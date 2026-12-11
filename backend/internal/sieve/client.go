package sieve

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	sasl "github.com/emersion/go-sasl"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// defaultPort is RFC 5804's registered ManageSieve port, used when
// SieveConfig.Port is left as the zero value.
const defaultPort = 4190

// maxLiteralSize caps a server-supplied {n}/{n+} literal length. The
// claimed length is checked before anything is allocated,
// so a hostile server cannot make the process allocate an arbitrary amount.
// 1 MiB matches the sieve script PUT body cap.
const maxLiteralSize = 1 << 20

// maxLineSize caps one response line (excluding CRLF). Without it a server
// that never sends a newline grows the line buffer without bound.
const maxLineSize = 64 << 10

// connectTimeout bounds the TCP dial and, as a connection deadline, the
// whole connect handshake (greeting, STARTTLS, AUTHENTICATE), so a server
// that accepts TCP and goes silent cannot hold a request open even when the
// caller's ctx has no deadline. A var so tests can shorten it.
var connectTimeout = 15 * time.Second

// commandTimeout bounds each command issued after connect (write plus the
// whole response) as a connection deadline, cleared when the command
// finishes, so a server that goes silent mid-session cannot hold a request
// open even when the caller's ctx has no deadline. A var so tests can
// shorten it.
var commandTimeout = 30 * time.Second

// maxResponseSize and maxResponseLines bound one whole multi-line response
// (all data lines before the status line). 2 MiB leaves room for a
// maxLiteralSize script plus its framing; 10,000 lines is far beyond any
// real LISTSCRIPTS or capability list.
const (
	maxResponseSize  = 2 << 20
	maxResponseLines = 10000
)

// errLineTooLong and errLiteralTooLarge report a response that exceeds
// maxLineSize or maxLiteralSize.
var (
	errLineTooLong      = errors.New("sieve: response line too long")
	errLiteralTooLarge  = errors.New("sieve: literal too large")
	errResponseTooLarge = errors.New("sieve: response too large")
)

// literalRe matches a trailing ManageSieve string-literal marker, e.g.
// `{42+}` (synchronizing literal, always used by this client/server pair
// since neither side needs the non-synchronizing `{42}` round trip) at the
// end of a response line (RFC 5804 §1.3 / RFC 5228 string literal syntax).
var literalRe = regexp.MustCompile(`\{(\d+)\+?\}$`)

// conn is the low-level RFC 5804 line/literal framing layer this package's
// connect/AUTHENTICATE/command logic is built on: a thin
// wrapper over bufio with a bounded line reader plus manual handling of
// ManageSieve's {n+}-prefixed string literals (net/textproto's ReadLine is
// unbounded, so it is not used).
type conn struct {
	nc  net.Conn
	buf *bufio.Reader
	w   *bufio.Writer
	// broken is set once a command failed for want of an answer, or the server said BYE: the
	// connection can't carry another command. Atomic, since a canceled command's reader may
	// still be running when the caller looks.
	broken atomic.Bool
}

// newConn wraps an established net.Conn (already dialed, TLS negotiated as
// applicable) in ManageSieve line/literal framing.
func newConn(nc net.Conn) *conn {
	return &conn{
		nc:  nc,
		buf: bufio.NewReader(nc),
		w:   bufio.NewWriter(nc),
	}
}

// Close closes the underlying network connection.
func (c *conn) Close() error {
	return c.nc.Close()
}

// closeConn closes c on a teardown or already-failing path, logging (not
// returning) a close failure at Debug: the error that led here, if any, is
// what the caller reports. A connection already closed (awaitConn closes it
// on cancellation) is not worth a log line.
func closeConn(log *slog.Logger, c *conn, msg string, attrs ...any) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Debug(msg, append(attrs[:len(attrs):len(attrs)], "error", err)...)
	}
}

// rebind re-wraps c's framing around a new net.Conn (used after a STARTTLS
// upgrade swaps the underlying transport in place).
func (c *conn) rebind(nc net.Conn) {
	c.nc = nc
	c.buf = bufio.NewReader(nc)
	c.w = bufio.NewWriter(nc)
}

