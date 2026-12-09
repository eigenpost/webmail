package sieve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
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

// A master user signing in as another mailbox sends that mailbox as SASL
// PLAIN's authorization identity, and nothing in its place otherwise.
func TestConnect_AuthorizationIdentity(t *testing.T) {
	for _, tc := range []struct {
		authzid, want string
	}{
		{"alice@example.com", "alice@example.com\x00mover\x00testpass"},
		{"", "\x00mover\x00testpass"},
	} {
		srv := newFakeSieveServer(t)
		cfg := testSieveConfig(srv.Addr())
		cfg.Username, cfg.AuthzID = "mover", tc.authzid
		c, _, err := connect(context.Background(), cfg)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
		srv.mu.Lock()
		got := string(srv.plain)
		srv.mu.Unlock()
		if got != tc.want {
			t.Errorf("PLAIN response = %q, want %q", got, tc.want)
		}
		srv.Close()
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

// TestConnect_HostileGreeting: a server-supplied literal
// length or line length beyond the caps makes connect() return an error
// instead of allocating the claimed size (which used to crash the whole
// process with a makeslice panic or a fatal out-of-memory), while a literal
// or line of exactly the allowed size still connects.
func TestConnect_HostileGreeting(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{
			name:    "huge literal length",
			raw:     "\"IMPLEMENTATION\" {99999999999999}\r\n",
			wantErr: true,
		},
		{
			// Above Go's maximum allocation: make() panics with
			// "makeslice: len out of range" on the unfixed client.
			name:    "literal length beyond max allocation",
			raw:     "\"IMPLEMENTATION\" {999999999999999}\r\n",
			wantErr: true,
		},
		{
			name:    "literal length overflowing int64",
			raw:     "\"IMPLEMENTATION\" {999999999999999999999999}\r\n",
			wantErr: true,
		},
		{
			name:    "literal one byte over the cap",
			raw:     fmt.Sprintf("\"IMPLEMENTATION\" {%d+}\r\n%s\r\n", maxLiteralSize+1, strings.Repeat("a", maxLiteralSize+1)),
			wantErr: true,
		},
		{
			name:    "literal of exactly the cap",
			raw:     fmt.Sprintf("\"IMPLEMENTATION\" {%d+}\r\n%s\r\n", maxLiteralSize, strings.Repeat("a", maxLiteralSize)),
			wantErr: false,
		},
		{
			name:    "line one byte over the cap",
			raw:     strings.Repeat("a", maxLineSize+1) + "\r\n",
			wantErr: true,
		},
		{
			name:    "line far over the cap without a newline",
			raw:     strings.Repeat("a", 4*maxLineSize),
			wantErr: true,
		},
		{
			name:    "line of exactly the cap",
			raw:     `"X-PAD" "` + strings.Repeat("a", maxLineSize-len(`"X-PAD" ""`)) + "\"\r\n",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeSieveServer(t, withSieveRawGreeting(tt.raw))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			c, caps, err := connect(ctx, testSieveConfig(srv.Addr()))
			if tt.wantErr {
				if err == nil {
					closeErr := c.Close()
					t.Fatalf("connect() error = nil (close: %v), want an error", closeErr)
				}
				if isCtxErr(err) {
					t.Fatalf("connect() error = %v, want an immediate protocol error, not a timeout", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("connect() error = %v, want nil", err)
			}
			defer c.Close()
			if !caps["SIEVE"] {
				t.Fatalf("connect() caps = %+v, want SIEVE capability present", caps)
			}
		})
	}
}

// TestConnect_SilentServerTimesOut proves a server that accepts TCP and
// never greets cannot hold connect() forever, even with a context that has
// no deadline: the handshake timeout ends it with ErrUnavailable.
func TestConnect_SilentServerTimesOut(t *testing.T) {
	old := connectTimeout
	connectTimeout = 200 * time.Millisecond
	t.Cleanup(func() { connectTimeout = old })

	srv := newFakeSieveServer(t, withSieveSilent())
	defer srv.Close()

	type outcome struct {
		c   *conn
		err error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		c, _, err := connect(context.Background(), testSieveConfig(srv.Addr()))
		done <- outcome{c, err}
	}()

	select {
	case o := <-done:
		if o.err == nil {
			closeErr := o.c.Close()
			t.Fatalf("connect() error = nil (close: %v), want a timeout error", closeErr)
		}
		var target *ErrUnavailable
		if !errors.As(o.err, &target) {
			t.Fatalf("connect() error = %v, want errors.As match for *ErrUnavailable", o.err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("connect() took %v, want about the 200ms handshake timeout", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("connect() still blocked after 5s against a silent server, want it to time out")
	}
}

// TestAwaitConn_RecoversPanic proves a panic inside the I/O goroutine comes
// back to the caller as an error instead of killing the process.
func TestAwaitConn_RecoversPanic(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	c := newConn(client)
	defer c.Close()

	_, err := awaitConn(context.Background(), c, func(*conn) (int, error) {
		panic("boom")
	})
	if err == nil {
		t.Fatalf("awaitConn() error = nil, want the recovered panic as an error")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("awaitConn() error = %v, want it to mention the panic value", err)
	}
}

// TestListScripts_ResponseTooLarge proves a whole response is bounded: a
// server answering LISTSCRIPTS with endless valid data lines (and never a
// status line) makes the command fail with errResponseTooLarge, by line
// count for short lines and by total bytes for long ones, instead of
// growing the client's memory without limit.
func TestListScripts_ResponseTooLarge(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "endless short lines", line: `"script"`},
		{name: "endless long lines", line: `"` + strings.Repeat("a", maxLineSize-2) + `"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeSieveServer(t, withSieveFloodCommand("LISTSCRIPTS", tt.line))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			_, err := (&Client{}).ListScripts(ctx, testSieveConfig(srv.Addr()))
			if !errors.Is(err, errResponseTooLarge) {
				t.Fatalf("ListScripts() error = %v, want errors.Is errResponseTooLarge", err)
			}
		})
	}
}

// TestListScripts_SilentServerTimesOut proves every command after connect
// carries its own I/O deadline: a server that goes silent after the
// greeting and AUTHENTICATE makes LISTSCRIPTS fail with ErrUnavailable
// within commandTimeout, even with a context that has no deadline.
func TestListScripts_SilentServerTimesOut(t *testing.T) {
	old := commandTimeout
	commandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })

	srv := newFakeSieveServer(t, withSieveHangCommand("LISTSCRIPTS"))
	defer srv.Close()

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := (&Client{}).ListScripts(context.Background(), testSieveConfig(srv.Addr()))
		done <- err
	}()

	select {
	case err := <-done:
		var target *ErrUnavailable
		if !errors.As(err, &target) {
			t.Fatalf("ListScripts() error = %v, want errors.As match for *ErrUnavailable", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("ListScripts() took %v, want about the 200ms command timeout", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("ListScripts() still blocked after 5s against a silent server, want it to time out")
	}
}

// TestGetScript_MaxSizeScriptFits proves the response bounds still admit a
// script of exactly maxLiteralSize bytes.
func TestGetScript_MaxSizeScriptFits(t *testing.T) {
	content := strings.Repeat("a", maxLiteralSize)
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{"big": content}, "big"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := (&Client{}).GetScript(ctx, testSieveConfig(srv.Addr()), "big")
	if err != nil {
		t.Fatalf("GetScript() error = %v, want nil", err)
	}
	if len(got.Content) != maxLiteralSize || !got.Active {
		t.Fatalf("GetScript() = %d bytes, active %v; want %d bytes, active true", len(got.Content), got.Active, maxLiteralSize)
	}
}

// TestResponseCode covers the RFC 5804 §1.3 response code carried into
// ScriptRejected.Code, so the API can tell a missing script (NONEXISTENT,
// 404) from any other refusal (422).
func TestResponseCode(t *testing.T) {
	for line, want := range map[string]string{
		`NO (NONEXISTENT) "There is no script by that name"`: "NONEXISTENT",
		`NO (nonexistent) "lower case"`:                      "NONEXISTENT",
		`NO (QUOTA/MAXSIZE) "Script too large"`:              "QUOTA/MAXSIZE",
		`NO (TAG "a1") "tagged"`:                             "TAG",
		`NO "Syntax error"`:                                  "",
		`NO`:                                                 "",
		`OK`:                                                 "",
		`NO (unterminated`:                                   "",
	} {
		if got := responseCode(line); got != want {
			t.Errorf("responseCode(%q) = %q, want %q", line, got, want)
		}
	}
}

// A config with a token signs in with XOAUTH2, never PLAIN, and a token that
// can't be had opens no connection.
func TestConnectWithToken(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()
	cfg := testSieveConfig(srv.Addr())
	cfg.Username, cfg.Secret = "alice@example.org", ""
	cfg.Token = func(context.Context) (string, error) { return "T", nil }
	c, _, err := connect(context.Background(), cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	srv.mu.Lock()
	got := string(srv.plain)
	srv.mu.Unlock()
	if want := "user=alice@example.org\x01auth=Bearer T\x01\x01"; got != want {
		t.Errorf("initial response = %q, want %q", got, want)
	}

	cfg.Token = func(context.Context) (string, error) {
		return "", &ErrReauthRequired{Err: errors.New("session ended")}
	}
	if _, _, err := connect(context.Background(), cfg); !errors.As(err, new(*ErrReauthRequired)) {
		t.Fatalf("withdrawn token: err = %v, want reauth required", err)
	}
	cfg.Token = func(context.Context) (string, error) { return "", errors.New("identity service down") }
	if _, _, err := connect(context.Background(), cfg); !errors.As(err, new(*ErrUnavailable)) {
		t.Fatalf("token unavailable: err = %v, want unavailable", err)
	}
}
