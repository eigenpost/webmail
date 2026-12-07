package imap

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ListMessages returns message summaries for the given folder, most recent
// first, bounded by window. Implements Engine.ListMessages with a live IMAP
// round trip on every call (SELECT/EXAMINE as needed, then FETCH); results
// are never cached across calls.
//
// History (2026-08-08): this used to FETCH every message in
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
// 2026-10-11 by the provider tests), messages are listed newest
// *arrival* first instead -- UID descending, the order the server received
// them, which is also the order Gmail's own web UI uses. The enumeration is
// one UID SEARCH (UIDs only) and the cursor is window.Before alone, so a
// page still FETCHes only window.Limit messages. Ordering by envelope Date
// here would need every message's Date first: the old full-scan fallback did
// exactly that and never finished on a ~12,000-message Gmail INBOX.
//
// No path FETCHes the whole folder: when a
// page's cursor UID is gone from the sorted list (that message was deleted
// between two page loads), the page resumes where that message stood
// (resumeAfterMissingCursor); when a capability-advertised SORT fails, the
// call degrades to arrival order, still bounded by window.Limit.
//
// The second result is the folder's UIDVALIDITY under which the returned
// UIDs are valid.
func (s *Session) ListMessages(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	selectData, uidValidity, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: list messages: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, 0, fmt.Errorf("imap: list messages: select %q: %w", folder, err)
	}
	summaries, err := s.listMessages(ctx, folder, selectData, window)
	if err != nil {
		return nil, 0, err
	}
	if window.DeferPreviews {
		markPreviewPending(summaries)
	}
	return summaries, uidValidity, nil
}

// MaxFetchUIDs is the most UIDs one FetchMessagesByUID call accepts.
const MaxFetchUIDs = 100

// FetchMessagesByUID returns the summaries of exactly uids (1 to
// MaxFetchUIDs; duplicates collapse) in folder, in the list's order: by
// envelope Date descending, then UID descending, when the server has SORT
// (ListMessages' order there); newest arrival (UID descending) without it.
// UIDs that don't exist are omitted. The second result is the folder's
// UIDVALIDITY.
//
// With SORT the rows are ordered here rather than by a UID SORT over the
// set: at most MaxFetchUIDs rows, and the caller inserts them into an
// already-sorted list anyway.
func (s *Session) FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]MessageSummary, uint32, error) {
	if len(uids) == 0 || len(uids) > MaxFetchUIDs {
		return nil, 0, fmt.Errorf("imap: fetch messages by uid: got %d UIDs, want 1 to %d", len(uids), MaxFetchUIDs)
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	_, uidValidity, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: fetch messages by uid: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
		}
		return nil, 0, fmt.Errorf("imap: fetch messages by uid: select %q: %w", folder, err)
	}

	unique := make([]uint32, 0, len(uids))
	seen := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		if !seen[uid] {
			seen[uid] = true
			unique = append(unique, uid)
		}
	}

	summaries, err := s.fetchSummariesForUIDs(ctx, folder, unique, deferPreviews)
	if err != nil {
		return nil, 0, err
	}
	byDate := s.sortAvailable(ctx)
	sort.SliceStable(summaries, func(i, j int) bool {
		a, b := summaries[i], summaries[j]
		if byDate && !a.Envelope.Date.Equal(b.Envelope.Date) {
			return a.Envelope.Date.After(b.Envelope.Date)
		}
		return a.UID > b.UID
	})
	if deferPreviews {
		markPreviewPending(summaries)
	}
	return summaries, uidValidity, nil
}

// markPreviewPending flags rows fetched without their preview text.
func markPreviewPending(summaries []MessageSummary) {
	for i := range summaries {
		summaries[i].PreviewPending = true
	}
}

