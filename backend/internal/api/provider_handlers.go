package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/provider"
)

// ProviderFlowCookie holds a provider sign-in in progress between start and
// callback. A stored name kept from before the rename; the sealed flow is bound
// to it too.
const ProviderFlowCookie = "imapio_provider_flow"

// providerFlowTTL is how long a person has at the provider before the
// sign-in has to start over.
const providerFlowTTL = 10 * time.Minute

// providerFlowAD binds the sealed flow to its cookie.
var providerFlowAD = []byte("cookie:" + ProviderFlowCookie)

// The intents a provider sign-in starts with.
const (
	intentSignIn = "signin"
	intentAdd    = "add"
	intentReauth = "reauth"
	intentSwitch = "switch"
	// intentCalendar asks a Google account's person for calendar access as
	// well, replacing the stored grant.
	intentCalendar = "calendar"
)

// Sealer seals and opens the flow cookie. *secrets.Keyring implements it.
type Sealer interface {
	Seal(plaintext, ad []byte) ([]byte, error)
	Open(ciphertext, ad []byte) ([]byte, error)
}

// ProviderHandlers serves signing in through Google and Microsoft.
type ProviderHandlers struct {
	Service auth.Service
	// Providers are the configured providers, swapped when an administrator
	// changes them.
	Providers *provider.Set
	// Matcher tells from an address which provider its mail is at.
	Matcher provider.Matcher
	Sealer  Sealer
	// Tokens, when set, keeps the access token a sign-in got, so the first
	// mail connection doesn't renew at once.
	Tokens        *provider.Tokens
	SecureCookies bool
	TrustProxy    []netip.Prefix
	// Webmail is the configured webmail address served at host, for the
	// redirect address registered with the provider.
	Webmail func(host string) (string, bool)
	// MatchLimit counts address lookups that need DNS, per client.
	MatchLimit *auth.Limiter
	// IsAdminHost reports whether a host is one of the admin app's, which
	// takes only password sign-in: no provider sign-in, and no account is
	// added or renewed. Nil means there is no admin app.
	IsAdminHost func(host string) bool
	// External limits whether anyone at each provider may sign in, and be
	// added, through its page; nil limits nothing. The address the provider
	// answers with is decided by the rules again when it signs in or is
	// added.
	External ProviderRules
	Now      func() time.Time
}

// ProviderRules says whether anyone at an outside mail service may use it
// here through its sign-in page. *access.Evaluator implements it.
type ProviderRules interface {
	// ProviderUses reports whether some address at service may sign in,
	// and whether some may be added by person, the address of who is signed
	// in ("" for nobody), whose domain may have an add list of its own.
	ProviderUses(ctx context.Context, person, service string) (signIn, add bool)
}

// providerFlow is what the flow cookie carries, sealed: the state, PKCE
// verifier and nonce that tie the provider's answer to this browser, and
// what the sign-in is for.
type providerFlow struct {
	Provider string `json:"p"`
	State    string `json:"s"`
	Verifier string `json:"v"`
	Nonce    string `json:"n"`
	Intent   string `json:"i"`
	Account  string `json:"a,omitempty"`
	// User is who started an add, reauth or switch. The session cookie is
	// SameSite=Strict, so it doesn't come back from the provider.
	User string `json:"u,omitempty"`
	// Person is the address User signed in with: their domain's own add
	// list, when it has one, decides what they may add.
	Person   string    `json:"w,omitempty"`
	Email    string    `json:"e,omitempty"`
	Host     string    `json:"h"`
	Redirect string    `json:"r"`
	Consent  bool      `json:"c,omitempty"`
	Expires  time.Time `json:"x"`
}

// Handler routes the provider endpoints.
func (h *ProviderHandlers) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/providers/match", h.match)
	mux.HandleFunc("GET /api/v1/auth/providers/{provider}/start", h.start)
	mux.HandleFunc("GET /api/v1/auth/providers/{provider}/callback", h.callback)
	return mux
}

