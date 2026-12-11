package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

// FactorsPath is where the person's own second factors on the bundled server
// are managed; the routes below it are the only ones open while a factor must
// be set up.
const FactorsPath = "/api/v1/auth/factors"

// FactorRoutes are the person's own second factors, kept by the bundled mail
// server for a primary mailbox on it.
var FactorRoutes = []string{
	"GET " + FactorsPath,
	"POST " + FactorsPath + "/totp",
	"POST " + FactorsPath + "/totp/finish",
	"POST " + FactorsPath + "/passkey",
	"POST " + FactorsPath + "/passkey/finish",
	"DELETE " + FactorsPath + "/{id}",
	"POST " + FactorsPath + "/recovery-codes",
	"POST " + FactorsPath + "/email",
	"POST " + FactorsPath + "/email/finish",
}

// FactorService lists, adds and removes an account's second factors at the
// bundled server's identity service with the account's own access token.
// *identity.Tokens is one; adding a first factor renews the account's token,
// whose setup state then ends.
type FactorService interface {
	ListFactors(ctx context.Context, userID, accountID string) (identity.FactorList, error)
	BeginTOTP(ctx context.Context, userID, accountID string) (identity.TOTPEnrollment, error)
	FinishTOTP(ctx context.Context, userID, accountID, enrollToken, code, name string) (identity.Factor, []string, error)
	BeginPasskey(ctx context.Context, userID, accountID, rpID, origin string) (identity.PasskeyEnrollment, error)
	FinishPasskey(ctx context.Context, userID, accountID, enrollToken string, credential json.RawMessage, origin, name string) (identity.Factor, []string, error)
	RemoveFactor(ctx context.Context, userID, accountID string, id int64) error
	RegenerateRecoveryCodes(ctx context.Context, userID, accountID string) ([]string, error)
	BeginEmail(ctx context.Context, userID, accountID, address string) (string, error)
	FinishEmail(ctx context.Context, userID, accountID, enrollToken, code string) (identity.Factor, []string, error)
}

// FactorAuth is what the factor routes need of the auth service; auth.Service
// is one.
type FactorAuth interface {
	SecondFactorAccount(ctx context.Context, userID string) (auth.MailAccount, error)
	SecondFactorSetup(ctx context.Context, userID string) (bool, error)
	WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error
	EmailFactorAddress(ctx context.Context, userID, requested string) (string, bool, error)
	AdoptRecoveryAddress(ctx context.Context, userID, address string) error
}

// Factors serves FactorRoutes.
type Factors struct {
	// Service is nil when the bundled server's identity service isn't set
	// up: no mailbox then has its factors there.
	Service FactorService
	Auth    FactorAuth
	// Required reports whether the mailbox's domain requires a second factor.
	// Nil says it doesn't.
	Required func(ctx context.Context, address string) (bool, error)
	// SecureCookies is as for NewAuthHandlers: the scheme of the page when
	// the request names no Origin.
	SecureCookies bool

	// emails are the email factors being added; NewFactorHandlers makes it.
	emails *emailEnrollments
}

// emailEnrollLifetime is how long an email factor waits for its code, as long
// as the mail server keeps its enroll token.
const emailEnrollLifetime = 10 * time.Minute

// emailEnrollment is an email factor being added: whose, and the address its
// code went to, kept here so finishing can't name another.
type emailEnrollment struct {
	userID  string
	address string
	// adopt says the address isn't the confirmed recovery address yet: the
	// code proves it, and finishing makes it so.
	adopt   bool
	expires time.Time
}

// emailEnrollments are the email factors being added, by enroll token, kept
// in memory: they live for minutes, and a restart only asks to start again.
type emailEnrollments struct {
	mu      sync.Mutex
	pending map[string]emailEnrollment
}

func (e *emailEnrollments) add(token string, en emailEnrollment, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending == nil {
		e.pending = make(map[string]emailEnrollment)
	}
	for t, old := range e.pending {
		if !old.expires.After(now) {
			delete(e.pending, t)
		}
	}
	e.pending[token] = en
}

