package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// ImapResolver maps a request's {accountID} path value to the live
// imap.Engine that should serve it (tasks.md T021, matching
// NewSmtpHandlers/NewSieveHandlers's existing resolveConfig-closure shape,
// research.md §9). cmd/server/main.go's real resolver
// decrypts that specific Mail Account's stored connection settings and
// leases a logged-in session from the connection pool. The
// resolver returns the imap.Engine interface (not a concrete type) to keep
// NewImapHandlers testable against a fake, exactly like
// NewSmtpHandlers/NewSieveHandlers already are against smtp.Sender/
// sieve.Manager.
type ImapResolver func(ctx context.Context, accountID string) (imap.Engine, error)

// NewImapHandlers builds an http.Handler serving the three REST endpoints
// from contracts/rest-api.md for User Story 1, backed by resolve. Per-
// account Engine resolution (accountID -> live Session/Engine) is now a
// per-request concern (cmd/server/main.go, tasks.md T022) rather than one
// Engine fixed at construction time -- see ImapResolver's doc comment.
func NewImapHandlers(resolve ImapResolver, opts ...ImapHandlersOption) http.Handler {
	cfg := imapHandlersConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders", handleListFolders(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages", handleListMessages(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/previews", handleFetchPreviews(resolve, cfg.previewParallelism))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}", handleFetchBodyPart(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/structure", handleFetchStructure(resolve, cfg.authservFor))
	mux.HandleFunc("PATCH /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/flags", handleSetFlags(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/move", handleMoveMessage(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/search", handleSearch(resolve))

	// specs/005-search-and-folder-management User Story 2 (folder
	// management, contracts/search-folder-api.md). PATCH/DELETE use the
	// Go 1.22+ "{folder...}" wildcard suffix, since {folder} is the final
	// path segment for those two routes and a folder name may itself
	// contain the hierarchy delimiter (e.g. "Archive/2024") -- the same
	// reasoning already applied to {partPath...} above. The subscribe/
	// unsubscribe routes below keep the plain (non-wildcard) "{folder}"
	// this file already uses everywhere {folder} isn't the last segment
	// (e.g. ".../folders/{folder}/messages"), since Go's ServeMux only
	// allows a wildcard in the final segment -- this is an existing,
	// unchanged limitation of every non-terminal {folder} route in this
	// file, not something new introduced here.
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders", handleCreateFolder(resolve))
	mux.HandleFunc("PATCH /api/v1/accounts/{accountID}/folders/{folder...}", handleRenameFolder(resolve))
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/folders/{folder...}", handleDeleteFolder(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe", handleSubscribeFolder(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe", handleUnsubscribeFolder(resolve))

	// specs/005-search-and-folder-management User Story 3 (copy/permanent
	// delete, contracts/search-folder-api.md). The trash route is
	// deliberately not nested under .../folders/{folder}/... -- Trash is
	// always resolved internally by Engine.PermanentDelete, never a
	// caller-supplied folder (data-model.md, spec.md Clarifications).
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy", handleCopyMessage(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete", handlePermanentDelete(resolve))

	// specs/023 contracts/essentials.md §3: delete all, which replaced
	// POST .../trash/empty.
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all", handleDeleteAll(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids", handleMoveUIDs(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read", handleMarkAllRead(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids", handleFlagsUIDs(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/special-folders/{role}", handleEnsureSpecialFolder(resolve))

	// specs/005-search-and-folder-management User Story 4 (bulk actions,
	// contracts/search-folder-api.md). A single account-level endpoint (not
	// nested under one folder) since targets may span multiple folders
	// (all-folders search results, Clarifications).
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/messages/bulk", handleBulkAction(resolve))

	return mux
}

// maxCreateFolderNameLength mirrors internal/imap's maxFolderNameLength --
// this handler-layer check is the "client-side minimal check" contracts/
// search-folder-api.md documents as producing 400 bad_request, distinct
// from internal/imap.CreateFolder's own defense-in-depth validation (which,
// if ever reached with an invalid name by some other caller, surfaces as a
// plain wrapped error mapped to 409 conflict instead -- see
// writeFolderMutationError).
const maxCreateFolderNameLength = 255

// folderResponse / messageResponse mirror the JSON shapes documented in
// contracts/rest-api.md.

type folderResponse struct {
	Name        string   `json:"name"`
	Delimiter   string   `json:"delimiter"`
	Attributes  []string `json:"attributes"`
	UIDValidity uint32   `json:"uidValidity"`
	Exists      uint32   `json:"exists"`
	Unseen      uint32   `json:"unseen"`
	// UIDNext is 0 when the server didn't answer it.
	UIDNext uint32 `json:"uidNext"`
}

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
	// (specs/010 research.md §9). Omitted otherwise, so the default response
	// is unchanged.
	PreviewPending bool `json:"previewPending,omitempty"`
}

func handleListFolders(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			folders, subscriptionKnown, err := engine.ListFolders(r.Context())
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			out := make([]folderResponse, 0, len(folders))
			for _, f := range folders {
				out = append(out, folderResponse{
					Name:        f.Name,
					Delimiter:   f.Delimiter,
					Attributes:  f.Attributes,
					UIDValidity: f.UIDValidity,
					Exists:      f.Exists,
					Unseen:      f.Unseen,
					UIDNext:     f.UIDNext,
				})
			}

			// specialFolders: resolved from the LIST
			// just fetched, by ResolveSpecialFolder's rules, so this request
			// costs one LIST (specs/011 B22). null when nothing matches.
			trash := specialFolderOrNil(folders, imap.SpecialFolderTrash)
			archive := specialFolderOrNil(folders, imap.SpecialFolderArchive)

			// subscriptionKnown (specs/020 contracts/preferences.md, "Folders
			// reply"): true when the LIST asked for subscription state; when
			// false, a missing "\Subscribed" does not mean "not subscribed".
			writeJSON(w, http.StatusOK, map[string]any{
				"folders": out,
				"specialFolders": map[string]any{
					"trash":   trash,
					"archive": archive,
				},
				"subscriptionKnown": subscriptionKnown,
			})
		})
	}
}

// specialFolderOrNil picks kind out of folders (imap.SpecialFolderIn),
// returning nil when no folder matches: contracts/rest-api.md's
// specialFolders value is null in that case, not an error.
func specialFolderOrNil(folders []imap.Folder, kind imap.SpecialFolder) *string {
	name, err := imap.SpecialFolderIn(folders, kind)
	if err != nil {
		return nil
	}
	return &name
}

func handleSetFlags(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body struct {
			Add         []string `json:"add"`
			Remove      []string `json:"remove"`
			UIDValidity uint32   `json:"uidValidity"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SetFlags(r.Context(), folder, uid, body.UIDValidity, body.Add, body.Remove); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

func handleMoveMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body moveRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			dest, err := engine.Move(r.Context(), folder, uid, body.UIDValidity, body.DestFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			// contracts/rest-api.md: 200 (not 204) -- the body carries the moved
			// message's new UID in destFolder, since IMAP UIDs are only unique
			// within one mailbox. null when the server didn't report one
			// (no UIDPLUS) -- never a guessed/stale value.
			writeJSON(w, http.StatusOK, destUIDResponse(dest))
		})
	}
}

// moveRequest is the body of the move and copy routes. UIDValidity is the
// source folder's, optional.
type moveRequest struct {
	DestFolder  string `json:"destFolder"`
	UIDValidity uint32 `json:"uidValidity"`
}

// destUIDResponse renders where a moved or copied message landed:
// {"newUid": n, "uidValidity": v}, or {"newUid": null} without a COPYUID.
// Built as a map so an unknown UID is an explicit null rather than omitted.
func destUIDResponse(dest imap.DestUID) map[string]any {
	if !dest.Known {
		return map[string]any{"newUid": nil}
	}
	return map[string]any{"newUid": dest.UID, "uidValidity": dest.UIDValidity}
}

// handleCopyMessage implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy
// (contracts/search-folder-api.md, FR-010). Mirrors handleMoveMessage's
// response shape exactly, except the original message is left in place in
// {folder} (Engine.Copy, unlike Engine.Move).
func handleCopyMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		var body moveRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			dest, err := engine.Copy(r.Context(), folder, uid, body.UIDValidity, body.DestFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			// contracts/search-folder-api.md: 200 (not 204) -- the body carries
			// the copied message's new UID in destFolder, null when the server
			// didn't report one (no UIDPLUS) -- never a guessed/stale value,
			// same contract as the existing move endpoint.
			writeJSON(w, http.StatusOK, destUIDResponse(dest))
		})
	}
}

// handlePermanentDelete implements
// POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete
// (contracts/search-folder-api.md, FR-011). {uid} is the message's UID
// *within Trash* -- Engine.PermanentDelete takes no folder argument and
// always resolves Trash internally, so this endpoint's path
// itself makes that scoping visible rather than accepting an arbitrary
// {folder}.
func handlePermanentDelete(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}

		// The body is optional: older callers send none.
		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
		}
		if !decodeOptionalJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.PermanentDelete(r.Context(), uid, body.UIDValidity); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleDeleteAll implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all (specs/023
// contracts/essentials.md §3). Body {uidValidity, uidNext}, both required:
// the folder as the person saw it when confirming. Answers
// {"count": n, "result": "moved" | "deleted"}.
func handleDeleteAll(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
			UIDNext     uint32 `json:"uidNext"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		if body.UIDValidity == 0 || body.UIDNext == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity and uidNext are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			res, err := engine.DeleteAll(r.Context(), folder, body.UIDValidity, body.UIDNext)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := map[string]any{
				"count":  res.Count,
				"result": res.Result,
			}
			if res.Moved != nil {
				ranges := make([][2]uint32, len(res.Moved.UIDs))
				for i, r := range res.Moved.UIDs {
					ranges[i] = [2]uint32{r.First, r.Last}
				}
				out["moved"] = map[string]any{
					"folder":      res.Moved.Folder,
					"uidValidity": res.Moved.UIDValidity,
					"uids":        ranges,
				}
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}

// maxMoveUIDRanges bounds move-uids' body: a COPYUID set from one Delete all
// is a handful of ranges.
const maxMoveUIDRanges = 1000

// handleMoveUIDs implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids (specs/023
// contracts/essentials.md §3), Undo of Delete all. Body {uidValidity,
// uids: [[first, last], ...], destFolder}; answers 204.
func handleMoveUIDs(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32      `json:"uidValidity"`
			UIDs        [][2]uint32 `json:"uids"`
			DestFolder  string      `json:"destFolder"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		valid := body.UIDValidity != 0 && body.DestFolder != "" && len(body.UIDs) > 0 && len(body.UIDs) <= maxMoveUIDRanges
		uids := make([]imap.UIDRange, 0, len(body.UIDs))
		for _, pair := range body.UIDs {
			if pair[0] == 0 || pair[0] > pair[1] {
				valid = false
				break
			}
			uids = append(uids, imap.UIDRange{First: pair[0], Last: pair[1]})
		}
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity, uids and destFolder are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.MoveUIDs(r.Context(), folder, body.UIDValidity, uids, body.DestFolder); err != nil {
				writeImapError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleMarkAllRead implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read. Body
// {uidValidity, uidNext}, both required: the folder as the person saw it, so
// mail arriving meanwhile stays unread. Answers {"count": n, "uids"?: [[first,
// last], ...]}, the UIDs Undo marks unread again.
func handleMarkAllRead(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32 `json:"uidValidity"`
			UIDNext     uint32 `json:"uidNext"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		if body.UIDValidity == 0 || body.UIDNext == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity and uidNext are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			res, err := engine.MarkAllRead(r.Context(), folder, body.UIDValidity, body.UIDNext)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := map[string]any{"count": res.Count}
			if len(res.UIDs) > 0 {
				ranges := make([][2]uint32, len(res.UIDs))
				for i, r := range res.UIDs {
					ranges[i] = [2]uint32{r.First, r.Last}
				}
				out["uids"] = ranges
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}

// ensurableRoles are the roles the client may ask to have made: an action
// that needs the folder (Archive, Delete, Report spam) on an account without it.
var ensurableRoles = map[string]imap.SpecialFolder{
	"archive": imap.SpecialFolderArchive,
	"trash":   imap.SpecialFolderTrash,
	"junk":    imap.SpecialFolderJunk,
}

// handleEnsureSpecialFolder implements
// POST /api/v1/accounts/{accountID}/special-folders/{role}: the folder for
// role, made first when the account has none. Answers {"name": "Archive"}.
func handleEnsureSpecialFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, ok := ensurableRoles[r.PathValue("role")]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "role must be archive, trash or junk",
			})
			return
		}
		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			name, err := engine.EnsureSpecialFolder(r.Context(), kind)
			if err != nil {
				writeFolderMutationError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"name": name})
		})
	}
}

