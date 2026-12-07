package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// addressResponse mirrors one parsed From/To/Cc entry. Name/Mailbox/Host are
// exposed alongside the derived Email so callers needing the raw address
// (e.g. reply-to) don't have to re-split Email themselves.
type addressResponse struct {
	Name    string `json:"name"`
	Mailbox string `json:"mailbox"`
	Host    string `json:"host"`
	Email   string `json:"email"`
}

type envelopeResponse struct {
	From    []addressResponse `json:"from"`
	To      []addressResponse `json:"to"`
	Cc      []addressResponse `json:"cc,omitempty"`
	Subject string            `json:"subject"`
	Date    string            `json:"date"`
}

// mapAddressResponses converts engine Addresses into their REST DTO form.
func mapAddressResponses(addrs []imap.Address) []addressResponse {
	out := make([]addressResponse, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, addressResponse{
			Name:    a.Name,
			Mailbox: a.Mailbox,
			Host:    a.Host,
			Email:   a.Email(),
		})
	}
	return out
}

type messageResponse struct {
	UID      uint32           `json:"uid"`
	Envelope envelopeResponse `json:"envelope"`
	Flags    []string         `json:"flags"`
	Size     uint32           `json:"size"`
	// Snippet is a short best-effort plain-text preview of the message body
	// (imap.MessageSummary.Snippet's own doc comment) — always present as a
	// field, but "" is a normal, expected value ("no preview available"),
	// not an error condition the frontend needs to branch on.
	Snippet string `json:"snippet"`
	// HasAttachments mirrors imap.MessageSummary.HasAttachments — computed
	// from BODYSTRUCTURE fetched alongside Envelope/Flags/Snippet, never a
	// second round trip.
	HasAttachments bool `json:"hasAttachments"`
	// PreviewPending is true when the list was requested with
	// previews=deferred: Snippet is empty until POST .../previews fills it
	// so the list can show before the slow preview fetch. Omitted otherwise, so the default response
	// is unchanged.
	PreviewPending bool `json:"previewPending,omitempty"`
	// MadeBy is the assistant connection that wrote this draft; absent
	// for every other message.
	MadeBy *madeByResponse `json:"madeBy,omitempty"`
}

func handleListMessages(resolve ImapResolver, authors DraftAuthors, muter *live.Muter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		q := r.URL.Query()

		// uids= fetches exactly those messages instead of a page; it takes
		// no paging parameters.
		var uids []uint32
		byUID := q.Has("uids")
		if byUID {
			var ok bool
			if uids, ok = parseUIDsQuery(w, q); !ok {
				return
			}
		}

		var window imap.FetchWindow
		if !byUID {
			// limit defaults to 50 and is at most 200, so no request FETCHes a
			// whole folder.
			limit, ok := parseListLimit(w, r)
			if !ok {
				return
			}
			window.Limit = limit
		}
		if v := q.Get("before"); v != "" {
			before, err := strconv.ParseUint(v, 10, 32)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error":   "bad_request",
					"message": "invalid before query parameter: " + err.Error(),
				})
				return
			}
			window.Before = uint32(before)
		}
		// beforeDate is the date half of the (date, uid) keyset cursor
		// (FetchWindow's own doc comment) — required alongside `before` for
		// any page after the first, since ListMessages sorts by Envelope
		// Date rather than UID and a UID-only cursor can silently skip or
		// duplicate messages once a moved/copied/restored message (fresh
		// UID, old Date) is in the folder.
		if v := q.Get("beforeDate"); v != "" {
			beforeDate, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error":   "bad_request",
					"message": "invalid beforeDate query parameter: " + err.Error(),
				})
				return
			}
			window.BeforeDate = &beforeDate
		}
		// previews=deferred returns rows without preview text, for the client
		// to fill in with POST .../previews.
		switch v := q.Get("previews"); v {
		case "", "inline":
		case "deferred":
			window.DeferPreviews = true
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid previews query parameter: want inline or deferred, got " + strconv.Quote(v),
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			var (
				messages    []imap.MessageSummary
				uidValidity uint32
				err         error
			)
			if byUID {
				messages, uidValidity, err = engine.FetchMessagesByUID(r.Context(), folder, uids, window.DeferPreviews)
			} else {
				// The first page is where new mail shows.
				if window.Before == 0 && window.BeforeDate == nil {
					muteUnwatched(r, muter, engine, folder)
				}
				messages, uidValidity, err = engine.ListMessages(r.Context(), folder, window)
			}
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			marks := loadDraftMarks(r, authors, slices.ContainsFunc(messages, func(m imap.MessageSummary) bool { return isDraft(m.Flags) }))
			out := make([]messageResponse, 0, len(messages))
			for _, m := range messages {
				row := newMessageResponse(m)
				row.MadeBy = marks.madeBy(folder, uidValidity, m.UID)
				out = append(out, row)
			}

			writeJSON(w, http.StatusOK, map[string]any{"messages": out, "uidValidity": uidValidity})
		})
	}
}

// newMessageResponse is one item of GET .../messages; the conversation
// list's latest member uses the same shape.
func newMessageResponse(m imap.MessageSummary) messageResponse {
	return messageResponse{
		UID: m.UID,
		Envelope: envelopeResponse{
			From:    mapAddressResponses(m.Envelope.From),
			To:      mapAddressResponses(m.Envelope.To),
			Cc:      mapAddressResponses(m.Envelope.Cc),
			Subject: m.Envelope.Subject,
			Date:    m.Envelope.Date.Format("2006-01-02T15:04:05Z07:00"),
		},
		Flags:          m.Flags,
		Size:           m.Size,
		Snippet:        m.Snippet,
		HasAttachments: m.HasAttachments,
		PreviewPending: m.PreviewPending,
	}
}

