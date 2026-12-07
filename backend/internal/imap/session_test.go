package imap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// TestSession_ConnectCloseCapabilities_HappyPath proves the full
// Connect -> Capabilities -> Close -> Close lifecycle against a well-behaved
// fake server: Connect succeeds, Capabilities reports what the server
// advertised via CAPABILITY, and Close is idempotent (safe to call twice).
func TestSession_ConnectCloseCapabilities_HappyPath(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSessionConfig(srv.Addr())
	if err := s.Connect(ctx, cfg); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}

	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if caps == nil {
		t.Fatalf("Capabilities() = nil map, want non-nil")
	}

	// The fake server advertises: "* CAPABILITY IMAP4rev1 AUTH=PLAIN IDLE
	// UIDPLUS MOVE" (see fake_server_test.go's CAPABILITY handler).
	wantCaps := []string{"IMAP4REV1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE"}
	for _, want := range wantCaps {
		found := false
		for got := range caps {
			if strings.EqualFold(got, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Capabilities() = %v, missing expected capability %q", caps, want)
		}
	}

	if err := s.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v, want nil", err)
	}

	// A second Close() must be safe: no error, no panic.
	if err := s.Close(ctx); err != nil {
		t.Fatalf("second Close() error = %v, want nil", err)
	}
}

// TestSession_Connect_ErrorPaths covers the ErrUnavailable (server
// unreachable) and ErrReauthRequired (bad credentials) branches of Connect.
func TestSession_Connect_ErrorPaths(t *testing.T) {
	t.Parallel()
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
				// immediately so nothing is listening by the time Connect
				// dials it.
				srv := newFakeIMAPServer(t)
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
				srv := newFakeIMAPServer(t, withRejectLogin())
				t.Cleanup(srv.Close)
				return srv.Addr()
			},
			wantErr: "reauth",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := tt.addr(t)

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			cfg := testSessionConfig(addr)
			err := s.Connect(ctx, cfg)
			if err == nil {
				t.Fatalf("Connect() error = nil, want an error")
			}

			switch tt.wantErr {
			case "unavailable":
				var target *ErrUnavailable
				if !errors.As(err, &target) {
					t.Fatalf("Connect() error = %v, want errors.As match for *ErrUnavailable", err)
				}
			case "reauth":
				var target *ErrReauthRequired
				if !errors.As(err, &target) {
					t.Fatalf("Connect() error = %v, want errors.As match for *ErrReauthRequired", err)
				}
			}
		})
	}
}

// TestSession_Connect_CancellationDuringLogin proves that a canceled/
// timed-out ctx during a hung LOGIN round trip causes Connect to return
// promptly with a context error, rather than hanging or misclassifying the
// timeout as ErrReauthRequired.
func TestSession_Connect_CancellationDuringLogin(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withHangCommand("LOGIN"))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	cfg := testSessionConfig(srv.Addr())

	start := time.Now()
	err := s.Connect(ctx, cfg)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("Connect() error = nil, want a context error")
	}
	if !isCtxErr(err) {
		t.Fatalf("Connect() error = %v, want a context cancellation/deadline error", err)
	}

	var reauth *ErrReauthRequired
	if errors.As(err, &reauth) {
		t.Fatalf("Connect() error = %v, misclassified cancellation as ErrReauthRequired", err)
	}

	if elapsed > time.Second {
		t.Fatalf("Connect() took %v to return after cancellation, want well under 1s", elapsed)
	}
}

// TestSession_RunCommand_CancellationInFlight exercises runCommand directly
// (this test file is in package imap, so the unexported method is
// reachable) against a server that hangs on NOOP, proving an in-flight
// command unblocks promptly on ctx cancellation/timeout.
func TestSession_RunCommand_CancellationInFlight(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withHangCommand("NOOP"))
	defer srv.Close()

	s := &Session{}
	connectCtx, connectCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer connectCancel()

	cfg := testSessionConfig(srv.Addr())
	if err := s.Connect(connectCtx, cfg); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	cmdCtx, cmdCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cmdCancel()

	start := time.Now()
	err := s.runCommand(cmdCtx, func(c *imapclient.Client) error {
		return c.Noop().Wait()
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("runCommand() error = nil, want a context error")
	}
	if !isCtxErr(err) {
		t.Fatalf("runCommand() error = %v, want a context cancellation/deadline error", err)
	}
	if elapsed > time.Second {
		t.Fatalf("runCommand() took %v to return after cancellation, want well under 1s", elapsed)
	}
}

