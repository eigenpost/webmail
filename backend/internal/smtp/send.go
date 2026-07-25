package smtp

import (
	"context"
	"errors"
	"fmt"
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
type Client struct{}

var _ Sender = (*Client)(nil)

// Send implements Sender. (Phase 3 tasks S013/S014 flesh this out with MIME
// composition and the MAIL FROM/RCPT TO/DATA sequence; Phase 2 only
// requires the connect/AUTH/cancellation machinery below to be solid.)
func (c *Client) Send(ctx context.Context, cfg SMTPConfig, msg OutgoingMessage) (SendResult, error) {
	conn, err := connect(ctx, cfg)
	if err != nil {
		return SendResult{}, err
	}
	defer conn.Close()

	return SendResult{}, fmt.Errorf("smtp: Send: not yet implemented")
}

// Capabilities implements Sender. (Phase 3 task S015 adds the full
// extension-set mapping/caching; Phase 2 only requires connect/AUTH to
// succeed so this can report *something* useful.)
func (c *Client) Capabilities(ctx context.Context, cfg SMTPConfig) (map[string]bool, error) {
	conn, err := connect(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	return nil, fmt.Errorf("smtp: Capabilities: not yet implemented")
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
