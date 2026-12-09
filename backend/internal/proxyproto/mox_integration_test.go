//go:build integration

package proxyproto_test

// mox installed beside the webmail trusts it as a proxy: these tests sign in to
// the test network's proxied mox through the webmail's own IMAP and CalDAV code
// with a wrong password, and read mox's sign-in history through the client the
// admin app uses, to see whom mox blames: the visitor the request was for, or
// the webmail itself for work no visitor asked for.

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/proxyproto"
)

// Documentation addresses (RFC 5737), never on the test network, so mox can only
// have them from the webmail.
var (
	imapVisitor   = netip.MustParseAddr("198.51.100.7")
	caldavVisitor = netip.MustParseAddr("198.51.100.8")
)

// localDialer dials directly and remembers the address the last connection left
// from: the address mox sees for the webmail itself.
type localDialer struct {
	mu    sync.Mutex
	local netip.Addr
}

func (d *localDialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	ap, err := netip.ParseAddrPort(conn.LocalAddr().String())
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	d.mu.Lock()
	d.local = ap.Addr().Unmap()
	d.mu.Unlock()
	return conn, nil
}

func (d *localDialer) address() netip.Addr {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.local
}

// proxiedMox returns the proxied mox and its administration client.
func proxiedMox(t *testing.T) (*moxtest.Mox, *mailadmin.Mox) {
	t.Helper()
	server := moxtest.Proxied(t)
	admin, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	return server, admin
}

// newAccount makes an account of its own, so its sign-ins are the test's alone,
// and returns its address.
func newAccount(t *testing.T, admin *mailadmin.Mox) string {
	t.Helper()
	ctx := context.Background()
	name := moxtest.Unique("visitor")
	// localserve's one domain.
	address := name + "@localhost"
	if err := admin.AccountAdd(ctx, name, address); err != nil {
		t.Fatalf("add account: %v", err)
	}
	if err := admin.SetPassword(ctx, name, "Right-"+strings.ToLower(rand.Text()[:12])); err != nil {
		t.Fatalf("set password: %v", err)
	}
	t.Cleanup(func() {
		if err := admin.AccountRemove(context.Background(), name); err != nil {
			t.Errorf("remove account: %v", err)
		}
	})
	return address
}

// signedInFrom waits for mox to record a failed sign-in of address over protocol,
// which it writes in the background, and returns the addresses it records them from.
func signedInFrom(t *testing.T, admin *mailadmin.Mox, address, protocol string) []string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		all, err := admin.SignIns(ctx, "", 1000)
		cancel()
		if err != nil {
			t.Fatalf("sign-ins: %v", err)
		}
		var from []string
		for _, s := range all {
			if strings.EqualFold(s.Address, address) && s.Protocol == protocol {
				if s.Result == "ok" {
					t.Errorf("sign-in with a wrong password recorded as ok: %+v", s)
				}
				from = append(from, s.RemoteIP)
			}
		}
		if len(from) > 0 {
			return from
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s sign-in of %s recorded", protocol, address)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// onlyFrom fails unless every recorded address is want.
func onlyFrom(t *testing.T, from []string, want netip.Addr) {
	t.Helper()
	for _, got := range from {
		if got != want.String() {
			t.Errorf("sign-in recorded from %s, want only %s (all: %v)", got, want, from)
		}
	}
}

// The IMAP sign-in the webmail makes for a visitor names the visitor in the PROXY
// header, and mox records the attempt from there; one made with no visitor
// behind it sends LOCAL and is recorded from the webmail's own address.
func TestMoxRecordsIMAPVisitor(t *testing.T) {
	server, admin := proxiedMox(t)
	tests := []struct {
		name    string
		visitor netip.Addr
	}{
		{"visitor", imapVisitor},
		{"background", netip.Addr{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address := newAccount(t, admin)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if tt.visitor.IsValid() {
				ctx = proxyproto.WithClient(ctx, tt.visitor)
			}
			local := &localDialer{}
			s := &imap.Session{}
			err := s.Connect(ctx, imap.SessionConfig{
				AccountID: address, Host: server.Host, Port: server.IMAPPort, TLSMode: imap.TLSModeStartTLS,
				Username: address, Secret: "wrong-password",
				Dial: imap.DialFunc(proxyproto.Dial(local.dial)),
			})
			if err == nil {
				if closeErr := s.Close(ctx); closeErr != nil {
					t.Errorf("close: %v", closeErr)
				}
				t.Fatal("signed in with a wrong password")
			}
			// Unavailable means mox closed the connection or TLS failed: the header was refused, not the password.
			var unavailable *imap.ErrUnavailable
			if errors.As(err, &unavailable) {
				t.Fatalf("connection failed rather than the sign-in: %v", err)
			}
			want := tt.visitor
			if !want.IsValid() {
				want = local.address()
			}
			onlyFrom(t, signedInFrom(t, admin, address, "imap"), want)
		})
	}
}

// A CalDAV request the webmail makes for a visitor carries the visitor in
// X-Forwarded-For to a host that accepts it, and mox records the attempt from
// there; one with no visitor is recorded from the webmail's own address.
func TestMoxRecordsCalDAVVisitor(t *testing.T) {
	server, admin := proxiedMox(t)
	base := server.URL("")
	tests := []struct {
		name    string
		visitor netip.Addr
	}{
		{"visitor", caldavVisitor},
		{"background", netip.Addr{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address := newAccount(t, admin)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if tt.visitor.IsValid() {
				ctx = proxyproto.WithClient(ctx, tt.visitor)
			}
			local := &localDialer{}
			svc := calendar.NewService(
				func(string) calendar.DialFunc { return local.dial },
				calendar.WithWellKnown(func(string) string { return base + "/.well-known/caldav" }),
				calendar.WithClientAddressTo(func(host string) bool { return host == server.Host }),
			)
			account := calendar.Account{ID: address, IMAPHost: server.Host, Username: address, Password: "wrong-password", Address: address}
			if _, err := svc.Open(ctx, account); err == nil {
				t.Fatal("opened the calendars with a wrong password")
			}
			want := tt.visitor
			if !want.IsValid() {
				want = local.address()
			}
			onlyFrom(t, signedInFrom(t, admin, address, "caldav"), want)
		})
	}
}