func (h *ProviderHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// match answers which provider an address's mail is at, and whether the
// operator set it up, so the app can show its button disabled when not.
// Only lookups of unknown domains, which ask DNS, count against the
// client's limit; with no provider set up at all, DNS isn't asked, since
// every button is disabled anyway. The answer never depends on whether
// anyone signs in with the address.
func (h *ProviderHandlers) match(w http.ResponseWriter, r *http.Request) {
	email := r.URL.Query().Get("email")
	addr, err := config.NormalizeAddress(email)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"provider": nil, "configured": false})
		return
	}
	_, domain, _ := strings.Cut(addr, "@")
	matcher := h.Matcher
	if h.Providers.Empty() {
		matcher.Resolver = nil
	} else if provider.KnownDomain(domain) == "" {
		if _, wait, ok := h.MatchLimit.Acquire(clientKey(ClientIP(r, h.TrustProxy))); !ok {
			writeTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
			return
		}
	}
	name, err := matcher.Match(r.Context(), addr)
	if err != nil {
		// No match is the honest answer when DNS failed; the sign-in still
		// works with a password.
		slog.Default().InfoContext(r.Context(), "api: provider match: lookup failed", "domain", domain, "error", err)
	}
	if name == "" {
		writeJSON(w, http.StatusOK, map[string]any{"provider": nil, "configured": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": name, "configured": h.Providers.Get(name) != nil})
}

func clientKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	return "ip:" + ip.Unmap().String()
}

func (h *ProviderHandlers) start(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	p := h.Providers.Get(name)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such provider"})
		return
	}
	q := r.URL.Query()
	flow := providerFlow{Provider: name, Intent: q.Get("intent"), Email: strings.TrimSpace(q.Get("email")), Account: q.Get("account"), Host: r.Host}
	if h.onAdminHost(r) {
		// The admin app takes only password sign-in; adding accounts is a
		// webmail action. A sign-in is refused as a wrong password would be.
		if flow.Intent == intentSignIn {
			slog.Default().InfoContext(r.Context(), "api: provider sign-in refused on the admin app", "provider", name)
			h.fail(w, r, flow, "invalid_credentials")
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "the admin app only signs in with a password"})
		return
	}
	switch flow.Intent {
	case intentSignIn:
	case intentAdd, intentReauth, intentSwitch:
		user, ok := h.sessionUser(r)
		if !ok {
			http.Redirect(w, r, "/login?error=expired", http.StatusFound)
			return
		}
		// The session alone signs this in, so the bearer routes' gate
		// doesn't see it: nothing but the second factor comes first.
		if user.SecondFactorSetup {
			writeSetupRequired(w)
			return
		}
		flow.User, flow.Person = user.ID, user.SignInSubject()
		if flow.Intent != intentAdd {
			account, ok, err := h.ownAccount(r.Context(), user.ID, flow.Account)
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "account is not one of yours"})
				return
			}
			if flow.Email == "" {
				flow.Email = account.IMAPUsername
			}
		} else {
			flow.Account = ""
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "intent must be signin, add, reauth or switch"})
		return
	}

	// An administrator may have limited the provider: answered as the
	// callback would, so the provider is never asked.
	if code := h.externalRefusal(r.Context(), flow); code != "" {
		h.fail(w, r, flow, code)
		return
	}

	// An add, reauth or switch always stores a new grant, and Google gives a
	// refresh token only with consent, so they ask for it. A sign-in doesn't:
	// whether the consent screen shows then depends only on what the provider
	// remembers, never on whether Eigenpost knows the address. A sign-in that
	// turns out to need a grant is asked again, with consent (refused).
	flow.Consent = flow.Intent != intentSignIn
	h.redirectToProvider(w, r, p, flow)
}

// externalRefusal is the error code for a flow the rules refuse for every
// address at the provider, "" when they don't: a sign-in answers as a refused
// password sign-in does; an add or switch says the provider is turned off for
// adding. Renewing an account already added is never refused.
func (h *ProviderHandlers) externalRefusal(ctx context.Context, flow providerFlow) string {
	if h.External == nil || flow.Intent != intentSignIn && flow.Intent != intentAdd && flow.Intent != intentSwitch {
		return ""
	}
	signIn, add := h.External.ProviderUses(ctx, flow.Person, flow.Provider)
	switch flow.Intent {
	case intentSignIn:
		if !signIn {
			slog.Default().InfoContext(ctx, "api: provider sign-in refused: the provider may not sign in", "provider", flow.Provider)
			return "invalid_credentials"
		}
	case intentAdd, intentSwitch:
		if !add {
			slog.Default().InfoContext(ctx, "api: provider add refused: the provider is turned off for adding", "provider", flow.Provider, "intent", flow.Intent)
			return "external_account_off"
		}
	}
	return ""
}

