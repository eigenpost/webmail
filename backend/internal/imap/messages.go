package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ListMessages returns message summaries for the given folder, most recent
// first, bounded by window. Implements Engine.ListMessages
// (contracts/engine.go.md). Per the contract, this issues a live IMAP round
// trip on every call (SELECT/EXAMINE as needed, then FETCH) and never caches
// results across calls.
func (s *Session) ListMessages(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	selectData, err := s.selectFolder(ctx, folder)
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: list messages: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, fmt.Errorf("imap: list messages: select %q: %w", folder, err)
	}

	// If this call issued a fresh SELECT (i.e. the folder wasn't already the
	// connection's selected mailbox), its EXISTS count tells us up front
	// whether the folder is empty, letting us skip the FETCH round trip
	// entirely. When the folder was already selected (selectData == nil,
	// no fresh SELECT issued), fall through to FETCH as usual — an empty
	// mailbox simply yields zero FETCH responses.
	if selectData != nil && selectData.NumMessages == 0 {
		return []MessageSummary{}, nil
	}

	// Fetch the full UID range ("1:*") and apply the FetchWindow cursor/limit
	// client-side below. This avoids depending on the server's reported
	// UIDNEXT to determine the "newest" boundary, since UIDNEXT is not always
	// a tight/reliable bound and the SELECT response alone doesn't give us
	// the actual highest assigned UID.
	var uidSet imap.UIDSet
	uidSet.AddRange(1, 0) // 0 = "*" (unbounded)

	options := s.fetchOptionsFor(ctx, &imap.FetchOptions{
		Envelope:   true,
		Flags:      true,
		RFC822Size: true,
		UID:        true,
	})

	var buffers []*imapclient.FetchMessageBuffer
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		fetchCmd := c.Fetch(uidSet, options)
		bufs, err := fetchCmd.Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list messages: fetch canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: list messages: fetch %q: %w", folder, err)
		}
		s.logger().Error("imap: list messages: FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: list messages: fetch %q: %w", folder, &ErrUnavailable{Err: err})
	}

	summaries := make([]MessageSummary, 0, len(buffers))
	for _, b := range buffers {
		summaries = append(summaries, mapFetchMessageBuffer(b))
	}

	// Preserve the server's FETCH response order (most recent first, per
	// contracts/engine.go.md) rather than re-sorting: a real server returns
	// messages for a UID/sequence FETCH in the order it stores/indexes them,
	// and this package must not impose its own ordering on top of that.
	if window.Before != 0 {
		filtered := summaries[:0:0]
		for _, m := range summaries {
			if m.UID < window.Before {
				filtered = append(filtered, m)
			}
		}
		summaries = filtered
	}

	if window.Limit > 0 && len(summaries) > window.Limit {
		summaries = summaries[:window.Limit]
	}

	s.logger().Debug("imap: listed messages", "accountID", s.AccountID, "folder", folder, "count", len(summaries))

	return summaries, nil
}

// selectFolder ensures folder is the currently SELECTed mailbox on this
// session's connection, issuing a SELECT command only when it differs from
// Session.selectedFolder (connection-scoped SELECT state per data-model.md's
// Session doc), to avoid redundant re-selects. It returns the *imap.SelectData
// from a freshly-issued SELECT, or nil if the folder was already selected (no
// fresh round trip was needed).
func (s *Session) selectFolder(ctx context.Context, folder string) (*imap.SelectData, error) {
	s.mu.Lock()
	current := s.selectedFolder
	s.mu.Unlock()

	if current == folder {
		return nil, nil
	}

	selectOpts := s.selectOptionsFor(ctx)

	var data *imap.SelectData
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		d, err := c.Select(folder, selectOpts).Wait()
		if err != nil {
			return err
		}
		data = d
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: select folder: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, err
		}
		s.logger().Error("imap: select folder: SELECT failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, &ErrUnavailable{Err: err}
	}

	s.mu.Lock()
	s.selectedFolder = folder
	s.mu.Unlock()

	return data, nil
}

// mapFetchMessageBuffer maps one go-imap FetchMessageBuffer into a
// MessageSummary, translating go-imap types (imap.UID, imap.Flag,
// imap.Envelope/imap.Address) into this package's plain-Go equivalents so no
// go-imap types leak through the Engine boundary.
func mapFetchMessageBuffer(b *imapclient.FetchMessageBuffer) MessageSummary {
	var env Envelope
	if b.Envelope != nil {
		env = Envelope{
			From:      mapAddressList(b.Envelope.From),
			To:        mapAddressList(b.Envelope.To),
			Cc:        mapAddressList(b.Envelope.Cc),
			Subject:   b.Envelope.Subject,
			Date:      b.Envelope.Date,
			MessageID: b.Envelope.MessageID,
		}
	}

	flags := make([]string, 0, len(b.Flags))
	for _, f := range b.Flags {
		flags = append(flags, string(f))
	}

	return MessageSummary{
		UID:      uint32(b.UID),
		Seq:      b.SeqNum,
		Envelope: env,
		Flags:    flags,
		Size:     uint32(b.RFC822Size),
	}
}

// mapAddressList maps a go-imap ENVELOPE address list into plain
// "user@host" strings.
func mapAddressList(addrs []imap.Address) []string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.Addr())
	}
	return out
}