// listMessages lists one page of folder, which the caller has just
// selected (selectData is that SELECT's data, nil when it was already
// selected).
func (s *Session) listMessages(ctx context.Context, folder string, selectData *imap.SelectData, window FetchWindow) ([]MessageSummary, error) {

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
			// A server that stopped answering won't answer the fallback
			// either: report it rather than wait out another timeout.
			if isCtxErr(err) || errors.Is(err, errCommandTimeout) {
				s.logger().Info("imap: list messages: sort canceled or timed out", "accountID", s.AccountID, "folder", folder, "error", err)
				return nil, fmt.Errorf("imap: list messages: sort %q: %w", folder, err)
			}
			// Not a hard failure: a capability-advertised SORT unexpectedly
			// erroring is unusual, and arrival order still answers the
			// request with one bounded page.
			s.logger().Info("imap: list messages: SORT failed; falling back to arrival order", "accountID", s.AccountID, "folder", folder, "error", err)
			return s.listMessagesByArrival(ctx, folder, window)
		}
		windowed, ok := windowSortedUIDs(orderedUIDs, window)
		if !ok {
			start, err := s.resumeAfterMissingCursor(ctx, orderedUIDs, window)
			if err != nil {
				if isCtxErr(err) {
					return nil, fmt.Errorf("imap: list messages: resume %q: %w", folder, err)
				}
				s.logger().Error("imap: list messages: locating a missing cursor failed", "accountID", s.AccountID, "folder", folder, "error", err)
				return nil, fmt.Errorf("imap: list messages: resume %q: %w", folder, &ErrUnavailable{Err: err})
			}
			windowed = pageFrom(orderedUIDs, start, window.Limit)
		}
		summaries, err := s.fetchSummariesForUIDs(ctx, folder, windowed, window.DeferPreviews)
		if err != nil {
			return nil, err
		}
		s.logger().Debug("imap: listed messages (sorted)", "accountID", s.AccountID, "folder", folder, "count", len(summaries))
		return summaries, nil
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
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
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

	summaries, err := s.fetchSummariesForUIDs(ctx, folder, uids, window.DeferPreviews)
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
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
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
// it pointed to was moved/expunged since the previous page was loaded. The
// caller then locates the page start with resumeAfterMissingCursor.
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

	return pageFrom(orderedUIDs, start, window.Limit), true
}

// pageFrom returns at most limit UIDs of orderedUIDs from index start on
// (all of them when limit <= 0), or an empty slice past the end.
func pageFrom(orderedUIDs []uint32, start, limit int) []uint32 {
	if start >= len(orderedUIDs) {
		return []uint32{}
	}
	end := len(orderedUIDs)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	return orderedUIDs[start:end]
}

// resumeAfterMissingCursor returns the index in orderedUIDs (newest first,
// as UID SORT (REVERSE DATE) returned it) where the page after a vanished
// cursor message starts: the position that message would have had.
//
// With window.BeforeDate it binary-searches the list by date, FETCHing the
// date of one message per probe (about 2*log2(n) small FETCHes, never the
// folder): the messages dated after the cursor came before it, those dated
// before it come after. Messages sharing the cursor's date sit in the
// server's tie order, which is UID order (RFC 5256 breaks ties by sequence
// number, so ascending on real servers); the cursor UID's place in that
// run splits it. A run of one is taken as UID-descending, FetchWindow's own
// tiebreak.
//
// Without BeforeDate it continues from the next lower UID present.
func (s *Session) resumeAfterMissingCursor(ctx context.Context, orderedUIDs []uint32, window FetchWindow) (int, error) {
	if window.BeforeDate == nil {
		return nextLowerUIDIndex(orderedUIDs, window.Before), nil
	}
	cursor := *window.BeforeDate

	dates := make(map[uint32]time.Time)
	dateAt := func(i int) (time.Time, error) {
		uid := orderedUIDs[i]
		if d, ok := dates[uid]; ok {
			return d, nil
		}
		d, err := s.sortDateOf(ctx, uid)
		if err != nil {
			return time.Time{}, err
		}
		dates[uid] = d
		return d, nil
	}

	// lo: first message not newer than the cursor; hi: first message
	// strictly older. Dates descend along orderedUIDs, so both predicates
	// are monotone.
	lo, err := searchIndex(0, len(orderedUIDs), func(i int) (bool, error) {
		d, err := dateAt(i)
		return !d.After(cursor), err
	})
	if err != nil {
		return 0, err
	}
	hi, err := searchIndex(lo, len(orderedUIDs), func(i int) (bool, error) {
		d, err := dateAt(i)
		return d.Before(cursor), err
	})
	if err != nil {
		return 0, err
	}
	return lo + tieRunResume(orderedUIDs[lo:hi], window.Before), nil
}

