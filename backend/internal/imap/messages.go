package imap

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ListMessages returns message summaries for the given folder, most recent
// first, bounded by window. Implements Engine.ListMessages
// (contracts/engine.go.md). Per the contract, this issues a live IMAP round
// trip on every call (SELECT/EXAMINE as needed, then FETCH) and never caches
// results across calls.
//
// research.md §20 (2026-08-08 revision): this used to FETCH every message in
// the folder ("1:*") on every call and apply window client-side afterward --
// fine against a small test mailbox, but against a real account with years
// of accumulated mail (confirmed live: a multi-minute hang against a real
// Gmail INBOX) that one FETCH grows to cover the whole mailbox before
// windowing ever gets a chance to matter. This now mirrors Search's own
// cheap-enumerate-then-bounded-fetch shape (search.go): when the server
// supports the SORT extension (RFC 5256; Greenmail, Stalwart and Dovecot do
// -- Gmail does NOT, see below), get a
// cheap, already-correctly-date-ordered UID list with `UID SORT` (no
// envelope/body data at all), window *that* list, and FETCH the full
// per-message data only for the resulting handful of UIDs.
//
// Without SORT (Gmail: its CAPABILITY has no SORT, confirmed live
// 2026-10-11 by specs/009's provider tests), messages are listed newest
// *arrival* first instead -- UID descending, the order the server received
// them, which is also the order Gmail's own web UI uses. The enumeration is
// one UID SEARCH (UIDs only) and the cursor is window.Before alone, so a
// page still FETCHes only window.Limit messages. Ordering by envelope Date
// here would need every message's Date first: the old full-scan fallback did
// exactly that and never finished on a ~12,000-message Gmail INBOX.
//
// The full scan remains only for the rare case where a capability-advertised
// SORT fails, or a page's cursor UID can no longer be found in the
// freshly-sorted list (e.g. that message was deleted between two page loads)
// -- see windowSortedUIDs' doc comment.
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
	// no fresh SELECT issued), fall through as usual — an empty mailbox
	// simply yields zero SORT/FETCH results either way.
	if selectData != nil && selectData.NumMessages == 0 {
		return []MessageSummary{}, nil
	}

	if s.sortAvailable(ctx) {
		orderedUIDs, err := s.sortedUIDsNewestFirst(ctx)
		if err != nil {
			if isCtxErr(err) {
				s.logger().Info("imap: list messages: sort canceled", "accountID", s.AccountID, "folder", folder, "error", err)
				return nil, fmt.Errorf("imap: list messages: sort %q: %w", folder, err)
			}
			// Not a hard failure: a capability-advertised SORT unexpectedly
			// erroring is unusual, but the full-scan fallback below is
			// still a completely valid (if more expensive) way to answer
			// this same request, so degrade rather than fail the call.
			s.logger().Info("imap: list messages: SORT failed; falling back to full scan", "accountID", s.AccountID, "folder", folder, "error", err)
		} else if windowed, ok := windowSortedUIDs(orderedUIDs, window); ok {
			summaries, err := s.fetchSummariesForUIDs(ctx, folder, windowed)
			if err != nil {
				return nil, err
			}
			s.logger().Debug("imap: listed messages (sorted)", "accountID", s.AccountID, "folder", folder, "count", len(summaries))
			return summaries, nil
		}
		// windowSortedUIDs returning ok=false (cursor UID no longer present)
		// falls through to the full scan below.
		return s.listMessagesFullScan(ctx, folder, window)
	}

	return s.listMessagesByArrival(ctx, folder, window)
}

