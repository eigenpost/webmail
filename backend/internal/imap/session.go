package imap

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Session represents one authenticated IMAP connection for one user, per
// data-model.md "Session". It implements the connect/close/capability
// discovery portion of the Engine interface (contracts/engine.go.md); the
// command-serialization and cancellation wrapper described in research.md
// §2-3 is layered on top of this in a follow-up change (tasks.md T006).
type Session struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   TLSMode
	Username  string

	secret string

	// Logger receives structured connect/reconnect/degradation/error/
	// cancellation log events for this session (tasks.md T021). It is
	// optional: a nil Logger falls back to slog.Default() via the logger()
	// helper below, so existing callers constructing &Session{} directly
	// (as the pre-T021 test suite does throughout this package) keep
	// working unchanged. Log calls in this package MUST NOT log s.secret
	// or SessionConfig.Secret — only individual safe fields (Host, Port,
	// AccountID, TLSMode, Username) are logged, never the whole struct.
	Logger *slog.Logger

	mu             sync.Mutex
	conn           *imapclient.Client
	capabilities   map[string]bool
	selectedFolder string
	// greeting is the server's untagged greeting line (e.g. "* OK IMAP4rev1
	// Server GreenMail v2.1.0 ready"), used only to work around known
	// server bugs (partialFetchSafe).
	greeting string
}

// logger returns s.Logger, falling back to slog.Default() when unset, so
// every log call site in this package can unconditionally call
// s.logger().Info(...) etc. without a nil check.
func (s *Session) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// Connect establishes (or re-establishes) the IMAP connection and performs
// authentication + capability discovery. It is idempotent: safe to call
// again after a prior failure (or to reconnect) with fresh credentials,
// closing any existing half-open connection first.
func (s *Session) Connect(ctx context.Context, cfg SessionConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Close any existing (possibly half-open) connection before retrying,
	// so Connect is safe to call repeatedly.
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.capabilities = nil
	s.selectedFolder = ""

	wasConnected := s.conn != nil

	s.AccountID = cfg.AccountID
	s.Host = cfg.Host
	s.Port = cfg.Port
	s.TLSMode = cfg.TLSMode
	s.Username = cfg.Username
	s.secret = cfg.Secret

	// Never log cfg.Secret/cfg.Username: only AccountID/Host/Port/TLSMode,
	// individually, never the whole SessionConfig struct.
	logAttrs := []any{"accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "tlsMode", cfg.TLSMode}
	if wasConnected {
		s.logger().Info("imap: reconnecting", logAttrs...)
	} else {
		s.logger().Info("imap: connecting", logAttrs...)
	}

	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))

	switch cfg.TLSMode {
	case TLSModeTLS, TLSModeStartTLS, TLSModeNone:
	default:
		return fmt.Errorf("imap: connect: unknown TLS mode %q", cfg.TLSMode)
	}

	greeting := &greetingRecorder{}
	client, err := dialRecordingGreeting(cfg.TLSMode, cfg.Host, addr, greeting)
	if err != nil {
		s.logger().Error("imap: connect: dial failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: %w", &ErrUnavailable{Err: err})
	}

	if err := s.awaitLocked(ctx, client, func(c *imapclient.Client) error {
		return c.Login(cfg.Username, cfg.Secret).Wait()
	}); err != nil {
		_ = client.Close()
		if isCtxErr(err) {
			s.logger().Info("imap: connect: login canceled", "accountID", cfg.AccountID, "error", err)
			return fmt.Errorf("imap: connect: login: %w", err)
		}
		s.logger().Error("imap: connect: login failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: login: %w", &ErrReauthRequired{Err: err})
	}

	var capSet imap.CapSet
	if err := s.awaitLocked(ctx, client, func(c *imapclient.Client) error {
		var err error
		capSet, err = c.Capability().Wait()
		return err
	}); err != nil {
		_ = client.Close()
		if isCtxErr(err) {
			s.logger().Info("imap: connect: capability discovery canceled", "accountID", cfg.AccountID, "error", err)
			return fmt.Errorf("imap: connect: capability: %w", err)
		}
		s.logger().Error("imap: connect: capability discovery failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: capability: %w", &ErrUnavailable{Err: err})
	}

	caps := make(map[string]bool, len(capSet))
	for c := range capSet {
		caps[string(c)] = true
	}

	s.conn = client
	s.capabilities = caps
	s.greeting = greeting.Line()

	s.logger().Info("imap: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "capabilityCount", len(caps))

	return nil
}