// handleFlagsUIDs implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids, Undo of
// Mark all as read. Body {uidValidity, uids: [[first, last], ...], add,
// remove}; answers 204.
func handleFlagsUIDs(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			UIDValidity uint32      `json:"uidValidity"`
			UIDs        [][2]uint32 `json:"uids"`
			Add         []string    `json:"add"`
			Remove      []string    `json:"remove"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}
		valid := body.UIDValidity != 0 && len(body.UIDs) > 0 && len(body.UIDs) <= imap.MaxUIDRanges &&
			len(body.Add)+len(body.Remove) > 0 && !slices.Contains(body.Add, "") && !slices.Contains(body.Remove, "")
		uids := make([]imap.UIDRange, 0, len(body.UIDs))
		for _, pair := range body.UIDs {
			if pair[0] == 0 || pair[0] > pair[1] {
				valid = false
				break
			}
			uids = append(uids, imap.UIDRange{First: pair[0], Last: pair[1]})
		}
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "uidValidity, uids and a flag to add or remove are required",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SetFlagsUIDs(r.Context(), folder, body.UIDValidity, uids, body.Add, body.Remove); err != nil {
				writeImapError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}

func handleListMessages(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		q := r.URL.Query()

		// uids= fetches exactly those messages instead of a page (specs/012
		// contracts/message-identity.md); it takes no paging parameters.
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
				messages, uidValidity, err = engine.ListMessages(r.Context(), folder, window)
			}
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			out := make([]messageResponse, 0, len(messages))
			for _, m := range messages {
				out = append(out, newMessageResponse(m))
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

// searchResultResponse mirrors one entry of contracts/search-folder-api.md's
// GET .../search "results" array shape.
type searchResultResponse struct {
	Folder      string          `json:"folder"`
	UIDValidity uint32          `json:"uidValidity"`
	Message     messageResponse `json:"message"`
}

func handleSearch(resolve ImapResolver) http.HandlerFunc {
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

// handleCreateFolder implements POST /api/v1/accounts/{accountID}/folders
// (contracts/search-folder-api.md, FR-005). name's non-empty/length check is
// the "client-side minimal check" the contract documents as a 400
// bad_request, performed here before any Engine call -- mirroring this
// file's existing uid/limit/q param validation pattern.
func handleCreateFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Parent string `json:"parent"`
			Name   string `json:"name"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		if body.Name == "" || len(body.Name) > maxCreateFolderNameLength {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "name must be non-empty and at most 255 characters",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.CreateFolder(r.Context(), body.Parent, body.Name); err != nil {
				writeFolderMutationError(w, r, err)
				return
			}

			// contracts/search-folder-api.md: 201 Created with the same
			// folderResponse shape as GET .../folders. Engine.CreateFolder
			// returns only an error (no Folder value for the newly created
			// mailbox), so this reports the request-known name with every
			// other field at its zero value (matching the contract's own
			// illustrative example: a freshly created folder has zero
			// exists/unseen and no attributes yet) rather than issuing an
			// extra ListFolders round trip this endpoint's contract doesn't
			// call for.
			writeJSON(w, http.StatusCreated, folderResponse{
				Name:       body.Name,
				Attributes: []string{},
			})
		})
	}
}

