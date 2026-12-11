package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// NewAccountsHandlers builds an http.Handler serving the account-management
// endpoints from docs/api/accounts.md#mail-accounts: GET/POST /api/v1/accounts,
// DELETE /api/v1/accounts/{accountID},
// PUT /api/v1/accounts/{accountID}/credentials and
// PUT /api/v1/accounts/{accountID}/password. Every handler requires an
// authenticated caller (UserFromContext, set by RequireAccessToken -- see
// cmd/server/main.go's wiring); userID scoping for all
// four is enforced by auth.Service itself, not
// re-derived here.
func NewAccountsHandlers(service auth.Service, opts ...AccountsOption) http.Handler {
	var o accountsOptions
	for _, opt := range opts {
		opt(&o)
	}
	if o.changed == nil {
		o.changed = func(string) {}
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts", handleListAccounts(service))
	mux.HandleFunc("POST /api/v1/accounts", handleAddAccount(service))
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}", afterSuccess(handleRemoveAccount(service), o.changed))
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/credentials", afterSuccess(handleUpdateCredentials(service), o.changed))
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/password", afterSuccess(handleChangeMailPassword(service), o.changed))
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/signature-defaults", handleSetSignatureDefaults(service))

	return mux
}

// AccountsOption configures NewAccountsHandlers.
type AccountsOption func(*accountsOptions)

type accountsOptions struct {
	changed func(accountID string)
}

// WithAccountChanged calls fn with the account ID after an account is
// removed or its credentials are updated, so caches keyed by account
// (the correspondents cache) drop it.
func WithAccountChanged(fn func(accountID string)) AccountsOption {
	return func(o *accountsOptions) { o.changed = fn }
}

// afterSuccess runs h and then, when it answered 2xx, changed(accountID).
func afterSuccess(h http.HandlerFunc, changed func(string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		h(rec, r)
		if rec.status >= 200 && rec.status < 300 {
			changed(r.PathValue("accountID"))
		}
	}
}

// statusRecorder notes the status a handler writes.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// accountSummaryResponse mirrors one entry of the
// GET /api/v1/accounts list shape (docs/api/accounts.md#list-accounts) (also used standalone as
// POST /api/v1/accounts's 201 Created body).
type accountSummaryResponse struct {
	ID               string `json:"id"`
	IMAPUsername     string `json:"imapUsername"`
	IsPrimary        bool   `json:"isPrimary"`
	CredentialStatus string `json:"credentialStatus"`
	// Address is the account's own email address, used to tell the
	// user's own addresses from others' when replying; omitted when
	// unknown. Only GET /api/v1/accounts sets it.
	Address string `json:"address,omitempty"`
	// NewSignatureID and ReplySignatureID are the account's default
	// signatures, null for none.
	NewSignatureID   *string `json:"newSignatureId"`
	ReplySignatureID *string `json:"replySignatureId"`
	// SignIn is how the account signs in: "password", "google" or
	// "microsoft".
	SignIn string `json:"signIn"`
	// Features says which Sieve features the account can have; a provider
	// account has neither, since Google and Microsoft offer no ManageSieve,
	// and nor does an account whose server has none, which says why.
	Features accountFeatures `json:"features"`
}

type accountFeatures struct {
	Filters   bool `json:"filters"`
	AutoReply bool `json:"autoReply"`
	// Reason is "server" when the account's mail server offers neither, so
	// the screens show them disabled with that reason; omitted otherwise.
	Reason string `json:"reason,omitempty"`
}

func toAccountSummaryResponse(a auth.AccountSummary) accountSummaryResponse {
	signIn := a.SignIn
	if signIn == "" {
		signIn = auth.SignInPassword
	}
	// An eigenpost account answers as a password account does.
	sieve := (signIn == auth.SignInPassword || signIn == auth.SignInEigenpost) && !a.NoServerSieve
	features := accountFeatures{Filters: sieve, AutoReply: sieve}
	if a.NoServerSieve {
		features.Reason = "server"
	}
	return accountSummaryResponse{
		SignIn:           signIn,
		Features:         features,
		ID:               a.ID,
		IMAPUsername:     a.IMAPUsername,
		IsPrimary:        a.IsPrimary,
		CredentialStatus: a.CredentialStatus,
		NewSignatureID:   a.NewSignatureID,
		ReplySignatureID: a.ReplySignatureID,
	}
}

