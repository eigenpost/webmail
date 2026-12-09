package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/proxyproto"
	buildversion "github.com/eigenpost/webmail/backend/internal/version"
)

// forwardedLog is a calendar server that keeps each request's X-Forwarded-For and User-Agent.
type forwardedLog struct {
	mu        sync.Mutex
	forwarded [][]string
	agents    []string
}

func (l *forwardedLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.forwarded = append(l.forwarded, r.Header.Values("X-Forwarded-For"))
	l.agents = append(l.agents, r.UserAgent())
	l.mu.Unlock()
	http.Error(w, "no calendars here", http.StatusNotFound)
}

func (l *forwardedLog) seen() ([][]string, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([][]string(nil), l.forwarded...), append([]string(nil), l.agents...)
}

// A calendar server on the host of a proxyProtocol entry learns the visitor from
// X-Forwarded-For over a plain connection (an HTTP server reading a PROXY header first would
// answer nothing usable); a server of an entry without it learns nothing.
func TestCalendarServiceClientAddress(t *testing.T) {
	marked, unmarked := &forwardedLog{}, &forwardedLog{}
	markedSrv, unmarkedSrv := httptest.NewServer(marked), httptest.NewServer(unmarked)
	t.Cleanup(markedSrv.Close)
	t.Cleanup(unmarkedSrv.Close)
	markedPort := markedSrv.Listener.Addr().(*net.TCPAddr).Port
	unmarkedPort := unmarkedSrv.Listener.Addr().(*net.TCPAddr).Port

	cfg, err := config.Parse(fmt.Appendf(nil, `
servers:
  - domains: ["example.com"]
    imap: {host: 127.0.0.1, port: 993, tls: tls}
    smtp: {host: 127.0.0.1, port: 465, tls: tls}
    calendars: {type: caldav, url: "http://127.0.0.1:%d/dav/cal/"}
    proxyProtocol: true
  - domains: ["example.org"]
    imap: {host: localhost, port: 993, tls: tls}
    smtp: {host: localhost, port: 465, tls: tls}
    calendars: {type: caldav, url: "http://localhost:%d/dav/cal/"}
`, markedPort, unmarkedPort))
	if err != nil {
		t.Fatal(err)
	}
	if calendarDialPolicy(cfg, nil)("127.0.0.1") != nil {
		t.Fatal("a proxyProtocol host's calendar connections don't dial plainly")
	}
	guarded := func(ctx context.Context, network, address string) (net.Conn, error) {
		t.Errorf("a configured calendar host went through the guarded dialer: %s", address)
		return nil, net.ErrClosed
	}
	svc := newCalendarService(cfg, guarded)
	visitor := proxyproto.WithClient(context.Background(), netip.MustParseAddr("192.0.2.7"))

	for _, tc := range []struct {
		log  *forwardedLog
		url  string
		want []string
	}{
		{log: marked, url: markedSrv.URL + "/dav/cal/", want: []string{"192.0.2.7"}},
		{log: unmarked, url: fmt.Sprintf("http://localhost:%d/dav/cal/", unmarkedPort)},
	} {
		if _, err := svc.Open(visitor, calendar.Account{ID: tc.url, URL: tc.url, Username: "alice@example.com", Password: "secret"}); err == nil {
			t.Fatalf("%s: Open found calendars on a server with none", tc.url)
		}
		forwarded, agents := tc.log.seen()
		if len(forwarded) == 0 {
			t.Fatalf("%s: no request arrived", tc.url)
		}
		for i := range forwarded {
			if fmt.Sprint(forwarded[i]) != fmt.Sprint(tc.want) {
				t.Errorf("%s: X-Forwarded-For = %q, want %q", tc.url, forwarded[i], tc.want)
			}
			if agents[i] != buildversion.UserAgent() {
				t.Errorf("%s: User-Agent = %q", tc.url, agents[i])
			}
		}
	}
}
