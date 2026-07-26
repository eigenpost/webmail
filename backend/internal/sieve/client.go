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
	"net/textproto"
	"regexp"
	"strconv"
	"strings"

	sasl "github.com/emersion/go-sasl"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// defaultPort is RFC 5804's registered ManageSieve port, used when
// SieveConfig.Port is left as the zero value.
const defaultPort = 4190

// literalRe matches a trailing ManageSieve string-literal marker, e.g.
// `{42+}` (synchronizing literal, always used by this client/server pair
// since neither side needs the non-synchronizing `{42}` round trip) at the
// end of a response line (RFC 5804 §1.3 / RFC 5228 string literal syntax).
var literalRe = regexp.MustCompile(`\{(\d+)\+?\}$`)

// conn is the low-level RFC 5804 line/literal framing layer this package's
// connect/AUTHENTICATE/command logic is built on (research.md §14): a thin
// wrapper over net/textproto plus manual handling of ManageSieve's
// {n+}-prefixed string literals, which textproto has no native support for
// (unlike IMAP/SMTP's line-only framing).
type conn struct {
	nc  net.Conn
	buf *bufio.Reader
	tp  *textproto.Reader
	w   *bufio.Writer
}

// newConn wraps an established net.Conn (already dialed, TLS negotiated as
// applicable) in ManageSieve line/literal framing.
func newConn(nc net.Conn) *conn {
	buf := bufio.NewReader(nc)
	return &conn{
		nc:  nc,
		buf: buf,
		tp:  textproto.NewReader(buf),
		w:   bufio.NewWriter(nc),
	}
}

// Close closes the underlying network connection.
func (c *conn) Close() error {
	return c.nc.Close()
}

