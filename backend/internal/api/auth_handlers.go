package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// NewAuthHandlers builds an http.Handler serving the login/logout/session
// endpoints from docs/api/accounts.md#signing-in, backed by the given auth.Service.
// secureCookies controls the session cookie's Secure attribute -- pass true
// in any real deployment; false is only for local development over plain
// HTTP, where a Secure cookie would otherwise be silently discarded by the
// browser (see auth.NewSessionCookie's doc comment).
func NewAuthHandlers(service auth.Service, secureCookies bool, opts ...AuthHandlerOption) http.Handler {
	var o authHandlerOptions
	for _, opt := range opts {
		opt(&o)
	}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/login", o.adminOnlyOnAdminHost(handleLogin(service, secureCookies, o.humanCheck, o.trustProxy)))
	mux.HandleFunc("POST /api/v1/auth/login/2fa", o.adminOnlyOnAdminHost(handleCompleteTwoFactorLogin(service, secureCookies, o.trustProxy)))
	mux.HandleFunc("POST /api/v1/auth/login/2fa/email", o.adminOnlyOnAdminHost(handleSendTwoFactorEmail(service, o.trustProxy)))
	mux.HandleFunc("POST /api/v1/auth/login/passkey/options", handlePasskeyOptions(service, secureCookies))
	mux.HandleFunc("POST /api/v1/auth/login/passkey", o.adminOnlyOnAdminHost(handlePasskeyLogin(service, secureCookies, o.trustProxy)))
	mux.HandleFunc("POST /api/v1/auth/logout", handleLogout(service, secureCookies))
	mux.HandleFunc("GET /api/v1/auth/session", handleGetSession(service, secureCookies, o.brandFor))

	return mux
}

// AuthHandlerOption configures NewAuthHandlers.
type AuthHandlerOption func(*authHandlerOptions)

type authHandlerOptions struct {
	trustProxy  []netip.Prefix
	brandFor    func(address string) *config.Brand
	isAdminHost func(host string) bool
	humanCheck  *turnstile.Verifier
}

// WithHumanCheck makes signing in with a password need a human-check token
// that v accepts. Without it the token is ignored.
func WithHumanCheck(v *turnstile.Verifier) AuthHandlerOption {
	return func(o *authHandlerOptions) { o.humanCheck = v }
}

// checkHuman checks a human-check token before anything else about the
// request is looked at, and answers 403 human_check_failed when it fails.
// A request refused here never reaches the limits, so a bot can't use up a
// real person's attempts. v nil is no check.
func checkHuman(w http.ResponseWriter, r *http.Request, v *turnstile.Verifier, token, action string, trustProxy []netip.Prefix) bool {
	if v == nil {
		return true
	}
	if err := v.Verify(r.Context(), token, action, ClientIP(r, trustProxy), r.Host); err != nil {
		// Refused, or the caller left while Cloudflare was asked: either way
		// nothing more is done for this request.
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "human_check_failed", "message": "The human check failed. Try again."})
		return false
	}
	return true
}

// WithAdminHost names the admin app's host: sign-in there admits
// administrators only.
func WithAdminHost(isAdminHost func(host string) bool) AuthHandlerOption {
	return func(o *authHandlerOptions) { o.isAdminHost = isAdminHost }
}

// adminOnlyOnAdminHost marks a sign-in that came to the admin host as one
// only administrators may finish.
func (o authHandlerOptions) adminOnlyOnAdminHost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if o.isAdminHost != nil && o.isAdminHost(r.Host) {
			r = r.WithContext(auth.AdministratorsOnly(r.Context()))
		}
		next(w, r)
	}
}

// writeAdministratorRequired answers a sign-in the admin app refuses.
func writeAdministratorRequired(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "administrator_required", "message": "administrators only"})
}

// WithBrands gives the session response the signed-in person's brand, from
// their sign-in address: the brand given to them, else their domain's.
func WithBrands(brandFor func(address string) *config.Brand) AuthHandlerOption {
	return func(o *authHandlerOptions) { o.brandFor = brandFor }
}

