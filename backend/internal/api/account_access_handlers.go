package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/mailadmin"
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
	mux.HandleFunc("GET /api/v1/auth/recovery-address", handleGetRecoveryAddress(service))
	mux.HandleFunc("PUT /api/v1/auth/recovery-address", handleSetRecoveryAddress(service, trustProxy))
	return mux
}

// NewAccountRecoveryHandlers serves the signed-out side: forgetting a password and
// following the links Imapio mails. A link's token travels in the body, never the URL.
// providers returns the sign-in providers set up now, listed by
// GET /api/v1/auth/options; nil for none. An administrator can change them
// at any time, so they are read on every request. rules narrows them to
// those that may sign in at the request's host and those that may be added,
// by the services' rules and by the sign-in and add-account lists; nil
// narrows nothing. isAdminHost tells the admin app's hosts, which take only
// password sign-in, so no provider signs in there; nil means there is no
// admin app.
func NewAccountRecoveryHandlers(service auth.Service, secureCookies bool, providers func() []string, rules ExternalOptionRules, isAdminHost func(host string) bool, trustProxy ...netip.Prefix) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/options", func(w http.ResponseWriter, r *http.Request) {
		listed := []string{}
		if providers != nil {
			listed = append(listed, providers()...)
		}
		signIn, addAccount := []string{}, []string{}
		var signInOut, addOut map[string]bool
		if rules != nil && len(listed) > 0 {
			signInOut, addOut = rules.ListsRuleOut(r.Context(), listed)
		}
		onAdminHost := isAdminHost != nil && isAdminHost(r.Host)
		for _, name := range listed {
			if !onAdminHost && (rules == nil || (rules.MaySignIn(name, r.Host) && !signInOut[name])) {
				signIn = append(signIn, name)
			}
			if rules == nil || (rules.MayAdd(name) && !addOut[name]) {
				addAccount = append(addAccount, name)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"forgotPassword": service.PasswordResetAvailable(), "providers": listed, "signIn": signIn, "addAccount": addAccount,
		})
	})
	mux.HandleFunc("POST /api/v1/auth/password/forgot", handleForgotPassword(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/password/reset", handleResetPassword(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/recovery-address/confirm", handleConfirmRecoveryAddress(service, trustProxy))
	mux.HandleFunc("POST /api/v1/auth/invitations/accept", handleAcceptInvitation(service, secureCookies, trustProxy))
	return mux
}

// ExternalOptionRules is ExternalAccountRules with what the sign-in and
// add-account lists decide on their own. external.Policy implements it.
type ExternalOptionRules interface {
	ExternalAccountRules
	// ListsRuleOut reports, of services, those whose every address the
	// sign-in lists refuse, and those the add-account lists do.
	ListsRuleOut(ctx context.Context, services []string) (signIn, addAccount map[string]bool)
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
}

func handleForgotPassword(service auth.Service, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req forgotPasswordBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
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
	case errors.Is(err, auth.ErrMethodNotAllowed):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_request", "message": "That can't verify this."})
	case errors.Is(err, auth.ErrLinkInvalid):
		writeJSON(w, http.StatusGone, map[string]any{"error": "link_invalid", "message": "This link has expired or was already used."})
	case errors.Is(err, auth.ErrResetCodeRequired):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "two_factor_required", "message": "code required"})
	case errors.Is(err, auth.ErrInvalidCode):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_code", "message": "wrong code"})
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
