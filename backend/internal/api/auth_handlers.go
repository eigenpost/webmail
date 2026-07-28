package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/auth"
	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// NewAuthHandlers builds an http.Handler serving the login/logout/session
// endpoints from contracts/auth-api.md, backed by the given auth.Service.
// secureCookies controls the session cookie's Secure attribute -- pass true
// in any real deployment; false is only for local development over plain
// HTTP, where a Secure cookie would otherwise be silently discarded by the
// browser (see auth.NewSessionCookie's doc comment).
func NewAuthHandlers(service auth.Service, secureCookies bool) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/login", handleLogin(service, secureCookies))
	mux.HandleFunc("POST /api/v1/auth/login/2fa", handleCompleteTwoFactorLogin(service, secureCookies))
	mux.HandleFunc("POST /api/v1/auth/logout", handleLogout(service, secureCookies))
	mux.HandleFunc("GET /api/v1/auth/session", handleGetSession(service))

	return mux
}

// loginRequestBody mirrors contracts/auth-api.md's POST /api/v1/auth/login
// request shape.
type loginRequestBody struct {
	IMAPHost     string `json:"imapHost"`
	IMAPPort     int    `json:"imapPort"`
	IMAPTLSMode  string `json:"imapTlsMode"`
	IMAPUsername string `json:"imapUsername"`
	IMAPPassword string `json:"imapPassword"` // never logged
}

func handleLogin(service auth.Service, secureCookies bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginRequestBody
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "malformed JSON request body: " + err.Error(),
			})
			return
		}

		tlsMode, err := parseTLSMode(req.IMAPTLSMode)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": err.Error(),
			})
			return
		}

		result, err := service.Login(r.Context(), auth.LoginRequest{
			IMAPHost:     req.IMAPHost,
			IMAPPort:     req.IMAPPort,
			IMAPTLSMode:  tlsMode,
			IMAPUsername: req.IMAPUsername,
			IMAPSecret:   req.IMAPPassword,
		})
		if err != nil {
			var twoFactor *auth.ErrTwoFactorRequired
			var unavailable *imap.ErrUnavailable
			switch {
			case errors.As(err, &twoFactor):
				// Still 200 OK per contracts/auth-api.md -- this is a
				// normal, expected step of the login flow, not an error.
				writeJSON(w, http.StatusOK, map[string]any{
					"status":            "two_factor_required",
					"pendingLoginToken": twoFactor.PendingLoginToken,
				})
			case errors.As(err, &unavailable):
				writeJSON(w, http.StatusBadGateway, map[string]any{
					"error":   "imap_unavailable",
					"message": err.Error(),
				})
			default:
				// Deliberately generic (FR-015): errors.Is(err,
				// auth.ErrInvalidCredentials) and any other non-
				// infrastructure failure both surface identically.
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"error":   "invalid_credentials",
					"message": "invalid credentials",
				})
			}
			return
		}

		http.SetCookie(w, auth.NewSessionCookie(result.Session.Token, result.Session.ExpiresAt, secureCookies))
		writeJSON(w, http.StatusOK, map[string]any{
			"status":               "ok",
			"userId":               result.Session.UserID,
			"accessToken":          result.AccessToken,
			"accessTokenExpiresAt": result.AccessTokenExpiresAt.Format(time.RFC3339),
		})
	}
}

// completeTwoFactorLoginRequestBody mirrors contracts/auth-api.md's
// POST /api/v1/auth/login/2fa request shape.
type completeTwoFactorLoginRequestBody struct {
	PendingLoginToken string `json:"pendingLoginToken"`
	Code              string `json:"code"`
}

// handleCompleteTwoFactorLogin implements POST /api/v1/auth/login/2fa
// (contracts/auth-api.md): completes a login that returned
// two_factor_required. Deliberately does NOT sit behind RequireSession --
// it authenticates via the pendingLoginToken carried in the request body
// instead of a session cookie (tasks.md T040), exactly like
// POST /api/v1/auth/login itself.
func handleCompleteTwoFactorLogin(service auth.Service, secureCookies bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req completeTwoFactorLoginRequestBody
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "malformed JSON request body: " + err.Error(),
			})
			return
		}

		result, err := service.CompleteTwoFactorLogin(r.Context(), req.PendingLoginToken, req.Code)
		if err != nil {
			// Deliberately generic (FR-015 applies to the second factor too,
			// contracts/auth-api.md): invalid/expired pendingLoginToken and
			// wrong/missing code both surface identically.
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   "invalid_credentials",
				"message": "invalid credentials",
			})
			return
		}

		http.SetCookie(w, auth.NewSessionCookie(result.Session.Token, result.Session.ExpiresAt, secureCookies))
		writeJSON(w, http.StatusOK, map[string]any{
			"status":               "ok",
			"userId":               result.Session.UserID,
			"accessToken":          result.AccessToken,
			"accessTokenExpiresAt": result.AccessTokenExpiresAt.Format(time.RFC3339),
		})
	}
}

func handleLogout(service auth.Service, secureCookies bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
			// Best-effort: Logout is idempotent, and logout must succeed
			// from the caller's point of view regardless of whether the
			// token was already invalid/expired.
			_ = service.Logout(r.Context(), cookie.Value)
		}
		http.SetCookie(w, auth.ExpiredSessionCookie(secureCookies))
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleGetSession implements GET /api/v1/auth/session, which deliberately
// does double duty (contracts/auth-api.md): it's both "am I logged in, and
// what's my profile" (the pre-existing cookie-based identity check) AND
// "give me a fresh access token" (this endpoint is the two-tier auth
// design's only refresh mechanism -- there is no separate /auth/refresh
// endpoint, by design).
func handleGetSession(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(auth.SessionCookieName)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		user, err := service.CurrentUser(r.Context(), cookie.Value)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		accessToken, accessTokenExpiresAt, err := service.MintAccessToken(r.Context(), user)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": "failed to mint access token",
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"userId":               user.ID,
			"isAdministrator":      user.IsAdministrator,
			"twoFactorEnabled":     user.TwoFactorEnabled,
			"accessToken":          accessToken,
			"accessTokenExpiresAt": accessTokenExpiresAt.Format(time.RFC3339),
		})
	}
}

// parseTLSMode maps a case-insensitive string to an imap.TLSMode, mirroring
// internal/config's unexported parseTLSMode (kept package-local here since
// that helper isn't exported and this feature's request bodies are
// JSON-sourced, not env-var-sourced).
func parseTLSMode(s string) (imap.TLSMode, error) {
	switch strings.ToLower(s) {
	case string(imap.TLSModeTLS):
		return imap.TLSModeTLS, nil
	case string(imap.TLSModeStartTLS):
		return imap.TLSModeStartTLS, nil
	case string(imap.TLSModeNone):
		return imap.TLSModeNone, nil
	default:
		return "", fmt.Errorf("unrecognized imapTlsMode %q (want tls, starttls, or none)", s)
	}
}
