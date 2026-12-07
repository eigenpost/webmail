package live

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Mute on arrival: new mail replying to a conversation the person muted is
// marked read and muted as it arrives, and never notified. The notifier
// (and so Web Push), the folder watch and the list loads all run the same
// check, through one Muter.

const (
	// maxMuteMessages is the most new messages one check reads, the
	// newest; a larger burst (an import) is not worth the headers.
	maxMuteMessages = 50
	// maxMuteIDs is the most Message-IDs one check looks up, so one
	// SEARCH per folder stays small. A reply's own parent comes first.
	maxMuteIDs = 50
)

// MuteSession is what the check needs of a session; imap.Engine and the
// pool's leases have it.
type MuteSession interface {
	FolderKeywords(ctx context.Context, folder string) (bool, error)
	UnseenUIDs(ctx context.Context, folder string, uidValidity, fromUID uint32) ([]uint32, uint32, error)
	ReplyIDs(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error)
	ConversationFolders(ctx context.Context) ([]string, error)
	MutedIDs(ctx context.Context, folder string, ids []string) ([]string, error)
	SetFlagsUIDs(ctx context.Context, folder string, uidValidity uint32, uids []imap.UIDRange, add, remove []string) error
}

// Muter runs the arrival check and remembers, per account and folder, the
// UID it has checked up to, so the watch, the notifier and the next list
// load don't read the same mail's headers again. Safe for concurrent use;
// two checks of the same mail at once only store the same flags twice.
type Muter struct {
	mu    sync.Mutex
	marks map[muteKey]muteMark
}

type muteKey struct{ accountID, folder string }

// muteMark is where the last check of a folder ended: the UID after the
// newest message it read, under uidValidity.
type muteMark struct {
	uidValidity uint32
	next        uint32
}

// NewMuter returns a Muter with nothing checked yet.
func NewMuter() *Muter {
	return &Muter{marks: make(map[muteKey]muteMark)}
}

// mark returns where the last check of the folder ended.
func (m *Muter) mark(k muteKey) (muteMark, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mk, ok := m.marks[k]
	return mk, ok
}

// advance records that the folder is checked up to next, never moving
// a mark back under the same UIDVALIDITY.
func (m *Muter) advance(k muteKey, uidValidity, next uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mk, ok := m.marks[k]; ok && mk.uidValidity == uidValidity && mk.next >= next {
		return
	}
	m.marks[k] = muteMark{uidValidity: uidValidity, next: next}
}

// forget drops the folder's mark: its UIDVALIDITY changed.
func (m *Muter) forget(k muteKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.marks, k)
}

// Check mutes the unseen mail in folder from UID fromUID up (and past
// what earlier checks covered) whose In-Reply-To or References names a
// message carrying imap.KeywordMuted, in folder itself or in Sent or
// Archive: it stores \Seen and the keyword on it, and returns its UIDs.
// uidValidity is what the caller read fromUID under; 0 means the caller
// knows neither (a list load), and the check starts where the last one
// ended, or at the newest unseen mail. Folders that keep no keywords are
// left alone.
func (m *Muter) Check(ctx context.Context, s MuteSession, accountID, folder string, uidValidity, fromUID uint32) ([]uint32, error) {
	allowed, err := s.FolderKeywords(ctx, folder)
	if err != nil {
		return nil, fmt.Errorf("live: mute: %w", err)
	}
	if !allowed {
		return nil, nil
	}

	k := muteKey{accountID, folder}
	from, want := fromUID, uidValidity
	if mk, ok := m.mark(k); ok && (want == 0 || mk.uidValidity == want) {
		from, want = max(from, mk.next), mk.uidValidity
	}
	uids, validity, err := s.UnseenUIDs(ctx, folder, want, from)
	var stale *imap.ErrUIDValidityChanged
	if errors.As(err, &stale) && uidValidity == 0 {
		// Only the mark was out of date: start again from the newest mail.
		m.forget(k)
		from = fromUID
		uids, validity, err = s.UnseenUIDs(ctx, folder, 0, from)
	}
	if err != nil {
		return nil, fmt.Errorf("live: mute: %w", err)
	}
	if len(uids) == 0 {
		return nil, nil
	}
	newest := uids[len(uids)-1]
	if len(uids) > maxMuteMessages {
		uids = uids[len(uids)-maxMuteMessages:]
	}

	muted, err := mutedReplies(ctx, s, folder, validity, uids)
	if err != nil {
		return nil, err
	}
	if len(muted) > 0 {
		ranges := make([]imap.UIDRange, 0, len(muted))
		for _, uid := range muted {
			ranges = append(ranges, imap.UIDRange{First: uid, Last: uid})
		}
		if err := s.SetFlagsUIDs(ctx, folder, validity, ranges, []string{`\Seen`, imap.KeywordMuted}, nil); err != nil {
			return nil, fmt.Errorf("live: mute: %w", err)
		}
	}
	m.advance(k, validity, newest+1)
	return muted, nil
}

// mutedReplies returns which of uids (in folder, under uidValidity) reply
// to a muted message.
func mutedReplies(ctx context.Context, s MuteSession, folder string, uidValidity uint32, uids []uint32) ([]uint32, error) {
	replies, err := s.ReplyIDs(ctx, folder, uidValidity, uids)
	if err != nil {
		return nil, fmt.Errorf("live: mute: %w", err)
	}
	ids := muteLookups(uids, replies)
	if len(ids) == 0 {
		return nil, nil
	}

	lookIn := []string{folder}
	others, err := s.ConversationFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("live: mute: %w", err)
	}
	for _, f := range others {
		if !slices.Contains(lookIn, f) {
			lookIn = append(lookIn, f)
		}
	}

	found := make(map[string]bool)
	for _, f := range lookIn {
		muted, err := s.MutedIDs(ctx, f, ids)
		if err != nil {
			return nil, fmt.Errorf("live: mute: %w", err)
		}
		for _, id := range muted {
			found[id] = true
		}
		// What is found already needs no other folder's answer.
		ids = slices.DeleteFunc(ids, func(id string) bool { return found[id] })
		if len(ids) == 0 {
			break
		}
	}
	return repliesTo(uids, replies, found), nil
}

// muteLookups is the Message-IDs worth looking up for uids: each
// message's own (its parent, then older ancestors), taking one from every
// message in turn so one long References can't crowd out the others, at
// most maxMuteIDs, without repeats.
func muteLookups(uids []uint32, replies map[uint32][]string) []string {
	var out []string
	seen := make(map[string]bool)
	for depth := 0; len(out) < maxMuteIDs; depth++ {
		more := false
		for _, uid := range uids {
			ids := replies[uid]
			if depth >= len(ids) {
				continue
			}
			more = true
			if id := ids[depth]; !seen[id] {
				seen[id] = true
				out = append(out, id)
				if len(out) == maxMuteIDs {
					break
				}
			}
		}
		if !more {
			break
		}
	}
	return out
}

// repliesTo returns the uids whose reply headers name any id in muted.
func repliesTo(uids []uint32, replies map[uint32][]string, muted map[string]bool) []uint32 {
	var out []uint32
	for _, uid := range uids {
		if slices.ContainsFunc(replies[uid], func(id string) bool { return muted[id] }) {
			out = append(out, uid)
		}
	}
	return out
}
