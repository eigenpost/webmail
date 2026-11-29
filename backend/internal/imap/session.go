package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Session represents one authenticated IMAP connection for one user. It
// implements the Engine interface; commands are serialized onto the one
// connection and made cancellable by runCommand.
type Session struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   TLSMode
	Username  string

	secret string

	// Logger receives structured connect/reconnect/degradation/error/
	// cancellation log events for this session. It is
	// optional: a nil Logger falls back to slog.Default() via the logger()
	// helper below, so existing callers constructing &Session{} directly
	// (as many tests in this package do) keep
	// working unchanged. Log calls in this package MUST NOT log s.secret
	// or SessionConfig.Secret — only individual safe fields (Host, Port,
	// AccountID, TLSMode, Username) are logged, never the whole struct.
	Logger *slog.Logger

	// Quirks is what is known about the server, shared with the pool's
	// other sessions to it (conversations.go). Nil: the session keeps its
	// own.
	Quirks *ServerQuirks

	mu   sync.Mutex
	conn *imapclient.Client
	// wire is conn's socket wrapper, which holds the command deadline
	// (awaitLocked arms it for each command).
	wire           *setupConn
	capabilities   map[string]bool
	selectedFolder string
	// selectedUIDValidity is selectedFolder's UIDVALIDITY as its SELECT
	// reported it; 0 when no folder is selected. It is set and cleared
	// together with selectedFolder.
	selectedUIDValidity uint32
	// selectedFlags are the flags selectedFolder's SELECT listed in FLAGS
	// and PERMANENTFLAGS together; set and cleared with selectedFolder.
	selectedFlags []string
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
	// connFailed reports whether the last command failed because the
	// connection failed or the server stopped answering: not a NO/BAD
	// answer, not a cancellation (ConnectionFailed).
	connFailed bool
	// malformed reports whether the last command failed because go-imap
	// could not decode the server's answer (ErrMalformedResponse). The
	// connection is broken then, but the server answered.
	malformed bool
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
	// re-resolves when a SELECT of a cached name fails.
	specialNames map[SpecialFolder]string
	// stall is called when a command makes no progress for a while
	// (OnStall).
	stall stallHook
}

// stallHook is a callback for a command that has made no progress for
// after (OnStall). The zero value does nothing.
type stallHook struct {
	after time.Duration
	fn    func()
}

