package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// ImapResolver maps a request's {accountID} path value to the live
// imap.Engine that should serve it (tasks.md T021, matching
// NewSmtpHandlers/NewSieveHandlers's existing resolveConfig-closure shape,
// research.md §9). cmd/server/main.go's real resolver (tasks.md T022)
// decrypts that specific Mail Account's stored connection settings and
// connects a fresh *imap.Session per request; *imap.Session implements
// imap.Engine, so this resolver returns the interface type (not the
// concrete struct) to keep NewImapHandlers testable against a fake, exactly
// like NewSmtpHandlers/NewSieveHandlers already are against smtp.Sender/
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
	// delete/empty trash, contracts/search-folder-api.md). The trash routes
	// are deliberately not nested under .../folders/{folder}/... -- Trash is
	// always resolved internally by Engine.PermanentDelete/EmptyTrash, never
	// a caller-supplied folder (data-model.md, spec.md Clarifications).
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy", handleCopyMessage(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete", handlePermanentDelete(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/trash/empty", handleEmptyTrash(resolve))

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
		accountID := r.PathValue("accountID")
		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		// resolve connects a fresh Engine per request (tasks.md T022's
		// resolver, since there is no per-account connection pool yet --
		// research.md §9 defers that as a future optimization); close it
		// once this request is done with it so the connection isn't
		// leaked.
		defer func() { _ = engine.Close(r.Context()) }()

		folders, err := engine.ListFolders(r.Context())
		if err != nil {
			writeImapError(w, err)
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
			})
		}

		// specialFolders (message-actions plan, contracts/rest-api.md):
		// resolved on this same live call via Engine.ResolveSpecialFolder,
		// no extra round trip from the caller's perspective. ErrUnsupported
		// (neither SPECIAL-USE nor name-fallback resolves) is the expected,
		// non-error outcome represented as a null value here -- not
		// propagated as a request failure, since the whole point of this
		// field is to let the frontend degrade gracefully (hide the
		// Archive/Delete actions) rather than treat an unresolved special
		// folder as a hard error. Any other error (e.g. ErrUnavailable/
		// ErrReauthRequired) is a genuine failure of this request, though,
		// and is surfaced via writeImapError same as ListFolders' own error.
		trash, err := resolveSpecialFolderOrNil(r.Context(), engine, imap.SpecialFolderTrash)
		if err != nil {
			writeImapError(w, err)
			return
		}
		archive, err := resolveSpecialFolderOrNil(r.Context(), engine, imap.SpecialFolderArchive)
		if err != nil {
			writeImapError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"folders": out,
			"specialFolders": map[string]any{
				"trash":   trash,
				"archive": archive,
			},
		})
	}
}

// resolveSpecialFolderOrNil resolves kind via engine.ResolveSpecialFolder,
// translating the expected "no candidate resolves" outcome (ErrUnsupported)
// into a nil *string rather than propagating it as a request failure --
// contracts/rest-api.md's specialFolders field is `null` for that case, not
// an error. Any other error is returned as-is for the caller to map via
// writeImapError.
func resolveSpecialFolderOrNil(ctx context.Context, engine imap.Engine, kind imap.SpecialFolder) (*string, error) {
	name, err := engine.ResolveSpecialFolder(ctx, kind)
	if err != nil {
		var unsupported *imap.ErrUnsupported
		if errors.As(err, &unsupported) {
			return nil, nil
		}
		return nil, err
	}
	return &name, nil
}