// WithTrustedProxies sets the proxy ranges whose X-Forwarded-For header
// names the client the failure limits count against (ClientIP). Without it
// the connection's address is the client.
func WithTrustedProxies(p []netip.Prefix) AuthHandlerOption {
	return func(o *authHandlerOptions) { o.trustProxy = append([]netip.Prefix(nil), p...) }
}

// writeTooManyAttempts writes 429 too_many_attempts with Retry-After in
// whole seconds, rounded up.
func writeTooManyAttempts(w http.ResponseWriter, e *auth.ErrTooManyAttempts) {
	seconds := int64(math.Ceil(e.RetryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":   "too_many_attempts",
		"message": "too many attempts",
	})
}

// loginRequestBody is POST /api/v1/auth/login's request: an address, a
// password and the human check's token, nothing else; the servers are never
// taken from the client.
type loginRequestBody struct {
	Email    string `json:"email"`
	Password string `json:"password"` // never logged
	// TurnstileToken is the human check's token, read only when the check is on.
	TurnstileToken string `json:"turnstileToken"` // never logged
}

func handleLogin(service auth.Service, secureCookies bool, humanCheck *turnstile.Verifier, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginRequestBody
		// Unknown fields (the removed server fields among them) are a
		// malformed request, not silently ignored.
		if !decodeStrictJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if !checkHuman(w, r, humanCheck, req.TurnstileToken, turnstile.ActionSignIn, trustProxy) {
			return
		}

		result, err := service.Login(r.Context(), auth.LoginRequest{
			Email: req.Email, Password: req.Password, ClientIP: ClientIP(r, trustProxy), Host: r.Host,
			Origin: pageOrigin(r, secureCookies),
		})
		writeLoginOutcome(w, result, err, secureCookies)
	}
}

// writeLoginOutcome answers a sign-in: the session cookie and access token, or
// why not. Accepting an invitation signs in the same way.
func writeLoginOutcome(w http.ResponseWriter, result auth.LoginResult, err error, secureCookies bool) {
	if err != nil {
		var twoFactor *auth.ErrTwoFactorRequired
		var unavailable *imap.ErrUnavailable
		var tooMany *auth.ErrTooManyAttempts
		var wrongAddress *auth.ErrWrongAddress
		switch {
		case errors.Is(err, auth.ErrNotAdministrator):
			writeAdministratorRequired(w)
		case errors.As(err, &wrongAddress):
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "wrong_address", "message": "This mailbox signs in at its own address.", "signInAt": wrongAddress.SignInAt,
			})
		case errors.As(err, &tooMany):
			writeTooManyAttempts(w, tooMany)
		case errors.Is(err, auth.ErrNoFactorHere):
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "no_factor_here", "message": "Your passkey can't be used at this address.",
			})
		case errors.As(err, &twoFactor):
			// Still 200 OK (docs/api/accounts.md#sign-in) -- this is a
			// normal, expected step of the login flow, not an error.
			factors := twoFactor.Factors
			if factors == nil {
				factors = []string{}
			}
			var passkey any
			if len(twoFactor.Passkey) > 0 {
				passkey = twoFactor.Passkey
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":            "two_factor_required",
				"pendingLoginToken": twoFactor.PendingLoginToken,
				"factors":           factors,
				"passkey":           passkey,
				"emailHint":         orNull(twoFactor.EmailHint),
			})
		case errors.As(err, &unavailable):
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":   "imap_unavailable",
				"message": err.Error(),
			})
		default:
			// Deliberately generic: errors.Is(err,
			// auth.ErrInvalidCredentials) and any other non-
			// infrastructure failure both surface identically.
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   "invalid_credentials",
				"message": "invalid credentials",
			})
		}
		return
	}

	writeSignedIn(w, result, secureCookies)
}

