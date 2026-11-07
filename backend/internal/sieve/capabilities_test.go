package sieve

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestCapabilities_ReportsGreetingCapabilities proves Capabilities reflects
// the capability set advertised in the ManageSieve greeting (SASL mechanism
// list, SIEVE extension set), mirroring internal/imap.Engine.Capabilities /
// internal/smtp.Sender.Capabilities.
func TestCapabilities_ReportsGreetingCapabilities(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	caps, err := client.Capabilities(ctx, testSieveConfig(srv.Addr()))
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}

	if !caps["SASL"] {
		t.Errorf("Capabilities()[%q] = %v, want true (fake server advertises SASL PLAIN)", "SASL", caps["SASL"])
	}
	if !caps["SIEVE"] {
		t.Errorf("Capabilities()[%q] = %v, want true (fake server advertises a SIEVE extension list)", "SIEVE", caps["SIEVE"])
	}
	if !caps["IMPLEMENTATION"] {
		t.Errorf("Capabilities()[%q] = %v, want true (fake server advertises IMPLEMENTATION)", "IMPLEMENTATION", caps["IMPLEMENTATION"])
	}
}

// TestCapabilities_ErrorPaths proves Capabilities surfaces the same
// connect-time error taxonomy as connect(): ErrUnavailable when the server
// can't be reached, ErrReauthRequired when credentials are rejected, and
// ErrUnsupported when the greeting doesn't indicate ManageSieve support.
func TestCapabilities_ErrorPaths(t *testing.T) {
	t.Run("server unreachable", func(t *testing.T) {
		srv := newFakeSieveServer(t)
		addr := srv.Addr()
		srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		client := &Client{}
		_, err := client.Capabilities(ctx, testSieveConfig(addr))
		if err == nil {
			t.Fatalf("Capabilities() error = nil, want an error")
		}
		var target *ErrUnavailable
		if !errors.As(err, &target) {
			t.Fatalf("Capabilities() error = %v, want errors.As match for *ErrUnavailable", err)
		}
	})

	t.Run("bad credentials", func(t *testing.T) {
		srv := newFakeSieveServer(t, withSieveAuthReject())
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		client := &Client{}
		_, err := client.Capabilities(ctx, testSieveConfig(srv.Addr()))
		if err == nil {
			t.Fatalf("Capabilities() error = nil, want an error")
		}
		var target *ErrReauthRequired
		if !errors.As(err, &target) {
			t.Fatalf("Capabilities() error = %v, want errors.As match for *ErrReauthRequired", err)
		}
	})

	t.Run("no ManageSieve support", func(t *testing.T) {
		srv := newFakeSieveServer(t, withNoManageSieveGreeting())
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		client := &Client{}
		_, err := client.Capabilities(ctx, testSieveConfig(srv.Addr()))
		if err == nil {
			t.Fatalf("Capabilities() error = nil, want an error")
		}
		var target *ErrUnsupported
		if !errors.As(err, &target) {
			t.Fatalf("Capabilities() error = %v, want errors.As match for *ErrUnsupported", err)
		}
	})
}

func TestExtensionsFromGreeting(t *testing.T) {
	ext := extensionsFromData([]string{
		`"IMPLEMENTATION" "Example Sieve"`,
		`"SIEVE" "fileinto vacation date relational"`,
		`"STARTTLS"`,
	})
	if !ext.Has("vacation") || !ext.Has("Date") || !ext.Has("relational") || ext.Has("include") {
		t.Errorf("extensions = %q", ext)
	}
}