func (e *emailEnrollments) get(token, userID string, now time.Time) (emailEnrollment, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.pending[token]
	if !ok || en.userID != userID || !en.expires.After(now) {
		return emailEnrollment{}, false
	}
	return en, true
}

func (e *emailEnrollments) done(token string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.pending, token)
}

// factorNameMax is the longest name a factor may have, in characters.
const factorNameMax = 64

// NewFactorHandlers serves FactorRoutes. Mount it behind RequireAccessToken.
func NewFactorHandlers(d Factors) http.Handler {
	d.emails = &emailEnrollments{}
	mux := http.NewServeMux()
	mux.HandleFunc(FactorRoutes[0], d.list)
	mux.HandleFunc(FactorRoutes[1], d.beginTOTP)
	mux.HandleFunc(FactorRoutes[2], d.finishTOTP)
	mux.HandleFunc(FactorRoutes[3], d.beginPasskey)
	mux.HandleFunc(FactorRoutes[4], d.finishPasskey)
	mux.HandleFunc(FactorRoutes[5], d.remove)
	mux.HandleFunc(FactorRoutes[6], d.recoveryCodes)
	mux.HandleFunc(FactorRoutes[7], d.beginEmail)
	mux.HandleFunc(FactorRoutes[8], d.finishEmail)
	return mux
}

// account is the caller and their primary account, whose factors the bundled
// server keeps. ok is false once an answer is written.
func (d Factors) account(w http.ResponseWriter, r *http.Request) (string, auth.MailAccount, bool) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return "", auth.MailAccount{}, false
	}
	if d.Service == nil {
		writeFactorsUnsupported(w)
		return "", auth.MailAccount{}, false
	}
	account, err := d.Auth.SecondFactorAccount(r.Context(), user.ID)
	if err != nil {
		writeFactorError(w, r, err)
		return "", auth.MailAccount{}, false
	}
	return user.ID, account, true
}

func writeFactorsUnsupported(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_supported", "message": "Second factors here are kept by Eigenpost."})
}

// authorize runs do with the proof a change of factors needs: none while a
// factor must be set up (the person just signed in with the password), else a
// grant for two_factor_on while there is no factor, two_factor_manage once
// there is.
func (d Factors) authorize(ctx context.Context, userID string, account auth.MailAccount, grant string, do func(ctx context.Context) error) error {
	setup, err := d.Auth.SecondFactorSetup(ctx, userID)
	if err != nil {
		return err
	}
	if setup {
		return do(ctx)
	}
	list, err := d.Service.ListFactors(ctx, userID, account.ID)
	if err != nil {
		return err
	}
	action := auth.ActionTwoFactorManage
	if len(list.Factors) == 0 {
		action = auth.ActionTwoFactorOn
	}
	return d.Auth.WithGrant(ctx, userID, grant, action, do)
}

func factorJSON(f identity.Factor) map[string]any {
	var used any
	if !f.LastUsed.IsZero() {
		used = f.LastUsed.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id": strconv.FormatInt(f.ID, 10), "type": f.Type, "name": f.Name,
		"createdAt": f.Created.UTC().Format(time.RFC3339), "lastUsedAt": used,
	}
}

func (d Factors) list(w http.ResponseWriter, r *http.Request) {
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	list, err := d.Service.ListFactors(r.Context(), userID, account.ID)
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	required := false
	if d.Required != nil {
		required, err = d.Required(r.Context(), account.IMAPUsername)
		if err != nil {
			writeFactorError(w, r, err)
			return
		}
	}
	items := make([]map[string]any, 0, len(list.Factors))
	for _, f := range list.Factors {
		items = append(items, factorJSON(f))
	}
	writeJSON(w, http.StatusOK, map[string]any{"factors": items, "recoveryCodesLeft": list.RecoveryCodesLeft, "required": required})
}

// grantBody is what the routes that start a change take.
type grantBody struct {
	Grant string `json:"grant"` // never logged
}

func (d Factors) beginTOTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body grantBody
	if !decodeOptionalJSON(w, r, &body, invalidRequestBody) {
		return
	}
	var e identity.TOTPEnrollment
	err := d.authorize(r.Context(), userID, account, body.Grant, func(ctx context.Context) error {
		var err error
		e, err = d.Service.BeginTOTP(ctx, userID, account.ID)
		return err
	})
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enrollToken": e.EnrollToken, "secret": e.Secret, "provisioningUri": e.URI})
}

