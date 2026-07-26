package smtp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"

	sasl "github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// clientHelloName is the local name this package introduces itself as in
// EHLO/HELO. A real hostname isn't required for correctness (servers accept
// arbitrary EHLO names), so a fixed value keeps this package free of
// environment-dependent behavior.
const clientHelloName = "localhost"

// Client is the concrete Sender implementation backed by go-smtp's client
// mode (research.md §9). It is stateless between calls: per data-model.md's
// "State transitions (SMTPConfig connection)", SMTP has no long-lived
// selected-mailbox-equivalent state (unlike IMAP's SELECT), so connecting
// fresh per Send/Capabilities call is the simplest correct implementation
// and is explicitly permitted by the contract.
type Client struct {
	// Logger receives structured connect/send/reject log events (S020),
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

// Send implements Sender: validates msg (S016), connects, composes msg via
// composeMIME (S013), and issues MAIL FROM/RCPT TO/DATA (S014), honoring ctx
// cancellation throughout via awaitCancelable exactly like connect() does.
func (c *Client) Send(ctx context.Context, cfg SMTPConfig, msg OutgoingMessage) (SendResult, error) {
	if err := msg.validate(); err != nil {
		return SendResult{}, err
	}

	conn, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("smtp: send: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return SendResult{}, err
	}
	defer conn.Close()

	// Generate the Message-Id once here so composeMIME's header and the
	// returned SendResult.MessageID report the exact same value.
	if msg.messageID == "" {
		msg.messageID = generateMessageID()
	}

	body, recipients, err := composeMIME(msg)
	if err != nil {
		c.logger().Error("smtp: send: compose failed", "accountID", cfg.AccountID, "error", err)
		return SendResult{}, err
	}

	if err := awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
		return cl.Mail(msg.From, nil)
	}); err != nil {
		if isCtxErr(err) {
			c.logger().Info("smtp: send: MAIL FROM canceled", "accountID", cfg.AccountID, "error", err)
			return SendResult{}, err
		}
		c.logger().Info("smtp: send: MAIL FROM rejected", "accountID", cfg.AccountID, "error", err)
		return SendResult{}, &SendRejected{Err: err}
	}

	accepted := make([]string, 0, len(recipients))
	rejected := make(map[string]string, len(recipients))
	for _, rcpt := range recipients {
		addr := rcpt
		rcptErr := awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
			return cl.Rcpt(addr, nil)
		})
		if rcptErr != nil {
			if isCtxErr(rcptErr) {
				c.logger().Info("smtp: send: RCPT TO canceled", "accountID", cfg.AccountID, "error", rcptErr)
				return SendResult{}, rcptErr
			}
			rejected[addr] = rcptErr.Error()
			continue
		}
		accepted = append(accepted, addr)
	}

	if len(accepted) == 0 {
		c.logger().Info("smtp: send: all recipients rejected", "accountID", cfg.AccountID, "rejectedCount", len(rejected))
		return SendResult{}, &SendRejected{Rejected: rejected}
	}

	if err := awaitCancelable(ctx, conn, func(cl *gosmtp.Client) error {
		dataCmd, dataErr := cl.Data()
		if dataErr != nil {
			return dataErr
		}
		if _, copyErr := io.Copy(dataCmd, body); copyErr != nil {
			_ = dataCmd.Close()
			return copyErr
		}
		return dataCmd.Close()
	}); err != nil {
		if isCtxErr(err) {
			c.logger().Info("smtp: send: DATA canceled", "accountID", cfg.AccountID, "error", err)
			return SendResult{}, err
		}
		c.logger().Info("smtp: send: DATA rejected", "accountID", cfg.AccountID, "error", err)
		return SendResult{}, &SendRejected{Rejected: rejected, Err: err}
	}

	c.logger().Info("smtp: send: complete", "accountID", cfg.AccountID, "acceptedCount", len(accepted), "rejectedCount", len(rejected))

	return SendResult{
		Accepted:  accepted,
		Rejected:  rejected,
		MessageID: msg.messageID,
	}, nil
}

// Capabilities implements Sender by delegating to capabilities() (S015),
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

// connect dials cfg's host, negotiates TLS per cfg.TLSMode, issues EHLO, and
// authenticates via go-sasl, honoring ctx cancellation during the EHLO/AUTH
// round trips per data-model.md "State transitions (SMTPConfig connection)"
// and research.md §9/§11 — mirroring internal/imap/session.go's Connect
// (dial outside the cancellation wrapper since go-smtp's Dial* functions
// are not themselves ctx-aware, same as imapclient's; EHLO/AUTH each go
// through the awaitCancelable wrapper below).
func connect(ctx context.Context, cfg SMTPConfig) (*gosmtp.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))

	var client *gosmtp.Client
	var err error
	switch cfg.TLSMode {
	case imap.TLSModeTLS:
		client, err = gosmtp.DialTLS(addr, nil)
	case imap.TLSModeStartTLS:
		client, err = gosmtp.DialStartTLS(addr, nil)
	case imap.TLSModeNone:
		client, err = gosmtp.Dial(addr)
	default:
		return nil, fmt.Errorf("smtp: connect: unknown TLS mode %q", cfg.TLSMode)
	}
	if err != nil {
		return nil, fmt.Errorf("smtp: connect: %w", &ErrUnavailable{Err: err})
	}

	if err := awaitCancelable(ctx, client, func(c *gosmtp.Client) error {
		return c.Hello(clientHelloName)
	}); err != nil {
		_ = client.Close()
		if isCtxErr(err) {
			return nil, fmt.Errorf("smtp: connect: ehlo: %w", err)
		}
		return nil, fmt.Errorf("smtp: connect: ehlo: %w", &ErrUnavailable{Err: err})
	}

	if cfg.Username != "" {
		auth := sasl.NewPlainClient("", cfg.Username, cfg.Secret)
		if err := awaitCancelable(ctx, client, func(c *gosmtp.Client) error {
			return c.Auth(auth)
		}); err != nil {
			_ = client.Close()
			if isCtxErr(err) {
				return nil, fmt.Errorf("smtp: connect: auth: %w", err)
			}
			return nil, fmt.Errorf("smtp: connect: auth: %w", &ErrReauthRequired{Err: err})
		}
	}

	slog.Default().Debug("smtp: connected", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)

	return client, nil
}

// awaitCancelable runs fn(client) in a goroutine and blocks until either it
// completes or ctx is done, per research.md §9 "Alternatives" and the
// Sender contract's cancellation requirement — mirroring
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
		_ = client.Close()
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