// handleSetSignatureDefaults serves PUT
// /api/v1/accounts/{accountID}/signature-defaults: which signature new
// messages and replies start with.
func handleSetSignatureDefaults(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var body struct {
			NewSignatureID   *string `json:"newSignatureId"`
			ReplySignatureID *string `json:"replySignatureId"`
		}
		if !decodeJSON(w, r, &body, invalidRequestBody) {
			return
		}
		// In request order, so two bad ids always name the first.
		for _, f := range []struct {
			field string
			id    *string
		}{{"newSignatureId", body.NewSignatureID}, {"replySignatureId", body.ReplySignatureID}} {
			if f.id != nil && !uuidPattern.MatchString(*f.id) {
				writeSignatureFieldError(w, f.field, f.field+" is not one of your signatures")
				return
			}
		}

		account, err := service.SetAccountSignatureDefaults(r.Context(), user.ID, r.PathValue("accountID"), body.NewSignatureID, body.ReplySignatureID)
		var fieldErr *auth.SignatureFieldError
		switch {
		case errors.As(err, &fieldErr):
			writeSignatureFieldError(w, fieldErr.Field, fieldErr.Field+" is not one of your signatures")
		case errors.Is(err, auth.ErrMailAccountNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": "account not found",
			})
		case err != nil:
			writeInternalError(w, r, err)
		default:
			writeJSON(w, http.StatusOK, toAccountSummaryResponse(account))
		}
	}
}

// accountAddress is the lower-cased email address of account a owned by user:
// the user's sign-in address for the
// primary account, otherwise the IMAP username when it is an email address,
// else "" (a server with "username: localpart" logs in as a bare local part).
func accountAddress(user auth.User, a auth.AccountSummary) string {
	if a.IsPrimary && user.SignInAddress != nil {
		if addr, err := config.NormalizeAddress(*user.SignInAddress); err == nil {
			return addr
		}
	}
	if addr, err := config.NormalizeAddress(a.IMAPUsername); err == nil {
		return addr
	}
	return ""
}

// OwnAddresses is the person's own addresses, lower-cased: every account's
// address, else its IMAP username when that has an "@". user's sign-in
// address names the primary account.
func OwnAddresses(user auth.User, accounts []auth.AccountSummary) map[string]bool {
	own := map[string]bool{}
	for _, a := range accounts {
		if addr := accountAddress(user, a); addr != "" {
			own[addr] = true
		} else if strings.Contains(a.IMAPUsername, "@") {
			own[strings.ToLower(a.IMAPUsername)] = true
		}
	}
	return own
}

func hasPrimary(accounts []auth.AccountSummary) bool {
	for _, a := range accounts {
		if a.IsPrimary {
			return true
		}
	}
	return false
}

