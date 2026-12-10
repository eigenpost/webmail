package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

// AppPasswordRoutes are the person's own app passwords, one per device or mail
// app, on a mailbox of the bundled server.
var AppPasswordRoutes = []string{
	"GET " + accountSourcePrefix + "/app-passwords",
	"POST " + accountSourcePrefix + "/app-passwords",
	"DELETE " + accountSourcePrefix + "/app-passwords/{id}",
}

// AppPasswordService lists, makes and removes an account's app passwords at
// the bundled server's identity service with the account's own access token.
// *identity.Tokens is one.
type AppPasswordService interface {
	ListAppPasswords(ctx context.Context, userID, accountID string) ([]identity.AppPassword, error)
	CreateAppPassword(ctx context.Context, userID, accountID, name, scope string) (identity.AppPassword, string, error)
	RemoveAppPassword(ctx context.Context, userID, accountID string, id int64) error
}

// AppPasswordGrants checks the verification making an app password needs.
// auth.Service is one.
type AppPasswordGrants interface {
	WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error
}

// AppPasswords serves AppPasswordRoutes.
type AppPasswords struct {
	// Service is nil when the bundled server's identity service isn't set up:
	// its mailboxes then can't reach their mail either, and must sign in again.
	Service AppPasswordService
	Grants  AppPasswordGrants
	// CalDAV is where a device reaches the account's calendars, "" when its
	// server has none. Nil is none.
	CalDAV func(account auth.MailAccount) string
}

// appPasswordNameMax is the longest name an app password may have, in
// characters.
const appPasswordNameMax = 64

// NewAppPasswordHandlers serves AppPasswordRoutes. Mount it behind
// RequireAccessToken and RequireAccountOwnership.
func NewAppPasswordHandlers(d AppPasswords) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(AppPasswordRoutes[0], d.list)
	mux.HandleFunc(AppPasswordRoutes[1], d.create)
	mux.HandleFunc(AppPasswordRoutes[2], d.remove)
	return mux
}

// account is the request's account and its owner. ok is false once an answer
// is written.
func (d AppPasswords) account(w http.ResponseWriter, r *http.Request) (auth.MailAccount, string, bool) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return auth.MailAccount{}, "", false
	}
	account, ok := AccountFromContext(r.Context())
	if !ok || account.ID != r.PathValue("accountID") {
		writeInternalError(w, r, errors.New("api: app passwords: no account in request context"))
		return auth.MailAccount{}, "", false
	}
	return account, user.ID, true
}

// writeAppPasswordsUnsupported answers for an account that can't have app
// passwords: any but a mailbox signed in to the bundled server with tokens.
func writeAppPasswordsUnsupported(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": "not_supported", "message": "App passwords need the Eigenpost mail server."})
}

// errIdentityOff is an eigenpost account while the identity service isn't
// set up: it holds no password, so it must sign in again.
var errIdentityOff = errors.New("api: the bundled server's identity service isn't set up")