// OnStall makes the session call fn, on a goroutine of its own, when a
// command has gone after without any progress: no byte received from the
// server and none sent to it. It fires once per silence and again only
// after progress followed by a new silence, and never between commands or
// while IDLE waits for news (an IDLE wait is not a command in flight). The
// pool sets it on the sessions it lends, to probe the server on another
// connection long before the command timeout.
// fn must not block and must not call this session. after <= 0 or fn nil
// turns it off. It takes effect from the next command.
func (s *Session) OnStall(after time.Duration, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stall = stallHook{after: after, fn: fn}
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
		closeClient(s.logger(), s.conn, "imap: connect: close previous connection", "accountID", s.AccountID)
		s.conn = nil
		s.wire = nil
	}
	s.capabilities = nil
	s.selectedFolder = ""
	s.selectedUIDValidity = 0
	s.selectedFlags = nil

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

	// The token comes first: without one there is nothing to sign in with,
	// so no connection is opened. Waiting for it is bounded like the setup,
	// since s.mu is held meanwhile.
	var token string
	if cfg.Token != nil {
		tctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
		t, err := cfg.Token(tctx)
		cancel()
		if err != nil {
			return fmt.Errorf("imap: connect: access token: %w", tokenErr(ctx, err))
		}
		token = t
	}

	// The whole setup (dial, TLS, greeting, STARTTLS, LOGIN, CAPABILITY)
	// must finish by this deadline; s.mu is held throughout, so without it a
	// server that accepts TCP and goes silent would hold this session (and
	// its pool slot) for as long as it liked.
	deadline := time.Now().Add(handshakeTimeout)
	greeting := &greetingRecorder{}
	client, conn, err := dialRecordingGreeting(ctx, deadline, cfg.Dial, cfg.TLSMode, cfg.Host, addr, greeting, s.unilateralHandler())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			s.logger().Info("imap: connect: dial canceled", "accountID", cfg.AccountID, "error", err)
			return fmt.Errorf("imap: connect: %w", ctxErr)
		}
		s.logger().Error("imap: connect: dial failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: %w", &ErrUnavailable{Err: setupErr(err)})
	}

	if err := s.awaitLocked(ctx, client, func(c *imapclient.Client) error {
		if cfg.Token != nil {
			return c.Authenticate(NewXOAuth2Client(cfg.Username, token))
		}
		return c.Login(cfg.Username, cfg.Secret).Wait()
	}); err != nil {
		closeClient(s.logger(), client, "imap: connect: close after failed setup", "accountID", cfg.AccountID)
		if isCtxErr(err) {
			s.logger().Info("imap: connect: login canceled", "accountID", cfg.AccountID, "error", err)
			return fmt.Errorf("imap: connect: login: %w", err)
		}
		s.logger().Error("imap: connect: login failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		// Only the server answering NO means the credentials were rejected;
		// a connection that failed during LOGIN says nothing about them.
		var imapErr *imap.Error
		if !errors.As(err, &imapErr) {
			return fmt.Errorf("imap: connect: login: %w", &ErrUnavailable{Err: conn.explain(err)})
		}
		return fmt.Errorf("imap: connect: login: %w", &ErrReauthRequired{Err: err})
	}

	var capSet imap.CapSet
	if err := s.awaitLocked(ctx, client, func(c *imapclient.Client) error {
		var err error
		capSet, err = c.Capability().Wait()
		return err
	}); err != nil {
		closeClient(s.logger(), client, "imap: connect: close after failed setup", "accountID", cfg.AccountID)
		if isCtxErr(err) {
			s.logger().Info("imap: connect: capability discovery canceled", "accountID", cfg.AccountID, "error", err)
			return fmt.Errorf("imap: connect: capability: %w", err)
		}
		s.logger().Error("imap: connect: capability discovery failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: capability: %w", &ErrUnavailable{Err: conn.explain(err)})
	}

	// Set up: lift the handshake deadline so the connection can idle in
	// the pool. If it already passed, the read loop has failed and the
	// connection is useless.
	if err := conn.endSetup(); err != nil {
		closeClient(s.logger(), client, "imap: connect: close after failed setup", "accountID", cfg.AccountID)
		s.logger().Error("imap: connect: handshake deadline", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return fmt.Errorf("imap: connect: %w", &ErrUnavailable{Err: err})
	}

	caps := make(map[string]bool, len(capSet))
	for c := range capSet {
		caps[string(c)] = true
	}

	s.conn = client
	s.wire = conn
	s.live.Store(client)
	s.capabilities = caps
	s.greeting = greeting.Line()
	s.cfg = cfg
	s.broken = false
	s.connFailed = false
	s.malformed = false
	s.specialNames = nil
	s.lastUsed = time.Now()

	s.logger().Info("imap: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "capabilityCount", len(caps))

	return nil
}

// tokenErr classifies a failure to get an access token: the caller's own
// cancellation stays a context error and a withdrawn grant stays
// *ErrReauthRequired; anything else is the provider out of reach.
func tokenErr(ctx context.Context, err error) error {
	var reauth *ErrReauthRequired
	if errors.As(err, &reauth) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return &ErrUnavailable{Err: err}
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
	s.wire = nil
	s.capabilities = nil
	s.selectedFolder = ""
	s.selectedUIDValidity = 0
	s.selectedFlags = nil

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
// issuing a blocking IMAP command against the current connection: commands
// are serialized onto the single connection via s.mu, and the blocking call
// runs in a goroutine selected against ctx.Done(), closing the connection to
// unblock a stuck command on cancellation and reconnecting lazily on the
// next call.
//
// fn is called with the live *imapclient.Client and should perform exactly
// one blocking round trip (e.g. `return c.List(...).Wait()`); its error is
// returned as-is on normal completion so callers can wrap it in the
// Err*-sentinel taxonomy as appropriate for the specific command. Every
// command goes through this method rather than touching s.conn directly.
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
	if s.malformed {
		s.logger().Info("imap: unreadable response; dropping the connection", "accountID", s.AccountID, "host", s.Host, "error", err)
		return &ErrMalformedResponse{Err: err}
	}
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
//
// On an established connection (client is s.conn) the command runs under
// the command deadline: if the server sends nothing for commandTimeout,
// the read fails, go-imap's read loop closes the connection, and the
// result is ErrUnavailable wrapping errCommandTimeout. Connection setup
// (LOGIN, CAPABILITY, before client becomes s.conn) is bounded by the
// handshake deadline instead.
func (s *Session) awaitLocked(ctx context.Context, client *imapclient.Client, fn func(*imapclient.Client) error) error {
	wire := s.wireFor(client)
	if err := wire.arm(s.stall); err != nil {
		return &ErrUnavailable{Err: err}
	}
	defer s.disarm(wire)

	done := make(chan error, 1)
	go func() {
		done <- fn(client)
	}()

	select {
	case err := <-done:
		if err != nil && wire.timedOut() {
			return s.commandTimedOut(client, err)
		}
		return err
	case <-ctx.Done():
		s.logger().Info("imap: command canceled; closing connection to unblock", "accountID", s.AccountID, "error", ctx.Err())
		closeClient(s.logger(), client, "imap: close after cancel", "accountID", s.AccountID)
		if s.conn == client {
			s.conn = nil
		}
		return ctx.Err()
	}
}

// wireFor returns the socket wrapper of client if it is the session's
// current connection, else nil. Callers must hold s.mu.
func (s *Session) wireFor(client *imapclient.Client) *setupConn {
	if client != nil && client == s.conn {
		return s.wire
	}
	return nil
}

// disarm lifts the command deadline after a command. A failure only means
// the socket is already closed or failing, which the command's own result
// and Usable report; it is logged, not returned.
func (s *Session) disarm(wire *setupConn) {
	if err := wire.disarm(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.logger().Debug("imap: lift command deadline", "accountID", s.AccountID, "error", err)
	}
}

// commandTimedOut handles a command that failed because the server sent
// nothing for commandTimeout: go-imap's read loop has already closed the
// connection, so it is closed here too (a no-op then) and err is reported
// as ErrUnavailable. noteResultLocked then marks the session broken.
func (s *Session) commandTimedOut(client *imapclient.Client, err error) error {
	s.logger().Warn("imap: server stopped answering; dropping the connection", "accountID", s.AccountID, "host", s.Host, "timeout", commandTimeout, "error", err)
	closeClient(s.logger(), client, "imap: close after command timeout", "accountID", s.AccountID)
	return &ErrUnavailable{Err: fmt.Errorf("%w: %w", errCommandTimeout, err)}
}

// isCtxErr reports whether err is (or wraps) a context cancellation/deadline
// error, distinguishing "the caller gave up waiting" from a genuine IMAP
// protocol-level failure (e.g. auth rejection) so callers can avoid
// misclassifying a cancellation as ErrReauthRequired/ErrUnavailable.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// handshakeTimeout bounds connection setup: dial, TLS, greeting, STARTTLS,
// LOGIN and CAPABILITY together. A variable so
// tests can shorten it.
var handshakeTimeout = 15 * time.Second

// commandTimeout bounds how long a command on an established connection
// may go without the server sending anything, so a silent server can't
// hang a request: it is an inactivity limit, renewed on every read, so a large body
// that keeps arriving is never cut off. IDLE's wait for news is exempt. A
// variable so tests can shorten it; a session takes it when it connects.
var commandTimeout = 30 * time.Second

// errCommandTimeout is reported (inside ErrUnavailable) when a command on
// an established connection got no answer within commandTimeout.
var errCommandTimeout = errors.New("imap: server stopped answering")

// errHandshakeTimeout is reported (inside ErrUnavailable) when connection
// setup did not finish within handshakeTimeout.
var errHandshakeTimeout = errors.New("imap: server did not complete the handshake in time")

// setupErr names a handshake timeout as such; other errors pass through.
func setupErr(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", errHandshakeTimeout, err)
	}
	return err
}

// dialRecordingGreeting connects like imapclient's DialTLS/DialStartTLS/
// DialInsecure, but wraps the connection so greeting sees the first bytes
// the server sends. It only ever sees server-to-client traffic (go-imap
// writes LOGIN before it has read the greeting, so a two-way tap would see
// the client's credentials first). With STARTTLS the greeting arrives in
// plaintext before the upgrade.
//
// Everything it does honours ctx and finishes by deadline: the dial (through
// dial; a plain net.Dialer when nil) and an implicit-TLS handshake under
// dialCtx, the greeting and STARTTLS
// through the returned setupConn, which caps every I/O deadline at
// deadline until endSetup. The caller runs LOGIN and CAPABILITY on the
// returned client with the cap still in force, then calls endSetup.
func dialRecordingGreeting(ctx context.Context, deadline time.Time, dial DialFunc, mode TLSMode, host, addr string, greeting *greetingRecorder, unilateral *imapclient.UnilateralDataHandler) (*imapclient.Client, *setupConn, error) {
	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	switch mode {
	case TLSModeTLS, TLSModeStartTLS, TLSModeNone:
	default:
		return nil, nil, fmt.Errorf("unknown TLS mode %q", mode)
	}
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	opts := &imapclient.Options{UnilateralDataHandler: unilateral}
	raw, err := dial(dialCtx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	if mode == TLSModeTLS {
		// The certificate is checked for host, whatever address dial
		// connected to.
		tc := tls.Client(raw, &tls.Config{ServerName: host, NextProtos: []string{"imap"}})
		if err := tc.HandshakeContext(dialCtx); err != nil {
			closeConnQuietly(raw)
			return nil, nil, err
		}
		raw = tc
	}

	conn := &setupConn{Conn: raw, rec: greeting, idle: commandTimeout}
	if err := conn.startSetup(deadline); err != nil {
		return nil, nil, errors.Join(err, raw.Close())
	}
	if mode != TLSModeStartTLS {
		return imapclient.New(conn, opts), conn, nil
	}

	// NewStartTLS blocks on the greeting and the STARTTLS round trip; the
	// deadline cap bounds it, and closing the socket ends it early when ctx
	// is done. On failure NewStartTLS closes the connection itself.
	stop := context.AfterFunc(ctx, conn.abort)
	opts.TLSConfig = &tls.Config{ServerName: host}
	client, err := imapclient.NewStartTLS(conn, opts)
	stopped := stop()
	if err != nil {
		return nil, nil, conn.explain(err)
	}
	if !stopped {
		// ctx ended just as STARTTLS finished; abort already closed the
		// socket, so the client is unusable.
		closeErr := client.Close()
		if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			return nil, nil, errors.Join(ctx.Err(), closeErr)
		}
		return nil, nil, ctx.Err()
	}
	return client, conn, nil
}

// closeClient closes a client being discarded (failed setup, canceled
// command, replaced connection), logging (not returning) a close failure at
// Debug under msg with attrs: the error that led here, if any, is what the
// caller reports.
func closeClient(log *slog.Logger, client io.Closer, msg string, attrs ...any) {
	if err := client.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Debug(msg, append(attrs[:len(attrs):len(attrs)], "error", err)...)
	}
}

// noteResultLocked records a finished command on conn: the time, and
// whether its error means the connection itself failed. Callers must hold
// s.mu.
func (s *Session) noteResultLocked(conn *imapclient.Client, err error) {
	s.lastUsed = time.Now()
	s.connFailed = false
	s.malformed = false
	if err == nil {
		return
	}
	if isCtxErr(err) || isTransportErr(err) || connClosed(conn) {
		s.broken = true
		s.malformed = s.undecodableLocked(conn, err)
		s.connFailed = !isCtxErr(err) && !s.malformed
	}
}

// undecodableLocked reports whether err, which ended conn, came from a
// response go-imap could not decode rather than from the connection: the
// socket never failed, nobody gave up and nothing timed out. go-imap
// reports a decoding error only as text, so the socket's own record is
// what tells the two apart. Without a socket record for conn it answers
// false, keeping the old reading of a connection failure.
func (s *Session) undecodableLocked(conn *imapclient.Client, err error) bool {
	wire := s.wireFor(conn)
	if wire == nil || isCtxErr(err) || isTransportErr(err) || errors.Is(err, errCommandTimeout) {
		return false
	}
	return !wire.socketFailed() && !wire.timedOut()
}

// ConnectionFailed reports whether the last command failed because the
// connection failed (dropped, refused on reconnect) or the server stopped
// answering, as opposed to the server answering NO or BAD or the caller
// cancelling. The pool uses it to tell a server that went away from every
// other failure.
func (s *Session) ConnectionFailed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connFailed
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
// issues a fresh SELECT and sees every change made since (a pooled
// session may have sat idle while other clients changed the folder).
func (s *Session) ResetSelection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selectedFolder = ""
	s.selectedUIDValidity = 0
	s.selectedFlags = nil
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
		// No accountID: Abort runs without s.mu, and Connect writes it.
		closeClient(s.logger(), c, "imap: abort")
	}
}