func handleListAccounts(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		accounts, err := service.ListAccounts(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		// RequireAccessToken builds the context User from the token's claims
		// only, so its SignInAddress is nil there: load the stored User when
		// the primary account's address depends on it.
		if user.SignInAddress == nil && hasPrimary(accounts) {
			stored, err := service.GetUser(r.Context(), user.ID)
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			user.SignInAddress = stored.SignInAddress
		}

		out := make([]accountSummaryResponse, 0, len(accounts))
		for _, a := range accounts {
			item := toAccountSummaryResponse(a)
			item.Address = accountAddress(user, a)
			out = append(out, item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
	}
}

// connectionConfigRequestBody mirrors one of the
// POST /api/v1/accounts request's "imap"/"smtp"/"sieve" sub-objects.
type connectionConfigRequestBody struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLSMode  string `json:"tlsMode"`
	Username string `json:"username"`
	Secret   string `json:"secret"` // never logged
}

// accountConfigRequestBody mirrors the
// POST /api/v1/accounts request shape (docs/api/accounts.md#add-an-account): IMAP required, SMTP/Sieve optional
// (nil/omitted if not configured for this account).
type accountConfigRequestBody struct {
	IMAP  connectionConfigRequestBody  `json:"imap"`
	SMTP  *connectionConfigRequestBody `json:"smtp"`
	Sieve *connectionConfigRequestBody `json:"sieve"`
}

// decodeAccountConfigRequestBody parses and validates an
// accountConfigRequestBody from r's body into an auth.AccountConfig, shared
// by handleAddAccount and handleUpdateCredentials since
// PUT /api/v1/accounts/{accountID}/credentials uses "the same request shape
// as POST /api/v1/accounts". On failure it writes
// the 400 invalid_request (or, for an oversized body, 413
// payload_too_large) response itself and returns ok=false so the caller can
// simply return.
func decodeAccountConfigRequestBody(w http.ResponseWriter, r *http.Request) (auth.AccountConfig, bool) {
	var req accountConfigRequestBody
	if !decodeJSON(w, r, &req, invalidRequestBody) {
		return auth.AccountConfig{}, false
	}
	return toAccountConfig(w, req)
}

// toAccountConfig converts and validates the full shape. On failure it
// writes the 400 invalid_request response and returns ok=false.
func toAccountConfig(w http.ResponseWriter, req accountConfigRequestBody) (auth.AccountConfig, bool) {
	imapTLSMode, err := parseTLSMode(req.IMAP.TLSMode)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": err.Error()})
		return auth.AccountConfig{}, false
	}

	cfg := auth.AccountConfig{
		IMAP: auth.IMAPConnectionConfig{
			Host:     req.IMAP.Host,
			Port:     req.IMAP.Port,
			TLSMode:  imapTLSMode,
			Username: req.IMAP.Username,
			Secret:   req.IMAP.Secret,
		},
	}

	if req.SMTP != nil {
		tlsMode, err := parseTLSMode(req.SMTP.TLSMode)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": err.Error()})
			return auth.AccountConfig{}, false
		}
		cfg.SMTP = &auth.SMTPConnectionConfig{
			Host:     req.SMTP.Host,
			Port:     req.SMTP.Port,
			TLSMode:  tlsMode,
			Username: req.SMTP.Username,
			Secret:   req.SMTP.Secret,
		}
	}

	if req.Sieve != nil {
		tlsMode, err := parseTLSMode(req.Sieve.TLSMode)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": err.Error()})
			return auth.AccountConfig{}, false
		}
		cfg.Sieve = &auth.SieveConnectionConfig{
			Host:     req.Sieve.Host,
			Port:     req.Sieve.Port,
			TLSMode:  tlsMode,
			Username: req.Sieve.Username,
			Secret:   req.Sieve.Secret,
		}
	}

	return cfg, true
}

func handleAddAccount(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var req addAccountRequestBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}

		var summary auth.AccountSummary
		var err error
		switch {
		case req.Email != nil && req.IMAP == nil && req.SMTP == nil && req.Sieve == nil:
			if req.Password == nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "password is required"})
				return
			}
			summary, err = service.AddAccountByAddress(r.Context(), user.ID, *req.Email, *req.Password)
		case req.IMAP != nil && req.Email == nil && req.Password == nil:
			cfg, ok := toAccountConfig(w, req.accountConfigRequestBody())
			if !ok {
				return
			}
			summary, err = service.AddAccount(r.Context(), user.ID, cfg)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "send either email and password, or imap with optional smtp and sieve",
			})
			return
		}
		if err != nil {
			writeAddAccountError(w, r, err)
			return
		}

		writeJSON(w, http.StatusCreated, toAccountSummaryResponse(summary))
	}
}

// addAccountRequestBody is POST /api/v1/accounts's request: either the
// short shape {email, password} or the full {imap, smtp?, sieve?} shape.
// The handler takes email present
// as the short shape and imap present as the full one; both, neither, or a
// field of the other shape alongside is a 400 invalid_request.
type addAccountRequestBody struct {
	Email    *string `json:"email"`
	Password *string `json:"password"` // never logged

	IMAP  *connectionConfigRequestBody `json:"imap"`
	SMTP  *connectionConfigRequestBody `json:"smtp"`
	Sieve *connectionConfigRequestBody `json:"sieve"`
}