// handleRenameFolder implements
// PATCH /api/v1/accounts/{accountID}/folders/{folder...} (contracts/
// search-folder-api.md, FR-006/FR-008).
func handleRenameFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			NewName string `json:"newName"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.RenameFolder(r.Context(), folder, body.NewName); err != nil {
				writeFolderMutationError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleDeleteFolder implements
// DELETE /api/v1/accounts/{accountID}/folders/{folder...} (contracts/
// search-folder-api.md, FR-007/FR-008).
func handleDeleteFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.DeleteFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleSubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe (contracts/
// search-folder-api.md, FR-009).
func handleSubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SubscribeFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleUnsubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe
// (contracts/search-folder-api.md, FR-009).
func handleUnsubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.UnsubscribeFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleFetchBodyPart implements GET .../messages/{uid}/parts/{partPath}:
// "-" (or nothing) streams the whole message as stored; any other path
// streams that part with its transfer encoding removed (specs/017
// contracts/message-parts.md). A part's bytes are the sender's, so they
// are served so a browser never runs them as Imapio (research.md R6b):
// nosniff, a sandboxing CSP, and an inline disposition carrying the file
// name. The optional uidValidity query parameter is checked like
// structure's (409 uid_validity_changed).
func handleFetchBodyPart(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		partPath := r.PathValue("partPath")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		uidValidity, ok := parseUIDValidityQuery(w, r)
		if !ok {
			return
		}

		// "-" or empty denotes the whole body per contracts/rest-api.md; the
		// Engine's convention is an empty string.
		if partPath == "-" {
			partPath = ""
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			body, meta, err := engine.FetchBodyPart(r.Context(), folder, uid, uidValidity, partPath)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			// Deferred inside withEngine's fn, so it runs before the engine is
			// closed: the streamed literal needs the connection until fully
			// read (research.md §4, feature 002), and a pooled session can
			// only be returned once it is free.
			defer func() {
				if err := body.Close(); err != nil {
					slog.Default().Warn("api: closing body part stream failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "error", err)
				}
			}()

			h := w.Header()
			h.Set("Content-Type", meta.MIMEType)
			h.Set("X-Content-Type-Options", "nosniff")
			if partPath != "" {
				h.Set("Content-Security-Policy", "sandbox")
				if meta.Filename != "" {
					h.Set("Content-Disposition", inlineDisposition(meta.Filename))
				}
			}
			if meta.Size >= 0 {
				h.Set("Content-Length", strconv.FormatInt(meta.Size, 10))
			}
			w.WriteHeader(http.StatusOK)

			// The status is already sent, so a failed copy (client gone,
			// server dropped mid-literal, a corrupt encoding) can only be
			// logged.
			if _, err := io.Copy(w, body); err != nil {
				slog.Default().Warn("api: streaming body part failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "part", partPath, "error", err)
			}
		})
	}
}

// inlineDisposition is a Content-Disposition naming filename, RFC 5987
// encoded (UTF-8, every byte outside attr-char percent-encoded), so any
// name, including control characters, fits in the header safely.
func inlineDisposition(filename string) string {
	var b strings.Builder
	b.WriteString("inline; filename*=UTF-8''")
	for _, c := range []byte(strings.ToValidUTF8(filename, "\uFFFD")) {
		if isAttrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// isAttrChar reports whether c is an RFC 5987 attr-char.
func isAttrChar(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

// parseUIDValidityQuery reads the optional uidValidity query parameter (0
// when absent). An invalid value is answered 400 bad_request here and ok
// is false.
func parseUIDValidityQuery(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	v := r.URL.Query().Get("uidValidity")
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid uidValidity query parameter: " + strconv.Quote(v),
		})
		return 0, false
	}
	return uint32(n), true
}

// structureResponse is GET .../messages/{uid}/structure's body (specs/017
// contracts/message-parts.md): absent headers and bodies are omitted.
type structureResponse struct {
	Headers structureHeaders        `json:"headers"`
	Size    int64                   `json:"size"`
	Text    string                  `json:"text,omitempty"`
	HTML    string                  `json:"html,omitempty"`
	Parts   []structurePartResponse `json:"parts"`
	// SenderVerified: the receiving server confirmed the sender's domain (specs/028).
	SenderVerified bool `json:"senderVerified,omitempty"`
}

type structureHeaders struct {
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Cc         string `json:"cc,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Date       string `json:"date,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	InReplyTo  string `json:"inReplyTo,omitempty"`
	References string `json:"references,omitempty"`
	ReplyTo    string `json:"replyTo,omitempty"`
	Bcc        string `json:"bcc,omitempty"`
}