// searchIndex is sort.Search over [from, to) for a predicate that may fail:
// the first index where pred is true, or to if none is.
func searchIndex(from, to int, pred func(int) (bool, error)) (int, error) {
	for from < to {
		mid := int(uint(from+to) >> 1)
		ok, err := pred(mid)
		if err != nil {
			return 0, err
		}
		if ok {
			to = mid
		} else {
			from = mid + 1
		}
	}
	return from, nil
}

// tieRunResume returns how many messages of run (all sharing the cursor's
// date, in the server's order) came before the vanished cursor UID before.
func tieRunResume(run []uint32, before uint32) int {
	ascending := len(run) >= 2 && run[0] < run[len(run)-1]
	for i, uid := range run {
		if (ascending && uid > before) || (!ascending && uid < before) {
			return i
		}
	}
	return len(run)
}

// nextLowerUIDIndex returns the index of the highest UID in orderedUIDs
// below before, or len(orderedUIDs) when there is none.
func nextLowerUIDIndex(orderedUIDs []uint32, before uint32) int {
	idx := len(orderedUIDs)
	var best uint32
	for i, uid := range orderedUIDs {
		if uid < before && uid > best {
			best, idx = uid, i
		}
	}
	return idx
}

// sortDateOf FETCHes the date UID SORT DATE orders uid by: its envelope
// Date, or its INTERNALDATE when the Date header is missing or unparseable
// (RFC 5256). A message that vanished meanwhile is an error.
func (s *Session) sortDateOf(ctx context.Context, uid uint32) (time.Time, error) {
	var set imap.UIDSet
	set.AddNum(imap.UID(uid))
	options := &imap.FetchOptions{UID: true, Envelope: true, InternalDate: true}

	var buffers []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(set, options).Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	for _, b := range buffers {
		if uint32(b.UID) != uid {
			continue
		}
		if b.Envelope != nil && !b.Envelope.Date.IsZero() {
			return b.Envelope.Date, nil
		}
		return b.InternalDate, nil
	}
	return time.Time{}, fmt.Errorf("imap: message UID %d vanished while locating a page", uid)
}

