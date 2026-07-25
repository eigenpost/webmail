package smtp

import (
	"context"
	"errors"
	"testing"
	"time"
)

// This file targets the existing Sender.Capabilities method
// (Client.Capabilities in backend/internal/smtp/send.go, currently a stub
// per S015's task description), which S015 is expected to flesh out in
// backend/internal/smtp/capabilities.go into a real implementation caching
// the ESMTP extension set observed during EHLO, e.g.:
//
//	map[string]bool{"8BITMIME": true, "AUTH": true, ...}
//
// mirroring internal/imap.Engine.Capabilities (per sender.go's doc comment).
// No new exported symbol is introduced by this test file — Capabilities is
// already part of the Sender interface (sender.go) and already has a stub
// method on *Client (send.go) that fails at runtime (not compile time) until
// S015 lands, so this file's assertions are expected to fail via
// t.Fatalf-on-error rather than a build error.

// TestCapabilities_ReportsESMTPExtensions proves that Capabilities reflects
// the extension set the fake server actually advertises in its EHLO
// response (go-smtp's server package advertises 8BITMIME and AUTH by
// default; SMTPUTF8 only when explicitly enabled, which the fake server
// harness does not do).
func TestCapabilities_ReportsESMTPExtensions(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	client := &Client{}

	caps, err := client.Capabilities(ctx, cfg)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}

	if !caps["8BITMIME"] {
		t.Errorf("Capabilities()[%q] = %v, want true (fake server advertises 8BITMIME by default)", "8BITMIME", caps["8BITMIME"])
	}
	if !caps["AUTH"] {
		t.Errorf("Capabilities()[%q] = %v, want true (fake server advertises AUTH PLAIN by default)", "AUTH", caps["AUTH"])
	}
	if caps["SMTPUTF8"] {
		t.Errorf("Capabilities()[%q] = %v, want false/absent (fake server does not enable SMTPUTF8)", "SMTPUTF8", caps["SMTPUTF8"])
	}
}

// TestCapabilities_ErrorPaths proves Capabilities surfaces the same
// connect-time error taxonomy as connect()/Send() rather than a bespoke
// error shape: ErrUnavailable when the server can't be reached, and
// ErrReauthRequired when credentials are rejected mid-connect.
func TestCapabilities_ErrorPaths(t *testing.T) {
	t.Run("server unreachable", func(t *testing.T) {
		srv := newFakeSMTPServer(t)
		addr := srv.Addr()
		srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		client := &Client{}
		_, err := client.Capabilities(ctx, testSMTPConfig(addr))
		if err == nil {
			t.Fatalf("Capabilities() error = nil, want an error")
		}
		var target *ErrUnavailable
		if !errors.As(err, &target) {
			t.Fatalf("Capabilities() error = %v, want errors.As match for *ErrUnavailable", err)
		}
	})

	t.Run("bad credentials", func(t *testing.T) {
		srv := newFakeSMTPServer(t, withRejectAuth())
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		client := &Client{}
		_, err := client.Capabilities(ctx, testSMTPConfig(srv.Addr()))
		if err == nil {
			t.Fatalf("Capabilities() error = nil, want an error")
		}
		var target *ErrReauthRequired
		if !errors.As(err, &target) {
			t.Fatalf("Capabilities() error = %v, want errors.As match for *ErrReauthRequired", err)
		}
	})
}
