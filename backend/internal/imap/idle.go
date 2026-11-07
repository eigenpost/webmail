package imap

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// FolderState is what a watcher knows about a folder between two deltas
// (specs/010 research.md §10).
type FolderState struct {
	UIDValidity uint32
	// UIDs are the folder's messages, ascending.
	UIDs []uint32
	// ModSeq is the folder's HIGHESTMODSEQ; 0 when the server has no
	// CONDSTORE.
	ModSeq uint64
	// UIDNext is the folder's UIDNEXT: with the message count it tells
	// whether anything was added or removed without listing the UIDs.
	UIDNext uint32
}

// FlagChange is one message's flags after a change.
type FlagChange struct {
	UID   uint32
	Flags []string
}

// FolderDelta is what changed in a folder between two FolderStates.
type FolderDelta struct {
	New     []uint32
	Removed []uint32
	Flags   []FlagChange
	// FlagsUnknown is set when the server has no CONDSTORE, so flag changes
	// can't be listed: the client refetches what it shows instead.
	FlagsUnknown bool
	// Reset is set when the folder's UIDVALIDITY changed: every UID the
	// client holds is meaningless and it must reload.
	Reset bool
}

// Empty reports whether d holds no change at all.
func (d FolderDelta) Empty() bool {
	return len(d.New) == 0 && len(d.Removed) == 0 && len(d.Flags) == 0 && !d.FlagsUnknown && !d.Reset
}

// ErrFolderGone is returned by FolderDelta when the folder no longer exists
// (deleted or renamed).
var ErrFolderGone = errors.New("imap: folder no longer exists")

// EnableUnilateralNotifications makes the session signal WaitForChange
// whenever the server reports a change unprompted. It must be called before
// Connect: go-imap takes the handler at connect time.
func (s *Session) EnableUnilateralNotifications() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notify == nil {
		s.notify = make(chan struct{}, 1)
	}
}

// unilateralHandler turns unprompted EXISTS, EXPUNGE and FETCH responses
// into a signal on s.notify. They are triggers only: FolderDelta works out
// what changed, so a missed or extra signal can't corrupt anything.
func (s *Session) unilateralHandler() *imapclient.UnilateralDataHandler {
	ch := s.notify
	if ch == nil {
		return nil
	}
	// Captured now (called from connectLocked with s.mu held): the handler
	// runs on go-imap's read goroutine, which must not read s's fields.
	log, accountID := s.logger(), s.AccountID
	signal := func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return &imapclient.UnilateralDataHandler{
		Expunge: func(uint32) { signal() },
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				signal()
			}
		},
		Fetch: func(msg *imapclient.FetchMessageData) {
			// Must be consumed, or the reader stalls. The data is only a
			// trigger, so a failed read is logged, not acted on.
			if _, err := msg.Collect(); err != nil {
				log.Debug("imap: unilateral fetch: collect", "accountID", accountID, "error", err)
			}
			signal()
		},
	}
}

// SupportsIdle reports whether the server advertises IDLE (RFC 2177) and
// this session was set up to receive its notifications.
func (s *Session) SupportsIdle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notify != nil && (s.capabilities["IDLE"] || s.capabilities["IMAP4rev2"])
}

// IdleNotificationsDelayed reports whether the server is known to deliver
// IDLE notifications late: Gmail (X-GM-EXT-1) reported a new INBOX message
// about 30 s after it arrived, and nothing at all for its Drafts label
// (probed 2026-10-11). Watchers then also check every few seconds.
func (s *Session) IdleNotificationsDelayed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capabilities["X-GM-EXT-1"]
}

