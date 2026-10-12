package imap

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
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

	// cfg is the config of the last successful Connect, kept so
	// runReadCommand can reconnect after a dropped connection (read.go).
	cfg SessionConfig
	// broken is set when a command failed because the connection itself
	// failed (transport error or cancellation), as opposed to a NO/BAD
	// answer. A broken Session must not be reused (Usable).
	broken bool
	// lastUsed is when the last command finished (LastUsed).
	lastUsed time.Time
	// notify, when set (EnableUnilateralNotifications), receives a signal
	// whenever the server reports a change on its own initiative (EXISTS,
	// EXPUNGE, FETCH) -- watching sessions only (idle.go).
	notify chan struct{}
	// live is the current connection, readable without s.mu so Abort can
	// interrupt a command (an IDLE) that holds s.mu.
	live atomic.Pointer[imapclient.Client]
	// specialNames caches EnsureSpecialFolder's result per kind for the life
	// of the connection: folder names only, never mail data. It is not
	// cleared by ResetSelection, only by (re)connecting, and selectDrafts
	// re-resolves when a SELECT of a cached name fails (specs/010 T038).
	specialNames map[SpecialFolder]string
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
	return s.connectLocked(ctx, cfg)
}

// connectLocked is Connect with s.mu already held.
func (s *Session) connectLocked(ctx context.Context, cfg SessionConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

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
	client, err := dialRecordingGreeting(cfg.TLSMode, cfg.Host, addr, greeting, s.unilateralHandler())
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
		// Only the server answering NO means the credentials were rejected;
		// a connection that failed during LOGIN says nothing about them.
		var imapErr *imap.Error
		if !errors.As(err, &imapErr) {
			return fmt.Errorf("imap: connect: login: %w", &ErrUnavailable{Err: err})
		}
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
	s.live.Store(client)
	s.capabilities = caps
	s.greeting = greeting.Line()
	s.cfg = cfg
	s.broken = false
	s.specialNames = nil
	s.lastUsed = time.Now()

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

	conn := s.conn
	err := s.awaitLocked(ctx, conn, func(c *imapclient.Client) error {
		return fn(c)
	})
	s.noteResultLocked(conn, err)
	return err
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
func dialRecordingGreeting(mode TLSMode, host, addr string, greeting *greetingRecorder, unilateral *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	opts := &imapclient.Options{UnilateralDataHandler: unilateral}
	switch mode {
	case TLSModeTLS:
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host, NextProtos: []string{"imap"}})
		if err != nil {
			return nil, err
		}
		return imapclient.New(&greetingConn{Conn: conn, rec: greeting}, opts), nil
	case TLSModeStartTLS:
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		opts.TLSConfig = &tls.Config{ServerName: host}
		return imapclient.NewStartTLS(&greetingConn{Conn: conn, rec: greeting}, opts)
	case TLSModeNone:
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		return imapclient.New(&greetingConn{Conn: conn, rec: greeting}, opts), nil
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

// noteResultLocked records a finished command on conn: the time, and
// whether its error means the connection itself failed. Callers must hold
// s.mu.
func (s *Session) noteResultLocked(conn *imapclient.Client, err error) {
	s.lastUsed = time.Now()
	if err == nil {
		return
	}
	if isCtxErr(err) || isTransportErr(err) || connClosed(conn) {
		s.broken = true
	}
}

// isTransportErr reports whether err came from the connection failing
// (EOF, a closed or reset socket, a network timeout) rather than from the
// server answering NO or BAD.
func isTransportErr(err error) bool {
	if err == nil || isCtxErr(err) {
		return false
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		return false
	}
	var netErr net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) ||
		errors.As(err, &netErr)
}

// connClosed reports whether conn's read loop has stopped. go-imap marks
// the client logged out before it fails the pending commands, so this is
// reliable right after a command returned.
func connClosed(conn *imapclient.Client) bool {
	if conn == nil {
		return true
	}
	if conn.State() == imap.ConnStateLogout {
		return true
	}
	select {
	case <-conn.Closed():
		return true
	default:
		return false
	}
}

// Usable reports whether the Session can serve another request: it is
// connected, no command has failed on a broken connection, and the server
// has not closed the connection.
func (s *Session) Usable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil && !s.broken && !connClosed(s.conn)
}

// ResetSelection forgets the selected folder, so the next folder operation
// issues a fresh SELECT and sees every change made since (specs/010
// research.md §3).
func (s *Session) ResetSelection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selectedFolder = ""
}

// LastUsed returns when the last command finished (or the connect, if no
// command ran since).
func (s *Session) LastUsed() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastUsed
}

// Ping checks the connection with a NOOP.
func (s *Session) Ping(ctx context.Context) error {
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Noop().Wait()
	})
	if err != nil {
		return fmt.Errorf("imap: ping: %w", err)
	}
	return nil
}

// Logout ends the IMAP session politely (LOGOUT) when the connection is
// still usable, then closes it. The connection is closed either way.
func (s *Session) Logout(ctx context.Context) error {
	var err error
	if s.Usable() {
		err = s.runCommand(ctx, func(c *imapclient.Client) error {
			return c.Logout().Wait()
		})
	}
	if cerr := s.Close(ctx); err == nil {
		err = cerr
	}
	return err
}

// Abort closes the connection at once, without waiting for a command in
// progress (an IDLE holds the session for minutes): that command fails and
// the session becomes unusable. For closing watching sessions.
func (s *Session) Abort() {
	if c := s.live.Load(); c != nil {
		_ = c.Close()
	}
}