func (b addAccountRequestBody) accountConfigRequestBody() accountConfigRequestBody {
	return accountConfigRequestBody{IMAP: *b.IMAP, SMTP: b.SMTP, Sieve: b.Sieve}
}

// writeAddAccountError maps an AddAccount/AddAccountByAddress error to its
// response.
func writeAddAccountError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *auth.ErrInvalidAccount
	var off *auth.ErrExternalAccountOff
	var tooMany *auth.ErrTooManyAttempts
	switch {
	case errors.As(err, &tooMany):
		writeTooManyAttempts(w, tooMany)
	case errors.Is(err, auth.ErrAccountNotAllowed):
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":   "account_not_allowed",
			"message": "this mailbox can't be added",
		})
	case errors.As(err, &off):
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":   "external_account_off",
			"message": "accounts at this mail service can't be added",
			"service": off.Service,
		})
	case errors.Is(err, auth.ErrDiscoveryFailed):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "discovery_failed",
			"message": "no mail servers found for this address",
		})
	case errors.Is(err, config.ErrInvalidAddress):
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "email is not an email address",
		})
	case errors.As(err, &invalid):
		writeMailError(w, r, http.StatusUnprocessableEntity, "invalid_account", publicMailMessage(invalid.Err), err)
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":   "internal_error",
			"message": err.Error(),
		})
	}
}

// handleUpdateCredentials implements PUT /api/v1/accounts/{accountID}/credentials
// (docs/api/accounts.md#update-connection-settings): same request shape as
// POST /api/v1/accounts, 204 No Content on success (CredentialStatus reset
// to "ok"), 422 invalid_account on a failed live re-validation, 404
// not_found for any other failure (account doesn't exist or isn't the
// caller's -- same "don't confirm existence to a non-owner" rule
// handleRemoveAccount already follows).
func handleUpdateCredentials(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		accountID := r.PathValue("accountID")

		cfg, ok := decodeAccountConfigRequestBody(w, r)
		if !ok {
			return
		}

		err := service.UpdateCredentials(r.Context(), user.ID, accountID, cfg)
		if errors.Is(err, auth.ErrProviderAccount) {
			writeProviderAccount(w)
			return
		}
		if err != nil {
			var invalid *auth.ErrInvalidAccount
			if errors.As(err, &invalid) {
				writeMailError(w, r, http.StatusUnprocessableEntity, "invalid_account", publicMailMessage(invalid.Err), err)
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": "account not found",
			})
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleChangeMailPassword serves PUT /api/v1/accounts/{accountID}/password:
// the account's new mailbox password, after it was changed outside
// Eigenpost. The password is never logged or echoed.
func handleChangeMailPassword(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var body struct {
			Password string `json:"password"`
		}
		if !decodeJSON(w, r, &body, invalidRequestBody) {
			return
		}
		if body.Password == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "password is required"})
			return
		}

		err := service.ChangeMailPassword(r.Context(), user.ID, r.PathValue("accountID"), body.Password)
		var unavailable *imap.ErrUnavailable
		var tooMany *auth.ErrTooManyAttempts
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, auth.ErrProviderAccount):
			writeProviderAccount(w)
		case errors.As(err, &tooMany):
			writeTooManyAttempts(w, tooMany)
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_credentials", "message": "The mail server refused the password"})
		case errors.As(err, &unavailable):
			writeMailError(w, r, http.StatusBadGateway, "imap_unavailable", msgMailUnavailable, err)
		case errors.Is(err, auth.ErrMailAccountNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "account not found"})
		default:
			writeInternalError(w, r, err)
		}
	}
}

// writeProviderAccount answers a password sent for an account that signs in
// through Google or Microsoft.
func writeProviderAccount(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provider_account", "message": "This account signs in through its provider."})
}

func handleRemoveAccount(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		accountID := r.PathValue("accountID")

		err := service.RemoveAccount(r.Context(), user.ID, accountID)
		if err != nil {
			if errors.Is(err, auth.ErrPrimaryAccountImmutable) {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error":   "primary_account_immutable",
					"message": err.Error(),
				})
				return
			}
			// Not the caller's account, or doesn't exist -- same 404 for
			// both, so a mismatched accountID never
			// confirms existence to a non-owner.
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": "account not found",
			})
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}
