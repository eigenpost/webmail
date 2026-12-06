package calendar_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// fakeDNS answers the CalDAV SRV and TXT records of one domain.
type fakeDNS struct {
	domain string
	srv    *net.SRV
	txt    []string
}

func (d fakeDNS) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if service != "caldavs" || proto != "tcp" || name != d.domain || d.srv == nil {
		return "", nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return "", []*net.SRV{d.srv}, nil
}

func (d fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if name != "_caldavs._tcp."+d.domain || len(d.txt) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return d.txt, nil
}

// A typed address is used as it is, once the sign-in works there.
func TestFindLinkTyped(t *testing.T) {
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil, calendar.WithResolver(fakeDNS{}))
	found, err := svc.FindLink(context.Background(), "alice@example.org", caldavtest.User, caldavtest.Password, srv.Endpoint())
	if err != nil || found != srv.Endpoint() {
		t.Fatalf("FindLink = %q, %v", found, err)
	}
	if _, err := svc.FindLink(context.Background(), "alice@example.org", caldavtest.User, "wrong", srv.Endpoint()); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("wrong password: %v, want ErrSignInRefused", err)
	}
}

// Without an address, the domain's well-known address leads to the server.
func TestFindLinkWellKnown(t *testing.T) {
	srv := caldavtest.New(t)
	var asked string
	svc := calendar.NewService(nil, calendar.WithResolver(fakeDNS{}), calendar.WithWellKnown(func(host string) string {
		asked = host
		return srv.URL + "/.well-known/caldav"
	}))
	found, err := svc.FindLink(context.Background(), "alice@example.org", caldavtest.User, caldavtest.Password, "")
	if err != nil || found == "" {
		t.Fatalf("FindLink = %q, %v", found, err)
	}
	if asked != "example.org" {
		t.Errorf("well-known asked of %q, want the address's domain", asked)
	}
	if _, err := svc.FindLink(context.Background(), "alice@example.org", caldavtest.User, "wrong", ""); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("wrong password: %v, want ErrSignInRefused", err)
	}
}

// The SRV record is tried after the well-known address: its target and TXT path name the
// server, reached over HTTPS. The fake speaks plain HTTP, so the server isn't there, and
// that is what's said.
func TestFindLinkSRV(t *testing.T) {
	srv := caldavtest.New(t)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	dns := &countingDNS{fakeDNS: fakeDNS{domain: "example.org", srv: &net.SRV{Target: "127.0.0.1.", Port: uint16(port)}, txt: []string{"path=" + caldavtest.Prefix + "/"}}}
	svc := calendar.NewService(nil, calendar.WithResolver(dns), calendar.WithWellKnown(func(string) string { return srv.URL + "/nothing-here" }))
	if _, err := svc.FindLink(context.Background(), "alice@example.org", caldavtest.User, caldavtest.Password, ""); !errors.Is(err, calendar.ErrNoServer) {
		t.Fatalf("FindLink = %v, want ErrNoServer", err)
	}
	if dns.srv != 1 || dns.txt != 1 {
		t.Errorf("SRV asked %d times, TXT %d, want once each", dns.srv, dns.txt)
	}
}

type countingDNS struct {
	fakeDNS
	srv, txt int
}

func (d *countingDNS) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	d.srv++
	return d.fakeDNS.LookupSRV(ctx, service, proto, name)
}

func (d *countingDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	d.txt++
	return d.fakeDNS.LookupTXT(ctx, name)
}

// An address whose domain offers nothing is ErrNoServer.
func TestFindLinkNothing(t *testing.T) {
	web := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(web.Close)
	svc := calendar.NewService(nil, calendar.WithResolver(fakeDNS{}), calendar.WithWellKnown(func(string) string { return web.URL + "/.well-known/caldav" }))
	if _, err := svc.FindLink(context.Background(), "alice@example.org", "alice", "pw", ""); !errors.Is(err, calendar.ErrNoServer) {
		t.Errorf("FindLink = %v, want ErrNoServer", err)
	}
}

