package calendar_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/proxyproto"
	"github.com/eigenpost/webmail/backend/internal/version"
)

// headerLog is a calendar server that keeps the headers of every request it gets.
type headerLog struct {
	mu      sync.Mutex
	headers []http.Header
}

func (l *headerLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.headers = append(l.headers, r.Header.Clone())
	l.mu.Unlock()
	http.Error(w, "no calendars here", http.StatusNotFound)
}

func (l *headerLog) all() []http.Header {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]http.Header(nil), l.headers...)
}

// Every request names the webmail; the visitor's address goes only to a host the setting
// accepts, and only when there is a visitor.
func TestClientAddressOnlyToAcceptingHosts(t *testing.T) {
	log := &headerLog{}
	srv := httptest.NewServer(log)
	t.Cleanup(srv.Close)
	// Every host reaches the one test server, so the URL's host alone decides.
	toServer := func(string) calendar.DialFunc {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
	}
	accepted := func(host string) bool { return host == "mail.example.com" }
	svc := calendar.NewService(toServer, calendar.WithClientAddressTo(accepted))
	visitor := proxyproto.WithClient(context.Background(), netip.MustParseAddr("192.0.2.7"))

	for _, tc := range []struct {
		name string
		ctx  context.Context
		url  string
		want string // X-Forwarded-For, "" for none
	}{
		{name: "accepting host with a visitor", ctx: visitor, url: "http://mail.example.com/dav/", want: "192.0.2.7"},
		{name: "other host with a visitor", ctx: visitor, url: "http://calendar.example.net/dav/"},
		{name: "accepting host without a visitor", ctx: context.Background(), url: "http://mail.example.com/dav/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(log.all())
			// The server has no calendars, so opening fails; only what it was asked matters.
			if _, err := svc.Open(tc.ctx, calendar.Account{ID: tc.name, URL: tc.url, Username: "alice@example.com", Password: "secret"}); err == nil {
				t.Fatal("Open found calendars on a server with none")
			}
			got := log.all()[before:]
			if len(got) == 0 {
				t.Fatal("no request reached the server")
			}
			for _, h := range got {
				if ua := h.Get("User-Agent"); ua != version.UserAgent() {
					t.Errorf("User-Agent = %q, want %q", ua, version.UserAgent())
				}
				if xff := h.Values("X-Forwarded-For"); tc.want == "" && len(xff) != 0 {
					t.Errorf("X-Forwarded-For = %q, want none", xff)
				} else if tc.want != "" && (len(xff) != 1 || xff[0] != tc.want) {
					t.Errorf("X-Forwarded-For = %q, want %q", xff, tc.want)
				}
			}
		})
	}
}

// Without the setting no host learns the visitor's address, and the webmail is still named.
func TestClientAddressOffByDefault(t *testing.T) {
	log := &headerLog{}
	srv := httptest.NewServer(log)
	t.Cleanup(srv.Close)
	visitor := proxyproto.WithClient(context.Background(), netip.MustParseAddr("2001:db8::7"))
	if _, err := calendar.NewService(nil).Open(visitor, calendar.Account{ID: "a", URL: srv.URL + "/dav/", Username: "alice@example.com", Password: "secret"}); err == nil {
		t.Fatal("Open found calendars on a server with none")
	}
	for _, h := range log.all() {
		if xff := h.Values("X-Forwarded-For"); len(xff) != 0 {
			t.Errorf("X-Forwarded-For = %q, want none", xff)
		}
		if ua := h.Get("User-Agent"); ua != version.UserAgent() {
			t.Errorf("User-Agent = %q", ua)
		}
	}
	if len(log.all()) == 0 {
		t.Fatal("no request reached the server")
	}
}
