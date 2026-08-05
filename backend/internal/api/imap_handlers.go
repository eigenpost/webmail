package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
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
func NewImapHandlers(resolve ImapResolver) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders", handleListFolders(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages", handleListMessages(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}", handleFetchBodyPart(resolve))
	mux.HandleFunc("PATCH /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/flags", handleSetFlags(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/move", handleMoveMessage(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/search", handleSearch(resolve))

	return mux
}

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

type envelopeResponse struct {
	From    []string `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc,omitempty"`
	Subject string   `json:"subject"`
	Date    string   `json:"date"`
}

type messageResponse struct {
	UID      uint32           `json:"uid"`
	Envelope envelopeResponse `json:"envelope"`
	Flags    []string         `json:"flags"`
	Size     uint32           `json:"size"`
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
					From:    m.Envelope.From,
					To:      m.Envelope.To,
					Cc:      m.Envelope.Cc,
					Subject: m.Envelope.Subject,
					Date:    m.Envelope.Date.Format("2006-01-02T15:04:05Z07:00"),
				},
				Flags: m.Flags,
				Size:  m.Size,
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
						From:    res.Message.Envelope.From,
						To:      res.Message.Envelope.To,
						Cc:      res.Message.Envelope.Cc,
						Subject: res.Message.Envelope.Subject,
						Date:    res.Message.Envelope.Date.Format("2006-01-02T15:04:05Z07:00"),
					},
					Flags: res.Message.Flags,
					Size:  res.Message.Size,
				},
			})
		}

		writeJSON(w, http.StatusOK, map[string]any{"results": out})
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

		body, meta, err := engine.FetchBodyPart(r.Context(), folder, uid, partPath)
		if err != nil {
			writeImapError(w, err)
			return
		}
		// Close the body stream before the underlying Engine connection --
		// the streamed literal depends on that connection staying open
		// until fully read (research.md §4, feature 002).
		defer func() { _ = engine.Close(r.Context()) }()
		defer body.Close()

		w.Header().Set("Content-Type", meta.MIMEType)
		if meta.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		}
		w.WriteHeader(http.StatusOK)

		_, _ = io.Copy(w, body)
	}
}

// writeImapError maps the Engine's error taxonomy (contracts/engine.go.md,
// data-model.md "Error types") to the shared HTTP error body shape from
// contracts/rest-api.md.
func writeImapError(w http.ResponseWriter, err error) {
	var unavailable *imap.ErrUnavailable
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported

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
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "not_found",
			"message": err.Error(),
		})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
