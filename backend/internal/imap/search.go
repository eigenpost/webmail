package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Search implements Engine.Search (contracts/search-folder-engine.go.md).
// For SearchScopeFolder it searches only folder, paged by q.Window. For
// SearchScopeAllFolders see searchAllFolders.
func (s *Session) Search(ctx context.Context, folder string, q SearchQuery) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if q.Scope == SearchScopeAllFolders {
		return s.searchAllFolders(ctx, q)
	}

	return s.searchFolder(ctx, folder, q)
}

// searchAllFolders searches every selectable folder in searchFolderLess
// order, newest UID first within each, sequentially on this Session's one
// connection (research.md §2). q.Window.Limit caps the total, and q.After
// resumes after the previous page's last result (specs/011 research.md R4,
// B18): because the folder order is fixed by name, a cursor whose folder
// has since been deleted still resumes at the right place. A listed folder
// the server refuses to SELECT is skipped with a warning instead of
// failing the whole search; any other failure is returned.
func (s *Session) searchAllFolders(ctx context.Context, q SearchQuery) ([]SearchResult, error) {
	// Names only: one LIST, no per-folder STATUS (B22).
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("imap: search: list folders: %w", err)
	}

	names := make([]string, 0, len(folders))
	for _, f := range folders {
		if !isNoSelectFolder(f) {
			names = append(names, f.Name)
		}
	}
	slices.SortFunc(names, searchFolderCompare)

	limit := q.Window.Limit
	results := []SearchResult{}
	for _, name := range names {
		window := FetchWindow{}
		if q.After != nil {
			switch c := searchFolderCompare(name, q.After.Folder); {
			case c < 0:
				continue // already returned on an earlier page
			case c == 0:
				if q.After.UID <= 1 {
					continue // nothing below the cursor in this folder
				}
				window.Before = q.After.UID
			}
		}
		if limit > 0 {
			window.Limit = limit - len(results)
		}

		if _, err := s.selectFolder(ctx, name); err != nil {
			var notFound *ErrNotFound
			if errors.As(err, &notFound) {
				s.logger().Warn("imap: search: skipping a folder the server won't select", "accountID", s.AccountID, "folder", name, "error", err)
				continue
			}
			return nil, fmt.Errorf("imap: search: select %q: %w", name, err)
		}

		r, err := s.searchFolder(ctx, name, SearchQuery{Keyword: q.Keyword, Scope: SearchScopeFolder, Window: window})
		if err != nil {
			return nil, err
		}
		results = append(results, r...)
		if limit > 0 && len(results) >= limit {
			break
		}
	}
	return results, nil
}

// searchFolderCompare orders folders for all-folders search: INBOX first,
// then by name (byte order). The order depends only on the names, not on
// the order LIST happens to return them in, so a folder:uid cursor means
// the same position on every page.
func searchFolderCompare(a, b string) int {
	aInbox, bInbox := strings.EqualFold(a, "INBOX"), strings.EqualFold(b, "INBOX")
	switch {
	case aInbox && bInbox:
		return 0
	case aInbox:
		return -1
	case bInbox:
		return 1
	}
	return strings.Compare(a, b)
}

// isNoSelectFolder reports whether f carries \Noselect or \NonExistent:
// such folders can't be searched.
func isNoSelectFolder(f Folder) bool {
	for _, a := range f.Attributes {
		if strings.EqualFold(a, string(imap.MailboxAttrNoSelect)) || strings.EqualFold(a, string(imap.MailboxAttrNonExistent)) {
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

	// Results carry the folder's UIDVALIDITY, so actions on them can be
	// checked (specs/012).
	_, uidValidity, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: search: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, fmt.Errorf("imap: search: select %q: %w", folder, err)
	}

	uids, err := s.searchKeywordUIDs(ctx, folder, q.Keyword)
	if err != nil {
		return nil, err
	}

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
	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions(s.partialFetchSafe()))

	var buffers []*imapclient.FetchMessageBuffer
	err = s.runReadCommand(ctx, func(c *imapclient.Client) error {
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
		results = append(results, SearchResult{Folder: folder, UIDValidity: uidValidity, Message: summary})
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

// searchKeywordUIDs runs the keyword search in the selected folder and
// returns the matching UIDs (ascending).
//
// The combined OR query (subject, sender, body) is all-or-nothing at the
// command level: if the server rejects any part of it with BAD, the whole
// search fails. Greenmail 2.1.0 does exactly that for FROM values its
// address parser can't read -- anything containing a space, ":", ",", ";"
// or "(" (probed live 2026-10-11), so every multi-word search failed. On
// BAD, each field is searched on its own and the results are merged; a
// field the server rejects is skipped, so one field's quirk costs only that
// field's matches instead of the whole search.
func (s *Session) searchKeywordUIDs(ctx context.Context, folder, keyword string) ([]imap.UID, error) {
	uids, err := s.uidSearch(ctx, searchCriteriaFor(keyword))
	if err == nil {
		return uids, nil
	}
	if isCtxErr(err) {
		s.logger().Info("imap: search: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: search: %q: %w", folder, err)
	}
	if !isBadResponse(err) {
		s.logger().Error("imap: search: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: search: %q: %w", folder, &ErrUnavailable{Err: err})
	}

	s.logger().Info("imap: search: combined query rejected; searching fields separately", "accountID", s.AccountID, "folder", folder, "error", err)
	fields := []struct {
		name     string
		criteria *imap.SearchCriteria
	}{
		{"subject", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: keyword}}}},
		{"from", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: keyword}}}},
		{"body", &imap.SearchCriteria{Body: []string{keyword}}},
	}
	var merged imap.UIDSet
	answered := 0
	for _, f := range fields {
		got, err := s.uidSearch(ctx, f.criteria)
		if err != nil {
			if isCtxErr(err) {
				return nil, fmt.Errorf("imap: search: %q: %w", folder, err)
			}
			if isBadResponse(err) {
				s.logger().Info("imap: search: server rejected one field; skipping it", "accountID", s.AccountID, "folder", folder, "field", f.name)
				continue
			}
			s.logger().Error("imap: search: SEARCH failed", "accountID", s.AccountID, "folder", folder, "field", f.name, "error", err)
			return nil, fmt.Errorf("imap: search: %q: %w", folder, &ErrUnavailable{Err: err})
		}
		answered++
		for _, u := range got {
			merged.AddNum(u)
		}
	}
	if answered == 0 {
		return nil, fmt.Errorf("imap: search: %q: server rejected every search field: %w", folder, &ErrUnavailable{Err: err})
	}
	nums, _ := merged.Nums()
	return nums, nil
}

// uidSearch issues one UID SEARCH in the selected folder.
func (s *Session) uidSearch(ctx context.Context, criteria *imap.SearchCriteria) ([]imap.UID, error) {
	var searchData *imap.SearchData
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return err
		}
		searchData = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return searchData.AllUIDs(), nil
}

// isBadResponse reports whether err is the server's tagged BAD response
// (it rejected the command's syntax/arguments), as opposed to NO or a
// connection failure.
func isBadResponse(err error) bool {
	var imapErr *imap.Error
	return errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeBad
}
