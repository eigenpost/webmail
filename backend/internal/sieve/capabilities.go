package sieve

import "context"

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
