package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
)

// maxPreferencesBodyBytes caps a PATCH /api/v1/preferences body
// (specs/020-settings-preferences/contracts/preferences.md): over it is 400
// invalid_request, not the 413 other JSON routes answer.
const maxPreferencesBodyBytes = 32768

// PreferencesStore is the part of auth.Store the preferences routes use.
// Both methods are scoped to the User they are given.
type PreferencesStore interface {
	GetPreferences(ctx context.Context, userID string) (auth.Preferences, *time.Time, error)
	PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (auth.Preferences, *time.Time, error)
}

// NewPreferencesHandlers serves the signed-in User's preferences document
// (specs/020-settings-preferences/contracts/preferences.md): GET and PATCH
// /api/v1/preferences. Mount it behind RequireAccessToken; the User always
// comes from the request context, so a User only reads or changes their
// own document.
func NewPreferencesHandlers(store PreferencesStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/preferences", handleGetPreferences(store))
	mux.HandleFunc("PATCH /api/v1/preferences", handlePatchPreferences(store))
	return mux
}

// preferencesJSON is the GET and PATCH reply. UpdatedAt is null for a User
// with nothing saved.
type preferencesJSON struct {
	Preferences auth.Preferences `json:"preferences"`
	UpdatedAt   *time.Time       `json:"updatedAt"`
}

func preferencesReply(prefs auth.Preferences, updatedAt *time.Time) preferencesJSON {
	if prefs == nil {
		prefs = auth.Preferences{}
	}
	if updatedAt != nil {
		utc := updatedAt.UTC()
		updatedAt = &utc
	}
	return preferencesJSON{Preferences: prefs, UpdatedAt: updatedAt}
}

func handleGetPreferences(store PreferencesStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		prefs, updatedAt, err := store.GetPreferences(r.Context(), user.ID)
		if err != nil {
			writePreferencesError(w, r, "get", err)
			return
		}
		writeJSON(w, http.StatusOK, preferencesReply(prefs, updatedAt))
	}
}

func handlePatchPreferences(store PreferencesStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPreferencesBodyBytes))
		if err != nil {
			message := "could not read request body"
			if isBodyTooLarge(err) {
				message = "request body is over 8192 bytes"
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": message})
			return
		}

		patch, err := auth.ParsePreferencesPatch(body)
		if err != nil {
			writePreferencesError(w, r, "patch", err)
			return
		}
		prefs, updatedAt, err := store.PatchPreferences(r.Context(), user.ID, patch)
		if err != nil {
			writePreferencesError(w, r, "patch", err)
			return
		}
		writeJSON(w, http.StatusOK, preferencesReply(prefs, updatedAt))
	}
}

// writePreferencesError answers a refused patch with 400 invalid_request
// naming the field (when there is one), and anything else with a logged,
// generic 500 internal_error.
func writePreferencesError(w http.ResponseWriter, r *http.Request, op string, err error) {
	if errors.Is(err, auth.ErrInvalidPreferences) {
		body := map[string]any{"error": "invalid_request", "message": "invalid preferences"}
		var invalid *auth.InvalidPreferenceError
		if errors.As(err, &invalid) {
			if invalid.Field != "" {
				body["message"] = invalid.Field + ": " + invalid.Reason
			} else {
				body["message"] = invalid.Reason
			}
		}
		writeJSON(w, http.StatusBadRequest, body)
		return
	}
	slog.Default().ErrorContext(r.Context(), "api: preferences: "+op+" failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": internalErrorMessage,
	})
}