// onAdminHost reports whether the request came to one of the admin app's hosts.
func (h *ProviderHandlers) onAdminHost(r *http.Request) bool {
	return h.IsAdminHost != nil && h.IsAdminHost(r.Host)
}

// redirectToProvider sets the flow cookie for flow, with new secrets, and
// sends the browser to the provider.
func (h *ProviderHandlers) redirectToProvider(w http.ResponseWriter, r *http.Request, p *provider.Provider, flow providerFlow) {
	target, err := h.beginFlow(w, r, p, flow)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// beginFlow sets the flow cookie for flow, with new secrets, and returns the
// provider's address to send the browser to.
func (h *ProviderHandlers) beginFlow(w http.ResponseWriter, r *http.Request, p *provider.Provider, flow providerFlow) (string, error) {
	var err error
	if flow.State, err = provider.NewState(); err == nil {
		flow.Nonce, err = provider.NewState()
	}
	if err != nil {
		return "", err
	}
	flow.Verifier = provider.NewVerifier()
	flow.Redirect = h.redirectURI(r, flow.Provider)
	flow.Expires = h.now().Add(providerFlowTTL)
	value, err := h.sealFlow(flow)
	if err != nil {
		return "", err
	}
	http.SetCookie(w, h.flowCookie(value, int(providerFlowTTL/time.Second)))
	var opts []provider.AuthOption
	if flow.Consent {
		opts = append(opts, provider.ForceConsent())
	}
	if flow.Intent == intentCalendar {
		// Calendar access is added to the mail access already granted.
		opts = append(opts, provider.IncludeGrantedScopes())
	}
	return p.AuthCodeURL(flow.State, flow.Verifier, flow.Nonce, flow.Email, flow.Redirect, opts...), nil
}

// CalendarAccess implements POST /api/v1/accounts/{accountID}/calendar/access:
// the Google address that asks the person for calendar access, beside the mail
// access their account has. The flow returns through the usual callback to the
// calendar settings. Mount it behind RequireAccessToken and
// RequireAccountOwnership.
func (h *ProviderHandlers) CalendarAccess(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	account, owned := AccountFromContext(r.Context())
	if !ok || !owned {
		writeAccountNotFound(w)
		return
	}
	if account.SignInKind != auth.SignInGoogle {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "not_a_google_account", "message": "Not a Google account"})
		return
	}
	p := h.Providers.Get(provider.Google)
	if p == nil || h.onAdminHost(r) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such provider"})
		return
	}
	// Google gives a refresh token only with consent, and the grant is replaced.
	flow := providerFlow{Provider: provider.Google, Intent: intentCalendar, Account: account.ID, User: user.ID, Person: user.SignInSubject(),
		Email: account.IMAPUsername, Host: r.Host, Consent: true}
	target, err := h.beginFlow(w, r, p, flow)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": target})
}

// redirectURI is the callback registered with the provider for the webmail
// address the request came to: the configured address at that host, else
// the host as asked, which only works if the operator registered it.
func (h *ProviderHandlers) redirectURI(r *http.Request, name string) string {
	base := ""
	if h.Webmail != nil {
		if a, ok := h.Webmail(r.Host); ok {
			base = a
		}
	}
	if base == "" {
		scheme := "http"
		if h.SecureCookies {
			scheme = "https"
		}
		base = scheme + "://" + strings.ToLower(r.Host)
	}
	return base + "/api/v1/auth/providers/" + name + "/callback"
}

func (h *ProviderHandlers) flowCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     ProviderFlowCookie,
		Value:    value,
		Path:     "/api/v1/auth/providers/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.SecureCookies,
		// Lax, so the cookie comes back on the provider's redirect.
		SameSite: http.SameSiteLaxMode,
	}
}