// TestSession_Cancellation_NoGoroutineLeak drives several cancellation
// scenarios and confirms the goroutine count returns to (approximately)
// baseline afterward, guarding against a broken cancellation wrapper
// leaking the goroutine started in awaitLocked.
func TestSession_Cancellation_NoGoroutineLeak(t *testing.T) {
	baseline := goroutineCountSettled(t)

	func() {
		srv := newFakeIMAPServer(t, withHangCommand("LOGIN"))
		defer srv.Close()

		s := &Session{}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_ = s.Connect(ctx, testSessionConfig(srv.Addr()))
	}()

	func() {
		srv := newFakeIMAPServer(t, withHangCommand("NOOP"))
		defer srv.Close()

		s := &Session{}
		connectCtx, connectCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer connectCancel()
		if err := s.Connect(connectCtx, testSessionConfig(srv.Addr())); err != nil {
			t.Fatalf("Connect() error = %v, want nil", err)
		}
		defer s.Close(context.Background())

		cmdCtx, cmdCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cmdCancel()
		_ = s.runCommand(cmdCtx, func(c *imapclient.Client) error {
			return c.Noop().Wait()
		})
	}()

	after := goroutineCountSettled(t)

	// Allow a little slack for test-runtime/background noise, but a genuine
	// leak (one goroutine per cancellation left stuck on a closed conn)
	// would show up as a persistent, larger delta than this.
	const slack = 3
	if after > baseline+slack {
		t.Fatalf("goroutine count after cancellations = %d, baseline = %d (delta %d exceeds slack %d): possible goroutine leak",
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

// testSessionConfig builds a SessionConfig pointed at addr with plaintext
// (TLSModeNone) transport, matching what fakeIMAPServer speaks.
func testSessionConfig(addr string) SessionConfig {
	hostStr, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		// Not host:port shaped (e.g. "127.0.0.1:1" style addresses always
		// are, so this really shouldn't happen); fall back to treating the
		// whole string as host with a clearly-unreachable port.
		return SessionConfig{
			AccountID: "test-account",
			Host:      addr,
			Port:      1,
			TLSMode:   TLSModeNone,
			Username:  "user",
			Secret:    "pass",
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		port = 1
	}
	return SessionConfig{
		AccountID: "test-account",
		Host:      hostStr,
		Port:      port,
		TLSMode:   TLSModeNone,
		Username:  "user",
		Secret:    "pass",
	}
}

func TestGreetingRecorder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{name: "greeting split across writes", writes: []string{"* OK IMAP4rev1 Server Green", "Mail v2.1.0 ready\r\n", "a1 LOGIN user secret\r\n"}, want: "* OK IMAP4rev1 Server GreenMail v2.1.0 ready"},
		{name: "never keeps what follows the greeting", writes: []string{"* OK ready\r\na1 LOGIN user secret\r\n"}, want: "* OK ready"},
		{name: "first line not a server response", writes: []string{"a1 LOGIN user secret\r\n"}, want: ""},
		{name: "no line ending yet", writes: []string{"* OK partial"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &greetingRecorder{}
			for _, w := range tt.writes {
				g.Write([]byte(w))
			}
			if got := g.Line(); got != tt.want {
				t.Fatalf("Line() = %q, want %q", got, tt.want)
			}
			if strings.Contains(string(g.buf), "secret") {
				t.Fatal("recorder retained bytes after the greeting")
			}
		})
	}
}

// TestListMessages_PreviewFetchIsByteLimitedExceptOnGreenmail: previews
// fetch only snippetByteBudget bytes of each body, except on Greenmail,
// whose malformed partial-fetch response would fail the whole FETCH.
func TestListMessages_PreviewFetchIsByteLimitedExceptOnGreenmail(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		opts        []fakeServerOption
		wantPartial bool
	}{
		{name: "regular server", wantPartial: true},
		{name: "greenmail", opts: []fakeServerOption{withGreeting("* OK IMAP4rev1 Server GreenMail v2.1.0 ready")}, wantPartial: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]fakeServerOption{withFolders([]fakeFolder{{
				Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 1,
				Messages: []fakeMessage{{UID: 1, Subject: "s", Body: "Subject: s\r\n\r\nhello"}},
			}})}, tt.opts...)
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			if _, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10}); err != nil {
				t.Fatalf("ListMessages() error = %v", err)
			}
			partial := false
			for _, l := range srv.Lines() {
				if strings.Contains(l, "FETCH") && strings.Contains(l, fmt.Sprintf("<0.%d>", snippetByteBudget)) {
					partial = true
				}
			}
			if partial != tt.wantPartial {
				t.Fatalf("byte-limited preview fetch = %v, want %v; commands: %v", partial, tt.wantPartial, srv.Lines())
			}
		})
	}
}

