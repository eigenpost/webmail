package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jimmy-yazji/imapio/backend/internal/auth"
)

// NewTwoFactorHandlers builds an http.Handler serving the caller's own
// two-factor-authentication endpoints from contracts/auth-api.md:
// POST /api/v1/auth/2fa/enroll, /verify, /disable, and
// /recovery-codes/regenerate. Every handler here requires an authenticated
// caller (UserFromContext, set by RequireSession -- see
// cmd/server/main.go's wiring, tasks.md T040); userID scoping is enforced
// by auth.Service itself (research.md §7), not re-derived here. Unlike
// these, POST /api/v1/auth/login/2fa authenticates via the pending-login
// token instead of a session cookie, so it is registered in
// auth_handlers.go/NewAuthHandlers alongside login/logout/session, not
// here.
func NewTwoFactorHandlers(service auth.Service) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/2fa/enroll", handleEnrollTwoFactor(service))
	mux.HandleFunc("POST /api/v1/auth/2fa/verify", handleVerifyTwoFactor(service))
	mux.HandleFunc("POST /api/v1/auth/2fa/disable", handleDisableTwoFactor(service))
	mux.HandleFunc("POST /api/v1/auth/2fa/recovery-codes/regenerate", handleRegenerateRecoveryCodes(service))

	return mux
}

func handleEnrollTwoFactor(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		enrollment, err := service.EnrollTwoFactor(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"provisioningUri": enrollment.ProvisioningURI})
	}
}

// twoFactorCodeRequestBody mirrors contracts/auth-api.md's
// POST /api/v1/auth/2fa/verify (and POST /api/v1/auth/login/2fa's "code"
// field, defined separately in auth_handlers.go alongside
// pendingLoginToken) request shape.
type twoFactorCodeRequestBody struct {
	Code string `json:"code"`
}

func handleVerifyTwoFactor(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var req twoFactorCodeRequestBody
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "malformed JSON request body: " + err.Error(),
			})
			return
		}

		recoveryCodes, err := service.VerifyTwoFactor(r.Context(), user.ID, req.Code)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidCode) {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
					"error":   "invalid_code",
					"message": err.Error(),
				})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": recoveryCodes})
	}
}

func handleDisableTwoFactor(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		if err := service.DisableTwoFactor(r.Context(), user.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleRegenerateRecoveryCodes(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		recoveryCodes, err := service.RegenerateRecoveryCodes(r.Context(), user.ID)
		if err != nil {
			if errors.Is(err, auth.ErrTwoFactorNotEnabled) {
				writeJSON(w, http.StatusNotFound, map[string]any{
					"error":   "not_found",
					"message": err.Error(),
				})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": recoveryCodes})
	}
}