type structurePartResponse struct {
	Path        string `json:"path"`
	Type        string `json:"type"`
	Charset     string `json:"charset,omitempty"`
	Size        uint32 `json:"size"`
	Disposition string `json:"disposition,omitempty"`
	Filename    string `json:"filename,omitempty"`
	ContentID   string `json:"contentId,omitempty"`
	Role        string `json:"role"`
}

func newStructureResponse(st imap.MessageStructure) structureResponse {
	h := st.Headers
	out := structureResponse{
		Headers: structureHeaders{
			From: h.From, To: h.To, Cc: h.Cc, Subject: h.Subject, Date: h.Date,
			MessageID: h.MessageID, InReplyTo: h.InReplyTo, References: h.References, ReplyTo: h.ReplyTo,
			Bcc: h.Bcc,
		},
		Size:  st.Size,
		Text:  st.Text,
		HTML:  st.HTML,
		Parts: make([]structurePartResponse, 0, len(st.Parts)),
	}
	for _, p := range st.Parts {
		out.Parts = append(out.Parts, structurePartResponse{
			Path: p.Path, Type: p.Type, Charset: p.Charset, Size: p.Size,
			Disposition: p.Disposition, Filename: p.Filename, ContentID: p.ContentID,
			Role: string(p.Role),
		})
	}
	return out
}

