package calendar

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// LinkTimeout bounds finding and checking a linked calendar server: up to three places
// may be tried, each a few requests.
const LinkTimeout = 20 * time.Second

// Resolver looks up the DNS records that point at a domain's CalDAV server (RFC 6764).
// *net.Resolver implements it.
type Resolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// WithResolver replaces the DNS lookups that find a linked server, so tests can answer them.
func WithResolver(r Resolver) Option { return func(s *Service) { s.srv = r } }

// knownServers are services whose CalDAV server is neither at the address's domain nor
// named by its DNS.
var knownServers = map[string]string{
	"icloud.com": "https://caldav.icloud.com/",
	"me.com":     "https://caldav.icloud.com/",
	"mac.com":    "https://caldav.icloud.com/",
}

// FindLink finds the CalDAV server of a calendar account linked without mail and checks
// that username and password sign in there. It returns the server's address, to keep.
// typed, when not "", is the address the person gave, tried as it is, then, when it isn't a
// calendar address, its host's /.well-known/caldav; otherwise a known service's, the address
// domain's /.well-known/caldav, then its _caldavs._tcp record are tried in turn.
// ErrSignInRefused means a server was found but refused the sign-in; ErrNoServer that none
// was found; ErrUnavailable that one couldn't be reached.
func (s *Service) FindLink(ctx context.Context, address, username, password, typed string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, LinkTimeout)
	defer cancel()
	a := Account{Username: username, Password: password}
	if typed != "" {
		return s.findTyped(ctx, typed, a)
	}
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(address)), "@")
	if !ok || domain == "" {
		return "", ErrNoServer
	}
	refused, transient := false, false
	try := func(endpoint string) bool {
		if endpoint == "" {
			return false
		}
		err := s.checkSignIn(ctx, endpoint, a)
		switch {
		case err == nil:
			return true
		case errors.Is(err, ErrSignInRefused):
			refused = true
		case errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrNoServer):
			transient = true
		}
		s.log.InfoContext(ctx, "calendar: a linked account's server isn't here", "endpoint", endpoint, "error", err)
		return false
	}
	if known := knownServers[domain]; try(known) {
		return known, nil
	}
	if found, err := s.followAnywhere(ctx, s.wellKnown(domain)); err != nil {
		transient = transient || isTransient(err)
	} else if try(found) {
		return found, nil
	}
	if found, err := s.lookupSRV(ctx, domain); err != nil {
		transient = transient || isTransient(err)
	} else if try(found) {
		return found, nil
	}
	switch {
	case refused:
		return "", ErrSignInRefused
	case transient:
		return "", fmt.Errorf("%w: no server answered in time", ErrUnavailable)
	}
	return "", ErrNoServer
}

// findTyped checks the address the person typed. People often give a server's bare address
// (https://cal.example.org/), whose root answers as a web page, not as a calendar server.
// That host's well-known address, on the typed scheme, then leads to the calendars; its
// redirects are followed as a domain's are. A refused sign-in anywhere is said as that.
func (s *Service) findTyped(ctx context.Context, typed string, a Account) (string, error) {
	err := s.checkSignIn(ctx, typed, a)
	if !errors.Is(err, ErrNoServer) || errors.Is(err, ErrSignInRefused) {
		return typed, err
	}
	u, perr := url.Parse(typed)
	if perr != nil || u.Host == "" {
		return "", err
	}
	wellKnown := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/.well-known/caldav"}).String()
	if wellKnown == typed {
		return "", err
	}
	s.log.InfoContext(ctx, "calendar: a typed address isn't a calendar server, trying its well-known address", "endpoint", typed, "error", err)
	found, ferr := s.followAnywhere(ctx, wellKnown)
	switch {
	case ferr != nil && isTransient(ferr):
		return "", fmt.Errorf("%w: %w", ErrUnavailable, ferr)
	case ferr != nil:
		return "", fmt.Errorf("%w: %w", ErrNoServer, ferr)
	case found == "":
		return "", err
	}
	if err := s.checkSignIn(ctx, found, a); err != nil {
		return "", err
	}
	return found, nil
}

// checkSignIn signs in at endpoint and finds the calendar home there.
func (s *Service) checkSignIn(ctx context.Context, endpoint string, a Account) error {
	dav, _, err := s.dav(endpoint, a)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoServer, err)
	}
	principal, err := dav.FindCurrentUserPrincipal(ctx)
	home := ""
	if err == nil {
		home, err = dav.FindCalendarHomeSet(ctx, principal)
	}
	switch {
	case err == nil && home != "":
		return nil
	case err == nil:
		return fmt.Errorf("%w: no calendar home", ErrNoServer)
	case statusOf(err) == http.StatusUnauthorized:
		return unavailable(err)
	case isTransient(err):
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return fmt.Errorf("%w: %w", ErrNoServer, err)
}

// isTransient reports a failure that may pass: a timeout or a server error. Anything else,
// a refused address included, means the server isn't there.
func isTransient(err error) bool {
	if code := statusOf(err); code >= 500 {
		return true
	}
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

// followAnywhere asks target, a domain's well-known address, without credentials, and
// follows its redirects to any host over HTTPS: a domain may keep its calendars on another
// one. Plain HTTP is followed only on the same host and port. The password only goes to
// where the redirects end. It returns that address when a
// DAV server answers there, "" when none does.
func (s *Service) followAnywhere(ctx context.Context, target string) (string, error) {
	noFollow := *s.http
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for hop := 0; hop < 5; hop++ {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(principalProps))
		if err != nil {
			return "", err
		}
		req.Header.Set("Depth", "0")
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		resp, err := noFollow.Do(req)
		if err != nil {
			return "", err
		}
		if err := resp.Body.Close(); err != nil {
			return "", err
		}
		switch code := resp.StatusCode; {
		case code == http.StatusMultiStatus, code == http.StatusUnauthorized:
			return target, nil
		case code >= 300 && code < 400:
			from, err := url.Parse(target)
			if err != nil {
				return "", err
			}
			next, err := from.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" {
				return "", nil
			}
			// Plain HTTP only on the host and port it started from: never down from HTTPS,
			// and never on to another host, where the password would travel in the clear.
			if next.Scheme != "https" && (next.Scheme != "http" || from.Scheme != "http" || next.Host != from.Host) {
				return "", nil
			}
			target = next.String()
		case code >= 500:
			return "", &statusError{code: code}
		default:
			return "", nil
		}
	}
	return "", nil
}

// lookupSRV finds the domain's server from its _caldavs._tcp record, and the path from the
// TXT record beside it, else the server's well-known address. "" when there's no record.
func (s *Service) lookupSRV(ctx context.Context, domain string) (string, error) {
	_, records, err := s.srv.LookupSRV(ctx, "caldavs", "tcp", domain)
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", nil
	}
	target := strings.TrimSuffix(records[0].Target, ".")
	// A target of "." says the service isn't offered.
	if target == "" {
		return "", nil
	}
	host := net.JoinHostPort(target, strconv.Itoa(int(records[0].Port)))
	texts, err := s.srv.LookupTXT(ctx, "_caldavs._tcp."+domain)
	if err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
		return "", err
	}
	for _, t := range texts {
		if p, ok := strings.CutPrefix(strings.TrimSpace(t), "path="); ok && strings.HasPrefix(p, "/") {
			return (&url.URL{Scheme: "https", Host: host, Path: p}).String(), nil
		}
	}
	return s.followAnywhere(ctx, (&url.URL{Scheme: "https", Host: host, Path: "/.well-known/caldav"}).String())
}