// listMessagesByArrival lists folder newest-arrival first (UID descending),
// for servers without SORT: one UID SEARCH for the UIDs below the cursor,
// then a FETCH of only the window.Limit highest. window.BeforeDate is
// ignored -- in this order the UID alone is an exact cursor, and it stays
// valid even if the cursor message itself was deleted meanwhile.
func (s *Session) listMessagesByArrival(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, error) {
	criteria := &imap.SearchCriteria{}
	if window.Before != 0 {
		if window.Before == 1 {
			return []MessageSummary{}, nil
		}
		var below imap.UIDSet
		below.AddRange(1, imap.UID(window.Before-1))
		criteria.UID = []imap.UIDSet{below}
	}

	var searchData *imap.SearchData
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return err
		}
		searchData = data
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list messages: search canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: list messages: search %q: %w", folder, err)
		}
		s.logger().Error("imap: list messages: UID SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: list messages: search %q: %w", folder, &ErrUnavailable{Err: err})
	}

	all := searchData.AllUIDs()
	uids := make([]uint32, 0, len(all))
	for _, u := range all {
		uids = append(uids, uint32(u))
	}
	// Highest UID first; RFC 3501 doesn't promise SEARCH result order.
	sort.Slice(uids, func(i, j int) bool { return uids[i] > uids[j] })
	if window.Limit > 0 && len(uids) > window.Limit {
		uids = uids[:window.Limit]
	}

	summaries, err := s.fetchSummariesForUIDs(ctx, folder, uids)
	if err != nil {
		return nil, err
	}
	s.logger().Debug("imap: listed messages (arrival order)", "accountID", s.AccountID, "folder", folder, "count", len(summaries))
	return summaries, nil
}

// sortedUIDsNewestFirst issues `UID SORT (REVERSE DATE) UTF-8 ALL`, returning
// every UID in the currently-selected mailbox in true envelope-date-
// descending order as the server itself computes it (RFC 5256) -- no
// envelope, flags, or body data, just the ordered UID list, which is cheap
// even against a huge mailbox since the server isn't fetching/returning any
// message content to produce it.
func (s *Session) sortedUIDsNewestFirst(ctx context.Context) ([]uint32, error) {
	var nums []uint32
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		got, err := c.UIDSort(&imapclient.SortOptions{
			SearchCriteria: &imap.SearchCriteria{},
			SortCriteria:   []imapclient.SortCriterion{{Key: imapclient.SortKeyDate, Reverse: true}},
		}).Wait()
		if err != nil {
			return err
		}
		nums = got
		return nil
	})
	return nums, err
}

// windowSortedUIDs applies window to orderedUIDs (already newest-first per
// sortedUIDsNewestFirst) by position rather than by comparing dates: since
// the server has already produced a correctly-ordered list (ties included,
// however it broke them), "the page after the one ending in UID X" is
// simply "the slice starting right after X's position in this list" -- no
// date arithmetic, and no dependency on this package's own tiebreak rule
// matching the server's.
//
// Returns ok=false only when window.Before is non-zero (a page after the
// first) and that UID can no longer be found in orderedUIDs -- the message
// it pointed to was moved/expunged since the previous page was loaded. That
// specific race is rare enough (and correctness-only, never a crash or an
// infinite loop either way) that the caller falls back to a full re-scan for
// that one request rather than this function guessing an approximate
// resume point.
func windowSortedUIDs(orderedUIDs []uint32, window FetchWindow) (windowed []uint32, ok bool) {
	start := 0
	if window.Before != 0 {
		idx := -1
		for i, uid := range orderedUIDs {
			if uid == window.Before {
				idx = i
				break
			}
		}
		if idx == -1 {
			return nil, false
		}
		start = idx + 1
	}

	if start >= len(orderedUIDs) {
		return []uint32{}, true
	}

	end := len(orderedUIDs)
	if window.Limit > 0 && start+window.Limit < end {
		end = start + window.Limit
	}
	return orderedUIDs[start:end], true
}

