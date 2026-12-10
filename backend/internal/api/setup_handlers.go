package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/setup"
)

// SetupBundled is what setup asks of the bundled mail server.
type SetupBundled interface {
	Domain(ctx context.Context, domain string) (string, error)
	DomainAdd(ctx context.Context, domain, accountName, localpart string) error
	CreateMailbox(ctx context.Context, address, password string) error
	EnsureSystemAddresses(ctx context.Context, domain string, deliverTo []string) error
}

// SetupAuth is what setup asks of the auth service: signing the first
// administrator in, and out again when another setup was first.
type SetupAuth interface {
	Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error)
	Logout(ctx context.Context, token string) error
}

// Setup is what the setup routes act on.
type Setup struct {
	State    *setup.Service
	Auth     SetupAuth
	Settings *settings.Store
	// Bundled is the bundled mail server's administration and the server
	// people read mail from; nil without one.
	Bundled       SetupBundled
	BundledServer *config.Server
	// RefreshBundled reads the bundled server's domains again, so a new
	// one signs in at once.
	RefreshBundled func(ctx context.Context) error
	// Discover finds a domain's mail servers as sign-in does.
	Discover func(ctx context.Context, domain string) (config.Server, error)
	// FindSieve finds the Sieve server beside an IMAP host given outright,
	// nil for none.
	FindSieve func(ctx context.Context, imapHost string) *config.Endpoint
	Test      ServerTester
	// Limiter counts wrong codes, per client, as failed sign-ins are.
	Limiter       *auth.Limiter
	TrustProxy    []netip.Prefix
	SecureCookies bool
	// PublicAddresses are the server's own public addresses, for the
	// records of the admin hosts; nil for none.
	PublicAddresses func(ctx context.Context) publicaddr.Addresses
}

// SetupRoutes are the patterns NewSetupHandlers serves.
var SetupRoutes = []string{
	"GET /api/v1/setup",
	"POST /api/v1/setup/code",
	"POST /api/v1/setup/server",
	"POST /api/v1/setup/administrator",
}

// NewSetupHandlers serves setup before anyone can sign in: no session, the
// code's cookie instead.
func NewSetupHandlers(d Setup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(SetupRoutes[0], d.get)
	mux.HandleFunc(SetupRoutes[1], d.code)
	mux.HandleFunc(SetupRoutes[2], d.withCode(d.server))
	mux.HandleFunc(SetupRoutes[3], d.withCode(d.administrator))
	return mux
}

func writeSetupNotNeeded(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "not found"})
}

func writeSetupDone(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": "setup_done", "message": "Setup is already done."})
}

func writeSetupCodeInvalid(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "setup_code_invalid", "message": "That code isn't right."})
}

// hasCookie reports whether the request carries a live setup cookie.
func (d Setup) hasCookie(r *http.Request) bool {
	c, err := r.Cookie(setup.CookieName)
	return err == nil && d.State.ValidCookie(c.Value)
}

func (d Setup) get(w http.ResponseWriter, r *http.Request) {
	st, err := d.State.State(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	step := st.Step
	// The screens before the first administrator need the code; a browser
	// without it starts there.
	if (step == setup.StepServer || step == setup.StepAdministrator) && !d.hasCookie(r) {
		step = setup.StepCode
	}
	// Only the bundled server's rule is known; a server Eigenpost didn't
	// install says no to a short password only when it is tried.
	var minLength any
	if d.Bundled != nil && st.Server != setup.ServerExisting {
		minLength = mailadmin.MoxPasswordMinLength
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"needed": step != setup.StepDone, "step": step, "bundled": d.Bundled != nil,
		"publicAddresses":   publicAddresses(r.Context(), d.PublicAddresses),
		"passwordMinLength": minLength,
	})
}

