package smtp

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// TestConnect_HappyPath proves connect() succeeds against a well-behaved
// fake server: dial, EHLO, and AUTH PLAIN all complete, yielding a live
// *gosmtp.Client the caller can issue further commands against.
func TestConnect_HappyPath(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	client, err := connect(ctx, cfg)
	if err != nil {
		t.Fatalf("connect() error = %v, want nil", err)
	}
	defer client.Close()
}

// TestConnect_ErrorPaths covers the ErrUnavailable (server down) and
// ErrReauthRequired (bad credentials) branches of connect().
func TestConnect_ErrorPaths(t *testing.T) {
	tests := []struct {
		name    string
		addr    func(t *testing.T) string
		wantErr string // "unavailable" or "reauth"
	}{
		{
			name: "server unreachable",
			addr: func(t *testing.T) string {
				t.Helper()
				// Start a fake server, grab its address, then close it
				// immediately so nothing is listening by the time connect
				// dials it.
				srv := newFakeSMTPServer(t)
				addr := srv.Addr()
				srv.Close()
				return addr
			},
			wantErr: "unavailable",
		},
		{
			name: "bad credentials",
			addr: func(t *testing.T) string {
				t.Helper()
				srv := newFakeSMTPServer(t, withRejectAuth())
				t.Cleanup(srv.Close)
				return srv.Addr()
			},
			wantErr: "reauth",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := tt.addr(t)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			cfg := testSMTPConfig(addr)
			_, err := connect(ctx, cfg)
			if err == nil {
				t.Fatalf("connect() error = nil, want an error")
			}

			switch tt.wantErr {
			case "unavailable":
				var target *ErrUnavailable
				if !errors.As(err, &target) {
					t.Fatalf("connect() error = %v, want errors.As match for *ErrUnavailable", err)
				}
			case "reauth":
				var target *ErrReauthRequired
				if !errors.As(err, &target) {
					t.Fatalf("connect() error = %v, want errors.As match for *ErrReauthRequired", err)
				}
			}
		})
	}
}

// TestConnect_CancellationDuringAuth proves that a canceled/timed-out ctx
// during a hung AUTH round trip causes connect() to return promptly with a
// context error, rather than hanging or misclassifying the timeout as
// ErrReauthRequired.
func TestConnect_CancellationDuringAuth(t *testing.T) {
	srv := newFakeSMTPServer(t, withHangCommand("AUTH"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())

	start := time.Now()
	_, err := connect(ctx, cfg)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("connect() error = nil, want a context error")
	}
	if !isCtxErr(err) {
		t.Fatalf("connect() error = %v, want a context cancellation/deadline error", err)
	}

	var reauth *ErrReauthRequired
	if errors.As(err, &reauth) {
		t.Fatalf("connect() error = %v, misclassified cancellation as ErrReauthRequired", err)
	}

	if elapsed > time.Second {
		t.Fatalf("connect() took %v to return after cancellation, want well under 1s", elapsed)
	}
}

// TestConnect_Cancellation_NoGoroutineLeak drives a hung-AUTH cancellation
// scenario and confirms the goroutine count returns to (approximately)
// baseline afterward, guarding against a broken cancellation wrapper
// leaking the goroutine started in awaitCancelable.
func TestConnect_Cancellation_NoGoroutineLeak(t *testing.T) {
	baseline := goroutineCountSettled(t)

	func() {
		srv := newFakeSMTPServer(t, withHangCommand("AUTH"))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, _ = connect(ctx, testSMTPConfig(srv.Addr()))
	}()

	after := goroutineCountSettled(t)

	// Allow a little slack for test-runtime/background noise, but a genuine
	// leak (one goroutine per cancellation left stuck on a closed conn)
	// would show up as a persistent, larger delta than this.
	const slack = 3
	if after > baseline+slack {
		t.Fatalf("goroutine count after cancellation = %d, baseline = %d (delta %d exceeds slack %d): possible goroutine leak",
			after, baseline, after-baseline, slack)
	}
}

// goroutineCountSettled polls runtime.NumGoroutine() briefly to let
// recently-finished background goroutines actually exit (GC/scheduler
// timing) before returning a stable reading, reducing test flakiness.
func goroutineCountSettled(t *testing.T) int {
	t.Helper()

	runtime.Gosched()
	last := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		time.Sleep(10 * time.Millisecond)
		runtime.GC()
		runtime.Gosched()
		current := runtime.NumGoroutine()
		if current == last {
			return current
		}
		last = current
	}
	return last
}

// testSMTPConfig builds an SMTPConfig pointed at addr with plaintext
// (imap.TLSModeNone) transport, matching what fakeSMTPServer speaks
// (AllowInsecureAuth is set so PLAIN AUTH is permitted without TLS).
func testSMTPConfig(addr string) SMTPConfig {
	hostStr, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		// Not host:port shaped (e.g. "127.0.0.1:1" style addresses always
		// are, so this really shouldn't happen); fall back to treating the
		// whole string as host with a clearly-unreachable port.
		return SMTPConfig{
			AccountID: "test-account",
			Host:      addr,
			Port:      1,
			TLSMode:   imap.TLSModeNone,
			Username:  "user",
			Secret:    "pass",
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		port = 1
	}
	return SMTPConfig{
		AccountID: "test-account",
		Host:      hostStr,
		Port:      port,
		TLSMode:   imap.TLSModeNone,
		Username:  "user",
		Secret:    "pass",
	}
}