// A refused sign-in on an open account is told apart from a server that's down.
func TestSignInRefusedMarked(t *testing.T) {
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	a := account(srv.Endpoint())
	a.Password = "wrong"
	_, err := svc.Open(context.Background(), a)
	if !errors.Is(err, calendar.ErrSignInRefused) || !errors.Is(err, calendar.ErrUnavailable) {
		t.Errorf("Open with a wrong password = %v, want ErrSignInRefused and ErrUnavailable", err)
	}
	srv.SetDown(true)
	_, err = svc.Open(context.Background(), account(srv.Endpoint()))
	if errors.Is(err, calendar.ErrSignInRefused) || !errors.Is(err, calendar.ErrUnavailable) {
		t.Errorf("Open on a server that's down = %v, want only ErrUnavailable", err)
	}
}

// A server's bare address, whose root answers a PROPFIND as a web page (200, no
// multistatus), leads through that host's well-known address to its calendars. A wrong
// password there is a refused sign-in, not a missing server.
func TestFindLinkTypedBareAddress(t *testing.T) {
	srv := caldavtest.New(t)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			if _, err := io.WriteString(w, "<html>Welcome</html>"); err != nil {
				t.Errorf("write: %v", err)
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	svc := calendar.NewService(nil, calendar.WithResolver(fakeDNS{}))
	ctx := context.Background()

	found, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, caldavtest.Password, front.URL+"/")
	if err != nil || !strings.HasPrefix(found, front.URL+"/") || found == front.URL+"/" {
		t.Fatalf("FindLink = %q, %v; want an address on %s past its root", found, err, front.URL)
	}
	if again, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, caldavtest.Password, found); err != nil || again != found {
		t.Errorf("the found address typed in = %q, %v", again, err)
	}
	if _, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, "wrong", front.URL+"/"); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("bare address, wrong password: %v, want ErrSignInRefused", err)
	}
	if _, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, "wrong", front.URL+caldavtest.Prefix+"/"); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("calendar address, wrong password: %v, want ErrSignInRefused", err)
	}

	// A bare address whose host has no well-known address is still not found.
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(web.Close)
	if _, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, caldavtest.Password, web.URL+"/"); !errors.Is(err, calendar.ErrNoServer) {
		t.Errorf("no calendar server: %v, want ErrNoServer", err)
	}
}

// A plain-HTTP address redirecting to another plain-HTTP host isn't followed: the password
// would travel there in the clear. Nothing reaches the other host.
func TestFindLinkPlainRedirectElsewhere(t *testing.T) {
	srv := caldavtest.New(t)
	var mu sync.Mutex
	reached := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reached++
		mu.Unlock()
		http.Redirect(w, r, srv.Endpoint(), http.StatusPermanentRedirect)
	}))
	t.Cleanup(other.Close)
	otherURL, err := url.Parse(other.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The same loopback address under another name, so the hosts differ in name and port.
	elsewhere := "http://localhost:" + otherURL.Port() + "/.well-known/caldav"
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/caldav" {
			http.Redirect(w, r, elsewhere, http.StatusPermanentRedirect)
		}
	}))
	t.Cleanup(front.Close)
	svc := calendar.NewService(nil, calendar.WithResolver(fakeDNS{}), calendar.WithWellKnown(func(string) string { return front.URL + "/.well-known/caldav" }))
	ctx := context.Background()
	if _, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, caldavtest.Password, front.URL+"/"); !errors.Is(err, calendar.ErrNoServer) {
		t.Errorf("typed bare address: %v, want ErrNoServer", err)
	}
	if _, err := svc.FindLink(ctx, "alice@example.org", caldavtest.User, caldavtest.Password, ""); !errors.Is(err, calendar.ErrNoServer) {
		t.Errorf("found from the domain: %v, want ErrNoServer", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if reached != 0 {
		t.Errorf("the other host had %d requests, want none", reached)
	}
}
