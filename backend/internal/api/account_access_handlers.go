package api

import (
	"errors"
	"net/http"
	"net/netip"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// NewAccountAccessHandlers serves a person's own password endpoints, which need
// a signed-in caller (see the wiring in cmd/server/main.go).
func NewAccountAccessHandlers(service auth.Service, trustProxy ...netip.Prefix) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/password", handlePasswordSupported(service))
	mux.HandleFunc("POST /api/v1/auth/password", handleChangePassword(service, trustProxy))
	mux.HandleFunc("GET /api/v1/auth/verify", handleVerifyOptions(service))
	mux.HandleFunc("POST /api/v1/auth/verify", handleVerify(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/verify/email", handleSendVerificationCode(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/verify/passkey", handleVerifyPasskeyOptions(service))
	mux.HandleFunc("GET /api/v1/auth/recovery-address", handleGetRecoveryAddress(service))
	mux.HandleFunc("PUT /api/v1/auth/recovery-address", handleSetRecoveryAddress(service, trustProxy))
	return mux
}

// NewAccountRecoveryHandlers serves the signed-out side: forgetting a password and
// following the links Eigenpost mails. A link's token travels in the body, never the URL.
// providers returns the sign-in providers set up now, listed by
// GET /api/v1/auth/options; nil for none. An administrator can change them
// at any time, so they are read on every request. rules narrows them to
// those through which someone may sign in and those through which someone
// may be added; nil narrows nothing. isAdminHost tells the admin app's hosts, which take only
// password sign-in, so no provider signs in there; nil means there is no
// admin app. humanCheck, nil for none, is the human check asking for a reset
// link needs, and whose site key the options give the pages.
func NewAccountRecoveryHandlers(service auth.Service, secureCookies bool, providers func() []string, rules ProviderRules, isAdminHost func(host string) bool, humanCheck *turnstile.Verifier, trustProxy ...netip.Prefix) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/options", func(w http.ResponseWriter, r *http.Request) {
		listed := []string{}
		if providers != nil {
			listed = append(listed, providers()...)
		}
		signIn, addAccount := []string{}, []string{}
		onAdminHost := isAdminHost != nil && isAdminHost(r.Host)
		person := ""
		if rules != nil && len(listed) > 0 {
			person = signedInPerson(r, service)
		}
		for _, name := range listed {
			maySignIn, mayAdd := true, true
			if rules != nil {
				maySignIn, mayAdd = rules.ProviderUses(r.Context(), person, name)
			}
			if maySignIn && !onAdminHost {
				signIn = append(signIn, name)
			}
			if mayAdd {
				addAccount = append(addAccount, name)
			}
		}
		var check any
		if humanCheck != nil {
			check = map[string]any{"siteKey": humanCheck.SiteKey()}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"forgotPassword": service.PasswordResetAvailable(), "providers": listed, "signIn": signIn, "addAccount": addAccount,
			"turnstile": check, "passkeys": service.PasskeysAvailable(),
		})
	})
	mux.HandleFunc("POST /api/v1/auth/password/forgot", handleForgotPassword(service, humanCheck, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/password/reset", handleResetPassword(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/recovery-address/confirm", handleConfirmRecoveryAddress(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/invitations/accept", handleAcceptInvitation(service, secureCookies, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/set-password", handleSetPassword(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/set-password/check", handleCheckSetPasswordLink(service, trustProxy))
	return mux
}

// signedInPerson is the address the session's person signed in with, "" when
// the request carries no session that is still good. It only chooses whose
// add list the options follow; nothing is allowed by it.
func signedInPerson(r *http.Request, service auth.Service) string {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || c.Value == "" {
		return ""
	}
	user, err := service.CurrentUser(r.Context(), c.Value)
	if err != nil {
		// Answered as to someone signed out, which is what they are to
		// every other route.
		return ""
	}
	return user.SignInSubject()
}

func handleGetRecoveryAddress(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		state, err := service.RecoveryAddress(r.Context(), user.ID)
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"address": orNull(state.Address), "pending": orNull(state.Pending)})
	}
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func handleVerifyOptions(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		options, err := service.VerificationOptions(r.Context(), user.ID, auth.VerifyAction(r.URL.Query().Get("action")))
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		methods := options.Methods
		if methods == nil {
			methods = []auth.VerifyMethod{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"methods": methods, "recoveryAddress": orNull(options.RecoveryAddress)})
	}
}

