package sieve

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Capabilities implements Manager by connecting fresh and returning the
// ManageSieve capability set observed in the greeting (RFC 5804 §1.7 — SASL
// mechanism list, SIEVE extension list, IMPLEMENTATION, etc.), mirroring
// internal/imap.Engine.Capabilities / internal/smtp.Sender.Capabilities for
// API-layer diagnostics and for detecting "no ManageSieve support at all"
// (research.md §17) before any script operation is attempted. connect()
// already parses and returns this same map from the greeting (and, when
// STARTTLS applies, the post-STARTTLS re-read per RFC 5804 §2.2), so this
// method has no additional protocol work beyond connecting and closing.
func (c *Client) Capabilities(ctx context.Context, cfg SieveConfig) (map[string]bool, error) {
	cn, caps, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: capabilities: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return nil, err
	}
	defer closeConn(c.logger(), cn, "sieve: capabilities: close", "accountID", cfg.AccountID)

	c.logger().Debug("sieve: capabilities: complete", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port)
	return caps, nil
}

// Extensions connects fresh and returns the server's SIEVE capability: the
// Sieve extensions it supports, so callers can check e.g. "vacation",
// "date" and "relational" (specs/023 R2). A server that advertises no SIEVE
// capability gives an empty list.
func (c *Client) Extensions(ctx context.Context, cfg SieveConfig) (Extensions, error) {
	cn, _, ext, err := connectWithExtensions(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: extensions: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return nil, err
	}
	defer closeConn(c.logger(), cn, "sieve: extensions: close", "accountID", cfg.AccountID)
	return ext, nil
}

// Probe checks that a ManageSieve server answers at host:port: it connects
// through dial, completes TLS or STARTTLS per mode, reads the greeting and
// closes, without logging in. Discovery uses it (specs/023 R1); dial is the
// guarded dialer there.
func Probe(ctx context.Context, dial imap.DialFunc, host string, port int, mode imap.TLSMode) error {
	cn, _, err := connect(ctx, SieveConfig{Host: host, Port: port, TLSMode: mode, Dial: dial})
	if err != nil {
		return fmt.Errorf("sieve: probe: %w", err)
	}
	if err := cn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("sieve: probe: close: %w", err)
	}
	return nil
}
