package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Search implements Engine.Search (contracts/search-folder-engine.go.md).
// For SearchScopeFolder it searches only folder; for SearchScopeAllFolders
// it enumerates every selectable folder via ListFolders and searches each in
// turn, sequentially reusing this Session's single connection (research.md
// §2 -- this package provisions exactly one connection per Session, so
// per-folder searches cannot run concurrently without a connection-pool
// change out of scope for this feature).
func (s *Session) Search(ctx context.Context, folder string, q SearchQuery) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if q.Scope == SearchScopeAllFolders {
		folders, err := s.ListFolders(ctx)
		if err != nil {
			return nil, fmt.Errorf("imap: search: list folders: %w", err)
		}

		results := []SearchResult{}
		for _, f := range folders {
			if isNoSelectFolder(f) {
				continue
			}
			r, err := s.searchFolder(ctx, f.Name, q)
			if err != nil {
				return nil, err
			}
			results = append(results, r...)
		}
		return results, nil
	}

	return s.searchFolder(ctx, folder, q)
}

// isNoSelectFolder reports whether f carries the \Noselect attribute
// (research.md §2: all-folders search skips these, matching ListFolders'
// own \Noselect handling in folders.go).
func isNoSelectFolder(f Folder) bool {
	for _, a := range f.Attributes {
		if a == string(imap.MailboxAttrNoSelect) {
			return true
		}
	}
	return false
}

// searchFolder performs one folder's worth of Search: SELECT folder, issue
// a cheap UID SEARCH for q.Keyword (subject/sender/body, research.md §1),
// apply q.Window to the matched UID set, and only then FETCH envelope data
// for the windowed subset (research.md §3) -- unlike ListMessages, which
// fetches an entire folder and filters client-side afterward, a keyword
// match can return thousands of UIDs, so windowing happens before the
// expensive FETCH here.
func (s *Session) searchFolder(ctx context.Context, folder string, q SearchQuery) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if _, err := s.selectFolder(ctx, folder); err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: search: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, fmt.Errorf("imap: search: select %q: %w", folder, err)
	}

	criteria := searchCriteriaFor(q.Keyword)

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
			s.logger().Info("imap: search: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: search: %q: %w", folder, err)
		}
		s.logger().Error("imap: search: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: search: %q: %w", folder, &ErrUnavailable{Err: err})
	}

	uids := searchData.AllUIDs()
	if len(uids) == 0 {
		return []SearchResult{}, nil
	}

	// imap.UIDSet.Nums() (which AllUIDs() wraps) always returns UIDs in
	// ascending order -- its underlying representation is a sorted range
	// list, regardless of the order the server actually wrote them in its
	// SEARCH response, so that ordering information can't be recovered
	// client-side. Reverse to "most recent first" (highest UID = newest,
	// the same convention ListMessages uses) before applying q.Window.
	matched := make([]uint32, len(uids))
	for i, u := range uids {
		matched[len(uids)-1-i] = uint32(u)
	}

	windowed := applySearchWindow(matched, q.Window)
	if len(windowed) == 0 {
		return []SearchResult{}, nil
	}

	var fetchSet imap.UIDSet
	for _, uid := range windowed {
		fetchSet.AddNum(imap.UID(uid))
	}

	// Identical to ListMessages' own fetch shape (messages.go's
	// listMessagesFetchOptions) — search results render through the exact
	// same row markup on the frontend, so they need the same envelope/
	// flags/size/BODYSTRUCTURE/snippet/top-level-Content-Type data, sharing
	// one definition rather than risking the two silently drifting apart
	// (research.md §21: this was one of two places the single-part-message
	// snippet fix had to land before the fix, now just one).
	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions())

	var buffers []*imapclient.FetchMessageBuffer
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		fetchCmd := c.Fetch(fetchSet, options)
		bufs, err := fetchCmd.Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: search: fetch canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: search: fetch %q: %w", folder, err)
		}
		s.logger().Error("imap: search: FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: search: fetch %q: %w", folder, &ErrUnavailable{Err: err})
	}

	// Build results in windowed's (most-recent-first) order explicitly,
	// rather than trusting the FETCH response order, since the windowed UID
	// set is generally non-contiguous (unlike ListMessages' full-range
	// fetch) and this package makes no assumption about how a server orders
	// FETCH responses for a discrete UID set.
	byUID := make(map[uint32]MessageSummary, len(buffers))
	for _, b := range buffers {
		summary := mapFetchMessageBuffer(b)
		byUID[summary.UID] = summary
	}

	results := make([]SearchResult, 0, len(windowed))
	for _, uid := range windowed {
		summary, ok := byUID[uid]
		if !ok {
			continue
		}
		results = append(results, SearchResult{Folder: folder, Message: summary})
	}

	s.logger().Debug("imap: searched", "accountID", s.AccountID, "folder", folder, "matches", len(matched), "returned", len(results))

	return results, nil
}