// writeLine writes s terminated by CRLF and flushes immediately (every
// ManageSieve command is a single line, or a line followed by an inline
// literal that the caller has already appended to s).
func (c *conn) writeLine(s string) error {
	if _, err := c.w.WriteString(s); err != nil {
		return err
	}
	if _, err := c.w.WriteString("\r\n"); err != nil {
		return err
	}
	return c.w.Flush()
}

// readRawLine reads one LF- or CRLF-terminated line and returns it without
// the terminator. A line longer than maxLineSize is an error; at most
// maxLineSize plus one buffer's worth of bytes is held while detecting that.
func (c *conn) readRawLine() (string, error) {
	var line []byte
	for {
		chunk, err := c.buf.ReadSlice('\n')
		if len(line)+len(chunk) > maxLineSize+2 {
			return "", errLineTooLong
		}
		line = append(line, chunk...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return "", err
	}
	line = line[:len(line)-1]
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	if len(line) > maxLineSize {
		return "", errLineTooLong
	}
	return string(line), nil
}

// readLine reads one CRLF-terminated line, resolving a trailing {n+}/{n}
// literal marker (if present) into its literal byte content appended in
// place of the marker. Sieve script text and capability/response strings
// are always textual in this package's usage, so literal content is decoded
// as-is (UTF-8/ASCII) rather than treated as opaque binary.
func (c *conn) readLine() (string, error) {
	line, err := c.readRawLine()
	if err != nil {
		return "", err
	}
	if m := literalRe.FindStringSubmatch(line); m != nil {
		// Check the claimed length before allocating anything.
		n, convErr := strconv.ParseInt(m[1], 10, 64)
		if convErr != nil {
			return "", fmt.Errorf("%w: malformed length %q: %w", errLiteralTooLarge, m[1], convErr)
		}
		if n > maxLiteralSize {
			return "", fmt.Errorf("%w: %d bytes exceeds %d", errLiteralTooLarge, n, maxLiteralSize)
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(c.buf, data); err != nil {
			return "", err
		}
		// Consume the CRLF terminating the literal payload.
		if _, err := c.readRawLine(); err != nil {
			return "", err
		}
		prefix := line[:len(line)-len(m[0])]
		return prefix + string(data), nil
	}
	return line, nil
}

// response is a parsed ManageSieve command response: zero or more data
// lines (capabilities, LISTSCRIPTS entries, GETSCRIPT content, ...)
// followed by a terminating OK/NO/BYE status line (RFC 5804 §1.3).
type response struct {
	Status string   // "OK", "NO", or "BYE"
	Code   string   // response code, upper-cased (e.g. "NONEXISTENT"), if any
	Human  string   // human-readable text from the status line, if any
	Data   []string // data lines preceding the status line
}

// readResponse reads lines until a terminating OK/NO/BYE status line is
// found, collecting every preceding line into Data. Used for the capability
// greeting and any command whose entire exchange is server-line(s) then a
// single status line (LISTSCRIPTS, GETSCRIPT, PUTSCRIPT, DELETESCRIPT,
// SETACTIVE); AUTHENTICATE's interactive challenge/response exchange reads
// lines directly instead, since a mid-exchange challenge is deliberately not
// a status line (see authenticate below).
//
// The data collected is bounded by maxResponseLines and maxResponseSize;
// exceeding either is an error wrapping errResponseTooLarge.
func (c *conn) readResponse() (*response, error) {
	var data []string
	total := 0
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		status, human, ok := parseStatusLine(line)
		if ok {
			if status == "BYE" {
				c.broken.Store(true)
			}
			return &response{Status: status, Code: responseCode(line), Human: human, Data: data}, nil
		}
		total += len(line)
		if len(data) >= maxResponseLines {
			return nil, fmt.Errorf("%w: more than %d lines", errResponseTooLarge, maxResponseLines)
		}
		if total > maxResponseSize {
			return nil, fmt.Errorf("%w: more than %d bytes", errResponseTooLarge, maxResponseSize)
		}
		data = append(data, line)
	}
}

// parseStatusLine reports whether line is a terminating OK/NO/BYE status
// line and, if so, extracts its optional human-readable text, stripping an
// optional response-code parenthetical (e.g. `NO (SASL) "reason"`).
func parseStatusLine(line string) (status, human string, ok bool) {
	upper := strings.ToUpper(strings.TrimSpace(line))
	for _, s := range []string{"OK", "NO", "BYE"} {
		if upper == s {
			return s, "", true
		}
		if strings.HasPrefix(upper, s+" ") {
			rest := strings.TrimSpace(line[len(s):])
			for strings.HasPrefix(rest, "(") {
				idx := strings.Index(rest, ")")
				if idx < 0 {
					break
				}
				rest = strings.TrimSpace(rest[idx+1:])
			}
			return s, unquote(rest), true
		}
	}
	return "", "", false
}

// responseCode returns the response code of status line line, upper-cased
// and without arguments (RFC 5804 §1.3: `NO (NONEXISTENT) "..."` gives
// "NONEXISTENT"), or "" when it has none.
func responseCode(line string) string {
	rest := strings.TrimSpace(line)
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		rest = strings.TrimSpace(rest[i+1:])
	} else {
		return ""
	}
	if !strings.HasPrefix(rest, "(") {
		return ""
	}
	end := strings.IndexAny(rest, " )")
	if end < 0 {
		return ""
	}
	return strings.ToUpper(rest[1:end])
}

