package imap

import (
	"context"
	"fmt"
	"sort"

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
		// The message's own text, folded into this same round trip so each
		// row's preview snippet (snippet.go) never costs a second FETCH —
		// Peek so listing a folder never has the side effect of marking
		// anything \Seen. Deliberately NOT a server-side partial/byte-range
		// fetch (no Partial field) despite snippet.go only ever needing a
		// small prefix: Greenmail (this project's own docker-compose.dev.yml
		// dev/test IMAP server) sends a non-RFC-3501-compliant response for
		// a partial BODY[] fetch -- it omits the SP the grammar requires
		// between the echoed "<offset>" and the literal's "{size}"
		// (`BODY[TEXT]<0>{50}` instead of `BODY[TEXT]<0> {50}`) -- which
		// go-imap's decoder correctly rejects, failing the *entire* FETCH
		// command, not just the snippet. mapFetchMessageBuffer truncates the
		// received bytes to snippetByteBudget itself instead, trading "the
		// server also limits wire bytes transferred" for "listing a folder
		// with unusually large message bodies (e.g. inline base64 content
		// living in the TEXT section) transfers more than snippetByteBudget
		// over the wire before truncation" -- acceptable for now given a
		// server-side partial fetch isn't safely usable against every real
		// server this app might connect to, confirmed for at least one.
		BodySection: []*imap.FetchItemBodySection{
			{
				Specifier: imap.PartSpecifierText,
				Peek:      true,
			},
		},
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

	// Explicitly sort most-recent-first (per contracts/engine.go.md), rather
	// than trusting the server's FETCH response order: a UID/sequence FETCH
	// for "1:*" is returned in ascending sequence-number order by real
	// servers (oldest first), not descending, and nothing about RFC 3501
	// guarantees FETCH response order matches Envelope.Date anyway (e.g.
	// backdated/misdated messages). UID descending is the tiebreaker for
	// messages sharing a Date (or missing one), keeping the order
	// deterministic and consistent with the UID-cursor pagination below.
	sort.SliceStable(summaries, func(i, j int) bool {
		di, dj := summaries[i].Envelope.Date, summaries[j].Envelope.Date
		if !di.Equal(dj) {
			return di.After(dj)
		}
		return summaries[i].UID > summaries[j].UID
	})

	// Cursor comparison mirrors the sort's own key/tiebreak (see FetchWindow's
	// doc comment): BeforeDate == nil means no cursor at all (first page).
	if window.BeforeDate != nil {
		cursor := *window.BeforeDate
		filtered := summaries[:0:0]
		for _, m := range summaries {
			if m.Envelope.Date.Before(cursor) ||
				(m.Envelope.Date.Equal(cursor) && m.UID < window.Before) {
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
			From:      mapAddresses(b.Envelope.From),
			To:        mapAddresses(b.Envelope.To),
			Cc:        mapAddresses(b.Envelope.Cc),
			Subject:   b.Envelope.Subject,
			Date:      b.Envelope.Date,
			MessageID: b.Envelope.MessageID,
		}
	}

	flags := make([]string, 0, len(b.Flags))
	for _, f := range b.Flags {
		flags = append(flags, string(f))
	}

	var snippet string
	// Only ever one entry in practice (ListMessages/Search each request
	// exactly one BODY[TEXT] item), but scan rather than index [0] so a
	// caller that requested no BodySection at all (none currently do, but
	// nothing here should panic if that ever changes) just yields "".
	for _, section := range b.BodySection {
		if section.Section != nil && section.Section.Specifier == imap.PartSpecifierText {
			// The fetch itself has no server-side byte limit (messages.go's
			// FetchOptions doc comment: a partial/byte-range request isn't
			// safely usable against every real IMAP server), so the budget
			// is enforced here instead, on whatever came back over the wire.
			raw := section.Bytes
			if len(raw) > snippetByteBudget {
				raw = raw[:snippetByteBudget]
			}
			snippet = buildSnippet(raw)
			break
		}
	}

	return MessageSummary{
		UID:      uint32(b.UID),
		Seq:      b.SeqNum,
		Envelope: env,
		Flags:    flags,
		Size:     uint32(b.RFC822Size),
		Snippet:  snippet,
	}
}

// mapAddresses maps a go-imap ENVELOPE address list into this package's
// Address type, preserving the display name alongside mailbox/host (unlike
// go-imap's own Address.Addr(), which discards the name).
func mapAddresses(addrs []imap.Address) []Address {
	out := make([]Address, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, Address{
			Name:    a.Name,
			Mailbox: a.Mailbox,
			Host:    a.Host,
		})
	}
	return out
}
