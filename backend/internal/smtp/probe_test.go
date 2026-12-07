package smtp

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

func probeAddr(t *testing.T, addr string) (string, int) {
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

func TestProbeReadsGreetingAndEHLO(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()
	host, port := probeAddr(t, srv.Addr())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Probe(ctx, (&net.Dialer{}).DialContext, host, port, imap.TLSModeNone); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	// The plaintext fake offers no STARTTLS: a STARTTLS probe must fail.
	if err := Probe(ctx, (&net.Dialer{}).DialContext, host, port, imap.TLSModeStartTLS); err == nil {
		t.Fatal("STARTTLS probe succeeded against a server without STARTTLS")
	}
}

func TestProbeSilentServerEndsWithContext(t *testing.T) {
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
	defer func() {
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
	}()
	host, port := probeAddr(t, ln.Addr().String())
	for _, mode := range []imap.TLSMode{imap.TLSModeNone, imap.TLSModeTLS, imap.TLSModeStartTLS} {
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

func TestProbeDialError(t *testing.T) {
	refused := errors.New("refused by test")
	dial := func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	if err := Probe(context.Background(), dial, "smtp.example.com", 465, imap.TLSModeTLS); !errors.Is(err, refused) {
		t.Fatalf("Probe err = %v, want the dial error", err)
	}
	if err := Probe(context.Background(), dial, "smtp.example.com", 465, "plain"); err == nil {
		t.Fatal("Probe accepted an unknown TLS mode")
	}
}