func (d Factors) finishTOTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body struct {
		EnrollToken string `json:"enrollToken"` // never logged
		Code        string `json:"code"`        // never logged
		Name        string `json:"name"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	name, ok := factorName(w, body.Name)
	if !ok {
		return
	}
	if body.EnrollToken == "" {
		writeInvalid(w, "enrollToken", "Start again.")
		return
	}
	f, codes, err := d.Service.FinishTOTP(r.Context(), userID, account.ID, body.EnrollToken, strings.TrimSpace(body.Code), name)
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	writeFactorAdded(w, f, codes)
}

func (d Factors) beginPasskey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body grantBody
	if !decodeOptionalJSON(w, r, &body, invalidRequestBody) {
		return
	}
	origin := pageOrigin(r, d.SecureCookies)
	rpID, ok := originHost(origin)
	if !ok {
		writeFactorError(w, r, identity.ErrInvalidRequest)
		return
	}
	var e identity.PasskeyEnrollment
	err := d.authorize(r.Context(), userID, account, body.Grant, func(ctx context.Context) error {
		var err error
		e, err = d.Service.BeginPasskey(ctx, userID, account.ID, rpID, origin)
		return err
	})
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enrollToken": e.EnrollToken, "options": e.Options})
}

func (d Factors) finishPasskey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body struct {
		EnrollToken string          `json:"enrollToken"` // never logged
		Credential  json.RawMessage `json:"credential"`
		Name        string          `json:"name"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	name, ok := factorName(w, body.Name)
	if !ok {
		return
	}
	if body.EnrollToken == "" {
		writeInvalid(w, "enrollToken", "Start again.")
		return
	}
	if !hasJSON(body.Credential) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_credential", "message": "The passkey wasn't accepted."})
		return
	}
	f, codes, err := d.Service.FinishPasskey(r.Context(), userID, account.ID, body.EnrollToken, body.Credential, pageOrigin(r, d.SecureCookies), name)
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	writeFactorAdded(w, f, codes)
}

func writeFactorAdded(w http.ResponseWriter, f identity.Factor, codes []string) {
	var recovery any
	if len(codes) > 0 {
		recovery = codes
	}
	writeJSON(w, http.StatusCreated, map[string]any{"factor": factorJSON(f), "recoveryCodes": recovery})
}

func (d Factors) remove(w http.ResponseWriter, r *http.Request) {
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
		return
	}
	var body grantBody
	if !decodeOptionalJSON(w, r, &body, invalidRequestBody) {
		return
	}
	err = d.authorize(r.Context(), userID, account, body.Grant, func(ctx context.Context) error {
		return d.Service.RemoveFactor(ctx, userID, account.ID, id)
	})
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d Factors) recoveryCodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body grantBody
	if !decodeOptionalJSON(w, r, &body, invalidRequestBody) {
		return
	}
	var codes []string
	err := d.authorize(r.Context(), userID, account, body.Grant, func(ctx context.Context) error {
		var err error
		codes, err = d.Service.RegenerateRecoveryCodes(ctx, userID, account.ID)
		return err
	})
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// beginEmail has the mail server mail a code to the person's confirmed
// recovery address, the one place an email factor may send codes to.
func (d Factors) beginEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body struct {
		Grant string `json:"grant"` // never logged
		// Address is where the code goes for a person without a confirmed
		// recovery address; ignored for one with.
		Address string `json:"address"`
	}
	if !decodeOptionalJSON(w, r, &body, invalidRequestBody) {
		return
	}
	// Checked before the grant, so a person doesn't verify for nothing.
	address, confirmed, err := d.Auth.EmailFactorAddress(r.Context(), userID, body.Address)
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	var enrollToken string
	err = d.authorize(r.Context(), userID, account, body.Grant, func(ctx context.Context) error {
		var err error
		enrollToken, err = d.Service.BeginEmail(ctx, userID, account.ID, address)
		return err
	})
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	d.emails.add(enrollToken, emailEnrollment{userID: userID, address: address, adopt: !confirmed, expires: time.Now().Add(emailEnrollLifetime)}, time.Now())
	writeJSON(w, http.StatusOK, map[string]any{"enrollToken": enrollToken, "address": auth.MaskAddress(address)})
}

