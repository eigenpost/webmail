package sieve

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// sniServer accepts one TLS connection and reports the server name the
// client asked for, then aborts the handshake.
func sniServer(t *testing.T) (addr string, sni <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ch := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() {
			if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Logf("close: %v", err)
			}
		}()
		srv := tls.Server(c, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			ch <- h.ServerName
			return nil, errors.New("test server: handshake stopped")
		}})
		if err := srv.Handshake(); err == nil {
			t.Error("test server: handshake unexpectedly succeeded")
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Logf("close listener: %v", err)
		}
		<-done
	})
	return ln.Addr().String(), ch
}

// redirectDial connects to target whatever address it is asked for, and
// records what it was asked.
type redirectDial struct {
	target string
	mu     sync.Mutex
	asked  []string
}

func (d *redirectDial) dial(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.asked = append(d.asked, address)
	d.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, d.target)
}

func (d *redirectDial) dialed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.asked...)
}

// checkDialAndServerName runs connect with a config naming
// mail.example.com:993 and the redirecting dialer: the dialer must be used,
// and implicit TLS must ask for (and verify) mail.example.com, not the IP it
// actually reached.
func checkDialAndServerName(t *testing.T, connect func(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) error) {
	t.Helper()
	addr, sni := sniServer(t)
	d := &redirectDial{target: addr}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := connect(ctx, d.dial); err == nil {
		t.Fatal("connect succeeded against a server that stops the handshake")
	}
	if got := d.dialed(); len(got) != 1 || got[0] != "mail.example.com:993" {
		t.Fatalf("dialer asked for %v, want mail.example.com:993 once", got)
	}
	select {
	case name := <-sni:
		if name != "mail.example.com" {
			t.Fatalf("TLS server name = %q, want mail.example.com", name)
		}
	case <-ctx.Done():
		t.Fatal("no TLS handshake reached the server")
	}
}

func TestConnect_UsesDialAndVerifiesHostName(t *testing.T) {
	checkDialAndServerName(t, func(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) error {
		_, err := (&Client{}).Capabilities(ctx, SieveConfig{
			Host: "mail.example.com", Port: 993, TLSMode: imap.TLSModeTLS,
			Username: "alice@example.com", Secret: "hunter2", Dial: dial,
		})
		return err
	})
}