// handleFetchStructure implements GET .../messages/{uid}/structure
// (specs/017 contracts/message-parts.md). The optional uidValidity query
// parameter is checked like the action routes' body field:
// a mismatch is 409 uid_validity_changed.
func handleFetchStructure(resolve ImapResolver, authservFor func(*http.Request, string) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		uidValidity, ok := parseUIDValidityQuery(w, r)
		if !ok {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			st, err := engine.FetchStructure(r.Context(), folder, uid, uidValidity)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := newStructureResponse(st)
			if authservFor != nil {
				out.SenderVerified = SenderVerified(st.ServerVerdict, authservFor(r, r.PathValue("accountID")), st.Headers.From)
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}

// maxBulkTargets is the request-shape cap FR-018/Clarifications document:
// enforced here at the handler layer (not inside internal/imap -- research.md
// §8's "Batch cap" note), before any Engine call, so a caller submitting an
// over-cap batch gets a clean 413 batch_too_large with nothing touched, rather
// than internal/imap's Bulk* methods (which accept whatever target list
// they're given) silently processing part of an oversized request.
const maxBulkTargets = 500

// bulkActionRequest mirrors the request body shape documented in
// contracts/search-folder-api.md's POST .../messages/bulk endpoint. add/
// remove are only meaningful for action == "set_flags"; destFolder is only
// meaningful for action == "move" (action == "delete" always targets the
// account's resolved Trash folder, same as the existing move-to-Trash
// semantics -- Engine.BulkDelete takes no destFolder argument at all;
// "spam" and "not_spam" move to the junk-role folder and INBOX, specs/023).
type bulkActionRequest struct {
	Action     string              `json:"action"`
	Targets    []bulkTargetRequest `json:"targets"`
	Add        []string            `json:"add"`
	Remove     []string            `json:"remove"`
	DestFolder string              `json:"destFolder"`
}

// bulkTargetRequest mirrors one entry of the request body's "targets" array.
type bulkTargetRequest struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
}

// handleBulkAction implements POST /api/v1/accounts/{accountID}/messages/bulk
// (contracts/search-folder-api.md, FR-013-FR-015/FR-018). Dispatches on the
// request body's "action" field to Engine.BulkSetFlags/BulkMove/BulkDelete
// (or BulkSpam for "spam"/"not_spam", specs/023 contracts/essentials.md §2;
// "spam" without a junk folder is 422 no_junk_folder) and maps each per-target imap.BulkResult to the contract's "results"
// response shape -- always a 200 OK with a per-item error field, never a
// single ambiguous request-level success/failure, except for the
// request-shape rejections below (empty/oversized targets, unknown action),
// which are all validated before any Engine/resolve call is made.
func handleBulkAction(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body bulkActionRequest
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		if len(body.Targets) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "targets must be non-empty",
			})
			return
		}
		// FR-018: reject before any Engine call so nothing is touched.
		if len(body.Targets) > maxBulkTargets {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":   "batch_too_large",
				"message": "targets must not exceed " + strconv.Itoa(maxBulkTargets) + " entries",
			})
			return
		}

		switch body.Action {
		case "set_flags", "move", "delete", "permanent_delete", "spam", "not_spam":
			// valid -- handled below.
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "unknown action: " + body.Action,
			})
			return
		}

		targets := make([]imap.BulkTarget, len(body.Targets))
		for i, t := range body.Targets {
			targets[i] = imap.BulkTarget{Folder: t.Folder, UID: t.UID, UIDValidity: t.UIDValidity}
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			var results []imap.BulkResult
			// spamDest is where spam/not_spam move to (specs/023
			// contracts/essentials.md §2), echoed in each result.
			var spamDest string
			switch body.Action {
			case "set_flags":
				results = engine.BulkSetFlags(r.Context(), targets, body.Add, body.Remove)
			case "move":
				results = engine.BulkMove(r.Context(), targets, body.DestFolder)
			case "delete":
				results = engine.BulkDelete(r.Context(), targets)
			case "permanent_delete":
				results = engine.BulkPermanentDelete(r.Context(), targets)
			case "spam":
				junk, err := engine.ResolveSpecialFolder(r.Context(), imap.SpecialFolderJunk)
				if err != nil {
					writeJunkFolderError(w, r, err)
					return
				}
				spamDest = junk
				results = engine.BulkSpam(r.Context(), targets, true, junk)
			case "not_spam":
				spamDest = "INBOX"
				results = engine.BulkSpam(r.Context(), targets, false, spamDest)
			}
			spamAction := body.Action == "spam" || body.Action == "not_spam"

			// contracts/search-folder-api.md: "newUid" is present for both
			// action == "move" and action == "delete" results -- BulkDelete is
			// implemented as a move to the resolved Trash folder (Engine.BulkDelete),
			// so the engine already populates NewUID/NewUIDKnown for delete the same
			// way it does for move, and the frontend's bulk-undo path (moving a
			// deleted/moved message back to its source folder) needs that UID for
			// delete results just as much as it does for move. Built via
			// map[string]any (rather than a fixed struct) for the same reason
			// handleMoveMessage/handleCopyMessage already do: a present-but-null
			// field (no UIDPLUS) must render as JSON null, not be silently omitted,
			// which a pointer+omitempty struct field can't distinguish from "this
			// action doesn't have this field at all". set_flags results never carry
			// a "newUid" field -- nothing moved, so there is no new UID to report.
			out := make([]map[string]any, 0, len(results))
			for _, res := range results {
				var errJSON any
				if res.Err != nil {
					errJSON = bulkTargetError(res.Err)
				}
				item := map[string]any{
					"folder": res.Folder,
					"uid":    res.UID,
					"error":  errJSON,
				}
				if spamAction {
					// Shaped like move's, plus ok and destFolder
					// (specs/023 contracts/essentials.md §2).
					item["ok"] = res.Err == nil
					item["destFolder"] = spamDest
				}
				if body.Action == "move" || body.Action == "delete" || spamAction {
					// The destination's uidValidity goes with a known newUid
					// (specs/012 contracts/message-identity.md).
					item["newUid"] = nil
					if res.NewUIDKnown {
						item["newUid"] = res.NewUID
						item["uidValidity"] = res.NewUIDValidity
					}
				}
				out = append(out, item)
			}

			writeJSON(w, http.StatusOK, map[string]any{"results": out})
		})
	}
}