// fetchSummariesForUIDs FETCHes full per-message data (the same fields
// listMessagesFullScan requests) for exactly uids, and returns the results
// in uids' own order -- FETCH response order for an arbitrary discrete UID
// set isn't guaranteed by RFC 3501, mirroring search.go's searchFolder's
// identical "build results in windowed's order explicitly" handling. Returns
// an empty slice without issuing a FETCH at all when uids is empty (e.g. a
// page past the end of the mailbox).
func (s *Session) fetchSummariesForUIDs(ctx context.Context, folder string, uids []uint32) ([]MessageSummary, error) {
	if len(uids) == 0 {
		return []MessageSummary{}, nil
	}

	var fetchSet imap.UIDSet
	for _, uid := range uids {
		fetchSet.AddNum(imap.UID(uid))
	}

	// options MUST be computed before entering runCommand's closure below,
	// not inside it: fetchOptionsFor -> condstoreAvailable -> Capabilities
	// takes s.mu itself via its own runCommand call, and s.mu is not
	// reentrant -- computing it inside the closure that already holds s.mu
	// (via this very runCommand call) deadlocks every call, silently, with
	// nothing ever reaching the wire (confirmed live while building this).
	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions(s.partialFetchSafe()))

	var buffers []*imapclient.FetchMessageBuffer
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(fetchSet, options).Collect()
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

	byUID := make(map[uint32]MessageSummary, len(buffers))
	for _, b := range buffers {
		summary := mapFetchMessageBuffer(b)
		byUID[summary.UID] = summary
	}

	summaries := make([]MessageSummary, 0, len(uids))
	for _, uid := range uids {
		if summary, ok := byUID[uid]; ok {
			summaries = append(summaries, summary)
		}
	}
	return summaries, nil
}

// listMessagesFetchOptions is the baseline *imap.FetchOptions every
// ListMessages path (sorted or full-scan) requests, factored out so both
// paths stay identical rather than risking drift between two copies.
//
// partial limits the TEXT section to snippetByteBudget bytes on the wire
// (BODY.PEEK[TEXT]<0.N>). Without it, a page containing a few large
// newsletters downloads megabytes just to build 2 KB previews: an INBOX
// page on Gmail took 11 s (specs/009 provider tests, 2026-10-11). Callers
// pass s.partialFetchSafe(), which is false only for servers known to
// answer partial fetches with a malformed response (Greenmail, below).
func listMessagesFetchOptions(partial bool) *imap.FetchOptions {
	opts := &imap.FetchOptions{
		Envelope:   true,
		Flags:      true,
		RFC822Size: true,
		UID:        true,
		// Extended BODYSTRUCTURE (disposition/filename data, not just MIME
		// types) folded into this same round trip so each row's attachment
		// indicator (mapFetchMessageBuffer's HasAttachments, attachments.go's
		// hasAttachment) never costs a second FETCH.
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		// The message's own text, folded into this same round trip so each
		// row's preview snippet (snippet.go) never costs a second FETCH —
		// Peek so listing a folder never has the side effect of marking
		// anything \Seen. Byte-limited to snippetByteBudget when partial is
		// set (see this function's doc comment); for servers where a
		// partial fetch isn't safe (Greenmail: malformed "<0>{50}" response,
		// which fails the whole FETCH), the full TEXT section is fetched and
		// mapFetchMessageBuffer truncates it to snippetByteBudget instead.
		BodySection: []*imap.FetchItemBodySection{
			{
				Specifier: imap.PartSpecifierText,
				Peek:      true,
			},
			// The message's own top-level Content-Type/Content-Transfer-
			// Encoding headers -- a second, separate section item, but
			// still the same single round trip. snippet.go's buildSnippet
			// needs these for a single-part message (e.g. a plain
			// text/html or quoted-printable email with no MIME multipart
			// structure at all): BODY[TEXT] is defined to exclude headers
			// entirely, so for a single-part message there is no
			// Content-Type visible anywhere in the TEXT section for
			// buildSnippet's existing embedded-multipart-header scan to
			// find -- confirmed live (2026-08-08, research.md §21): a
			// single-part quoted-printable HTML message showed up as raw,
			// undecoded markup in the preview because of exactly this.
			// This targeted HEADER.FIELDS request is cheap (a few dozen
			// bytes) and kept separate from snippetByteBudget's own
			// truncation of the TEXT section above.
			{
				Specifier:    imap.PartSpecifierHeader,
				HeaderFields: []string{"Content-Type", "Content-Transfer-Encoding"},
				Peek:         true,
			},
		},
	}
	if partial {
		opts.BodySection[0].Partial = &imap.SectionPartial{Offset: 0, Size: snippetByteBudget}
	}
	return opts
}

