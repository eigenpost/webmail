package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imapio/imapio/backend/internal/auth"
)

// SignatureStore is the part of auth.Store the signature routes use. Every
// method is scoped to the User it is given.
type SignatureStore interface {
	ListSignatures(ctx context.Context, userID string) ([]auth.Signature, error)
	CreateSignature(ctx context.Context, userID string, name string, html string, max int) (auth.Signature, error)
	UpdateSignature(ctx context.Context, userID string, id string, name string, html string) (auth.Signature, error)
	DeleteSignature(ctx context.Context, userID string, id string) error
}

const (
	// maxSignatureNameRunes and maxSignatureHTMLBytes bound one signature
	// (specs/021 contracts/compose-api.md "Signatures").
	maxSignatureNameRunes = 64
	maxSignatureHTMLBytes = 512 << 10
	// maxSignatureRequestBytes caps a signature request body: the HTML
	// limit JSON-escaped, with room.
	maxSignatureRequestBytes = 768 << 10
)

// uuidPattern matches a signature id; anything else can't be one, and
// would make Postgres fail the uuid cast.
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// NewSignaturesHandlers serves the signed-in User's signatures (specs/021
// contracts/compose-api.md "Signatures"): GET and POST /api/v1/signatures,
// PUT and DELETE /api/v1/signatures/{id}. Mount it behind
// RequireAccessToken; the User always comes from the request context.
func NewSignaturesHandlers(store SignatureStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/signatures", handleListSignatures(store))
	mux.HandleFunc("POST /api/v1/signatures", handleSaveSignature(store, false))
	mux.HandleFunc("PUT /api/v1/signatures/{id}", handleSaveSignature(store, true))
	mux.HandleFunc("DELETE /api/v1/signatures/{id}", handleDeleteSignature(store))
	return mux
}

type signatureJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	HTML      string    `json:"html"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func toSignatureJSON(s auth.Signature) signatureJSON {
	return signatureJSON{ID: s.ID, Name: s.Name, HTML: s.HTML, UpdatedAt: s.UpdatedAt}
}

func handleListSignatures(store SignatureStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		signatures, err := store.ListSignatures(r.Context(), user.ID)
		if err != nil {
			writeSignaturesError(w, r, "list", err)
			return
		}
		out := make([]signatureJSON, 0, len(signatures))
		for _, s := range signatures {
			out = append(out, toSignatureJSON(s))
		}
		writeJSON(w, http.StatusOK, map[string]any{"signatures": out})
	}
}

// handleSaveSignature serves POST (create) and PUT .../{id} (replace).
func handleSaveSignature(store SignatureStore, replace bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var body struct {
			Name *string `json:"name"`
			HTML *string `json:"html"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxSignatureRequestBytes)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			if isBodyTooLarge(err) {
				writePayloadTooLarge(w, maxSignatureRequestBytes)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": `body must be {"name": string, "html": string}`,
			})
			return
		}
		name := ""
		if body.Name != nil {
			name = strings.TrimSpace(*body.Name)
		}
		if n := utf8.RuneCountInString(name); n == 0 || n > maxSignatureNameRunes {
			writeSignatureFieldError(w, "name", "name must be 1 to 64 characters")
			return
		}
		if body.HTML == nil || len(*body.HTML) > maxSignatureHTMLBytes {
			writeSignatureFieldError(w, "html", "html must be a string of at most 512 KiB")
			return
		}

		var (
			saved auth.Signature
			err   error
		)
		if replace {
			id := r.PathValue("id")
			if !uuidPattern.MatchString(id) {
				writeSignatureNotFound(w)
				return
			}
			saved, err = store.UpdateSignature(r.Context(), user.ID, id, name, *body.HTML)
		} else {
			saved, err = store.CreateSignature(r.Context(), user.ID, name, *body.HTML, auth.MaxSignatures)
		}
		switch {
		case errors.Is(err, auth.ErrSignatureNotFound):
			writeSignatureNotFound(w)
		case errors.Is(err, auth.ErrTooManySignatures):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "too_many_signatures",
				"message": "at most 20 signatures",
			})
		case err != nil:
			writeSignaturesError(w, r, "save", err)
		case replace:
			writeJSON(w, http.StatusOK, toSignatureJSON(saved))
		default:
			writeJSON(w, http.StatusCreated, toSignatureJSON(saved))
		}
	}
}

func handleDeleteSignature(store SignatureStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		id := r.PathValue("id")
		if !uuidPattern.MatchString(id) {
			writeSignatureNotFound(w)
			return
		}
		err := store.DeleteSignature(r.Context(), user.ID, id)
		switch {
		case errors.Is(err, auth.ErrSignatureNotFound):
			writeSignatureNotFound(w)
		case err != nil:
			writeSignaturesError(w, r, "delete", err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func writeSignatureFieldError(w http.ResponseWriter, field string, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":   "invalid_request",
		"message": message,
		"field":   field,
	})
}

func writeSignatureNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error":   "not_found",
		"message": "signature not found",
	})
}

// writeSignaturesError logs a store failure and answers 500 internal_error
// without the database's error text.
func writeSignaturesError(w http.ResponseWriter, r *http.Request, op string, err error) {
	slog.Default().ErrorContext(r.Context(), "api: signatures: "+op+" failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": "signatures: " + op + " failed",
	})
}