// unquote strips a single layer of surrounding double quotes, if present.
func unquote(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		return s[1 : len(s)-1]
	}
	return s
}

// quoteString renders s as a ManageSieve quoted string.
func quoteString(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// firstToken extracts the first quoted-string token from a data line (e.g.
// `"SASL" "PLAIN LOGIN"` -> `SASL`), or "" if line doesn't start with one.
func firstToken(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, `"`) {
		return ""
	}
	rest := line[1:]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// capsFromData parses ManageSieve capability/greeting data lines (RFC 5804
// §1.7 — each a quoted capability name, optionally followed by a quoted or
// literal value) into a name -> present map, keyed by the capability name
// exactly as advertised.
func capsFromData(lines []string) map[string]bool {
	caps := make(map[string]bool, len(lines))
	for _, line := range lines {
		name := firstToken(line)
		if name == "" {
			continue
		}
		caps[name] = true
	}
	return caps
}

// Extensions is the server's SIEVE capability: the Sieve extensions it
// supports (RFC 5804 §1.7), e.g. "fileinto", "vacation", "date",
// "relational", in the order advertised.
type Extensions []string

// Has reports whether the server supports extension name. Sieve extension
// names compare without regard to case (RFC 5228 §2.10.5).
func (e Extensions) Has(name string) bool {
	for _, x := range e {
		if strings.EqualFold(x, name) {
			return true
		}
	}
	return false
}

// extensionsFromData returns the SIEVE capability's value, split on spaces,
// from greeting data lines: `"SIEVE" "fileinto vacation"`. The value may
// also arrive as a literal, which readLine has already put in place of its
// {n} marker unquoted.
func extensionsFromData(lines []string) Extensions {
	for _, line := range lines {
		if !strings.EqualFold(firstToken(line), "SIEVE") {
			continue
		}
		_, rest, ok := parseQuotedToken(line)
		if !ok {
			return nil
		}
		value := rest
		if v, _, ok := parseQuotedToken(rest); ok {
			value = v
		}
		return Extensions(strings.Fields(value))
	}
	return nil
}

// awaitConn runs fn(c) in a goroutine and blocks until either it completes
// or ctx is done, mirroring
// internal/imap/session.go's awaitLocked / internal/smtp/send.go's
// awaitCancelable. On cancellation it closes c to unblock the in-flight
// blocking call so the goroutine does not leak past this function
// returning; the caller is responsible for treating the connection as
// unusable afterward.
//
// The done channel is buffered so the goroutine can always send its result
// and exit even if awaitConn has already returned via the ctx.Done() path.
// A panic in fn is recovered and returned as an error: this goroutine runs
// parsing of untrusted server input, and an unrecovered panic here would
// take down the whole process.
func awaitConn[T any](ctx context.Context, c *conn, fn func(*conn) (T, error)) (T, error) {
	type result struct {
		val T
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				var zero T
				done <- result{zero, fmt.Errorf("sieve: recovered panic in connection I/O: %v", r)}
			}
		}()
		v, err := fn(c)
		done <- result{v, err}
	}()

	select {
	case r := <-done:
		return r.val, r.err
	case <-ctx.Done():
		closeConn(slog.Default(), c, "sieve: close after cancel")
		var zero T
		return zero, ctx.Err()
	}
}