func (h *ProviderHandlers) sealFlow(flow providerFlow) (string, error) {
	plain, err := json.Marshal(flow)
	if err != nil {
		return "", err
	}
	sealed, err := h.Sealer.Seal(plain, providerFlowAD)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (h *ProviderHandlers) openFlow(r *http.Request) (providerFlow, bool) {
	c, err := r.Cookie(ProviderFlowCookie)
	if err != nil {
		return providerFlow{}, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return providerFlow{}, false
	}
	plain, err := h.Sealer.Open(sealed, providerFlowAD)
	if err != nil {
		return providerFlow{}, false
	}
	var flow providerFlow
	if err := json.Unmarshal(plain, &flow); err != nil {
		return providerFlow{}, false
	}
	return flow, true
}

func (h *ProviderHandlers) sessionUser(r *http.Request) (auth.User, bool) {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || c.Value == "" {
		return auth.User{}, false
	}
	user, err := h.Service.CurrentUser(r.Context(), c.Value)
	if err != nil {
		return auth.User{}, false
	}
	return user, true
}

func (h *ProviderHandlers) ownAccount(ctx context.Context, userID, accountID string) (auth.AccountSummary, bool, error) {
	if accountID == "" {
		return auth.AccountSummary{}, false, nil
	}
	accounts, err := h.Service.ListAccounts(ctx, userID)
	if err != nil {
		return auth.AccountSummary{}, false, err
	}
	for _, a := range accounts {
		if a.ID == accountID {
			return a, true, nil
		}
	}
	return auth.AccountSummary{}, false, nil
}

// callback finishes the sign-in. Every outcome is a redirect into the app,
// and the flow cookie is cleared whatever happens.
func (h *ProviderHandlers) callback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, h.flowCookie("", -1))
	name := r.PathValue("provider")
	p := h.Providers.Get(name)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such provider"})
		return
	}
	q := r.URL.Query()
	flow, ok := h.openFlow(r)
	if !ok || flow.Provider != name || !h.now().Before(flow.Expires) || !strings.EqualFold(flow.Host, r.Host) || q.Get("state") == "" || q.Get("state") != flow.State {
		h.fail(w, r, flow, "expired")
		return
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			h.fail(w, r, flow, "cancelled")
		} else {
			slog.Default().InfoContext(r.Context(), "api: provider sign-in: the provider answered with an error", "provider", name, "error", safeParam(e))
			h.fail(w, r, flow, "provider_unavailable")
		}
		return
	}
	code := q.Get("code")
	if code == "" {
		h.fail(w, r, flow, "expired")
		return
	}
	// The admin hosts may have changed since start: a flow returning to one
	// is refused before the provider is asked for a grant.
	if h.IsAdminHost != nil && h.IsAdminHost(flow.Host) {
		code := "expired"
		if flow.Intent == intentSignIn {
			code = "invalid_credentials"
		}
		slog.Default().InfoContext(r.Context(), "api: provider flow refused on the admin app", "provider", name, "intent", flow.Intent)
		h.fail(w, r, flow, code)
		return
	}
	// The rules may have changed since start.
	if refusal := h.externalRefusal(r.Context(), flow); refusal != "" {
		h.fail(w, r, flow, refusal)
		return
	}

	grant, err := p.Exchange(r.Context(), code, flow.Verifier, flow.Nonce, flow.Redirect)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrScopeMissing):
			h.fail(w, r, flow, "scope_missing")
		case errors.Is(err, provider.ErrInvalidGrant):
			h.fail(w, r, flow, "expired")
		case errors.Is(err, provider.ErrIdentity):
			slog.Default().InfoContext(r.Context(), "api: provider sign-in refused", "provider", name, "error", err)
			h.fail(w, r, flow, "invalid_credentials")
		default:
			slog.Default().WarnContext(r.Context(), "api: provider sign-in: code exchange failed", "provider", name, "error", err)
			h.fail(w, r, flow, "provider_unavailable")
		}
		return
	}
	mail := p.Mail()
	login := auth.ProviderLogin{
		Kind:         name,
		Address:      grant.Address,
		RefreshToken: grant.RefreshToken,
		AccessToken:  grant.AccessToken,
		Scopes:       grant.Scopes,
		IMAP:         auth.ProviderServer{Host: mail.IMAP.Host, Port: mail.IMAP.Port, TLSMode: mail.IMAP.TLS},
		SMTP:         auth.ProviderServer{Host: mail.SMTP.Host, Port: mail.SMTP.Port, TLSMode: mail.SMTP.TLS},
		ClientIP:     ClientIP(r, h.TrustProxy),
		Host:         r.Host,
	}

	switch flow.Intent {
	case intentSignIn:
		result, err := h.Service.ProviderSignIn(r.Context(), login)
		var twoFactor *auth.ErrTwoFactorRequired
		switch {
		case errors.As(err, &twoFactor):
			http.Redirect(w, r, "/login?pending="+url.QueryEscape(twoFactor.PendingLoginToken), http.StatusFound)
		case err != nil:
			h.refused(w, r, p, flow, err)
		default:
			http.SetCookie(w, auth.NewSessionCookie(result.Session.Token, result.Session.ExpiresAt, h.SecureCookies))
			http.Redirect(w, r, "/", http.StatusFound)
		}
	case intentAdd, intentReauth, intentSwitch, intentCalendar:
		if flow.User == "" {
			h.fail(w, r, flow, "expired")
			return
		}
		var summary auth.AccountSummary
		if flow.Intent == intentAdd {
			summary, err = h.Service.AddProviderAccount(r.Context(), flow.User, login)
		} else {
			summary, err = h.Service.RenewProviderAccount(r.Context(), flow.User, flow.Account, login, flow.Intent == intentSwitch)
		}
		if err != nil {
			h.refused(w, r, p, flow, err)
			return
		}
		if h.Tokens != nil {
			h.Tokens.Put(summary.ID, grant.AccessToken, grant.Expiry)
		}
		if flow.Intent == intentCalendar {
			http.Redirect(w, r, "/settings/calendar?done="+flow.Intent, http.StatusFound)
			return
		}
		http.Redirect(w, r, "/settings/accounts?done="+flow.Intent, http.StatusFound)
	default:
		h.fail(w, r, flow, "expired")
	}
}