// writeSignedIn sets the session cookie and answers the first access token;
// setupRequired says a second factor must be set up before anything else.
func writeSignedIn(w http.ResponseWriter, result auth.LoginResult, secureCookies bool) {
	http.SetCookie(w, auth.NewSessionCookie(result.Session.Token, result.Session.ExpiresAt, secureCookies))
	body := map[string]any{
		"status":               "ok",
		"userId":               result.Session.UserID,
		"accessToken":          result.AccessToken,
		"accessTokenExpiresAt": result.AccessTokenExpiresAt.Format(time.RFC3339),
	}
	if result.SetupRequired {
		body["setupRequired"] = true
	}
	writeJSON(w, http.StatusOK, body)
}

// completeTwoFactorLoginRequestBody mirrors the
// POST /api/v1/auth/login/2fa request shape: a code, or a passkey (the
// browser's PublicKeyCredential as JSON). Method "email" says the code is
// the one mailed to the recovery address; any other code is an
// authenticator or recovery code, told apart by its shape.
type completeTwoFactorLoginRequestBody struct {
	PendingLoginToken string          `json:"pendingLoginToken"`
	Code              string          `json:"code"` // never logged
	Passkey           json.RawMessage `json:"passkey"`
	Method            string          `json:"method"`
}

// handleCompleteTwoFactorLogin implements POST /api/v1/auth/login/2fa
// (docs/api/accounts.md#second-factor): completes a login that returned
// two_factor_required. Deliberately does NOT sit behind any session check --
// it authenticates via the pendingLoginToken carried in the request body
// instead of a session cookie, exactly like
// POST /api/v1/auth/login itself.
func handleCompleteTwoFactorLogin(service auth.Service, secureCookies bool, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req completeTwoFactorLoginRequestBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}

		var result auth.LoginResult
		var err error
		switch {
		case hasJSON(req.Passkey):
			result, err = service.CompleteTwoFactorPasskey(r.Context(), req.PendingLoginToken, req.Passkey, ClientIP(r, trustProxy))
		case req.Method == "email":
			result, err = service.CompleteTwoFactorEmail(r.Context(), req.PendingLoginToken, req.Code, ClientIP(r, trustProxy))
		default:
			result, err = service.CompleteTwoFactorLogin(r.Context(), req.PendingLoginToken, req.Code, ClientIP(r, trustProxy))
		}
		var tooMany *auth.ErrTooManyAttempts
		if errors.As(err, &tooMany) {
			writeTooManyAttempts(w, tooMany)
			return
		}
		if errors.Is(err, auth.ErrNotAdministrator) {
			writeAdministratorRequired(w)
			return
		}
		if err != nil {
			// Deliberately generic, as for the password: an invalid or
			// expired pendingLoginToken and a wrong or missing code surface
			// identically, so a guesser learns nothing.
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   "invalid_credentials",
				"message": "invalid credentials",
			})
			return
		}

		writeSignedIn(w, result, secureCookies)
	}
}

// handleSendTwoFactorEmail implements POST /api/v1/auth/login/2fa/email: the
// mail server mails a code to the recovery address of a sign-in waiting for
// its second factor. The pending login stays valid, as it does for a wrong
// code.
func handleSendTwoFactorEmail(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PendingLoginToken string `json:"pendingLoginToken"` // never logged
		}
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		err := service.SendTwoFactorEmail(r.Context(), req.PendingLoginToken, ClientIP(r, trustProxy))
		var tooMany *auth.ErrTooManyAttempts
		var unavailable *imap.ErrUnavailable
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.As(err, &tooMany):
			writeTooManyAttempts(w, tooMany)
		case errors.As(err, &unavailable):
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "imap_unavailable", "message": "The mail server didn't answer."})
		case errors.Is(err, auth.ErrInvalidCredentials):
			// As for the code itself: an unknown or ended pending login says
			// nothing more.
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_credentials", "message": "invalid credentials"})
		default:
			writeInternalError(w, r, err)
		}
	}
}

// hasJSON reports whether a raw JSON field was sent with a value.
func hasJSON(v json.RawMessage) bool {
	return len(v) > 0 && string(v) != "null"
}