// runCommand runs one post-connect command exchange fn under a
// commandTimeout connection deadline, honouring ctx via awaitConn, and
// clears the deadline afterwards. A deadline expiry surfaces as a net.Error
// timeout, which callers map to ErrUnavailable.
func runCommand[T any](ctx context.Context, c *conn, fn func(*conn) (T, error)) (T, error) {
	var zero T
	if err := c.nc.SetDeadline(time.Now().Add(commandTimeout)); err != nil {
		return zero, err
	}
	v, err := awaitConn(ctx, c, fn)
	if err != nil {
		c.broken.Store(true)
		return zero, err
	}
	if err := c.nc.SetDeadline(time.Time{}); err != nil {
		c.broken.Store(true)
		return zero, err
	}
	return v, nil
}

// hungUp is a BYE answer to a command: the server is closing the connection, so the command
// wasn't carried out, which callers report like a dropped connection.
func hungUp(log *slog.Logger, cfg SieveConfig, resp *response) error {
	log.Info("sieve: server closed the connection", "accountID", cfg.AccountID, "reason", resp.Human)
	return &ErrUnavailable{Err: fmt.Errorf("server said BYE: %s", resp.Human)}
}

// awaitConnErr is awaitConn for functions with no meaningful return value
// beyond error.
func awaitConnErr(ctx context.Context, c *conn, fn func(*conn) error) error {
	_, err := awaitConn(ctx, c, func(cc *conn) (struct{}, error) {
		return struct{}{}, fn(cc)
	})
	return err
}

// isCtxErr reports whether err is (or wraps) a context cancellation/
// deadline error, distinguishing "the caller gave up waiting" from a
// genuine ManageSieve protocol-level failure so callers can avoid
// misclassifying a cancellation as ErrReauthRequired/ErrUnavailable/
// ErrUnsupported.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// tokenErr classifies a failure to get an access token: a withdrawn sign-in
// stays as it is, the caller's cancellation is returned as such, and anything
// else means the token couldn't be had now.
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

// isTimeout reports whether err is a network I/O timeout (connectTimeout's
// connection deadline expiring), which means the server is unreachable or
// stuck, not that it lacks ManageSieve or rejected the credentials.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// dialTLS opens the connection through cfg.Dial (a plain net.Dialer when
// nil), both bounded by connectTimeout, and completes implicit TLS for
// TLSModeTLS. The certificate is checked for cfg.Host, whatever address the
// dialer connected to.
func dialTLS(ctx context.Context, cfg SieveConfig, addr string) (net.Conn, error) {
	dctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	dial := cfg.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	nc, err := dial(dctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if cfg.TLSMode != imap.TLSModeTLS {
		return nc, nil
	}
	tc := tls.Client(nc, &tls.Config{ServerName: cfg.Host})
	if err := tc.HandshakeContext(dctx); err != nil {
		if cerr := nc.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
			err = errors.Join(err, cerr)
		}
		return nil, err
	}
	return tc, nil
}