// applySearchWindow applies q's Before/Limit cursor to matched -- a UID list
// already ordered newest (highest UID) first -- before any FETCH is issued
// (research.md §3). Mirrors ListMessages' own Before/Limit filtering
// (messages.go), just applied to a UID list instead of already-fetched
// MessageSummary values.
func applySearchWindow(matched []uint32, window FetchWindow) []uint32 {
	if window.Before != 0 {
		filtered := matched[:0:0]
		for _, uid := range matched {
			if uid < window.Before {
				filtered = append(filtered, uid)
			}
		}
		matched = filtered
	}

	if window.Limit > 0 && len(matched) > window.Limit {
		matched = matched[:window.Limit]
	}

	return matched
}

// KNOWN ISSUE (found 2026-08-07, not yet fixed): a keyword containing a
// colon (e.g. "Re:") makes the combined OR query below come back as a
// blanket "BAD Search command not supported" from Greenmail 2.1.0 -- IMAP
// SEARCH is all-or-nothing at the command level, so this loses every
// field's results, not just FROM's, breaking the search entirely for any
// such keyword. Reproduced directly against the dev Greenmail instance via
// raw IMAP commands (bypassing this package and its own fake-server-backed
// tests, which don't replicate this quirk):
//
//	UID SEARCH FROM "x"    -> OK (no match, but accepted)
//	UID SEARCH FROM "Re:"  -> BAD Search command not supported
//
// SUBJECT and BODY search accept the same colon-containing value fine; only
// FROM's matcher rejects it. Colons are valid ASCII inside an IMAP search
// string (RFC 3501/9051 impose no such restriction), so this is a
// Greenmail-side parsing quirk, not a bug in the command this package
// builds -- but it's still a real user-facing "search is broken" failure
// for any keyword containing a colon, and other IMAP servers may have
// similar per-field strictness.
//
// Planned fix (not yet implemented): if the combined query below comes back
// as a StatusResponseTypeBad *imap.Error, retry Subject/From/Body as three
// independent UID SEARCH commands and union whatever UIDs come back,
// skipping (rather than aborting on) any one field that itself also comes
// back BAD. This confines one field's server-side quirk to just that field
// instead of losing the whole search.
//
// searchCriteriaFor builds the imap.SearchCriteria OR-tree over Subject/From
// headers and Body for keyword kw (research.md §1, FR-001's "subject,
// sender, and body" scope). imap.SearchCriteria.Or is [][2]SearchCriteria --
// exactly two branches per entry -- and, per the type's own doc comment,
// multiple Or entries in that slice are additional top-level criteria
// (ANDed together, same as any other repeated SearchCriteria field), not a
// flat multi-way OR. A genuine three-way "subject OR sender OR body" match
// therefore has to be a nested tree -- Subject OR (From OR Body) -- built
// from two of the library's two-term Or pairs, one nested inside the other,
// rather than two Or pairs placed side by side in the same slice (which
// would AND them: research.md §1's own code illustration renders this as a
// flat two-entry Or slice, but that renders as (Subject OR From) AND (From
// OR Body) once encoded onto the wire -- never matching a keyword that only
// appears in the body, contradicting FR-001 and this file's own tests, so
// this implementation nests instead, matching the surrounding prose's
// explicit "small nested tree" description).
func searchCriteriaFor(kw string) *imap.SearchCriteria {
	return &imap.SearchCriteria{
		Or: [][2]imap.SearchCriteria{
			{
				{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: kw}}},
				{
					Or: [][2]imap.SearchCriteria{
						{
							{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: kw}}},
							{Body: []string{kw}},
						},
					},
				},
			},
		},
	}
}
