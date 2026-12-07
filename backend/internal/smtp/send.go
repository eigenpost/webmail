package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/textproto"
	"strconv"
	"time"

	sasl "github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// clientHelloName is the local name this package introduces itself as in
// EHLO/HELO. A real hostname isn't required for correctness (servers accept
// arbitrary EHLO names), so a fixed value keeps this package free of
// environment-dependent behavior.
const clientHelloName = "localhost"

// Client is the concrete Sender implementation backed by go-smtp's client
// mode. It is stateless between calls: SMTP has no long-lived
// selected-mailbox-equivalent state (unlike IMAP's SELECT), so connecting
// fresh per Send/Capabilities call is the simplest correct implementation
// and is explicitly permitted by the contract.
type Client struct {
	// Logger receives structured connect/send/reject log events,
	// mirroring internal/imap.Session's Logger field: optional, falling back
	// to slog.Default() via the logger() helper below. Log calls in this
	// package MUST NOT log cfg.Secret/cfg.Username, message content, or full
	// recipient addresses — only safe fields (AccountID, Host, Port,
	// accepted/rejected *counts*, error values) are logged.
	Logger *slog.Logger
}

var _ Sender = (*Client)(nil)

// logger returns c.Logger, falling back to slog.Default() when unset.
func (c *Client) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

// Send implements Sender: validates msg, connects, composes msg via
// composeMIME, and issues MAIL FROM/RCPT TO/DATA, honoring ctx
// cancellation throughout via awaitCancelable exactly like connect() does.
func (c *Client) Send(ctx context.Context, cfg SMTPConfig, msg OutgoingMessage) (SendResult, error) {
	if err := msg.validate(); err != nil {
		return SendResult{}, err
	}

	// Generate the Message-Id once here so composeMIME's header and the
	// returned SendResult.MessageID report the exact same value.
	if msg.MessageID == "" {
		msg.MessageID = GenerateMessageID(msg.From)
	}

	// The whole message is composed before connecting, so invalid input
	// never reaches the server and no goroutine is left behind by an early
	// return.
	body, recipients, err := composeMIME(msg)
	if err != nil {
		c.logger().Info("smtp: send: compose failed", "accountID", cfg.AccountID, "error", err)
		return SendResult{}, err
	}

	accepted, rejected, err := c.deliver(ctx, cfg, msg.From, recipients, body)
	if err != nil {
		return SendResult{}, err
	}

	return SendResult{
		Accepted:  accepted,
		Rejected:  rejected,
		MessageID: msg.MessageID,
	}, nil
}

// deliver connects with cfg and relays body from the envelope sender from to
// rcpts. Send and SendRaw share it so both dial, authenticate and classify
// errors the same way. A recipient the server refuses is reported in
// rejected; only when none is accepted, or MAIL FROM or DATA is refused, is
// the result a *SendRejected error. Connect failures keep their
// *ErrUnavailable / *ErrReauthRequired types and a cancellation stays a ctx
// error.
func (c *Client) deliver(ctx context.Context, cfg SMTPConfig, from string, rcpts []string, body io.Reader) (accepted []string, rejected map[string]string, err error) {
	conn, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("smtp: send: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return nil, nil, err
	}
	defer closeClient(conn)

	if err := awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
		return cl.Mail(from, nil)
	}); err != nil {
		if isCtxErr(err) {
			c.logger().Info("smtp: send: MAIL FROM canceled", "accountID", cfg.AccountID, "error", err)
			return nil, nil, err
		}
		c.logger().Info("smtp: send: MAIL FROM rejected", "accountID", cfg.AccountID, "error", err)
		return nil, nil, &SendRejected{Err: err}
	}

	accepted = make([]string, 0, len(rcpts))
	rejected = make(map[string]string, len(rcpts))
	for _, rcpt := range rcpts {
		addr := rcpt
		rcptErr := awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
			return cl.Rcpt(addr, nil)
		})
		if rcptErr != nil {
			if isCtxErr(rcptErr) {
				c.logger().Info("smtp: send: RCPT TO canceled", "accountID", cfg.AccountID, "error", rcptErr)
				return nil, nil, rcptErr
			}
			rejected[addr] = rcptErr.Error()
			continue
		}
		accepted = append(accepted, addr)
	}

	if len(accepted) == 0 {
		c.logger().Info("smtp: send: all recipients rejected", "accountID", cfg.AccountID, "rejectedCount", len(rejected))
		return nil, nil, &SendRejected{Rejected: rejected}
	}

	if err := sendData(ctx, conn, body); err != nil {
		if isCtxErr(err) {
			c.logger().Info("smtp: send: DATA canceled", "accountID", cfg.AccountID, "error", err)
			return nil, nil, err
		}
		c.logger().Info("smtp: send: DATA rejected", "accountID", cfg.AccountID, "error", err)
		return nil, nil, &SendRejected{Rejected: rejected, Err: err}
	}

	c.logger().Info("smtp: send: complete", "accountID", cfg.AccountID, "acceptedCount", len(accepted), "rejectedCount", len(rejected))
	return accepted, rejected, nil
}