// connect dials cfg's host, negotiates TLS per cfg.TLSMode (the shared
// TLSMode enum), reads the unsolicited capability greeting
// (RFC 5804 §1.7), and authenticates via AUTHENTICATE when credentials are
// present, honoring ctx cancellation throughout via awaitConn/awaitConnErr —
// mirroring internal/imap/session.go's Connect and internal/smtp/send.go's
// connect. A missing/malformed greeting (connection reachable but doesn't
// speak ManageSieve, or the greeting doesn't end in OK) is classified as
// ErrUnsupported ("no ManageSieve support") rather than a generic connect
// failure; a dial/network/TLS failure is ErrUnavailable;
// an AUTHENTICATE rejection is ErrReauthRequired.
func connect(ctx context.Context, cfg SieveConfig) (*conn, map[string]bool, error) {
	c, caps, _, err := connectWithExtensions(ctx, cfg)
	return c, caps, err
}

// connectWithExtensions is connect that also returns the SIEVE
// capability's extension list (from the post-STARTTLS greeting when
// STARTTLS applies).
func connectWithExtensions(ctx context.Context, cfg SieveConfig) (*conn, map[string]bool, Extensions, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}

	port := cfg.Port
	if port == 0 {
		port = defaultPort
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))

	switch cfg.TLSMode {
	case imap.TLSModeTLS, imap.TLSModeStartTLS, imap.TLSModeNone:
	default:
		return nil, nil, nil, fmt.Errorf("sieve: connect: unknown TLS mode %q", cfg.TLSMode)
	}
	// The token comes first: without one there is nothing to sign in with,
	// so no connection is opened.
	token := ""
	if cfg.Token != nil {
		tctx, cancel := context.WithTimeout(ctx, connectTimeout)
		t, err := cfg.Token(tctx)
		cancel()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("sieve: connect: access token: %w", tokenErr(ctx, err))
		}
		token = t
	}

	nc, err := dialTLS(ctx, cfg, addr)
	if err != nil {
		if isCtxErr(err) && ctx.Err() != nil {
			return nil, nil, nil, fmt.Errorf("sieve: connect: %w", err)
		}
		return nil, nil, nil, fmt.Errorf("sieve: connect: %w", &ErrUnavailable{Err: err})
	}

	// Bound the whole handshake; cleared once connected so later commands
	// are governed by their own ctx only.
	if err := nc.SetDeadline(time.Now().Add(connectTimeout)); err != nil {
		closeErr := nc.Close()
		return nil, nil, nil, fmt.Errorf("sieve: connect: %w", &ErrUnavailable{Err: errors.Join(err, closeErr)})
	}

	c := newConn(nc)

	greet, err := awaitConn(ctx, c, func(cc *conn) (*response, error) {
		return cc.readResponse()
	})
	if err != nil {
		closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
		if isCtxErr(err) {
			return nil, nil, nil, fmt.Errorf("sieve: connect: greeting: %w", err)
		}
		if isTimeout(err) {
			return nil, nil, nil, fmt.Errorf("sieve: connect: greeting: %w", &ErrUnavailable{Err: err})
		}
		slog.Default().Debug("sieve: greeting failed", "accountID", cfg.AccountID, "err", err)
		return nil, nil, nil, fmt.Errorf("sieve: connect: greeting: %w", &ErrUnsupported{Capability: "ManageSieve"})
	}
	if greet.Status != "OK" {
		closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
		return nil, nil, nil, fmt.Errorf("sieve: connect: greeting: %w", &ErrUnsupported{Capability: "ManageSieve"})
	}

	caps := capsFromData(greet.Data)
	ext := extensionsFromData(greet.Data)

	if cfg.TLSMode == imap.TLSModeStartTLS {
		if err := starttls(ctx, c, cfg.Host); err != nil {
			closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
			if isCtxErr(err) {
				return nil, nil, nil, fmt.Errorf("sieve: connect: starttls: %w", err)
			}
			return nil, nil, nil, fmt.Errorf("sieve: connect: starttls: %w", &ErrUnavailable{Err: err})
		}

		// RFC 5804 §2.2: capabilities MUST be re-read after STARTTLS since
		// the plaintext greeting's capability list cannot be trusted.
		greet2, err := awaitConn(ctx, c, func(cc *conn) (*response, error) {
			return cc.readResponse()
		})
		if err != nil {
			closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
			if isCtxErr(err) {
				return nil, nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", err)
			}
			return nil, nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", &ErrUnavailable{Err: err})
		}
		if greet2.Status != "OK" {
			closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
			return nil, nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", &ErrUnavailable{Err: errors.New(greet2.Human)})
		}
		caps = capsFromData(greet2.Data)
		ext = extensionsFromData(greet2.Data)
	}

	if cfg.Username != "" {
		if err := authenticate(ctx, c, cfg, token); err != nil {
			closeConn(slog.Default(), c, "sieve: connect: close after failure", "accountID", cfg.AccountID)
			if isCtxErr(err) {
				return nil, nil, nil, fmt.Errorf("sieve: connect: auth: %w", err)
			}
			if isTimeout(err) {
				return nil, nil, nil, fmt.Errorf("sieve: connect: auth: %w", &ErrUnavailable{Err: err})
			}
			return nil, nil, nil, fmt.Errorf("sieve: connect: auth: %w", &ErrReauthRequired{Err: err})
		}
	}

	if err := c.nc.SetDeadline(time.Time{}); err != nil {
		closeErr := c.Close()
		return nil, nil, nil, fmt.Errorf("sieve: connect: %w", &ErrUnavailable{Err: errors.Join(err, closeErr)})
	}

	slog.Default().Debug("sieve: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)

	return c, caps, ext, nil
}