// rebind re-wraps c's framing around a new net.Conn (used after a STARTTLS
// upgrade swaps the underlying transport in place).
func (c *conn) rebind(nc net.Conn) {
	c.nc = nc
	c.buf = bufio.NewReader(nc)
	c.tp = textproto.NewReader(c.buf)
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

// readLine reads one CRLF-terminated line, resolving a trailing {n+}/{n}
// literal marker (if present) into its literal byte content appended in
// place of the marker. Sieve script text and capability/response strings
// are always textual in this package's usage, so literal content is decoded
// as-is (UTF-8/ASCII) rather than treated as opaque binary.
func (c *conn) readLine() (string, error) {
	line, err := c.tp.ReadLine()
	if err != nil {
		return "", err
	}
	if m := literalRe.FindStringSubmatch(line); m != nil {
		n, convErr := strconv.Atoi(m[1])
		if convErr != nil {
			return "", fmt.Errorf("sieve: malformed literal length in %q: %w", line, convErr)
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(c.buf, data); err != nil {
			return "", err
		}
		// Consume the CRLF terminating the literal payload.
		if _, err := c.tp.ReadLine(); err != nil {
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
func (c *conn) readResponse() (*response, error) {
	var data []string
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		status, human, ok := parseStatusLine(line)
		if ok {
			return &response{Status: status, Human: human, Data: data}, nil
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

// awaitConn runs fn(c) in a goroutine and blocks until either it completes
// or ctx is done, per research.md §14 and mirroring
// internal/imap/session.go's awaitLocked / internal/smtp/send.go's
// awaitCancelable. On cancellation it closes c to unblock the in-flight
// blocking call so the goroutine does not leak past this function
// returning; the caller is responsible for treating the connection as
// unusable afterward.
//
// The done channel is buffered so the goroutine can always send its result
// and exit even if awaitConn has already returned via the ctx.Done() path.
func awaitConn[T any](ctx context.Context, c *conn, fn func(*conn) (T, error)) (T, error) {
	type result struct {
		val T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := fn(c)
		done <- result{v, err}
	}()

	select {
	case r := <-done:
		return r.val, r.err
	case <-ctx.Done():
		_ = c.Close()
		var zero T
		return zero, ctx.Err()
	}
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

// connect dials cfg's host, negotiates TLS per cfg.TLSMode (research.md
// §16's shared TLSMode enum), reads the unsolicited capability greeting
// (RFC 5804 §1.7), and authenticates via AUTHENTICATE when credentials are
// present, honoring ctx cancellation throughout via awaitConn/awaitConnErr —
// mirroring internal/imap/session.go's Connect and internal/smtp/send.go's
// connect. A missing/malformed greeting (connection reachable but doesn't
// speak ManageSieve, or the greeting doesn't end in OK) is classified as
// ErrUnsupported ("no ManageSieve support") rather than a generic connect
// failure (research.md §17); a dial/network/TLS failure is ErrUnavailable;
// an AUTHENTICATE rejection is ErrReauthRequired (research.md §18).
func connect(ctx context.Context, cfg SieveConfig) (*conn, map[string]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	port := cfg.Port
	if port == 0 {
		port = defaultPort
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))

	var nc net.Conn
	var err error
	switch cfg.TLSMode {
	case imap.TLSModeTLS:
		nc, err = tls.Dial("tcp", addr, nil)
	case imap.TLSModeStartTLS, imap.TLSModeNone:
		nc, err = net.Dial("tcp", addr)
	default:
		return nil, nil, fmt.Errorf("sieve: connect: unknown TLS mode %q", cfg.TLSMode)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("sieve: connect: %w", &ErrUnavailable{Err: err})
	}

	c := newConn(nc)

	greet, err := awaitConn(ctx, c, func(cc *conn) (*response, error) {
		return cc.readResponse()
	})
	if err != nil {
		_ = c.Close()
		if isCtxErr(err) {
			return nil, nil, fmt.Errorf("sieve: connect: greeting: %w", err)
		}
		return nil, nil, fmt.Errorf("sieve: connect: greeting: %w", &ErrUnsupported{Capability: "ManageSieve"})
	}
	if greet.Status != "OK" {
		_ = c.Close()
		return nil, nil, fmt.Errorf("sieve: connect: greeting: %w", &ErrUnsupported{Capability: "ManageSieve"})
	}

	caps := capsFromData(greet.Data)

	if cfg.TLSMode == imap.TLSModeStartTLS {
		if err := starttls(ctx, c, cfg.Host); err != nil {
			_ = c.Close()
			if isCtxErr(err) {
				return nil, nil, fmt.Errorf("sieve: connect: starttls: %w", err)
			}
			return nil, nil, fmt.Errorf("sieve: connect: starttls: %w", &ErrUnavailable{Err: err})
		}

		// RFC 5804 §2.2: capabilities MUST be re-read after STARTTLS since
		// the plaintext greeting's capability list cannot be trusted.
		greet2, err := awaitConn(ctx, c, func(cc *conn) (*response, error) {
			return cc.readResponse()
		})
		if err != nil {
			_ = c.Close()
			if isCtxErr(err) {
				return nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", err)
			}
			return nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", &ErrUnavailable{Err: err})
		}
		if greet2.Status != "OK" {
			_ = c.Close()
			return nil, nil, fmt.Errorf("sieve: connect: post-starttls capability: %w", &ErrUnavailable{Err: errors.New(greet2.Human)})
		}
		caps = capsFromData(greet2.Data)
	}

	if cfg.Username != "" {
		if err := authenticate(ctx, c, cfg); err != nil {
			_ = c.Close()
			if isCtxErr(err) {
				return nil, nil, fmt.Errorf("sieve: connect: auth: %w", err)
			}
			return nil, nil, fmt.Errorf("sieve: connect: auth: %w", &ErrReauthRequired{Err: err})
		}
	}

	slog.Default().Debug("sieve: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)

	return c, caps, nil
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
// sequence (research.md §16). Only the mechanism go-sasl's client selects
// (PLAIN, matching the SMTP/IMAP sides of this codebase) is exercised by an
// initial response; a server that instead issues a mid-exchange challenge
// (a non-status data line) is still handled generically via client.Next, so
// this isn't PLAIN-specific by construction.
func authenticate(ctx context.Context, c *conn, cfg SieveConfig) error {
	client := sasl.NewPlainClient("", cfg.Username, cfg.Secret)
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
