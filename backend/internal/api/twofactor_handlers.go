package api

import (
	"errors"
	"net/http"
	"net/netip"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// NewTwoFactorHandlers builds an http.Handler serving the caller's own
// two-factor-authentication endpoints from
// docs/api/accounts.md#two-factor-authentication:
// POST /api/v1/auth/2fa/enroll, /verify, /disable, and
// /recovery-codes/regenerate. Every handler here requires an authenticated
// caller (UserFromContext, set by RequireAccessToken -- see
// cmd/server/main.go's wiring); userID scoping is enforced
// by auth.Service itself, not re-derived here. Unlike
// these, POST /api/v1/auth/login/2fa authenticates via the pending-login
// token instead of a session cookie, so it is registered in
// auth_handlers.go/NewAuthHandlers alongside login/logout/session, not
// here.
func NewTwoFactorHandlers(service auth.Service, trustProxy ...netip.Prefix) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/2fa/enroll", handleEnrollTwoFactor(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/2fa/verify", handleVerifyTwoFactor(service))
	mux.HandleFunc("POST /api/v1/auth/2fa/disable", handleDisableTwoFactor(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/2fa/recovery-codes/regenerate", handleRegenerateRecoveryCodes(service, trustProxy))

	return mux
}

// twoFactorProofBody is what enroll, disable and regenerate take: the password
// to turn two-factor on, a current code while it is on.
type twoFactorProofBody struct {
	Password string `json:"password"` // never logged
	Code     string `json:"code"`
	Grant    string `json:"grant"` // never logged
}

func decodeTwoFactorProof(w http.ResponseWriter, r *http.Request, trustProxy []netip.Prefix) (auth.TwoFactorProof, bool) {
	var req twoFactorProofBody
	if !decodeJSON(w, r, &req, invalidRequestBody) {
		return auth.TwoFactorProof{}, false
	}
	return auth.TwoFactorProof{Password: req.Password, Code: req.Code, Grant: req.Grant, ClientIP: ClientIP(r, trustProxy)}, true
}

// writeTwoFactorProofError answers a failed two-factor change. A wrong password
// or code is 422, never 401: the session is fine, and a 401 would make the
// client refresh it or sign the person out.
func writeTwoFactorProofError(w http.ResponseWriter, err error) {
	var tooMany *auth.ErrTooManyAttempts
	var unavailable *imap.ErrUnavailable
	switch {
	case errors.Is(err, auth.ErrManagedByServer):
		writeManagedByServer(w)
	case errors.Is(err, auth.ErrVerificationRequired):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "verification_required", "message": "Verify again to continue."})
	case errors.As(err, &tooMany):
		writeTooManyAttempts(w, tooMany)
	case errors.Is(err, auth.ErrInvalidCode):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_code", "message": "wrong code"})
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_password", "message": "wrong password"})
	case errors.As(err, &unavailable):
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "imap_unavailable", "message": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": err.Error()})
	}
}

// writeManagedByServer answers Eigenpost's own two-factor routes for a mailbox
// whose second factor the bundled server keeps (the factor routes).
func writeManagedByServer(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": "managed_by_server", "message": "Your second factor is kept by the mail server."})
}

func handleEnrollTwoFactor(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		proof, ok := decodeTwoFactorProof(w, r, trustProxy)
		if !ok {
			return
		}
		enrollment, err := service.EnrollTwoFactor(r.Context(), user.ID, proof)
		if err != nil {
			writeTwoFactorProofError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"provisioningUri": enrollment.ProvisioningURI})
	}
}

// twoFactorCodeRequestBody mirrors the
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
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}

		recoveryCodes, err := service.VerifyTwoFactor(r.Context(), user.ID, req.Code)
		if err != nil {
			if errors.Is(err, auth.ErrManagedByServer) {
				writeManagedByServer(w)
				return
			}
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

func handleDisableTwoFactor(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		proof, ok := decodeTwoFactorProof(w, r, trustProxy)
		if !ok {
			return
		}
		if err := service.DisableTwoFactor(r.Context(), user.ID, proof); err != nil {
			writeTwoFactorProofError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func handleRegenerateRecoveryCodes(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		proof, ok := decodeTwoFactorProof(w, r, trustProxy)
		if !ok {
			return
		}
		recoveryCodes, err := service.RegenerateRecoveryCodes(r.Context(), user.ID, proof)
		if err != nil {
			if errors.Is(err, auth.ErrTwoFactorNotEnabled) {
				writeJSON(w, http.StatusNotFound, map[string]any{
					"error":   "not_found",
					"message": err.Error(),
				})
				return
			}
			writeTwoFactorProofError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": recoveryCodes})
	}
}
