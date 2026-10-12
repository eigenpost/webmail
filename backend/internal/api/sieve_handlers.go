package api

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/sieve"
)

// deactivateAllName is the reserved URL-safe literal name
// (contracts/rest-api.md Sieve Amendment's `POST .../{name}/activate`
// endpoint) standing in for RFC 5804's SETACTIVE "" deactivate-all form, so
// the activate endpoint shape stays a plain `POST .../{name}/activate` for
// both "activate this script" and "deactivate Sieve entirely" instead of
// branching on a query parameter.
const deactivateAllName = "-"

// SieveConfigResolver maps an {accountID} to the sieve.SieveConfig to use.
// ctx is the request's context, which carries the account the ownership
// middleware resolved (AccountFromContext).
type SieveConfigResolver func(ctx context.Context, accountID string) (sieve.SieveConfig, error)

// NewSieveHandlers builds an http.Handler serving the five Sieve filter
// management endpoints from contracts/rest-api.md's "Amendment
// (2026-07-26): Sieve filter management endpoints", backed by the given
// Manager. resolveConfig maps the {accountID} path value to the
// sieve.SieveConfig the Manager should use, mirroring how NewSmtpHandlers
// takes a resolveConfig closure (cmd/server/main.go wires the per-account
// resolver over the auth store). Every handler resolves
// SieveConfig first and maps a config.ErrSieveNotConfigured result to 404
// sieve_not_configured before any Manager/ManageSieve call is attempted, per
// the amendment's intro and contracts/sieve-engine.go.md's "Not-configured
// is not an error type on this interface" note.
func NewSieveHandlers(manager sieve.Manager, resolveConfig SieveConfigResolver) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts/{accountID}/sieve/scripts", handleListScripts(manager, resolveConfig))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/sieve/scripts/{name}", handleGetScript(manager, resolveConfig))
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/sieve/scripts/{name}", handlePutScript(manager, resolveConfig))
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/sieve/scripts/{name}", handleDeleteScript(manager, resolveConfig))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/sieve/scripts/{name}/activate", handleActivateScript(manager, resolveConfig))

	return mux
}

// scriptSummaryResponse / scriptResponse mirror the JSON shapes documented
// in contracts/rest-api.md's Sieve Amendment.
type scriptSummaryResponse struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type scriptResponse struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Active  bool   `json:"active"`
}

func handleListScripts(manager sieve.Manager, resolveConfig SieveConfigResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := resolveSieveConfig(w, r, resolveConfig)
		if err != nil {
			return
		}

		scripts, err := manager.ListScripts(r.Context(), cfg)
		if err != nil {
			writeSieveError(w, err, false)
			return
		}

		out := make([]scriptSummaryResponse, 0, len(scripts))
		for _, s := range scripts {
			out = append(out, scriptSummaryResponse{Name: s.Name, Active: s.Active})
		}

		writeJSON(w, http.StatusOK, map[string]any{"scripts": out})
	}
}

func handleGetScript(manager sieve.Manager, resolveConfig SieveConfigResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := resolveSieveConfig(w, r, resolveConfig)
		if err != nil {
			return
		}
		name := r.PathValue("name")

		script, err := manager.GetScript(r.Context(), cfg, name)
		if err != nil {
			// GetScript's only per-name failure mode is "no such script" on
			// the server, which contracts/rest-api.md's GET endpoint
			// documents as 404 not_found rather than 422 script_rejected.
			writeSieveError(w, err, true)
			return
		}

		writeJSON(w, http.StatusOK, scriptResponse{Name: script.Name, Content: script.Content, Active: script.Active})
	}
}

func handlePutScript(manager sieve.Manager, resolveConfig SieveConfigResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := resolveSieveConfig(w, r, resolveConfig)
		if err != nil {
			return
		}
		name := r.PathValue("name")

		content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSieveScriptBytes))
		if err != nil {
			if isBodyTooLarge(err) {
				writePayloadTooLarge(w, maxSieveScriptBytes)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "could not read request body: " + err.Error(),
			})
			return
		}

		if err := manager.PutScript(r.Context(), cfg, name, string(content)); err != nil {
			writeSieveError(w, err, false)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleDeleteScript(manager sieve.Manager, resolveConfig SieveConfigResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := resolveSieveConfig(w, r, resolveConfig)
		if err != nil {
			return
		}
		name := r.PathValue("name")

		if err := manager.DeleteScript(r.Context(), cfg, name); err != nil {
			writeSieveError(w, err, false)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleActivateScript(manager sieve.Manager, resolveConfig SieveConfigResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := resolveSieveConfig(w, r, resolveConfig)
		if err != nil {
			return
		}
		name := r.PathValue("name")
		if name == deactivateAllName {
			name = ""
		}

		if err := manager.SetActive(r.Context(), cfg, name); err != nil {
			writeSieveError(w, err, false)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// resolveSieveConfig resolves {accountID} to a sieve.SieveConfig, writing
// the shared 404 sieve_not_configured response (contracts/rest-api.md Sieve
// Amendment intro) when the account has none, before any Manager call is
// attempted. Returns a non-nil error (already written to w) when resolution
// failed, signaling the caller to stop handling the request.
func resolveSieveConfig(w http.ResponseWriter, r *http.Request, resolveConfig SieveConfigResolver) (sieve.SieveConfig, error) {
	accountID := r.PathValue("accountID")

	cfg, err := resolveConfig(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, config.ErrSieveNotConfigured) {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "sieve_not_configured",
				"message": err.Error(),
			})
			return sieve.SieveConfig{}, err
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
		return sieve.SieveConfig{}, err
	}

	return cfg, nil
}

// writeSieveError maps the Manager's error taxonomy
// (contracts/sieve-engine.go.md, data-model.md's "Error types (Sieve
// addition)") to the shared HTTP error body shape from
// contracts/rest-api.md's Sieve Amendment. notFoundOnReject is set by the
// GET single-script handler, whose only ScriptRejected cause is an unknown
// script name (documented there as 404 not_found rather than 422
// script_rejected).
func writeSieveError(w http.ResponseWriter, err error, notFoundOnReject bool) {
	var unavailable *sieve.ErrUnavailable
	var reauth *sieve.ErrReauthRequired
	var unsupported *sieve.ErrUnsupported
	var rejected *sieve.ScriptRejected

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
	case errors.As(err, &rejected):
		if notFoundOnReject {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "script_rejected",
			"message": err.Error(),
		})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	}
}