// WaitForChange idles on the selected folder until the server reports a
// change (true), refresh passes (false: the caller re-checks anyway and
// idles again, as Gmail ends idles after about 10 minutes), or ctx ends.
// The session must have been set up with EnableUnilateralNotifications and
// have a folder selected (FolderDelta does both of the latter).
func (s *Session) WaitForChange(ctx context.Context, refresh time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || s.notify == nil {
		return false, &ErrUnavailable{Err: errors.New("session not set up for idling")}
	}
	conn := s.conn

	// A change reported during the last delta: re-check right away.
	select {
	case <-s.notify:
		return true, nil
	default:
	}

	var idle *imapclient.IdleCommand
	if err := s.awaitLocked(ctx, conn, func(c *imapclient.Client) error {
		var err error
		idle, err = c.Idle()
		return err
	}); err != nil {
		s.noteResultLocked(conn, err)
		return false, fmt.Errorf("imap: idle: %w", err)
	}

	timer := time.NewTimer(refresh)
	defer timer.Stop()
	changed := false
	var waitErr error
	select {
	case <-s.notify:
		changed = true
	case <-timer.C:
	case <-ctx.Done():
		waitErr = ctx.Err()
	case <-conn.Closed():
		waitErr = errors.New("connection closed while idling")
	}

	if waitErr == nil || !connClosed(conn) {
		if err := idle.Close(); err == nil {
			// Bounded: a server that never answers DONE must not hang the
			// watcher (awaitLocked closes the connection on timeout).
			doneCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = s.awaitLocked(doneCtx, conn, func(*imapclient.Client) error { return idle.Wait() })
			cancel()
			if waitErr == nil {
				waitErr = err
			}
		} else if waitErr == nil {
			waitErr = err
		}
	}
	s.noteResultLocked(conn, waitErr)
	if waitErr != nil {
		if isCtxErr(waitErr) {
			return false, waitErr
		}
		return false, fmt.Errorf("imap: idle: %w", &ErrUnavailable{Err: waitErr})
	}
	return changed, nil
}

// FolderDelta selects folder afresh and compares it with prev: new and
// removed UIDs from a UID SEARCH, and with CONDSTORE the flags of messages
// changed since prev.ModSeq. With prev nil it only takes the first
// snapshot. The folder stays selected, ready for WaitForChange.
func (s *Session) FolderDelta(ctx context.Context, folder string, prev *FolderState) (FolderState, FolderDelta, error) {
	s.ResetSelection()
	data, err := s.selectFolder(ctx, folder)
	if err != nil {
		if IsNonexistent(err) {
			return FolderState{}, FolderDelta{}, fmt.Errorf("imap: folder delta %q: %w", folder, ErrFolderGone)
		}
		return FolderState{}, FolderDelta{}, fmt.Errorf("imap: folder delta %q: %w", folder, err)
	}
	state := FolderState{UIDValidity: data.UIDValidity, ModSeq: data.HighestModSeq, UIDNext: uint32(data.UIDNext)}

	// Nothing added or removed (same UIDNEXT and count) and, with
	// CONDSTORE, no flag changed: the SELECT alone answers, which keeps
	// frequent checks cheap (Gmail, see IdleNotificationsDelayed).
	if prev != nil && prev.UIDValidity == state.UIDValidity && state.UIDNext != 0 &&
		state.UIDNext == prev.UIDNext && data.NumMessages == uint32(len(prev.UIDs)) {
		state.UIDs = prev.UIDs
		if state.ModSeq != 0 && state.ModSeq == prev.ModSeq {
			return state, FolderDelta{}, nil
		}
		if prev.ModSeq == 0 || state.ModSeq == 0 {
			return state, FolderDelta{FlagsUnknown: true}, nil
		}
		changes, err := s.flagsChangedSince(ctx, prev.ModSeq)
		if err != nil {
			return FolderState{}, FolderDelta{}, fmt.Errorf("imap: folder delta %q: %w", folder, err)
		}
		return state, FolderDelta{Flags: changes}, nil
	}

	var search *imap.SearchData
	if err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		search, err = c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		return err
	}); err != nil {
		return FolderState{}, FolderDelta{}, fmt.Errorf("imap: folder delta %q: search: %w", folder, err)
	}
	for _, uid := range search.AllUIDs() {
		state.UIDs = append(state.UIDs, uint32(uid))
	}
	sort.Slice(state.UIDs, func(i, j int) bool { return state.UIDs[i] < state.UIDs[j] })

	if prev == nil {
		return state, FolderDelta{}, nil
	}
	if prev.UIDValidity != state.UIDValidity {
		return state, FolderDelta{Reset: true}, nil
	}

	var delta FolderDelta
	delta.New, delta.Removed = diffUIDs(prev.UIDs, state.UIDs)

	switch {
	case prev.ModSeq == 0 || state.ModSeq == 0:
		delta.FlagsUnknown = true
	case state.ModSeq > prev.ModSeq:
		changes, err := s.flagsChangedSince(ctx, prev.ModSeq)
		if err != nil {
			return FolderState{}, FolderDelta{}, fmt.Errorf("imap: folder delta %q: %w", folder, err)
		}
		isNew := make(map[uint32]bool, len(delta.New))
		for _, uid := range delta.New {
			isNew[uid] = true
		}
		for _, c := range changes {
			if !isNew[c.UID] {
				delta.Flags = append(delta.Flags, c)
			}
		}
	}
	return state, delta, nil
}