func (d AppPasswords) list(w http.ResponseWriter, r *http.Request) {
	account, userID, ok := d.account(w, r)
	if !ok {
		return
	}
	if !account.SignsInWithTokens() {
		writeJSON(w, http.StatusOK, map[string]any{"appPasswords": false, "items": []any{}})
		return
	}
	if d.Service == nil {
		writeAppPasswordError(w, r, errIdentityOff)
		return
	}
	list, err := d.Service.ListAppPasswords(r.Context(), userID, account.ID)
	if err != nil {
		writeAppPasswordError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, p := range list {
		items = append(items, appPasswordJSON(p.ID, p.Name, p.Scope, p.Created, p.LastUsed, p.LastAddress))
	}
	writeJSON(w, http.StatusOK, map[string]any{"appPasswords": true, "items": items})
}

// create makes an app password, given a grant for app_password, and answers
// its value this once with what to type into the device. The value is never
// logged: the errors written here never hold it.
func (d AppPasswords) create(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	account, userID, ok := d.account(w, r)
	if !ok {
		return
	}
	if !account.SignsInWithTokens() {
		writeAppPasswordsUnsupported(w)
		return
	}
	body, ok := readNewAppPassword(w, r)
	if !ok {
		return
	}
	if d.Service == nil {
		writeAppPasswordError(w, r, errIdentityOff)
		return
	}

	var made identity.AppPassword
	var value string
	err := d.Grants.WithGrant(r.Context(), userID, body.Grant, auth.ActionAppPassword, func(ctx context.Context) error {
		var err error
		made, value, err = d.Service.CreateAppPassword(ctx, userID, account.ID, body.Name, body.Scope)
		return err
	})
	if err != nil {
		writeAppPasswordError(w, r, err)
		return
	}
	out := appPasswordJSON(made.ID, made.Name, made.Scope, made.Created, made.LastUsed, made.LastAddress)
	out["password"] = value
	out["settings"] = d.deviceSettings(account)
	writeJSON(w, http.StatusCreated, out)
}

// newAppPassword is what making an app password asks for, in any form.
type newAppPassword struct {
	Grant string `json:"grant"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
	// Description is what an Apple device calls the account; empty is its address.
	// Only a profile uses it.
	Description string `json:"description"`
}

// readNewAppPassword reads and checks a request to make an app password, its
// name trimmed. ok is false once an answer is written.
func readNewAppPassword(w http.ResponseWriter, r *http.Request) (newAppPassword, bool) {
	var body newAppPassword
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return newAppPassword{}, false
	}
	body.Name = strings.TrimSpace(body.Name)
	if !validKeyName(body.Name, appPasswordNameMax) {
		writeInvalid(w, "name", "Enter a name of 1 to 64 characters.")
		return newAppPassword{}, false
	}
	switch body.Scope {
	case identity.ScopeMail, identity.ScopeCalendar, identity.ScopeBoth:
	default:
		writeInvalid(w, "scope", "The scope is mail, calendar or both.")
		return newAppPassword{}, false
	}
	return body, true
}

func (d AppPasswords) remove(w http.ResponseWriter, r *http.Request) {
	account, userID, ok := d.account(w, r)
	if !ok {
		return
	}
	if !account.SignsInWithTokens() {
		writeAppPasswordsUnsupported(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
		return
	}
	if d.Service == nil {
		writeAppPasswordError(w, r, errIdentityOff)
		return
	}
	if err := d.Service.RemoveAppPassword(r.Context(), userID, account.ID, id); err != nil {
		writeAppPasswordError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deviceSettings is what to type into a device beside the app password. App
// passwords exist only on the bundled server, whose public listeners are mox's
// usual ones: IMAP on 993 and submission on 465, both TLS from the start, at the
// mail host. The ports and TLS stored for the account describe how Eigenpost
// itself reaches mox (often a private link), so they are never handed to a
// device. tls is true for TLS from the start.
func (d AppPasswords) deviceSettings(account auth.MailAccount) map[string]any {
	host := account.IMAPHost
	var caldav any
	if d.CalDAV != nil {
		if url := d.CalDAV(account); url != "" {
			caldav = map[string]any{"url": url}
		}
	}
	return map[string]any{
		"imap":     map[string]any{"host": host, "port": 993, "tls": true},
		"smtp":     map[string]any{"host": host, "port": 465, "tls": true},
		"caldav":   caldav,
		"username": account.IMAPUsername,
	}
}

func writeAppPasswordError(w http.ResponseWriter, r *http.Request, err error) {
	var tooMany *identity.TooManyAttemptsError
	switch {
	case errors.Is(err, auth.ErrVerificationRequired):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "verification_required", "message": "Verify again to continue."})
	case errors.Is(err, identity.ErrSetupRequired):
		writeSetupRequired(w)
	case errors.Is(err, identity.ErrInvalidGrant), errors.Is(err, identity.ErrInvalidToken), errors.Is(err, errIdentityOff),
		// A session from before the domain required a second factor: signing
		// in again, with the factor, lets it make app passwords.
		errors.Is(err, identity.ErrFactorNeeded):
		// 409, not 401: the Eigenpost session is fine; the mail server wants
		// the person to sign in to the mailbox again.
		writeMailError(w, r, http.StatusConflict, "reauth_required", msgMailSignIn, err)
	case errors.Is(err, identity.ErrExists):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "exists", "message": "That name is already used."})
	case errors.Is(err, identity.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
	case errors.Is(err, identity.ErrInvalidRequest):
		writeInvalid(w, "name", "The mail server refused this name.")
	case errors.Is(err, identity.ErrUnavailable), errors.As(err, &tooMany):
		writeMailError(w, r, http.StatusBadGateway, "imap_unavailable", msgMailUnavailable, err)
	default:
		writeInternalError(w, r, err)
	}
}