// fetchSummariesForUIDs FETCHes full per-message data
// (listMessagesFetchOptions) for exactly uids, and returns the results
// in uids' own order -- FETCH response order for an arbitrary discrete UID
// set isn't guaranteed by RFC 3501, mirroring search.go's searchFolder's
// identical "build results in windowed's order explicitly" handling. Returns
// an empty slice without issuing a FETCH at all when uids is empty (e.g. a
// page past the end of the mailbox).
func (s *Session) fetchSummariesForUIDs(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]MessageSummary, error) {
	if len(uids) == 0 {
		return []MessageSummary{}, nil
	}

	// options MUST be computed before entering runCommand's closure below,
	// not inside it: fetchOptionsFor -> condstoreAvailable -> Capabilities
	// takes s.mu itself via its own runCommand call, and s.mu is not
	// reentrant -- computing it inside the closure that already holds s.mu
	// (via this very runCommand call) deadlocks every call, silently, with
	// nothing ever reaching the wire (confirmed live while building this).
	options := s.fetchOptionsFor(ctx, listMessagesFetchOptions())

	// A message the server describes in a form go-imap cannot decode is
	// left out of the page rather than failing it.
	buffers, err := s.fetchSkippingUnreadable(ctx, folder, uids, func(set imap.UIDSet) ([]*imapclient.FetchMessageBuffer, error) {
		var buffers []*imapclient.FetchMessageBuffer
		err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
			bufs, err := c.Fetch(set, options).Collect()
			if err != nil {
				return err
			}
			buffers = bufs
			return nil
		})
		return buffers, err
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list messages: fetch canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: list messages: fetch %q: %w", folder, err)
		}
		s.logger().Error("imap: list messages: FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: list messages: fetch %q: %w", folder, readError(err))
	}

	var snippets map[uint32]string
	if !deferPreviews {
		snippets, err = s.fetchSnippets(ctx, folder, buffers)
		if err != nil {
			return nil, err
		}
	}

	byUID := make(map[uint32]MessageSummary, len(buffers))
	for _, b := range buffers {
		summary := mapFetchMessageBuffer(b)
		summary.Snippet = snippets[summary.UID]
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
// ListMessages path (sorted or arrival order) and Search requests,
// factored out so they stay identical.
//
// The preview text is not part of it: which body section to read depends
// on each message's BODYSTRUCTURE, so fetchSnippets fetches it in a second
// round, only the text (or HTML) body part, byte-limited.
func listMessagesFetchOptions() *imap.FetchOptions {
	return &imap.FetchOptions{
		Envelope:   true,
		Flags:      true,
		RFC822Size: true,
		UID:        true,
		// Extended BODYSTRUCTURE (disposition/filename data, not just MIME
		// types): each row's attachment indicator (hasAttachment) and the
		// choice of the part a preview is read from (snippetSourceFor)
		// come from it without another round trip.
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}
}

// selectFolder ensures folder is the currently SELECTed mailbox on this
// session's connection, issuing a SELECT command only when it differs from
// Session.selectedFolder (connection-scoped SELECT state), to avoid
// redundant re-selects. It returns the *imap.SelectData
// from a freshly-issued SELECT, or nil if the folder was already selected (no
// fresh round trip was needed).
func (s *Session) selectFolder(ctx context.Context, folder string) (*imap.SelectData, error) {
	data, _, err := s.selectFolderValidity(ctx, folder)
	return data, err
}

// selectFolderValidity is selectFolder that also returns folder's
// UIDVALIDITY: from the fresh SELECT, or the one recorded with the
// selection when folder was already selected (data nil).
func (s *Session) selectFolderValidity(ctx context.Context, folder string) (*imap.SelectData, uint32, error) {
	s.mu.Lock()
	current, currentValidity := s.selectedFolder, s.selectedUIDValidity
	s.mu.Unlock()

	if current == folder {
		return nil, currentValidity, nil
	}

	selectOpts := s.selectOptionsFor(ctx)

	var data *imap.SelectData
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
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
			return nil, 0, err
		}
		s.logger().Error("imap: select folder: SELECT failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, 0, selectFailure(folder, err)
	}

	s.mu.Lock()
	s.selectedFolder = folder
	s.selectedUIDValidity = data.UIDValidity
	s.selectedFlags = selectionFlags(data)
	s.mu.Unlock()
	// Kept for the folder list and mute, so neither has to select the
	// folder again to learn it.
	s.quirks().setFolderKeywords(s.Username, folder, keywordsAllowed(data.PermanentFlags))

	return data, data.UIDValidity, nil
}

// selectionFlags lists the flags a SELECT reported in FLAGS and
// PERMANENTFLAGS together: the keywords the folder says its messages can
// carry.
func selectionFlags(data *imap.SelectData) []string {
	flags := make([]string, 0, len(data.Flags)+len(data.PermanentFlags))
	for _, f := range data.Flags {
		flags = append(flags, string(f))
	}
	for _, f := range data.PermanentFlags {
		flags = append(flags, string(f))
	}
	return flags
}