func (d Setup) code(w http.ResponseWriter, r *http.Request) {
	if !d.State.Needed() {
		writeSetupNotNeeded(w)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	attempt, wait, ok := d.Limiter.Acquire(auth.ClientKey(ClientIP(r, d.TrustProxy)))
	if !ok {
		writeTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	if !d.State.CheckCode(body.Code) {
		// The attempt stays counted.
		writeSetupCodeInvalid(w)
		return
	}
	attempt.Release()
	if err := d.State.CodeGiven(r.Context()); err != nil && !errors.Is(err, setup.ErrDone) {
		writeInternalError(w, r, err)
		return
	}
	value, expires := d.State.Cookie()
	http.SetCookie(w, &http.Cookie{
		Name: setup.CookieName, Value: value, Path: "/api/v1/setup", Expires: expires, MaxAge: int(setup.CookieLife.Seconds()),
		HttpOnly: true, Secure: d.SecureCookies, SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// withCode lets through only a browser that gave the code, while setup is on.
func (d Setup) withCode(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.State.Needed() {
			writeSetupNotNeeded(w)
			return
		}
		if !d.hasCookie(r) {
			writeSetupCodeInvalid(w)
			return
		}
		next(w, r)
	}
}

func endpointJSON(e config.Endpoint) map[string]any {
	return map[string]any{"host": e.Host, "port": e.Port, "tls": string(e.TLS)}
}

func serverJSON(s config.Server) map[string]any {
	var sieve any
	if s.Sieve != nil {
		sieve = endpointJSON(*s.Sieve)
	}
	return map[string]any{"imap": endpointJSON(s.IMAP), "smtp": endpointJSON(s.SMTP), "sieve": sieve}
}

func writeUnreachable(w http.ResponseWriter, which string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"error": "mail_server_unreachable", "which": which, "message": "The mail server didn't answer.",
	})
}

func (d Setup) server(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind   string             `json:"kind"`
		Domain string             `json:"domain"`
		IMAP   *settings.Endpoint `json:"imap"`
		SMTP   *settings.Endpoint `json:"smtp"`
	}
	if !decodeStrictJSON(w, r, &body, invalidRequestBody) {
		return
	}
	var server config.Server
	switch body.Kind {
	case setup.ServerBundled:
		if d.Bundled == nil || d.BundledServer == nil {
			writeInvalid(w, "kind", "There's no bundled mail server here.")
			return
		}
		server = *d.BundledServer
	case setup.ServerExisting:
		var ok bool
		if server, ok = d.existing(w, r, body.Domain, body.IMAP, body.SMTP); !ok {
			return
		}
	default:
		writeInvalid(w, "kind", "kind must be bundled or existing")
		return
	}
	if err := d.State.ChooseServer(r.Context(), body.Kind); err != nil {
		if errors.Is(err, setup.ErrDone) {
			writeSetupDone(w)
			return
		}
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serverJSON(server))
}

// existing finds or checks the server Eigenpost didn't install, tests it and
// makes it the default; false after answering.
func (d Setup) existing(w http.ResponseWriter, r *http.Request, domain string, imap, smtp *settings.Endpoint) (config.Server, bool) {
	var server config.Server
	switch {
	case imap != nil || smtp != nil:
		if imap == nil || smtp == nil {
			writeInvalid(w, "smtp", "Give both the IMAP and the SMTP server.")
			return config.Server{}, false
		}
		var err error
		if server, err = (settings.Server{IMAP: *imap, SMTP: *smtp}).Check("setup", ""); err != nil {
			writeSettingError(w, r, err)
			return config.Server{}, false
		}
		if d.FindSieve != nil {
			server.Sieve = d.FindSieve(r.Context(), server.IMAP.Host)
		}
	case strings.TrimSpace(domain) != "":
		name, err := config.NewMailDomain(domain)
		if err != nil || strings.HasPrefix(name, "*") {
			writeInvalid(w, "domain", "That isn't a domain.")
			return config.Server{}, false
		}
		server, err = d.Discover(r.Context(), name)
		switch {
		case discoveredNothing(r.Context(), err):
			slog.Default().InfoContext(r.Context(), "setup: no mail server found", "domain", name, "error", err)
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "No mail server was found for that domain."})
			return config.Server{}, false
		case err != nil:
			writeInternalError(w, r, err)
			return config.Server{}, false
		}
	default:
		writeInvalid(w, "domain", "Give the domain, or the IMAP and SMTP servers.")
		return config.Server{}, false
	}
	if which := d.Test(r.Context(), server); which != "" {
		writeUnreachable(w, which)
		return config.Server{}, false
	}
	value := settings.MailServers{Default: &settings.Server{}, Domains: []settings.DomainServer{}}
	*value.Default = settingsServer(server)
	body, err := json.Marshal(value)
	if err != nil {
		writeInternalError(w, r, err)
		return config.Server{}, false
	}
	// Setup has no administrator yet to name as the one who set it.
	if _, err := d.Settings.Put(r.Context(), config.KeyMailServers, body, ""); err != nil {
		writeSettingError(w, r, err)
		return config.Server{}, false
	}
	return server, true
}