// refused redirects with the code for a refused sign-in. A provider that gave
// no grant where one is needed is asked again, with consent, once.
func (h *ProviderHandlers) refused(w http.ResponseWriter, r *http.Request, p *provider.Provider, flow providerFlow, err error) {
	var tooMany *auth.ErrTooManyAttempts
	var wrong *auth.ErrWrongAddress
	var unavailable *imap.ErrUnavailable
	switch {
	case errors.Is(err, auth.ErrNotAdministrator):
		h.fail(w, r, flow, "administrator_required")
	case errors.Is(err, auth.ErrProviderGrantNeeded) && !flow.Consent:
		flow.Consent = true
		h.redirectToProvider(w, r, p, flow)
	case errors.Is(err, auth.ErrProviderGrantNeeded):
		slog.Default().WarnContext(r.Context(), "api: provider sign-in: no refresh token even with consent", "provider", flow.Provider, "intent", flow.Intent)
		h.fail(w, r, flow, "provider_unavailable")
	case errors.As(err, &tooMany):
		h.fail(w, r, flow, "too_many_attempts")
	case errors.As(err, &wrong):
		h.failWith(w, r, flow, "wrong_address", url.Values{"signInAt": {wrong.SignInAt}})
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrAccountNotAllowed):
		h.fail(w, r, flow, "invalid_credentials")
	case errors.As(err, new(*auth.ErrExternalAccountOff)):
		h.fail(w, r, flow, "external_account_off")
	case errors.As(err, &unavailable):
		h.fail(w, r, flow, "imap_unavailable")
	case errors.Is(err, auth.ErrAccountExists):
		h.fail(w, r, flow, "account_exists")
	case errors.Is(err, auth.ErrAccountMismatch), errors.Is(err, auth.ErrMailAccountNotFound):
		h.fail(w, r, flow, "account_mismatch")
	default:
		// The database or the keyset failed; the person can only try again.
		slog.Default().ErrorContext(r.Context(), "api: provider sign-in failed", "provider", flow.Provider, "intent", flow.Intent, "error", err)
		h.fail(w, r, flow, "provider_unavailable")
	}
}

func (h *ProviderHandlers) fail(w http.ResponseWriter, r *http.Request, flow providerFlow, code string) {
	h.failWith(w, r, flow, code, nil)
}

// failWith redirects to where the flow started: the sign-in page, or the
// accounts settings for an add, reauth or switch.
func (h *ProviderHandlers) failWith(w http.ResponseWriter, r *http.Request, flow providerFlow, code string, extra url.Values) {
	page := "/login"
	switch flow.Intent {
	case "", intentSignIn:
	case intentCalendar:
		page = "/settings/calendar"
	default:
		page = "/settings/accounts"
	}
	v := url.Values{"error": {code}}
	for k, vs := range extra {
		v[k] = vs
	}
	http.Redirect(w, r, page+"?"+v.Encode(), http.StatusFound)
}

// safeParam keeps a provider's error code for the log: short and printable.
func safeParam(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return -1
		}
		return r
	}, s)
}
