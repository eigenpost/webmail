package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Search implements Engine.Search.
// For SearchScopeFolder it searches only folder, paged by q.Window. For
// SearchScopeAllFolders see searchAllFolders.
func (s *Session) Search(ctx context.Context, folder string, q SearchQuery) ([]SearchResult, []SearchFilter, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if q.Keyword == "" && q.Filters.IsZero() {
		return nil, nil, errors.New("imap: search: no keyword or filter")
	}

	if q.Scope == SearchScopeAllFolders {
		return s.searchAllFolders(ctx, q)
	}

	return s.searchFolder(ctx, folder, q)
}

// searchAllFolders searches every selectable folder in searchFolderLess
// order, newest UID first within each, sequentially on this Session's one
// connection. q.Window.Limit caps the total, and q.After
// resumes after the previous page's last result (specs/011 research.md R4,
// B18): because the folder order is fixed by name, a cursor whose folder
// has since been deleted still resumes at the right place. A listed folder
// the server refuses to SELECT is skipped with a warning instead of
// failing the whole search; any other failure is returned.
//
// A filter the server refuses in one folder is left out of the folders
// after it too: it is the same server, and asking again would only cost
// another refusal per folder.
func (s *Session) searchAllFolders(ctx context.Context, q SearchQuery) ([]SearchResult, []SearchFilter, error) {
	// Names only: one LIST, no per-folder STATUS.
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("imap: search: list folders: %w", err)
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
	filters := q.Filters
	var skipped []SearchFilter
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
			return nil, nil, fmt.Errorf("imap: search: select %q: %w", name, err)
		}

		r, refused, err := s.searchFolder(ctx, name, SearchQuery{Keyword: q.Keyword, Filters: filters, Scope: SearchScopeFolder, Window: window})
		if err != nil {
			return nil, nil, err
		}
		results = append(results, r...)
		skipped = append(skipped, refused...)
		filters = filters.without(refused)
		if limit > 0 && len(results) >= limit {
			break
		}
	}
	return results, skipped, nil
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
// a cheap UID SEARCH for q.Keyword (subject/sender/body) and q.Filters,
// apply q.Window to the matched UID set, and only then FETCH envelope data
// for the windowed subset -- unlike ListMessages, which
// fetches an entire folder and filters client-side afterward, a keyword
// match can return thousands of UIDs, so windowing happens before the
// expensive FETCH here.
func (s *Session) searchFolder(ctx context.Context, folder string, q SearchQuery) ([]SearchResult, []SearchFilter, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	// Results carry the folder's UIDVALIDITY, so actions on them can be
	// checked.
	_, uidValidity, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: search: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, nil, fmt.Errorf("imap: search: select %q: %w", folder, err)
	}

	terms := q.Filters.terms(s.selectedFolderLists(hasAttachmentKeyword))
	uids, skipped, err := s.searchUIDs(ctx, folder, q.Keyword, terms)
	if err != nil {
		return nil, nil, err
	}

	if len(uids) == 0 {
		return []SearchResult{}, skipped, nil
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
		return []SearchResult{}, skipped, nil
	}

	var fetchSet imap.UIDSet
	for _, uid := range windowed {
		fetchSet.AddNum(imap.UID(uid))
	}

	// Identical to ListMessages' own fetch shape (messages.go's
	// listMessagesFetchOptions), previews included (fetchSnippets below):
	// search results render through the same row markup on the frontend.
	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions())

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
			return nil, nil, fmt.Errorf("imap: search: fetch %q: %w", folder, err)
		}
		s.logger().Error("imap: search: FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, nil, fmt.Errorf("imap: search: fetch %q: %w", folder, &ErrUnavailable{Err: err})
	}

	// Build results in windowed's (most-recent-first) order explicitly,
	// rather than trusting the FETCH response order, since the windowed UID
	// set is generally non-contiguous (unlike ListMessages' full-range
	// fetch) and this package makes no assumption about how a server orders
	// FETCH responses for a discrete UID set.
	snippets, err := s.fetchSnippets(ctx, folder, buffers)
	if err != nil {
		return nil, nil, fmt.Errorf("imap: search: %w", err)
	}

	byUID := make(map[uint32]MessageSummary, len(buffers))
	for _, b := range buffers {
		summary := mapFetchMessageBuffer(b)
		summary.Snippet = snippets[summary.UID]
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

	s.logger().Debug("imap: searched", "accountID", s.AccountID, "folder", folder, "matches", len(matched), "returned", len(results), "skipped", skipped)

	return results, skipped, nil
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

// hasAttachmentKeyword is the keyword some servers set on mail with
// attachments (RFC 9051 §2.3.2). Searching for it is only worth it where
// the folder lists it: elsewhere nothing carries it.
const hasAttachmentKeyword = "$HasAttachment"

// filterTerm is one filter's search criteria, named so a refusal can be
// reported.
type filterTerm struct {
	name     SearchFilter
	criteria imap.SearchCriteria
}

// terms turns f into search criteria, one term per filter set, in a fixed
// order. attachmentKeyword says whether the selected folder lists
// $HasAttachment.
func (f SearchFilters) terms(attachmentKeyword bool) []filterTerm {
	var terms []filterTerm
	add := func(name SearchFilter, c imap.SearchCriteria) {
		terms = append(terms, filterTerm{name: name, criteria: c})
	}
	header := func(key, value string) imap.SearchCriteria {
		return imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: key, Value: value}}}
	}

	if f.Unread {
		add(SearchFilterUnread, imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}})
	}
	if f.Flagged {
		add(SearchFilterFlagged, imap.SearchCriteria{Flag: []imap.Flag{imap.FlagFlagged}})
	}
	if f.Attachments {
		// Nearly all mail with real attachments is multipart/mixed. HEADER
		// matches a substring, so the boundary parameter after the type
		// doesn't get in the way.
		mixed := header("Content-Type", "multipart/mixed")
		if attachmentKeyword {
			add(SearchFilterAttachments, imap.SearchCriteria{Or: [][2]imap.SearchCriteria{
				{mixed, {Flag: []imap.Flag{hasAttachmentKeyword}}},
			}})
		} else {
			add(SearchFilterAttachments, mixed)
		}
	}
	if f.From != "" {
		add(SearchFilterFrom, header("From", f.From))
	}
	if f.To != "" {
		add(SearchFilterTo, imap.SearchCriteria{Or: [][2]imap.SearchCriteria{
			{header("To", f.To), header("Cc", f.To)},
		}})
	}
	if !f.Since.IsZero() {
		add(SearchFilterSince, imap.SearchCriteria{Since: searchDay(f.Since)})
	}
	if !f.Until.IsZero() {
		// BEFORE excludes its own day, and Until includes it.
		add(SearchFilterUntil, imap.SearchCriteria{Before: searchDay(f.Until).AddDate(0, 0, 1)})
	}
	if f.LargerBytes > 0 {
		add(SearchFilterLarger, imap.SearchCriteria{Larger: f.LargerBytes})
	}
	return terms
}