// writeJunkFolderError answers a spam action whose junk folder could not
// be resolved: 422 no_junk_folder when the account has none (specs/023
// contracts/essentials.md §2), else writeImapError's mapping.
func writeJunkFolderError(w http.ResponseWriter, r *http.Request, err error) {
	var unsupported *imap.ErrUnsupported
	if errors.As(err, &unsupported) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "no_junk_folder",
			"message": "no spam folder",
		})
		return
	}
	writeImapError(w, r, err)
}

// writeImapError maps the Engine's error taxonomy to the shared error body
// (specs/011 contracts/error-codes.md):
//
//	ErrReauthRequired                   409 reauth_required
//	ErrUnsupported                      404 unsupported_extension
//	ErrProtectedFolder                  409 protected_folder
//	ErrUIDValidityChanged               409 uid_validity_changed
//	ErrNotFound, ErrFolderGone          404 not_found
//	ErrUnavailable, a dropped
//	connection, a deadline              502 imap_unavailable
//	anything else                       500 internal_error
//
// The last covers database, decryption and pool failures and unexpected
// server replies: the body carries a generic message and the error itself
// is only logged (writeInternalError).
func writeImapError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged

	switch {
	case errors.As(err, &reauth):
		// 409, not 401: the Imapio session is fine, the stored mail
		// credentials are not, so a client must not refresh its token.
		writeMailError(w, r, http.StatusConflict, "reauth_required", msgMailSignIn, err)
	case errors.As(err, &unsupported):
		writeMailError(w, r, http.StatusNotFound, "unsupported_extension", msgMailUnsupported, err)
	case errors.As(err, &protected):
		// RenameFolder/DeleteFolder targeting a system/special-use folder
		// (FR-008): distinct from writeFolderMutationError's "conflict".
		writeMailError(w, r, http.StatusConflict, "protected_folder", "System folders can't be changed", err)
	case errors.As(err, &staleValidity):
		// specs/012 contracts/message-identity.md: nothing was changed;
		// the client reloads the folder.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   uidValidityChangedCode,
			"message": uidValidityChangedMessage,
		})
	case errors.As(err, &notFound), errors.Is(err, imap.ErrFolderGone):
		writeMailError(w, r, http.StatusNotFound, "not_found", msgNotFound, err)
	case isUnavailable(err):
		writeMailError(w, r, http.StatusBadGateway, "imap_unavailable", msgMailUnavailable, err)
	default:
		writeInternalError(w, r, err)
	}
}

