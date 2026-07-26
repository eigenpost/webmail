package sieve

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// testSieveConfig returns a SieveConfig pointed at addr ("host:port"),
// TLSModeNone (the fake server speaks plaintext), with fixed test
// credentials.
func testSieveConfig(addr string) SieveConfig {
	host, portStr, err := splitHostPort(addr)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		panic(err)
	}
	return SieveConfig{
		AccountID: "test",
		Host:      host,
		Port:      port,
		TLSMode:   imap.TLSModeNone,
		Username:  "test@example.com",
		Secret:    "testpass",
	}
}

func splitHostPort(addr string) (string, string, error) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return "", "", errors.New("sieve: testSieveConfig: malformed addr " + addr)
	}
	return addr[:i], addr[i+1:], nil
}

// TestConnect_HappyPath proves connect() succeeds against a well-behaved
// fake server: dial, capability greeting, and AUTHENTICATE PLAIN all
// complete, yielding a live *conn plus the parsed capability set.
func TestConnect_HappyPath(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, caps, err := connect(ctx, testSieveConfig(srv.Addr()))
	if err != nil {
		t.Fatalf("connect() error = %v, want nil", err)
	}
	defer c.Close()

	if !caps["SASL"] {
		t.Fatalf("connect() caps = %+v, want SASL capability present", caps)
	}
	if !caps["SIEVE"] {
		t.Fatalf("connect() caps = %+v, want SIEVE capability present", caps)
	}
}

// TestConnect_ErrorPaths covers the ErrUnavailable (server down),
// ErrReauthRequired (bad credentials), and ErrUnsupported (fake server's
// greeting omits ManageSieve support) branches of connect().
func TestConnect_ErrorPaths(t *testing.T) {
	tests := []struct {
		name string
		addr func(t *testing.T) string
		want string // "unavailable", "reauth", or "unsupported"
	}{
		{
			name: "server unreachable",
			addr: func(t *testing.T) string {
				t.Helper()
				srv := newFakeSieveServer(t)
				addr := srv.Addr()
				srv.Close()
				return addr
			},
			want: "unavailable",
		},
		{
			name: "bad credentials",
			addr: func(t *testing.T) string {
				t.Helper()
				srv := newFakeSieveServer(t, withSieveAuthReject())
				t.Cleanup(srv.Close)
				return srv.Addr()
			},
			want: "reauth",
		},
		{
			name: "no ManageSieve support",
			addr: func(t *testing.T) string {
				t.Helper()
				srv := newFakeSieveServer(t, withNoManageSieveGreeting())
				t.Cleanup(srv.Close)
				return srv.Addr()
			},
			want: "unsupported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := tt.addr(t)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			_, _, err := connect(ctx, testSieveConfig(addr))
			if err == nil {
				t.Fatalf("connect() error = nil, want an error")
			}

			switch tt.want {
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
			case "unsupported":
				var target *ErrUnsupported
				if !errors.As(err, &target) {
					t.Fatalf("connect() error = %v, want errors.As match for *ErrUnsupported", err)
				}
			}
		})
	}
}

// TestConnect_CancellationDuringAuth proves that a canceled/timed-out ctx
// during a hung AUTHENTICATE round trip causes connect() to return promptly
// with a context error, rather than hanging or misclassifying the timeout
// as ErrReauthRequired.
func TestConnect_CancellationDuringAuth(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveHangCommand("AUTHENTICATE"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, err := connect(ctx, testSieveConfig(srv.Addr()))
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

// TestConnect_Cancellation_NoGoroutineLeak drives a hung-AUTHENTICATE
// cancellation scenario and confirms the goroutine count returns to
// (approximately) baseline afterward, guarding against a broken
// cancellation wrapper leaking the goroutine started in awaitConn.
func TestConnect_Cancellation_NoGoroutineLeak(t *testing.T) {
	baseline := goroutineCountSettled(t)

	func() {
		srv := newFakeSieveServer(t, withSieveHangCommand("AUTHENTICATE"))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, _, _ = connect(ctx, testSieveConfig(srv.Addr()))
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