// silentServer accepts TCP connections and then never answers a command:
// with greeting set it sends that one line first (so a STARTTLS client gets
// as far as asking for STARTTLS), otherwise it sends nothing at all. It
// reads and discards whatever the client writes. Every accepted connection
// is closed when the test ends.
func silentServer(t *testing.T, greeting string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			go func() {
				if greeting != "" {
					if _, err := c.Write([]byte(greeting + "\r\n")); err != nil {
						return
					}
				}
				// Read until the client goes away; never answer.
				if _, err := io.Copy(io.Discard, c); err != nil {
					return
				}
			}()
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
		<-done
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Errorf("close conn: %v", err)
			}
		}
	})
	return ln.Addr().String()
}

// shortenHandshakeTimeout sets handshakeTimeout to d for the rest of the
// test. Tests using it must not run in parallel.
func shortenHandshakeTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := handshakeTimeout
	handshakeTimeout = d
	t.Cleanup(func() { handshakeTimeout = old })
}

// connectWithin runs Connect and fails the test if it has not returned
// within limit, so a hang shows up as a failure rather than a stuck test.
func connectWithin(ctx context.Context, t *testing.T, s *Session, cfg SessionConfig, limit time.Duration) (time.Duration, error) {
	t.Helper()
	type result struct {
		err     error
		elapsed time.Duration
	}
	ch := make(chan result, 1)
	start := time.Now()
	go func() {
		err := s.Connect(ctx, cfg)
		ch <- result{err, time.Since(start)}
	}()
	select {
	case r := <-ch:
		return r.elapsed, r.err
	case <-time.After(limit):
		t.Fatalf("Connect() still blocked after %v", limit)
		return 0, nil
	}
}

// TestSession_Connect_SilentServerTimesOut: a server that
// accepts TCP and then goes silent (no greeting, or no answer to STARTTLS,
// or no TLS handshake) must fail Connect with ErrUnavailable once the
// handshake deadline passes, even when ctx has no deadline of its own.
func TestSession_Connect_SilentServerTimesOut(t *testing.T) {
	shortenHandshakeTimeout(t, 200*time.Millisecond)

	tests := []struct {
		name     string
		greeting string
		mode     TLSMode
	}{
		{name: "no greeting, plaintext", mode: TLSModeNone},
		{name: "no greeting, implicit TLS", mode: TLSModeTLS},
		{name: "no greeting, STARTTLS", mode: TLSModeStartTLS},
		{name: "no answer to STARTTLS", greeting: "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready", mode: TLSModeStartTLS},
		{name: "no answer to LOGIN", greeting: "* OK [CAPABILITY IMAP4rev1] ready", mode: TLSModeNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testSessionConfig(silentServer(t, tt.greeting))
			cfg.TLSMode = tt.mode

			s := &Session{}
			elapsed, err := connectWithin(context.Background(), t, s, cfg, 3*time.Second)
			var unavailable *ErrUnavailable
			if !errors.As(err, &unavailable) {
				t.Fatalf("Connect() error = %v, want *ErrUnavailable", err)
			}
			if elapsed > time.Second {
				t.Fatalf("Connect() took %v, want about the 200ms handshake deadline", elapsed)
			}
			if s.Usable() {
				t.Fatalf("Usable() = true after a failed connect")
			}
		})
	}
}

// TestSession_Connect_CtxEndsSilentStartTLS: with the default (long)
// handshake deadline, cancelling ctx while the server sits on STARTTLS ends
// Connect at once with the context's error.
func TestSession_Connect_CtxEndsSilentStartTLS(t *testing.T) {
	t.Parallel()
	cfg := testSessionConfig(silentServer(t, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready"))
	cfg.TLSMode = TLSModeStartTLS

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	s := &Session{}
	elapsed, err := connectWithin(ctx, t, s, cfg, 3*time.Second)
	if !isCtxErr(err) {
		t.Fatalf("Connect() error = %v, want a context error", err)
	}
	if elapsed > time.Second {
		t.Fatalf("Connect() took %v after ctx expired at 150ms", elapsed)
	}
}

// TestSession_HandshakeDeadlineLiftedAfterConnect: the handshake deadline
// covers only connection setup; an idle connected session outlives it.
func TestSession_HandshakeDeadlineLiftedAfterConnect(t *testing.T) {
	shortenHandshakeTimeout(t, 100*time.Millisecond)
	srv := newFakeIMAPServer(t)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	time.Sleep(300 * time.Millisecond)
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() after the handshake deadline passed: %v", err)
	}
}