func handleSetFlags(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")
		uidStr := r.PathValue("uid")

		uid64, err := strconv.ParseUint(uidStr, 10, 32)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid uid path parameter: " + err.Error(),
			})
			return
		}
		uid := uint32(uid64)

		var body struct {
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
			return
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.SetFlags(r.Context(), folder, uid, body.Add, body.Remove); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleMoveMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")
		uidStr := r.PathValue("uid")

		uid64, err := strconv.ParseUint(uidStr, 10, 32)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid uid path parameter: " + err.Error(),
			})
			return
		}
		uid := uint32(uid64)

		var body struct {
			DestFolder string `json:"destFolder"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
			return
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		newUID, ok, err := engine.Move(r.Context(), folder, uid, body.DestFolder)
		if err != nil {
			writeImapError(w, err)
			return
		}

		// contracts/rest-api.md: 200 (not 204) -- the body carries the moved
		// message's new UID in destFolder, since IMAP UIDs are only unique
		// within one mailbox. null when the server didn't report one
		// (ok == false, no UIDPLUS) -- never a guessed/stale value.
		var newUIDJSON any
		if ok {
			newUIDJSON = newUID
		}
		writeJSON(w, http.StatusOK, map[string]any{"newUid": newUIDJSON})
	}
}

// handleCopyMessage implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy
// (contracts/search-folder-api.md, FR-010). Mirrors handleMoveMessage's
// response shape exactly, except the original message is left in place in
// {folder} (Engine.Copy, unlike Engine.Move).
func handleCopyMessage(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")
		uidStr := r.PathValue("uid")

		uid64, err := strconv.ParseUint(uidStr, 10, 32)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid uid path parameter: " + err.Error(),
			})
			return
		}
		uid := uint32(uid64)

		var body struct {
			DestFolder string `json:"destFolder"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
			return
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		newUID, ok, err := engine.Copy(r.Context(), folder, uid, body.DestFolder)
		if err != nil {
			writeImapError(w, err)
			return
		}

		// contracts/search-folder-api.md: 200 (not 204) -- the body carries
		// the copied message's new UID in destFolder, null when the server
		// didn't report one (ok == false, no UIDPLUS) -- never a guessed/
		// stale value, same contract as the existing move endpoint.
		var newUIDJSON any
		if ok {
			newUIDJSON = newUID
		}
		writeJSON(w, http.StatusOK, map[string]any{"newUid": newUIDJSON})
	}
}

// handlePermanentDelete implements
// POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete
// (contracts/search-folder-api.md, FR-011). {uid} is the message's UID
// *within Trash* -- Engine.PermanentDelete takes no folder argument and
// always resolves Trash internally (data-model.md), so this endpoint's path
// itself makes that scoping visible rather than accepting an arbitrary
// {folder}.
func handlePermanentDelete(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		uidStr := r.PathValue("uid")

		uid64, err := strconv.ParseUint(uidStr, 10, 32)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid uid path parameter: " + err.Error(),
			})
			return
		}
		uid := uint32(uid64)

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.PermanentDelete(r.Context(), uid); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleEmptyTrash implements
// POST /api/v1/accounts/{accountID}/trash/empty (contracts/
// search-folder-api.md, FR-012). No request body; Engine.EmptyTrash
// resolves Trash internally and reports success even when Trash was already
// empty (no-op).
func handleEmptyTrash(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.EmptyTrash(r.Context()); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleListMessages(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		window := imap.FetchWindow{}
		q := r.URL.Query()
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
		// to fill in with POST .../previews (specs/010 research.md §9).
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

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		messages, err := engine.ListMessages(r.Context(), folder, window)
		if err != nil {
			writeImapError(w, err)
			return
		}

		out := make([]messageResponse, 0, len(messages))
		for _, m := range messages {
			out = append(out, messageResponse{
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
			})
		}

		writeJSON(w, http.StatusOK, map[string]any{"messages": out})
	}
}

// searchResultResponse mirrors one entry of contracts/search-folder-api.md's
// GET .../search "results" array shape.
type searchResultResponse struct {
	Folder  string          `json:"folder"`
	Message messageResponse `json:"message"`
}