// pageOrigin is the origin of the page a request comes from: the Origin
// header when it names the host the request was sent to, else that host with
// the scheme the deployment serves. It is the passkey relying party's.
func pageOrigin(r *http.Request, secure bool) string {
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err == nil && (u.Scheme == "https" || u.Scheme == "http") && strings.EqualFold(u.Host, r.Host) {
			return u.Scheme + "://" + u.Host
		}
	}
	if r.Host == "" {
		return ""
	}
	scheme := "https"
	if !secure && r.TLS == nil {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

// handlePasskeyOptions starts a sign-in with a passkey alone, for mailboxes on
// the bundled server.
func handlePasskeyOptions(service auth.Service, secureCookies bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		challenge, err := service.PasskeyOptions(r.Context(), pageOrigin(r, secureCookies))
		var tooMany *auth.ErrTooManyAttempts
		var unavailable *imap.ErrUnavailable
		switch {
		case errors.Is(err, auth.ErrPasskeysOff):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_supported", "message": "Passkeys aren't available here."})
		case errors.As(err, &tooMany):
			writeTooManyAttempts(w, tooMany)
		case errors.As(err, &unavailable):
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "imap_unavailable", "message": "The mail server didn't answer."})
		case err != nil:
			writeInternalError(w, r, err)
		default:
			writeJSON(w, http.StatusOK, map[string]any{"options": challenge.Options, "passkeyToken": challenge.Token})
		}
	}
}

// passkeyLoginRequestBody is POST /api/v1/auth/login/passkey's request.
type passkeyLoginRequestBody struct {
	PasskeyToken string          `json:"passkeyToken"` // never logged
	Passkey      json.RawMessage `json:"passkey"`
}

// handlePasskeyLogin signs in with a passkey alone; it answers as a sign-in
// with the password does.
func handlePasskeyLogin(service auth.Service, secureCookies bool, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req passkeyLoginRequestBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if req.PasskeyToken == "" || !hasJSON(req.Passkey) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_credentials", "message": "invalid credentials"})
			return
		}
		result, err := service.PasskeyLogin(r.Context(), auth.PasskeyLogin{
			Token: req.PasskeyToken, Passkey: req.Passkey, Origin: pageOrigin(r, secureCookies),
			ClientIP: ClientIP(r, trustProxy), Host: r.Host,
		})
		writeLoginOutcome(w, result, err, secureCookies)
	}
}

func handleLogout(service auth.Service, secureCookies bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
			// Best-effort: Logout is idempotent, and logout must succeed
			// from the caller's point of view regardless of whether the
			// token was already invalid/expired. A failure is only logged
			// (never the token).
			if err := service.Logout(r.Context(), cookie.Value); err != nil {
				slog.Default().Warn("api: logout: ending the session failed", "error", err)
			}
		}
		http.SetCookie(w, auth.ExpiredSessionCookie(secureCookies))
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleGetSession implements GET /api/v1/auth/session, which deliberately
// does double duty: it's both "am I logged in, and
// what's my profile" (the pre-existing cookie-based identity check) AND
// "give me a fresh access token" (this endpoint is the two-tier auth
// design's only refresh mechanism -- there is no separate /auth/refresh
// endpoint, by design).
func handleGetSession(service auth.Service, secureCookies bool, brandFor func(string) *config.Brand) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(auth.SessionCookieName)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		user, err := service.CurrentUser(r.Context(), cookie.Value)
		if err != nil {
			writeUnauthenticated(w, err, secureCookies)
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

		var brand *config.Brand
		if brandFor != nil {
			brand = brandFor(user.SignInSubject())
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"userId":               user.ID,
			"isAdministrator":      user.IsAdministrator,
			"twoFactorEnabled":     user.TwoFactorEnabled,
			"accessToken":          accessToken,
			"accessTokenExpiresAt": accessTokenExpiresAt.Format(time.RFC3339),
			"brand":                brand,
		})
	}
}

// parseTLSMode maps a case-insensitive request-body string to an
// imap.TLSMode.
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