// starttls issues STARTTLS, awaits the server's OK, then performs the TLS
// handshake over the same underlying connection, rebinding c's framing to
// the upgraded transport (RFC 5804 §2.2).
func starttls(ctx context.Context, c *conn, host string) error {
	if err := awaitConnErr(ctx, c, func(cc *conn) error {
		if err := cc.writeLine("STARTTLS"); err != nil {
			return err
		}
		resp, err := cc.readResponse()
		if err != nil {
			return err
		}
		if resp.Status != "OK" {
			return fmt.Errorf("sieve: starttls refused: %s", resp.Human)
		}
		return nil
	}); err != nil {
		return err
	}

	tlsConn := tls.Client(c.nc, &tls.Config{ServerName: host})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return err
	}
	c.rebind(tlsConn)
	return nil
}

// authenticate performs RFC 5804 §2.1's AUTHENTICATE command via go-sasl,
// mirroring internal/imap/session.go's and internal/smtp/send.go's AUTH
// sequence: PLAIN with the password, or XOAUTH2 with token when cfg has a
// Token. Both send an initial response; a server that instead issues a
// mid-exchange challenge (a non-status data line) is still handled
// generically via client.Next.
func authenticate(ctx context.Context, c *conn, cfg SieveConfig, token string) error {
	client := sasl.NewPlainClient(cfg.AuthzID, cfg.Username, cfg.Secret)
	if cfg.Token != nil {
		client = imap.NewXOAuth2Client(cfg.Username, token)
	}
	mech, initial, err := client.Start()
	if err != nil {
		return err
	}

	return awaitConnErr(ctx, c, func(cc *conn) error {
		cmd := "AUTHENTICATE " + quoteString(mech)
		if len(initial) > 0 {
			cmd += " " + quoteString(base64.StdEncoding.EncodeToString(initial))
		}
		if err := cc.writeLine(cmd); err != nil {
			return err
		}

		for {
			line, err := cc.readLine()
			if err != nil {
				return err
			}
			status, human, ok := parseStatusLine(line)
			if ok {
				if status == "OK" {
					return nil
				}
				if human == "" {
					human = status
				}
				return errors.New(human)
			}

			challenge, decErr := base64.StdEncoding.DecodeString(unquote(line))
			if decErr != nil {
				return fmt.Errorf("sieve: authenticate: malformed challenge: %w", decErr)
			}
			resp, nextErr := client.Next(challenge)
			if nextErr != nil {
				return nextErr
			}
			if err := cc.writeLine(quoteString(base64.StdEncoding.EncodeToString(resp))); err != nil {
				return err
			}
		}
	})
}