// flagsChangedSince returns the flags of every message whose mod-sequence
// is above modSeq (RFC 7162 CHANGEDSINCE).
func (s *Session) flagsChangedSince(ctx context.Context, modSeq uint64) ([]FlagChange, error) {
	var all imap.UIDSet
	all.AddRange(1, 0)
	var bufs []*imapclient.FetchMessageBuffer
	if err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		bufs, err = c.Fetch(all, &imap.FetchOptions{UID: true, Flags: true, ModSeq: true, ChangedSince: modSeq}).Collect()
		return err
	}); err != nil {
		return nil, fmt.Errorf("fetch changed flags: %w", err)
	}
	changes := make([]FlagChange, 0, len(bufs))
	for _, b := range bufs {
		flags := make([]string, 0, len(b.Flags))
		for _, f := range b.Flags {
			flags = append(flags, string(f))
		}
		changes = append(changes, FlagChange{UID: uint32(b.UID), Flags: flags})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].UID < changes[j].UID })
	return changes, nil
}

// diffUIDs returns the UIDs only in next (added) and only in prev
// (removed); both inputs ascending.
func diffUIDs(prev, next []uint32) (added, removed []uint32) {
	i, j := 0, 0
	for i < len(prev) || j < len(next) {
		switch {
		case j == len(next) || (i < len(prev) && prev[i] < next[j]):
			removed = append(removed, prev[i])
			i++
		case i == len(prev) || next[j] < prev[i]:
			added = append(added, next[j])
			j++
		default:
			i++
			j++
		}
	}
	return added, removed
}

// FolderStatus returns folder's message and unseen counts from STATUS,
// without selecting it.
func (s *Session) FolderStatus(ctx context.Context, folder string) (messages, unseen uint32, err error) {
	var data *imap.StatusData
	if err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.Status(folder, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
		return err
	}); err != nil {
		return 0, 0, fmt.Errorf("imap: status %q: %w", folder, err)
	}
	if data.NumMessages != nil {
		messages = *data.NumMessages
	}
	if data.NumUnseen != nil {
		unseen = *data.NumUnseen
	}
	return messages, unseen, nil
}

// IsNonexistent reports whether err is the server saying a folder doesn't
// exist (NO [NONEXISTENT], or the wording of servers that omit the code).
func IsNonexistent(err error) bool {
	var imapErr *imap.Error
	if !errors.As(err, &imapErr) {
		return false
	}
	if imapErr.Code == imap.ResponseCodeNonExistent {
		return true
	}
	text := strings.ToLower(imapErr.Text)
	return strings.Contains(text, "doesn't exist") || strings.Contains(text, "does not exist") ||
		strings.Contains(text, "unknown mailbox") || strings.Contains(text, "no such mailbox")
}