// parseUIDsQuery parses the list's uids= parameter: one value of 1 to
// imap.MaxFetchUIDs comma-separated non-zero decimal UIDs, not combined
// with limit, before or beforeDate. Duplicates collapse. On a bad value
// it writes 400 bad_request and returns ok false.
func parseUIDsQuery(w http.ResponseWriter, q url.Values) (uids []uint32, ok bool) {
	badRequest := func(message string) ([]uint32, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": message})
		return nil, false
	}
	for _, p := range []string{"limit", "before", "beforeDate"} {
		if q.Has(p) {
			return badRequest("uids cannot be combined with " + p)
		}
	}
	values := q["uids"]
	if len(values) != 1 {
		return badRequest("uids must be given once, as a comma-separated list")
	}
	if values[0] == "" {
		return badRequest("uids must not be empty")
	}
	parts := strings.Split(values[0], ",")
	if len(parts) > imap.MaxFetchUIDs {
		return badRequest(fmt.Sprintf("uids: at most %d UIDs, got %d", imap.MaxFetchUIDs, len(parts)))
	}
	seen := make(map[uint32]bool, len(parts))
	uids = make([]uint32, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || n == 0 {
			return badRequest("uids: invalid UID " + strconv.Quote(part))
		}
		uid := uint32(n)
		if !seen[uid] {
			seen[uid] = true
			uids = append(uids, uid)
		}
	}
	return uids, true
}

// searchResultResponse mirrors one entry of the
// GET .../search "results" array shape.
type searchResultResponse struct {
	Folder      string          `json:"folder"`
	UIDValidity uint32          `json:"uidValidity"`
	Message     messageResponse `json:"message"`
}

func handleSearch(resolve ImapResolver, authors DraftAuthors) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		filters, bad := parseSearchFilters(q)
		if bad != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": bad.message,
				"field":   bad.field,
			})
			return
		}

		// The words are optional once a filter narrows the search.
		keyword := q.Get("q")
		if keyword == "" && filters.IsZero() {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "missing required query parameter: q",
			})
			return
		}

		scope := imap.SearchScopeFolder
		if v := q.Get("scope"); v != "" {
			scope = imap.SearchScope(v)
		}

		folder := q.Get("folder")
		if scope == imap.SearchScopeFolder && folder == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "missing required query parameter: folder (required when scope=folder)",
			})
			return
		}

		window := imap.FetchWindow{}
		if v := q.Get("limit"); v != "" {
			limit, err := strconv.Atoi(v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error":   "bad_request",
					"message": "invalid limit query parameter: " + err.Error(),
				})
				return
			}
			window.Limit = limit
		}
		var after *imap.SearchCursor
		if v := q.Get("before"); v != "" {
			if scope == imap.SearchScopeAllFolders {
				// all_folders pages by "folder:uid".
				cursor, err := parseSearchCursor(v)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{
						"error":   "bad_request",
						"message": "invalid before query parameter: " + err.Error(),
					})
					return
				}
				after = cursor
			} else {
				before, err := strconv.ParseUint(v, 10, 32)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{
						"error":   "bad_request",
						"message": "invalid before query parameter: " + err.Error(),
					})
					return
				}
				window.Before = uint32(before)
			}
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			results, skipped, err := engine.Search(r.Context(), folder, imap.SearchQuery{
				Keyword: keyword,
				Filters: filters,
				Scope:   scope,
				Window:  window,
				After:   after,
			})
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			marks := loadDraftMarks(r, authors, slices.ContainsFunc(results, func(res imap.SearchResult) bool { return isDraft(res.Message.Flags) }))
			out := make([]searchResultResponse, 0, len(results))
			for _, res := range results {
				out = append(out, searchResultResponse{
					Folder:      res.Folder,
					UIDValidity: res.UIDValidity,
					Message: messageResponse{
						UID: res.Message.UID,
						Envelope: envelopeResponse{
							From:    mapAddressResponses(res.Message.Envelope.From),
							To:      mapAddressResponses(res.Message.Envelope.To),
							Cc:      mapAddressResponses(res.Message.Envelope.Cc),
							Subject: res.Message.Envelope.Subject,
							Date:    res.Message.Envelope.Date.Format("2006-01-02T15:04:05Z07:00"),
						},
						Flags:          res.Message.Flags,
						Size:           res.Message.Size,
						Snippet:        res.Message.Snippet,
						HasAttachments: res.Message.HasAttachments,
						MadeBy:         marks.madeBy(res.Folder, res.UIDValidity, res.Message.UID),
					},
				})
			}

			body := map[string]any{"results": out}
			if len(skipped) > 0 {
				body["skipped"] = skipped
			}
			writeJSON(w, http.StatusOK, body)
		})
	}
}

// parseSearchCursor parses an all-folders search cursor "folder:uid". The
// UID follows the last colon, since folder names may contain colons; the
// folder must be non-empty and the UID a non-zero 32-bit number.
func parseSearchCursor(v string) (*imap.SearchCursor, error) {
	i := strings.LastIndexByte(v, ':')
	if i <= 0 {
		return nil, errors.New(`want "folder:uid" with scope=all_folders`)
	}
	uid, err := strconv.ParseUint(v[i+1:], 10, 32)
	if err != nil || uid == 0 {
		return nil, errors.New(`want "folder:uid" with a non-zero uid`)
	}
	return &imap.SearchCursor{Folder: v[:i], UID: uint32(uid)}, nil
}