// writeFolderMutationError maps errors from CreateFolder/RenameFolder.
// Their contract treats the server
// refusing the name (already exists, a naming policy) as 409 conflict;
// those refusals reach here as plain errors. Everything writeImapError
// classifies -- including a missing source folder (404) and a dead
// connection (502) -- keeps writeImapError's mapping.
func writeFolderMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if isClassifiedImapError(err) {
		writeImapError(w, r, err)
		return
	}
	writeMailError(w, r, http.StatusConflict, "conflict", "The mail server refused this name", err)
}

// isClassifiedImapError reports whether writeImapError maps err to
// something other than 500 internal_error, or err is the request's own
// context ending.
func isClassifiedImapError(err error) bool {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged
	return errors.As(err, &reauth) || errors.As(err, &unsupported) ||
		errors.As(err, &protected) || errors.As(err, &notFound) ||
		errors.As(err, &staleValidity) ||
		errors.Is(err, imap.ErrFolderGone) || isUnavailable(err) ||
		errors.Is(err, context.Canceled)
}

// uidValidityChangedCode and uidValidityChangedMessage are the error body
// for imap.ErrUIDValidityChanged.
const (
	uidValidityChangedCode    = "uid_validity_changed"
	uidValidityChangedMessage = "folder changed; reload"
)