// searchDay is t's calendar day as midnight UTC. IMAP dates carry no time
// or zone, and go-imap writes the day in the value's own location, so
// pinning it to UTC keeps the day the caller meant.
func searchDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// without returns f with the named filters cleared.
func (f SearchFilters) without(names []SearchFilter) SearchFilters {
	for _, n := range names {
		switch n {
		case SearchFilterUnread:
			f.Unread = false
		case SearchFilterFlagged:
			f.Flagged = false
		case SearchFilterAttachments:
			f.Attachments = false
		case SearchFilterFrom:
			f.From = ""
		case SearchFilterTo:
			f.To = ""
		case SearchFilterSince:
			f.Since = time.Time{}
		case SearchFilterUntil:
			f.Until = time.Time{}
		case SearchFilterLarger:
			f.LargerBytes = 0
		}
	}
	return f
}

// matchCriteria ANDs the keyword criteria (nil for none) with every
// filter term into one search.
func matchCriteria(keyword *imap.SearchCriteria, terms []filterTerm) *imap.SearchCriteria {
	c := &imap.SearchCriteria{}
	if keyword != nil {
		c.And(keyword)
	}
	for i := range terms {
		c.And(&terms[i].criteria)
	}
	return c
}

// selectedFolderLists reports whether the selected folder's SELECT listed
// flag in FLAGS or PERMANENTFLAGS. Flags compare case-insensitively
// (RFC 9051 §2.3.2).
func (s *Session) selectedFolderLists(flag string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.selectedFlags, func(f string) bool { return strings.EqualFold(f, flag) })
}