// Capabilities implements Sender by delegating to capabilities(),
// which connects fresh and reports the ESMTP extension set observed in the
// EHLO response.
func (c *Client) Capabilities(ctx context.Context, cfg SMTPConfig) (map[string]bool, error) {
	caps, err := capabilities(ctx, cfg)
	if err != nil {
		c.logger().Error("smtp: capabilities: failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return nil, err
	}
	return caps, nil
}

// handshakeTimeout bounds dial, greeting, EHLO, STARTTLS and AUTH even
// when ctx has no deadline, so a server that accepts TCP and goes silent
// cannot hang a send. A var so
// tests can shorten it.
var handshakeTimeout = 15 * time.Second

// connect dials cfg's host, negotiates TLS per cfg.TLSMode, issues EHLO, and
// authenticates via go-sasl, all within ctx and handshakeTimeout.
func connect(ctx context.Context, cfg SMTPConfig) (*gosmtp.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	client, err := handshake(ctx, cfg)
	if err != nil {
		return nil, err
	}

	slog.Default().Debug("smtp: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)

	return client, nil
}

// handshake dials cfg and completes the greeting, EHLO, the TLS upgrade
// (for STARTTLS) and AUTH within handshakeTimeout. If ctx is done or the
// deadline passes first, the connection is closed, which unblocks the
// go-smtp call in progress. A caller cancellation is returned as the ctx
// error; the deadline and other failures as *ErrUnavailable; an AUTH
// rejection as *ErrReauthRequired.
func handshake(ctx context.Context, cfg SMTPConfig) (*gosmtp.Client, error) {
	hctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	tlsConfig := &tls.Config{ServerName: cfg.Host}

	switch cfg.TLSMode {
	case imap.TLSModeTLS, imap.TLSModeStartTLS, imap.TLSModeNone:
	default:
		return nil, fmt.Errorf("smtp: connect: unknown TLS mode %q", cfg.TLSMode)
	}

	// The token comes first: without one there is nothing to sign in with,
	// so no connection is opened.
	var token string
	if cfg.Token != nil {
		t, err := cfg.Token(hctx)
		if err != nil {
			return nil, tokenErr(ctx, err)
		}
		token = t
	}
	dial := cfg.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	conn, err := dial(hctx, "tcp", addr)
	if err != nil {
		return nil, handshakeError(ctx, "dial", err)
	}
	if cfg.TLSMode == imap.TLSModeTLS {
		// The certificate is checked for cfg.Host, whatever address dial
		// connected to.
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(hctx); err != nil {
			closeConnQuietly(conn)
			return nil, handshakeError(ctx, "tls", &TLSError{Err: err})
		}
		conn = tc
	}

	// Closing conn when hctx ends unblocks greet/EHLO/STARTTLS/AUTH; go-smtp
	// resets its own conn deadlines inside those calls, so a deadline set
	// here would not hold.
	stop := context.AfterFunc(hctx, func() {
		if cerr := conn.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
			slog.Default().Debug("smtp: connect: close after handshake deadline", "accountID", cfg.AccountID, "error", cerr)
		}
	})

	step := "ehlo"
	var client *gosmtp.Client
	if cfg.TLSMode == imap.TLSModeStartTLS {
		client, err = gosmtp.NewClientStartTLS(conn, tlsConfig)
		if err != nil && !plainFailure(err) {
			// The greeting and EHLO fail as replies or as a broken
			// connection; anything else is the server not offering STARTTLS.
			step, err = "starttls", &TLSError{Err: err}
		}
	} else {
		client = gosmtp.NewClient(conn)
	}
	if err == nil {
		err = client.Hello(clientHelloName)
		if err != nil && cfg.TLSMode == imap.TLSModeStartTLS && !isReply(err) {
			// After STARTTLS the TLS handshake runs on the first EHLO, so a
			// failure that isn't the server's reply is the handshake's.
			step, err = "starttls", &TLSError{Err: err}
		}
	}
	if err == nil && cfg.Username != "" {
		step = "auth"
		switch {
		case cfg.Token != nil:
			err = client.Auth(imap.NewXOAuth2Client(cfg.Username, token))
		case cfg.TokenAuth:
			err = client.Auth(sasl.NewOAuthBearerClient(&sasl.OAuthBearerOptions{Username: cfg.Username, Token: cfg.Secret}))
		default:
			err = client.Auth(sasl.NewPlainClient("", cfg.Username, cfg.Secret))
		}
	}

	fired := !stop()
	if fired || err != nil {
		if client != nil {
			closeClient(client)
		} else if cerr := conn.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
			slog.Default().Debug("smtp: connect: close after failed handshake", "accountID", cfg.AccountID, "error", cerr)
		}
	}
	switch {
	case fired:
		// hctx ended and conn is (being) closed: whatever the handshake
		// returned, the connection is unusable.
		return nil, handshakeError(ctx, step, hctx.Err())
	case err != nil && step == "auth":
		return nil, fmt.Errorf("smtp: connect: auth: %w", &ErrReauthRequired{Err: err})
	case err != nil:
		return nil, handshakeError(ctx, step, err)
	}
	return client, nil
}

