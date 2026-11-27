package imap

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/imap/imaptest"
)

func splitAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split %q: %v", addr, err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatalf("port %q: %v", p, err)
	}
	return host, port
}

func TestProbeReadsGreeting(t *testing.T) {
	cases := []struct {
		name    string
		opts    []imaptest.Option
		wantErr bool
	}{
		{name: "ok greeting", wantErr: false},
		{name: "bye greeting", opts: []imaptest.Option{imaptest.WithGreeting("* BYE not today")}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := imaptest.NewServer(t, tc.opts...)
			defer srv.Close()
			host, port := splitAddr(t, srv.Addr())
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := Probe(ctx, (&net.Dialer{}).DialContext, host, port, TLSModeNone)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Probe err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestProbeSilentServerEndsWithContext(t *testing.T) {
	addr := silentListener(t)
	host, port := splitAddr(t, addr)
	for _, mode := range []TLSMode{TLSModeNone, TLSModeTLS, TLSModeStartTLS} {
		t.Run(string(mode), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			err := Probe(ctx, (&net.Dialer{}).DialContext, host, port, mode)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Probe err = %v, want deadline exceeded", err)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Fatalf("Probe took %v after ctx ended", d)
			}
		})
	}
}

// silentListener accepts connections and never writes to them. Everything
// is closed when the test ends.
func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conns := make(chan net.Conn, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
		<-done
		close(conns)
		for c := range conns {
			if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Errorf("close server side: %v", err)
			}
		}
	})
	return ln.Addr().String()
}

func TestProbeDialError(t *testing.T) {
	refused := errors.New("refused by test")
	dial := func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	err := Probe(context.Background(), dial, "imap.example.com", 993, TLSModeTLS)
	if !errors.Is(err, refused) {
		t.Fatalf("Probe err = %v, want the dial error", err)
	}
	if err := Probe(context.Background(), dial, "imap.example.com", 993, "plain"); err == nil {
		t.Fatal("Probe accepted an unknown TLS mode")
	}
}