// bulkTargetError renders one bulk target's failure for the "error" field.
// A stale uidValidity starts with its code, "uid_validity_changed: …", so
// clients can tell it apart; a
// target already in its destination is "already_there"; every
// other failure is a fixed message.
func bulkTargetError(err error) string {
	var staleValidity *imap.ErrUIDValidityChanged
	if errors.As(err, &staleValidity) {
		return uidValidityChangedCode + ": " + uidValidityChangedMessage
	}
	// specs/023 contracts/essentials.md §2: the code alone.
	var alreadyThere *imap.ErrAlreadyThere
	if errors.As(err, &alreadyThere) {
		return "already_there"
	}
	var notInTrash *imap.ErrNotInTrash
	if errors.As(err, &notInTrash) {
		return "not_in_trash"
	}
	return publicMailMessage(err)
}

// isUnavailable reports whether err means the mail server could not be
// reached or did not answer in time: an ErrUnavailable from the protocol
// packages, a connection that failed mid-command, or a deadline.
func isUnavailable(err error) bool {
	var unavailable *imap.ErrUnavailable
	return errors.As(err, &unavailable) || imap.IsConnectionFailure(err) ||
		errors.Is(err, context.DeadlineExceeded)
}

// internalErrorMessage is the whole message of every 500: internal error
// text (database, decryption, server replies) never reaches the client.
const internalErrorMessage = "internal error"

// writeInternalError writes 500 internal_error with the generic message
// and logs err with the account and route. err never carries credentials
// or mail content: the protocol packages wrap server status lines and
// local failures only.
func writeInternalError(w http.ResponseWriter, r *http.Request, err error) {
	level := slog.LevelError
	if errors.Is(err, context.Canceled) {
		// The client went away; nothing failed on our side.
		level = slog.LevelInfo
	}
	slog.Default().Log(r.Context(), level, "api: request failed", "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": internalErrorMessage,
	})
}

// writeJSON writes v as the JSON response body. A 5xx body's message is
// replaced by a generic one (publicServerError), for every endpoint.
func writeJSON(w http.ResponseWriter, status int, v any) {
	if status >= http.StatusInternalServerError {
		v = publicServerError(status, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent; log the failure, not the body.
		slog.Default().Warn("api: writing JSON response failed", "status", status, "error", err)
	}
}