type verifyBody struct {
	Action string `json:"action"`
	Method string `json:"method"`
	Secret string `json:"secret"` // never logged
}

func handleVerify(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req verifyBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		grant, err := service.Verify(r.Context(), user.ID, auth.VerifyRequest{
			Action: auth.VerifyAction(req.Action), Method: auth.VerifyMethod(req.Method), Secret: req.Secret, ClientIP: ClientIP(r, trustProxy),
		})
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"grant": grant})
	}
}

// handleVerifyPasskeyOptions starts verifying with a passkey the mail server
// keeps. The page's origin is its Origin header, which a browser's POST
// always carries; without one the page is taken to be https, as it is
// everywhere but a developer's machine.
func handleVerifyPasskeyOptions(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req struct {
			Action string `json:"action"`
		}
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		options, err := service.VerifyPasskeyOptions(r.Context(), user.ID, auth.VerifyAction(req.Action), pageOrigin(r, true))
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"options": options})
	}
}

func handleSendVerificationCode(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if err := service.SendVerificationCode(r.Context(), user.ID, ClientIP(r, trustProxy)); err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type recoveryAddressBody struct {
	Grant   string `json:"grant"` // never logged
	Address string `json:"address"`
}

func handleSetRecoveryAddress(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req recoveryAddressBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		proof := auth.TwoFactorProof{Grant: req.Grant, ClientIP: ClientIP(r, trustProxy)}
		if err := service.ChangeRecoveryAddress(r.Context(), user.ID, proof, req.Address); err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type forgotPasswordBody struct {
	Email string `json:"email"`
	// TurnstileToken is the human check's token, read only when the check is on.
	TurnstileToken string `json:"turnstileToken"`
}

func handleForgotPassword(service auth.Service, humanCheck *turnstile.Verifier, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req forgotPasswordBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if !checkHuman(w, r, humanCheck, req.TurnstileToken, turnstile.ActionForgotPassword, trustProxy) {
			return
		}
		if err := service.RequestPasswordReset(r.Context(), req.Email, ClientIP(r, trustProxy)); err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

type resetPasswordBody struct {
	Token       string `json:"token"`       // never logged
	NewPassword string `json:"newPassword"` // never logged
	Code        string `json:"code"`
}

func handleResetPassword(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req resetPasswordBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		err := service.ResetPassword(r.Context(), auth.PasswordReset{
			Token: req.Token, New: req.NewPassword, Code: req.Code, ClientIP: ClientIP(r, trustProxy),
		})
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type linkBody struct {
	Token string `json:"token"` // never logged
}

func handleConfirmRecoveryAddress(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req linkBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		if err := service.ConfirmRecoveryAddress(r.Context(), req.Token, auth.TwoFactorProof{ClientIP: ClientIP(r, trustProxy)}); err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type setPasswordBody struct {
	Token    string `json:"token"`    // never logged
	Password string `json:"password"` // never logged
}

// handleSetPassword sets a mailbox's password from a set-password link. It
// signs nobody in: the person signs in afterwards like anyone else.
func handleSetPassword(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req setPasswordBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		err := service.SetPasswordFromLink(r.Context(), auth.SetPassword{
			Token: req.Token, Password: req.Password, ClientIP: ClientIP(r, trustProxy),
		})
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleCheckSetPasswordLink names the mailbox a set-password link is for,
// so the page can show it before anyone types a password.
func handleCheckSetPasswordLink(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req linkBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		address, err := service.SetPasswordLinkAddress(r.Context(), req.Token, ClientIP(r, trustProxy))
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"address": address})
	}
}

func writeAccountAccessError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrNoPassword):
		writeNoPassword(w)
	case errors.Is(err, auth.ErrSystemMailOff):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "not set up on this server"})
	case errors.Is(err, auth.ErrVerificationRequired):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "verification_required", "message": "Verify again to continue."})
	case errors.Is(err, auth.ErrPasswordNeeded):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "password_needed", "message": "Verify with your current password."})
	case errors.Is(err, auth.ErrNoRecoveryAddress):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_recovery_address", "message": "No recovery address to send a code to."})
	case errors.Is(err, auth.ErrNoPasskey):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_passkey", "message": "No passkey to verify with."})
	case errors.Is(err, auth.ErrPasskeyRefused):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_credential", "message": "That passkey didn't work."})
	case errors.Is(err, auth.ErrMethodNotAllowed):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_request", "message": "That can't verify this."})
	case errors.Is(err, auth.ErrLinkInvalid):
		writeJSON(w, http.StatusGone, map[string]any{"error": "link_invalid", "message": "This link has expired or was already used."})
	case errors.Is(err, auth.ErrResetCodeRequired):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "two_factor_required", "message": "code required"})
	case errors.Is(err, auth.ErrInvalidCode):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_code", "message": "wrong code"})
	case errors.Is(err, auth.ErrResetNeedsAdministrator):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "reset_needs_administrator", "message": "Ask your administrator to reset your password."})
	case errors.Is(err, auth.ErrLastFactor):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_factor", "message": "Your domain requires a second factor; add another first."})
	case errors.Is(err, auth.ErrResetUnavailable):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "reset_unavailable", "message": "This password can't be reset here."})
	case errors.Is(err, auth.ErrInvalidAddress):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_address", "message": "Use an address outside this mailbox."})
	default:
		writeChangePasswordError(w, err)
	}
}