// searchUIDs runs the search for keyword (may be empty) and terms in the
// selected folder and returns the matching UIDs (ascending) and the
// filters the server refused.
//
// Everything goes in one UID SEARCH, which is all-or-nothing: if the
// server answers BAD to any part of it, the whole search fails. Greenmail
// 2.1.0 does exactly that for FROM values its address parser can't read
// -- anything containing a space, ":", ",", ";" or "(" (probed live
// 2026-10-11). So on BAD, each filter is tried on its own to find the ones
// the server refuses; those are dropped and reported, and the rest are
// searched. If the keyword is still refused, its fields are searched one
// at a time (searchKeywordFields).
func (s *Session) searchUIDs(ctx context.Context, folder, keyword string, terms []filterTerm) ([]imap.UID, []SearchFilter, error) {
	var kw *imap.SearchCriteria
	if keyword != "" {
		kw = searchCriteriaFor(keyword)
	}
	uids, combinedErr := s.uidSearch(ctx, matchCriteria(kw, terms))
	if combinedErr == nil {
		return uids, nil, nil
	}
	if !isBadResponse(combinedErr) {
		return nil, nil, s.searchError(folder, combinedErr)
	}
	s.logger().Info("imap: search: combined query rejected; narrowing down", "accountID", s.AccountID, "folder", folder, "error", combinedErr)

	accepted, skipped, err := s.probeFilters(ctx, folder, terms)
	if err != nil {
		return nil, nil, err
	}

	if kw == nil {
		if len(skipped) == 0 {
			// Each filter alone is fine but not together: nothing to drop.
			return nil, nil, fmt.Errorf("imap: search: %q: server rejected the filters together: %w", folder, &ErrUnavailable{Err: combinedErr})
		}
		if len(accepted) == 0 {
			// Searching with no criteria left would list the whole
			// folder as if it matched.
			return nil, nil, fmt.Errorf("imap: search: %q: server rejected every filter: %w", folder, &ErrUnavailable{Err: errors.New("every filter refused")})
		}
		uids, err := s.uidSearch(ctx, matchCriteria(nil, accepted))
		if err != nil {
			return nil, nil, s.searchError(folder, err)
		}
		return uids, skipped, nil
	}

	if len(skipped) > 0 {
		// The refusal may have been the filters' alone: try the keyword
		// whole again before splitting it.
		uids, err := s.uidSearch(ctx, matchCriteria(kw, accepted))
		if err == nil {
			return uids, skipped, nil
		}
		if !isBadResponse(err) {
			return nil, nil, s.searchError(folder, err)
		}
	}
	uids, err = s.searchKeywordFields(ctx, folder, keyword, accepted)
	if err != nil {
		return nil, nil, err
	}
	return uids, skipped, nil
}

// probeFilters searches for each term on its own and splits terms into
// those the server accepts and the names of those it answers BAD to. It
// runs only after a refusal, so the extra round trips are rare.
func (s *Session) probeFilters(ctx context.Context, folder string, terms []filterTerm) (accepted []filterTerm, refused []SearchFilter, err error) {
	for _, t := range terms {
		_, err := s.uidSearch(ctx, matchCriteria(nil, []filterTerm{t}))
		switch {
		case err == nil:
			accepted = append(accepted, t)
		case isBadResponse(err):
			s.logger().Info("imap: search: server rejected a filter; dropping it", "accountID", s.AccountID, "folder", folder, "filter", t.name)
			refused = append(refused, t.name)
		default:
			return nil, nil, s.searchError(folder, err)
		}
	}
	return accepted, refused, nil
}

// searchKeywordFields searches each of the keyword's fields (subject,
// sender, body) on its own, each ANDed with terms, and merges the results.
// A field the server rejects is skipped, so one field's quirk costs only
// that field's matches instead of the whole search.
func (s *Session) searchKeywordFields(ctx context.Context, folder, keyword string, terms []filterTerm) ([]imap.UID, error) {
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
	var lastBad error
	for _, f := range fields {
		got, err := s.uidSearch(ctx, matchCriteria(f.criteria, terms))
		if err != nil {
			if isBadResponse(err) {
				s.logger().Info("imap: search: server rejected one field; skipping it", "accountID", s.AccountID, "folder", folder, "field", f.name)
				lastBad = err
				continue
			}
			return nil, s.searchError(folder, err)
		}
		answered++
		for _, u := range got {
			merged.AddNum(u)
		}
	}
	if answered == 0 {
		return nil, fmt.Errorf("imap: search: %q: server rejected every search field: %w", folder, &ErrUnavailable{Err: lastBad})
	}
	nums, ok := merged.Nums()
	if !ok {
		// Only a set holding "*" has no list of numbers, and this one
		// holds only UIDs the server returned.
		return nil, fmt.Errorf("imap: search: %q: merged results not a plain UID list", folder)
	}
	return nums, nil
}

// searchError logs a failed SEARCH and wraps it: a canceled context stays
// itself, anything else means the server couldn't be used.
func (s *Session) searchError(folder string, err error) error {
	if isCtxErr(err) {
		s.logger().Info("imap: search: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("imap: search: %q: %w", folder, err)
	}
	s.logger().Error("imap: search: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
	return fmt.Errorf("imap: search: %q: %w", folder, &ErrUnavailable{Err: err})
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