func handleSearch(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		q := r.URL.Query()

		keyword := q.Get("q")
		if keyword == "" {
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

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		results, err := engine.Search(r.Context(), folder, imap.SearchQuery{
			Keyword: keyword,
			Scope:   scope,
			Window:  window,
		})
		if err != nil {
			writeImapError(w, err)
			return
		}

		out := make([]searchResultResponse, 0, len(results))
		for _, res := range results {
			out = append(out, searchResultResponse{
				Folder: res.Folder,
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

		writeJSON(w, http.StatusOK, map[string]any{"results": out})
	}
}

// handleCreateFolder implements POST /api/v1/accounts/{accountID}/folders
// (contracts/search-folder-api.md, FR-005). name's non-empty/length check is
// the "client-side minimal check" the contract documents as a 400
// bad_request, performed here before any Engine call -- mirroring this
// file's existing uid/limit/q param validation pattern.
func handleCreateFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		var body struct {
			Parent string `json:"parent"`
			Name   string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
			return
		}

		if body.Name == "" || len(body.Name) > maxCreateFolderNameLength {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "name must be non-empty and at most 255 characters",
			})
			return
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.CreateFolder(r.Context(), body.Parent, body.Name); err != nil {
			writeFolderMutationError(w, err)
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
	}
}

// handleRenameFolder implements
// PATCH /api/v1/accounts/{accountID}/folders/{folder...} (contracts/
// search-folder-api.md, FR-006/FR-008).
func handleRenameFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		var body struct {
			NewName string `json:"newName"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
			return
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.RenameFolder(r.Context(), folder, body.NewName); err != nil {
			writeFolderMutationError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleDeleteFolder implements
// DELETE /api/v1/accounts/{accountID}/folders/{folder...} (contracts/
// search-folder-api.md, FR-007/FR-008).
func handleDeleteFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.DeleteFolder(r.Context(), folder); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleSubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe (contracts/
// search-folder-api.md, FR-009).
func handleSubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.SubscribeFolder(r.Context(), folder); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleUnsubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe
// (contracts/search-folder-api.md, FR-009).
func handleUnsubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		if err := engine.UnsubscribeFolder(r.Context(), folder); err != nil {
			writeImapError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleFetchBodyPart(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		folder := r.PathValue("folder")
		uidStr := r.PathValue("uid")
		partPath := r.PathValue("partPath")

		uid64, err := strconv.ParseUint(uidStr, 10, 32)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid uid path parameter: " + err.Error(),
			})
			return
		}
		uid := uint32(uid64)

		// "-" or empty denotes the whole body per contracts/rest-api.md; the
		// Engine's convention (contracts/engine.go.md) is an empty string.
		if partPath == "-" {
			partPath = ""
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		body, meta, err := engine.FetchBodyPart(r.Context(), folder, uid, partPath)
		if err != nil {
			writeImapError(w, err)
			return
		}
		// Deferred after engine.Close, so it runs first: the streamed literal
		// needs the connection until fully read (research.md §4, feature
		// 002), and a pooled session can only be returned once it is free.
		defer body.Close()

		w.Header().Set("Content-Type", meta.MIMEType)
		if meta.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		}
		w.WriteHeader(http.StatusOK)

		_, _ = io.Copy(w, body)
	}
}

// maxBulkTargets is the request-shape cap FR-018/Clarifications document:
// enforced here at the handler layer (not inside internal/imap -- research.md
// §8's "Batch cap" note), before any Engine call, so a caller submitting an
// over-cap batch gets a clean 400 rejection with nothing touched, rather
// than internal/imap's Bulk* methods (which accept whatever target list
// they're given) silently processing part of an oversized request.
const maxBulkTargets = 500

// bulkActionRequest mirrors the request body shape documented in
// contracts/search-folder-api.md's POST .../messages/bulk endpoint. add/
// remove are only meaningful for action == "set_flags"; destFolder is only
// meaningful for action == "move" (action == "delete" always targets the
// account's resolved Trash folder, same as the existing move-to-Trash
// semantics -- Engine.BulkDelete takes no destFolder argument at all).
type bulkActionRequest struct {
	Action     string              `json:"action"`
	Targets    []bulkTargetRequest `json:"targets"`
	Add        []string            `json:"add"`
	Remove     []string            `json:"remove"`
	DestFolder string              `json:"destFolder"`
}

// bulkTargetRequest mirrors one entry of the request body's "targets" array.
type bulkTargetRequest struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
}

// handleBulkAction implements POST /api/v1/accounts/{accountID}/messages/bulk
// (contracts/search-folder-api.md, FR-013-FR-015/FR-018). Dispatches on the
// request body's "action" field to Engine.BulkSetFlags/BulkMove/BulkDelete
// and maps each per-target imap.BulkResult to the contract's "results"
// response shape -- always a 200 OK with a per-item error field, never a
// single ambiguous request-level success/failure (FR-015), except for the
// request-shape rejections below (empty/oversized targets, unknown action),
// which are all validated before any Engine/resolve call is made.
func handleBulkAction(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		var body bulkActionRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid request body: " + err.Error(),
			})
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
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "batch_too_large",
				"message": "targets must not exceed " + strconv.Itoa(maxBulkTargets) + " entries",
			})
			return
		}

		switch body.Action {
		case "set_flags", "move", "delete":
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
			targets[i] = imap.BulkTarget{Folder: t.Folder, UID: t.UID}
		}

		engine, err := resolve(r.Context(), accountID)
		if err != nil {
			writeImapError(w, err)
			return
		}
		defer func() { _ = engine.Close(r.Context()) }()

		var results []imap.BulkResult
		switch body.Action {
		case "set_flags":
			results = engine.BulkSetFlags(r.Context(), targets, body.Add, body.Remove)
		case "move":
			results = engine.BulkMove(r.Context(), targets, body.DestFolder)
		case "delete":
			results = engine.BulkDelete(r.Context(), targets)
		}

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
				errJSON = res.Err.Error()
			}
			item := map[string]any{
				"folder": res.Folder,
				"uid":    res.UID,
				"error":  errJSON,
			}
			if body.Action == "move" || body.Action == "delete" {
				var newUIDJSON any
				if res.NewUIDKnown {
					newUIDJSON = res.NewUID
				}
				item["newUid"] = newUIDJSON
			}
			out = append(out, item)
		}

		writeJSON(w, http.StatusOK, map[string]any{"results": out})
	}
}

// writeImapError maps the Engine's error taxonomy (contracts/engine.go.md,
// data-model.md "Error types") to the shared HTTP error body shape from
// contracts/rest-api.md.
func writeImapError(w http.ResponseWriter, err error) {
	var unavailable *imap.ErrUnavailable
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder

	switch {
	case errors.As(err, &unavailable):
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	case errors.As(err, &reauth):
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":   "reauth_required",
			"message": err.Error(),
		})
	case errors.As(err, &unsupported):
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "unsupported_extension",
			"message": err.Error(),
		})
	case errors.As(err, &protected):
		// contracts/search-folder-api.md: RenameFolder/DeleteFolder targeting
		// a system/special-use folder (FR-008) -- 409 conflict with the
		// "protected_folder" code, distinct from the generic "conflict" code
		// writeFolderMutationError's fallback branch below uses.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "protected_folder",
			"message": err.Error(),
		})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "not_found",
			"message": err.Error(),
		})
	}
}

// writeFolderMutationError maps errors from CreateFolder/RenameFolder --
// endpoints whose contract (contracts/search-folder-api.md) treats any
// error that isn't one of the three sentinel types or ErrProtectedFolder as
// a naming conflict (409 conflict, e.g. "already exists" or a server-side
// policy rejection) rather than writeImapError's own shared default of 404
// not_found. That 404 default fits DeleteFolder and every other IMAP
// endpoint's "target doesn't exist" semantics, but not create/rename's
// "server rejected this name" case -- so Create/RenameFolder's handlers use
// this instead of writeImapError directly, while DeleteFolder keeps using
// writeImapError unchanged (contracts/search-folder-api.md documents no
// special non-protected-folder DeleteFolder error case).
func writeFolderMutationError(w http.ResponseWriter, err error) {
	var unavailable *imap.ErrUnavailable
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder

	switch {
	case errors.As(err, &unavailable), errors.As(err, &reauth), errors.As(err, &unsupported), errors.As(err, &protected):
		writeImapError(w, err)
	default:
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "conflict",
			"message": err.Error(),
		})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
