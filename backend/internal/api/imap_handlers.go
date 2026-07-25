package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// NewImapHandlers builds an http.Handler serving the three REST endpoints
// from contracts/rest-api.md for User Story 1, backed by the given Engine.
// Per-account Engine resolution (accountID -> live Session/Engine) is T020's
// concern (wiring in cmd/server/main.go); this handler set uses a single
// Engine regardless of the {accountID} path value.
func NewImapHandlers(engine imap.Engine) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders", handleListFolders(engine))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages", handleListMessages(engine))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}", handleFetchBodyPart(engine))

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

func handleListFolders(engine imap.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

		writeJSON(w, http.StatusOK, map[string]any{"folders": out})
	}
}

func handleListMessages(engine imap.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

func handleFetchBodyPart(engine imap.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

		body, meta, err := engine.FetchBodyPart(r.Context(), folder, uid, partPath)
		if err != nil {
			writeImapError(w, err)
			return
		}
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