// writeNoPassword answers a password action for a person who signs in
// through Google or Microsoft and so has no password here.
func writeNoPassword(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_password", "message": "You sign in through your provider."})
}

func handlePasswordSupported(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		has, err := service.HasPassword(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": err.Error()})
			return
		}
		if !has {
			writeJSON(w, http.StatusOK, map[string]any{"hasPassword": false, "supported": false, "changedAt": nil})
			return
		}
		supported, err := service.PasswordChangeSupported(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": err.Error()})
			return
		}
		changedAt, err := service.PasswordChangedAt(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": err.Error()})
			return
		}
		answer := map[string]any{"hasPassword": true, "supported": supported, "changedAt": changedAt}
		if !supported {
			answer["reason"] = "server"
		}
		writeJSON(w, http.StatusOK, answer)
	}
}

type changePasswordBody struct {
	Grant       string `json:"grant"`       // never logged
	NewPassword string `json:"newPassword"` // never logged
}

func handleChangePassword(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req changePasswordBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		// The session this request came from carries on; every other one ends.
		var keepSession string
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
			keepSession = cookie.Value
		}
		err := service.ChangePassword(r.Context(), user.ID, keepSession, auth.PasswordChange{
			Grant:    req.Grant,
			New:      req.NewPassword,
			ClientIP: ClientIP(r, trustProxy),
		})
		if err != nil {
			writeAccountAccessError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeChangePasswordError(w http.ResponseWriter, err error) {
	var rejected *mailadmin.ErrRejected
	var unavailable *mailadmin.ErrUnavailable
	switch {
	case errors.Is(err, auth.ErrNoPassword):
		writeNoPassword(w)
	case errors.Is(err, auth.ErrPasswordChangeUnsupported):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "not supported on this mail server"})
	case errors.As(err, &rejected):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "password_rejected", "message": rejected.Reason})
	case errors.As(err, &unavailable):
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "imap_unavailable", "message": mailServerUnavailableMessage})
	default:
		writeTwoFactorProofError(w, err)
	}
}