func (d Factors) finishEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, account, ok := d.account(w, r)
	if !ok {
		return
	}
	var body struct {
		EnrollToken string `json:"enrollToken"` // never logged
		Code        string `json:"code"`        // never logged
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	enrollment, ok := d.emails.get(body.EnrollToken, userID, time.Now())
	if !ok {
		writeInvalid(w, "enrollToken", "Start again.")
		return
	}
	f, codes, err := d.Service.FinishEmail(r.Context(), userID, account.ID, body.EnrollToken, strings.TrimSpace(body.Code))
	if err != nil {
		writeFactorError(w, r, err)
		return
	}
	d.emails.done(body.EnrollToken)
	if enrollment.adopt {
		// The factor is added; failing to keep the address as the recovery
		// address too only leaves the person to set it again.
		if err := d.Auth.AdoptRecoveryAddress(context.WithoutCancel(r.Context()), userID, enrollment.address); err != nil {
			slog.Default().ErrorContext(r.Context(), "api: email factor added, but keeping its address as the recovery address failed", "userID", userID, "error", err)
		}
	}
	writeFactorAdded(w, f, codes)
}

// factorName checks a factor's name; ok is false once an answer is written.
func factorName(w http.ResponseWriter, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if !validKeyName(name, factorNameMax) {
		writeInvalid(w, "name", "Enter a name of 1 to 64 characters.")
		return "", false
	}
	return name, true
}

// originHost is the relying party of a page at origin: its host without the
// port.
func originHost(origin string) (string, bool) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	return strings.ToLower(u.Hostname()), true
}

func writeFactorError(w http.ResponseWriter, r *http.Request, err error) {
	var tooMany *identity.TooManyAttemptsError
	var tooManyCodes *identity.TooManyCodesError
	switch {
	case errors.Is(err, auth.ErrFactorsNotOnServer):
		writeFactorsUnsupported(w)
	case errors.As(err, &tooManyCodes):
		writeTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: tooManyCodes.RetryAfter})
	case errors.Is(err, auth.ErrNoRecoveryAddress):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_recovery_address", "message": "Add a recovery address first."})
	case errors.Is(err, auth.ErrInvalidAddress), errors.Is(err, identity.ErrInvalidAddress):
		// The mail server refuses an address of the mailbox's own, as
		// Eigenpost does.
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_address", "message": "Use an address outside this mailbox."})
	case errors.Is(err, identity.ErrExists):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "exists", "message": "You already get codes by email."})
	case errors.Is(err, auth.ErrVerificationRequired):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "verification_required", "message": "Verify again to continue."})
	case errors.Is(err, identity.ErrInvalidCode):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_code", "message": "wrong code"})
	case errors.Is(err, identity.ErrInvalidCredential):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_credential", "message": "The passkey wasn't accepted."})
	case errors.Is(err, identity.ErrLastFactor):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_factor", "message": "Your domain requires a second factor; add another before removing this one."})
	case errors.Is(err, identity.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
	case errors.Is(err, identity.ErrInvalidRequest):
		// An enroll token unknown or over its 10 minutes, or a page the mail
		// server doesn't take passkeys from.
		writeInvalid(w, "enrollToken", "Start again.")
	case errors.Is(err, identity.ErrInvalidGrant), errors.Is(err, identity.ErrInvalidToken):
		// 409, not 401: the Eigenpost session is fine; the mail server wants
		// the person to sign in to the mailbox again.
		writeMailError(w, r, http.StatusConflict, "reauth_required", msgMailSignIn, err)
	case errors.Is(err, identity.ErrUnavailable), errors.As(err, &tooMany):
		writeMailError(w, r, http.StatusBadGateway, "imap_unavailable", msgMailUnavailable, err)
	default:
		writeInternalError(w, r, err)
	}
}
