package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// HandoffAuth is what the handoff routes ask of the accounts.
type HandoffAuth interface {
	AdminCheck
	BeginHandoff(ctx context.Context, userID string) (string, error)
	RedeemHandoff(ctx context.Context, token string, clientIP netip.Addr) (auth.LoginResult, error)
}

// Handoff signs an administrator in on one of the admin app's hosts from
// another of the server's hosts, whose session cookie isn't sent there: setup
// runs wherever the install's link named, and ends at the admin app's own
// address.
type Handoff struct {
	Auth HandoffAuth
	// AdminHosts gives the admin app's hosts in force.
	AdminHosts func() []string
	// IsAdminHost tells whether a request came to an admin host, where only
	// administrators may be signed in.
	IsAdminHost func(host string) bool
	// SecureCookies is the session cookie's Secure attribute, and says the
	// server is reached over HTTPS when nothing in the request says.
	SecureCookies bool
	// TrustProxy are the proxies whose X-Forwarded-For and
	// X-Forwarded-Proto are believed.
	TrustProxy []netip.Prefix
	Activity   ActivityLog
}

// The routes the handoff handlers serve: the first behind an access token,
// the second for anyone, its token being its proof.
const (
	HandoffBeginRoute  = "POST /api/v1/admin/handoff"
	HandoffRedeemRoute = "GET /api/v1/auth/handoff"
)

// handoffRequest is POST /api/v1/admin/handoff's body.
type handoffRequest struct {
	Host string `json:"host"`
}

// NewHandoffBeginHandler answers a link on one of the admin hosts that signs
// the administrator in there, at the scheme and port this request came on.
func NewHandoffBeginHandler(d Handoff) http.Handler {
	return adminOnly(d.Auth, func(w http.ResponseWriter, r *http.Request, adminID string) {
		var req handoffRequest
		if !decodeStrictJSON(w, r, &req, invalidRequestBody) {
			return
		}
		var hosts []string
		if d.AdminHosts != nil {
			hosts = d.AdminHosts()
		}
		host, ok := matchAdminHost(hosts, req.Host)
		if !ok {
			writeInvalid(w, "host", "host must be one of the admin app's hosts")
			return
		}
		token, err := d.Auth.BeginHandoff(r.Context(), adminID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		u := url.URL{
			Scheme:   requestScheme(r, d.SecureCookies, d.TrustProxy),
			Host:     withRequestPort(host, r.Host),
			Path:     "/api/v1/auth/handoff",
			RawQuery: url.Values{"token": {token}}.Encode(),
		}
		writeJSON(w, http.StatusOK, map[string]any{"url": u.String()})
	})
}

// NewHandoffRedeemHandler signs in the person a handoff link was made for,
// with a new session as sign-in makes, and sends the browser to the app; an
// unknown, used or expired link sends it to sign in.
func NewHandoffRedeemHandler(d Handoff) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if d.IsAdminHost != nil && d.IsAdminHost(r.Host) {
			ctx = auth.AdministratorsOnly(ctx)
		}
		result, err := d.Auth.RedeemHandoff(ctx, r.URL.Query().Get("token"), ClientIP(r, d.TrustProxy))
		if err != nil {
			var tooMany *auth.ErrTooManyAttempts
			if !errors.Is(err, auth.ErrLinkInvalid) && !errors.As(err, &tooMany) {
				slog.Default().ErrorContext(ctx, "api: handoff failed", "error", err)
			}
			// A page the browser was sent to: it can only go somewhere.
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		http.SetCookie(w, auth.NewSessionCookie(result.Session.Token, result.Session.ExpiresAt, d.SecureCookies))
		audit(r, d.Activity, result.Session.UserID, "auth.handoff", hostOnly(r.Host))
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
}

// matchAdminHost finds given among the admin hosts, as they are kept: lower
// case, without a trailing dot, an address in its shortest form and without
// brackets. A port is not part of a host.
func matchAdminHost(hosts []string, given string) (string, bool) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(given)), ".")
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" {
			return "", false
		}
		h = a.String()
	}
	if h == "" {
		return "", false
	}
	for _, c := range hosts {
		if c == h {
			return c, true
		}
	}
	return "", false
}

// withRequestPort is host with the port the request came to, if its Host
// named one; an IPv6 address is bracketed either way.
func withRequestPort(host, requestHost string) string {
	if _, port, err := net.SplitHostPort(requestHost); err == nil && port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// hostOnly is a Host header without its port.
func hostOnly(requestHost string) string {
	if h, _, err := net.SplitHostPort(requestHost); err == nil {
		return h
	}
	return requestHost
}

// requestScheme is the scheme the browser used: https over TLS here, what a
// trusted proxy says it was in X-Forwarded-Proto, else what the session
// cookie's Secure setting says the server is reached over.
func requestScheme(r *http.Request, secureCookies bool, trustProxy []netip.Prefix) string {
	if r.TLS != nil {
		return "https"
	}
	if remote := remoteAddr(r.RemoteAddr); remote.IsValid() && isTrusted(remote, trustProxy) {
		switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))) {
		case "https":
			return "https"
		case "http":
			return "http"
		}
	}
	if secureCookies {
		return "https"
	}
	return "http"
}