// listMessagesFullScan is ListMessages' original algorithm (research.md §20:
// now the fallback path for servers without SORT, or the rare cursor-UID-
// not-found race in windowSortedUIDs): FETCH every message in the folder
// ("1:*") and apply window client-side afterward. Still correct on its own,
// just not scalable to a large mailbox on its own -- see ListMessages' doc
// comment for why it's no longer the only path.
func (s *Session) listMessagesFullScan(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, error) {
	// Fetch the full UID range ("1:*") and apply the FetchWindow cursor/limit
	// client-side below. This avoids depending on the server's reported
	// UIDNEXT to determine the "newest" boundary, since UIDNEXT is not always
	// a tight/reliable bound and the SELECT response alone doesn't give us
	// the actual highest assigned UID.
	var uidSet imap.UIDSet
	uidSet.AddRange(1, 0) // 0 = "*" (unbounded)

	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions(s.partialFetchSafe()))

	var buffers []*imapclient.FetchMessageBuffer
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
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

	s.logger().Debug("imap: listed messages (full scan)", "accountID", s.AccountID, "folder", folder, "count", len(summaries))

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

	// ListMessages/Search each request exactly two BodySection items
	// (listMessagesFetchOptions): the message text (for the snippet body)
	// and the top-level Content-Type/Content-Transfer-Encoding headers
	// (snippet.go's single-part-message fallback, research.md §21) — scan
	// for both rather than assuming a fixed index, so a caller requesting
	// no/fewer BodySection items (none currently do, but nothing here
	// should panic if that ever changes) just yields zero values.
	var rawText, rawHeaders []byte
	for _, section := range b.BodySection {
		if section.Section == nil {
			continue
		}
		switch section.Section.Specifier {
		case imap.PartSpecifierText:
			rawText = section.Bytes
		case imap.PartSpecifierHeader:
			rawHeaders = section.Bytes
		}
	}
	// Greenmail answers BODY[HEADER.FIELDS ("Content-Type" ...)] -- the
	// quoted field names go-imap sends, valid per RFC 3501 -- with an empty
	// literal (unquoted names work; probed live 2026-10-11). Without these
	// headers a single-part quoted-printable message's preview showed raw
	// "caf=C3=A9". BODYSTRUCTURE, fetched in the same round trip, carries
	// the same facts for a single-part message, so rebuild them from it.
	if len(bytes.TrimSpace(rawHeaders)) == 0 {
		rawHeaders = contentHeadersFromBodyStructure(b.BodyStructure)
	}
	// The fetch is byte-limited server-side where that's safe
	// (listMessagesFetchOptions); the budget is enforced here too for the
	// servers where it isn't (Greenmail), on whatever came back. The
	// header-fields section is already just two short header lines —
	// nowhere near this budget in practice, so it isn't separately capped.
	if len(rawText) > snippetByteBudget {
		rawText = rawText[:snippetByteBudget]
	}
	snippet := buildSnippet(rawText, rawHeaders)

	return MessageSummary{
		UID:            uint32(b.UID),
		Seq:            b.SeqNum,
		Envelope:       env,
		Flags:          flags,
		Size:           uint32(b.RFC822Size),
		Snippet:        snippet,
		HasAttachments: hasAttachment(b.BodyStructure),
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

// contentHeadersFromBodyStructure renders a single-part message's
// Content-Type and Content-Transfer-Encoding as header lines, in the form
// buildSnippet expects from the HEADER.FIELDS section. It returns nil for a
// multipart message (its parts' headers sit inside BODY[TEXT] already) or
// when bs is unknown.
func contentHeadersFromBodyStructure(bs imap.BodyStructure) []byte {
	sp, ok := bs.(*imap.BodyStructureSinglePart)
	if !ok || sp.Type == "" {
		return nil
	}
	contentType := mime.FormatMediaType(sp.MediaType(), sp.Params)
	if contentType == "" {
		contentType = sp.MediaType()
	}
	headers := "Content-Type: " + contentType + "\r\n"
	if sp.Encoding != "" {
		headers += "Content-Transfer-Encoding: " + strings.ToLower(sp.Encoding) + "\r\n"
	}
	return []byte(headers)
}