func settingsServer(s config.Server) settings.Server {
	ep := func(e config.Endpoint) settings.Endpoint {
		return settings.Endpoint{Host: e.Host, Port: e.Port, TLS: string(e.TLS)}
	}
	out := settings.Server{IMAP: ep(s.IMAP), SMTP: ep(s.SMTP)}
	if s.Sieve != nil {
		sieve := ep(*s.Sieve)
		out.Sieve = &sieve
	}
	return out
}

// loginFailed carries a sign-in's answer out of the setup step.
type loginFailed struct {
	result auth.LoginResult
	err    error
}

func (e *loginFailed) Error() string { return e.err.Error() }
func (e *loginFailed) Unwrap() error { return e.err }

func (d Setup) administrator(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address  string `json:"address"`
		Password string `json:"password"` // never logged
	}
	if !decodeStrictJSON(w, r, &body, invalidRequestBody) {
		return
	}
	address, err := config.NormalizeAddress(body.Address)
	if err != nil {
		writeInvalid(w, "address", "That isn't an address.")
		return
	}
	if body.Password == "" {
		writeInvalid(w, "password", "password is required")
		return
	}
	st, err := d.State.State(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if st.Server == "" {
		writeInvalid(w, "server", "Choose the mail server first.")
		return
	}
	var result auth.LoginResult
	err = d.State.Administrator(r.Context(), func(ctx context.Context) (string, error) {
		if st.Server == setup.ServerBundled {
			if err := d.createMailbox(ctx, address, body.Password); err != nil {
				return "", err
			}
		}
		res, err := d.Auth.Login(ctx, auth.LoginRequest{Email: address, Password: body.Password, ClientIP: ClientIP(r, d.TrustProxy), Host: r.Host})
		if err != nil {
			return "", &loginFailed{result: res, err: err}
		}
		result = res
		return res.Session.UserID, nil
	}, func(ctx context.Context) {
		if err := d.Auth.Logout(ctx, result.Session.Token); err != nil {
			slog.Default().ErrorContext(r.Context(), "setup: ending the session of a setup that came second failed", "error", err)
		}
	})
	var rejected *mailadmin.ErrRejected
	var login *loginFailed
	switch {
	case err == nil:
		writeLoginOutcome(w, result, nil, d.SecureCookies)
	case errors.Is(err, setup.ErrDone):
		writeSetupDone(w)
	case errors.As(err, &login):
		writeLoginOutcome(w, login.result, login.err, d.SecureCookies)
	case errors.As(err, &rejected):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "password_rejected", "message": rejected.Reason})
	default:
		writeMailAdminError(w, r, err)
	}
}

// createMailbox makes the first administrator's mailbox on the bundled
// server, and its domain when the server doesn't serve it yet. A mailbox
// already there, as after an interrupted setup, is signed in to as it is.
func (d Setup) createMailbox(ctx context.Context, address, password string) error {
	_, domain, _ := strings.Cut(address, "@")
	if _, err := d.Bundled.Domain(ctx, domain); errors.Is(err, mailadmin.ErrNotFound) {
		if err := d.Bundled.DomainAdd(ctx, domain, postmaster(domain), "postmaster"); err != nil && !errors.Is(err, mailadmin.ErrAddressTaken) {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := d.Bundled.CreateMailbox(ctx, address, password); err != nil && !errors.Is(err, mailadmin.ErrAddressTaken) {
		return err
	}
	// The mailbox works without them, and the admin app shows what is missing.
	if err := d.Bundled.EnsureSystemAddresses(ctx, domain, []string{address}); err != nil {
		slog.Default().WarnContext(ctx, "setup: the domain's system addresses couldn't be set up", "domain", domain, "error", err)
	}
	if d.RefreshBundled != nil {
		if err := d.RefreshBundled(ctx); err != nil {
			return err
		}
	}
	return nil
}

// SetupFinish ends setup, for the first administrator.
type SetupFinish struct {
	Auth     AdminCheck
	State    *setup.Service
	Activity ActivityLog
}

// SetupFinishRoute is the pattern NewSetupFinishHandler serves.
const SetupFinishRoute = "POST /api/v1/admin/setup/finish"

// NewSetupFinishHandler ends setup: the code and its cookie stop working.
// Setup that is done already, as the admin hosts step ends it, answers the
// same.
func NewSetupFinishHandler(d SetupFinish) http.Handler {
	return adminOnly(d.Auth, func(w http.ResponseWriter, r *http.Request, adminID string) {
		if err := d.State.Finish(r.Context()); err != nil {
			if errors.Is(err, setup.ErrDone) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			writeInternalError(w, r, err)
			return
		}
		audit(r, d.Activity, adminID, "setup.finish", "")
		w.WriteHeader(http.StatusNoContent)
	})
}
