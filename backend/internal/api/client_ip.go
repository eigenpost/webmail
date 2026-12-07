package api

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/proxyproto"
)

// WithClientAddress records each request's client, so a mail connection opened for it can name that
// client to the mail server, and a sign-in can be kept in the person's history with where it came from.
// The address comes only from ClientIP, so a visitor can't choose it.
func WithClientAddress(trusted []netip.Prefix, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r, trusted)
		ctx := proxyproto.WithClient(r.Context(), ip)
		ctx = auth.WithSignInClient(ctx, auth.SignInClient{Address: ip, UserAgent: r.UserAgent()})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ClientIP returns the address a request came from, for the failure limits.
// It is the connection's remote address, unless that address
// is inside one of the trusted proxy ranges: then X-Forwarded-For is read
// from the right, skipping addresses that are themselves trusted proxies,
// and the first untrusted one is the client. Each trusted proxy appends the
// address it got the request from, so everything left of the first untrusted
// entry may have been written by the client and is never used. A header on
// a connection from an untrusted address is ignored. When every entry is
// trusted, or one that would be used is malformed, the connection address is
// returned. IPv4-mapped IPv6 addresses are returned as IPv4. The zero Addr
// means the remote address itself couldn't be read.
func ClientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	remote := remoteAddr(r.RemoteAddr)
	if !remote.IsValid() || !isTrusted(remote, trusted) {
		return remote
	}
	values := r.Header.Values("X-Forwarded-For")
	// Header lines are in arrival order, so the last line's last entry is
	// the one the nearest proxy appended.
	for i := len(values) - 1; i >= 0; i-- {
		entries := strings.Split(values[i], ",")
		for j := len(entries) - 1; j >= 0; j-- {
			addr, ok := forwardedAddr(entries[j])
			if !ok {
				return remote
			}
			if !isTrusted(addr, trusted) {
				return addr
			}
		}
	}
	return remote
}

// remoteAddr parses http.Request.RemoteAddr ("host:port", or a bare host).
func remoteAddr(s string) netip.Addr {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone("")
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone("")
	}
	return netip.Addr{}
}

// forwardedAddr parses one X-Forwarded-For entry: an IP, optionally with a
// port ("192.0.2.1:8080", "[2001:db8::1]:443").
func forwardedAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