// isReply reports whether err is the server's SMTP reply.
func isReply(err error) bool {
	var reply *gosmtp.SMTPError
	return errors.As(err, &reply)
}

// plainFailure reports whether err is a reply, a broken or closed connection,
// or a reply that doesn't parse: the failures that aren't about TLS.
func plainFailure(err error) bool {
	var netErr net.Error
	var protocol textproto.ProtocolError
	return isReply(err) || errors.As(err, &netErr) || errors.As(err, &protocol) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed)
}

// tokenErr classifies a failure to get an access token: the caller's own
// cancellation stays a ctx error and a withdrawn grant *ErrReauthRequired;
// anything else, the handshake deadline included, is *ErrUnavailable.
func tokenErr(ctx context.Context, err error) error {
	var reauth *ErrReauthRequired
	if errors.As(err, &reauth) {
		return fmt.Errorf("smtp: connect: access token: %w", err)
	}
	return handshakeError(ctx, "access token", err)
}

// handshakeError classifies a dial/handshake failure: the caller's own
// cancellation stays a ctx error; anything else, including the handshake
// deadline, is *ErrUnavailable.
func handshakeError(ctx context.Context, step string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("smtp: connect: %s: %w", step, ctxErr)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("no response within %s", handshakeTimeout)
	}
	return fmt.Errorf("smtp: connect: %s: %w", step, &ErrUnavailable{Err: err})
}

// sendData issues DATA and writes body. On any error after DATA is
// accepted, the connection is closed without the terminating ".", so the
// server discards the partial message instead of delivering it truncated:
// go-smtp's DataCommand.Close always ends DATA, so it is only called
// once the whole body is written.
func sendData(ctx context.Context, conn *gosmtp.Client, body io.Reader) error {
	return awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
		dataCmd, err := cl.Data()
		if err != nil {
			return err
		}
		if _, err := io.Copy(dataCmd, body); err != nil {
			closeClient(cl)
			return err
		}
		return dataCmd.Close()
	})
}

// closeClient closes the connection under client without sending QUIT. A
// second close (after a cancellation or a failed DATA already closed it)
// is expected and not logged.
func closeClient(client *gosmtp.Client) {
	if err := client.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Default().Debug("smtp: close connection", "error", err)
	}
}

// awaitCancelable runs fn(client) in a goroutine and blocks until either it
// completes or ctx is done, per the Sender contract's cancellation
// requirement — mirroring
// internal/imap/session.go's awaitLocked. On cancellation it closes client
// to unblock the in-flight blocking call so the goroutine does not leak
// past this function returning; the caller is responsible for treating the
// connection as unusable afterward (it always closes it, matching this
// package's per-call connection lifecycle).
//
// The done channel is buffered so the goroutine can always send its result
// and exit even if awaitCancelable has already returned via the ctx.Done()
// path.
func awaitCancelable(ctx context.Context, client *gosmtp.Client, fn func(*gosmtp.Client) error) error {
	done := make(chan error, 1)
	go func() {
		done <- fn(client)
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		closeClient(client)
		return ctx.Err()
	}
}

// isCtxErr reports whether err is (or wraps) a context cancellation/
// deadline error, distinguishing "the caller gave up waiting" from a
// genuine SMTP protocol-level failure (e.g. auth rejection) so callers can
// avoid misclassifying a cancellation as ErrReauthRequired/ErrUnavailable.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