// Close releases the underlying connection. Safe to call on an
// already-closed or never-connected Session.
func (s *Session) Close(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn == nil {
		return nil
	}

	err := s.conn.Close()
	s.conn = nil
	s.capabilities = nil
	s.selectedFolder = ""

	if err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// Capabilities returns the cached capability set from the last successful
// Connect, for API-layer diagnostics / feature-gating decisions.
func (s *Session) Capabilities(ctx context.Context) (map[string]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn == nil || s.capabilities == nil {
		return nil, fmt.Errorf("imap: capabilities: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	// Return a copy so callers can't mutate the cached set.
	caps := make(map[string]bool, len(s.capabilities))
	for k, v := range s.capabilities {
		caps[k] = v
	}
	return caps, nil
}

// runCommand is the cancellation-safe, per-session-serialized wrapper for
// issuing a blocking IMAP command against the current connection, per
// research.md §2 (serialize commands onto the single connection via s.mu)
// and §3 (run the blocking call in a goroutine and select on ctx.Done() vs.
// completion, closing the connection to unblock a stuck command on
// cancellation and reconnecting lazily on the next call).
//
// fn is called with the live *imapclient.Client and should perform exactly
// one blocking round trip (e.g. `return c.List(...).Wait()`); its error is
// returned as-is on normal completion so callers can wrap it in the
// Err*-sentinel taxonomy as appropriate for the specific command. Future
// tasks (T014-T017: ListFolders/ListMessages/FetchBodyPart) issue their IMAP
// commands through this method rather than touching s.conn directly.
func (s *Session) runCommand(ctx context.Context, fn func(*imapclient.Client) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn == nil {
		return fmt.Errorf("imap: command: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	return s.awaitLocked(ctx, s.conn, func(c *imapclient.Client) error {
		return fn(c)
	})
}

// awaitLocked runs fn(client) in a goroutine and blocks until either it
// completes or ctx is done. It must be called with s.mu already held (the
// name mirrors the "Locked" convention for methods requiring the caller to
// hold the mutex). On cancellation it closes client to unblock the in-flight
// blocking call (so the goroutine itself does not leak past this method
// returning) and, if client is the session's current connection, clears
// s.conn so the next call reconnects lazily rather than reusing a closed
// connection.
//
// The done channel is buffered so the goroutine can always send its result
// and exit even if awaitLocked has already returned via the ctx.Done() path.
func (s *Session) awaitLocked(ctx context.Context, client *imapclient.Client, fn func(*imapclient.Client) error) error {
	done := make(chan error, 1)
	go func() {
		done <- fn(client)
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		s.logger().Info("imap: command canceled; closing connection to unblock", "accountID", s.AccountID, "error", ctx.Err())
		_ = client.Close()
		if s.conn == client {
			s.conn = nil
		}
		return ctx.Err()
	}
}

// isCtxErr reports whether err is (or wraps) a context cancellation/deadline
// error, distinguishing "the caller gave up waiting" from a genuine IMAP
// protocol-level failure (e.g. auth rejection) so callers can avoid
// misclassifying a cancellation as ErrReauthRequired/ErrUnavailable.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// dialRecordingGreeting connects like imapclient's DialTLS/DialStartTLS/
// DialInsecure, but wraps the connection so greeting sees the first bytes
// the server sends. It only ever sees server-to-client traffic (go-imap
// writes LOGIN before it has read the greeting, so a two-way tap would see
// the client's credentials first). With STARTTLS the greeting arrives in
// plaintext before the upgrade.
func dialRecordingGreeting(mode TLSMode, host, addr string, greeting *greetingRecorder) (*imapclient.Client, error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	switch mode {
	case TLSModeTLS:
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host, NextProtos: []string{"imap"}})
		if err != nil {
			return nil, err
		}
		return imapclient.New(&greetingConn{Conn: conn, rec: greeting}, nil), nil
	case TLSModeStartTLS:
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		return imapclient.NewStartTLS(&greetingConn{Conn: conn, rec: greeting}, &imapclient.Options{TLSConfig: &tls.Config{ServerName: host}})
	case TLSModeNone:
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		return imapclient.New(&greetingConn{Conn: conn, rec: greeting}, nil), nil
	default:
		return nil, fmt.Errorf("unknown TLS mode %q", mode)
	}
}

// greetingConn feeds the bytes read from the server to rec.
type greetingConn struct {
	net.Conn
	rec *greetingRecorder
}

func (c *greetingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.rec.Write(p[:n])
	}
	return n, err
}

// greetingRecorder keeps the first line the server sends (its greeting),
// if it is an untagged response ("* ..."), and nothing after it.
type greetingRecorder struct {
	mu   sync.Mutex
	buf  []byte
	done bool
}

func (g *greetingRecorder) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return len(p), nil
	}
	if i := bytes.IndexByte(p, '\n'); i >= 0 {
		g.buf = append(g.buf, p[:i]...)
		g.done = true
		if !bytes.HasPrefix(g.buf, []byte("* ")) {
			g.buf = nil
		}
		return len(p), nil
	}
	if len(g.buf)+len(p) > 1024 { // not a sane greeting; stop recording
		g.buf, g.done = nil, true
		return len(p), nil
	}
	g.buf = append(g.buf, p...)
	return len(p), nil
}

// Line returns the recorded greeting, or "" if none was seen.
func (g *greetingRecorder) Line() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.done {
		return ""
	}
	return strings.TrimRight(string(g.buf), "\r")
}