// checkUIDValidity reports whether want, the UIDVALIDITY a caller read its
// UIDs under, still matches the selected folder's. It assumes the caller
// has just called selectFolder for the folder. want == 0 means the caller
// sent none, and always passes.
func (s *Session) checkUIDValidity(want uint32) error {
	if want == 0 {
		return nil
	}
	s.mu.Lock()
	folder, got := s.selectedFolder, s.selectedUIDValidity
	s.mu.Unlock()
	if got != want {
		return &ErrUIDValidityChanged{Folder: folder, Want: want, Got: got}
	}
	return nil
}

// selectForAction selects folder for an action on UIDs the caller read
// under uidValidity, then checks it (checkUIDValidity). A non-zero
// uidValidity always issues a fresh SELECT, even when folder is already
// selected: the UIDVALIDITY recorded with an older SELECT may predate the
// folder being deleted and recreated by another client, and would then
// pass the check. Pooled sessions
// are reset on every lease, so this costs no extra round trip there.
//
// A SELECT failure is returned as selectFolder returns it; a mismatch as
// *ErrUIDValidityChanged, before anything else is sent for the action.
func (s *Session) selectForAction(ctx context.Context, folder string, uidValidity uint32) (selectErr, staleErr error) {
	if uidValidity != 0 {
		s.ResetSelection()
	}
	if _, err := s.selectFolder(ctx, folder); err != nil {
		return err, nil
	}
	if err := s.checkUIDValidity(uidValidity); err != nil {
		s.logger().Info("imap: action refused: folder uidvalidity changed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, err
	}
	return nil, nil
}

// selectFailure classifies a failed SELECT of folder (not a context
// error): the server answering NO means the folder does not exist or
// cannot be opened, so ErrNotFound; anything else (a dropped connection, a
// BAD) is ErrUnavailable as before.
func selectFailure(folder string, err error) error {
	var imapErr *imap.Error
	if errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeNo {
		return &ErrNotFound{Folder: folder, Err: err}
	}
	return &ErrUnavailable{Err: err}
}

// missingMailboxFailure returns ErrNotFound for folder when err is the
// server saying it does not exist (NO [NONEXISTENT], NO [TRYCREATE] on
// COPY/MOVE/APPEND, or IsNonexistent's wording), otherwise err unchanged.
func missingMailboxFailure(folder string, err error) error {
	var imapErr *imap.Error
	if IsNonexistent(err) || (errors.As(err, &imapErr) && imapErr.Code == imap.ResponseCodeTryCreate) {
		return &ErrNotFound{Folder: folder, Err: err}
	}
	return err
}

// readError is a failed read's error for the caller: as is when it is
// already one of this package's answers (a folder that went missing or
// changed UIDVALIDITY while the connection was replaced, or the server
// unavailable), else inside ErrUnavailable.
func readError(err error) error {
	var stale *ErrUIDValidityChanged
	var missing *ErrNotFound
	var unavailable *ErrUnavailable
	if errors.As(err, &stale) || errors.As(err, &missing) || errors.As(err, &unavailable) {
		return err
	}
	return &ErrUnavailable{Err: err}
}

// IsConnectionFailure reports whether err is the connection to the server
// failing (EOF, a closed or reset socket, a network timeout) rather than
// the server answering, so the API layer can report it as unavailable
// even when it reached the caller without an ErrUnavailable wrapper.
func IsConnectionFailure(err error) bool {
	return isTransportErr(err)
}

// mapFetchMessageBuffer maps one go-imap FetchMessageBuffer into a
// MessageSummary, translating go-imap types (imap.UID, imap.Flag,
// imap.Envelope/imap.Address) into this package's plain-Go equivalents so no
// go-imap types leak through the Engine boundary. Snippet is left empty:
// the caller fills it from fetchSnippets.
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

	return MessageSummary{
		UID:            uint32(b.UID),
		Seq:            b.SeqNum,
		Envelope:       env,
		Flags:          flags,
		Size:           uint32(b.RFC822Size),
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
