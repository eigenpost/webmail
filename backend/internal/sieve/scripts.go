package sieve

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// Client is the concrete Manager implementation backed by this package's
// hand-rolled RFC 5804 client (client.go). It is stateless between calls:
// like internal/smtp.Client, ManageSieve has no long-lived
// selected-mailbox-equivalent state, so connecting fresh per method call is
// the simplest correct implementation.
type Client struct {
	// Logger receives structured connect/list/put/delete/activate log
	// events (G022), mirroring internal/smtp.Client's Logger field:
	// optional, falling back to slog.Default() via the logger() helper
	// below. Log calls in this package MUST NOT log cfg.Secret or script
	// content — only safe fields (AccountID, Host, Port, script names,
	// operation outcomes) are logged.
	Logger *slog.Logger
}

var _ Manager = (*Client)(nil)

// logger returns c.Logger, falling back to slog.Default() when unset.
func (c *Client) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

// ListScripts implements Manager by issuing LISTSCRIPTS (RFC 5804 §2.7) and
// parsing each returned data line into a ScriptSummary.
func (c *Client) ListScripts(ctx context.Context, cfg SieveConfig) ([]ScriptSummary, error) {
	cn, _, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: listscripts: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return nil, err
	}
	defer closeConn(c.logger(), cn, "sieve: listscripts: close", "accountID", cfg.AccountID)

	return listScripts(ctx, c.logger(), cn, cfg)
}

// listScripts issues LISTSCRIPTS on an open connection.
func listScripts(ctx context.Context, log *slog.Logger, cn *conn, cfg SieveConfig) ([]ScriptSummary, error) {
	resp, err := runSimpleCommand(ctx, cn, "LISTSCRIPTS")
	if err != nil {
		if isCtxErr(err) {
			log.Info("sieve: listscripts: canceled", "accountID", cfg.AccountID, "error", err)
			return nil, err
		}
		log.Error("sieve: listscripts: failed", "accountID", cfg.AccountID, "error", err)
		return nil, fmt.Errorf("sieve: listscripts: %w", &ErrUnavailable{Err: err})
	}
	if resp.Status == "BYE" {
		return nil, fmt.Errorf("sieve: listscripts: %w", hungUp(log, cfg, resp))
	}
	if resp.Status != "OK" {
		log.Info("sieve: listscripts: rejected", "accountID", cfg.AccountID, "reason", resp.Human)
		return nil, &ScriptRejected{Reason: resp.Human, Code: resp.Code}
	}

	out := make([]ScriptSummary, 0, len(resp.Data))
	for _, line := range resp.Data {
		name, rest, ok := parseQuotedToken(line)
		if !ok {
			continue
		}
		out = append(out, ScriptSummary{
			Name:   name,
			Active: strings.EqualFold(strings.TrimSpace(rest), "ACTIVE"),
		})
	}

	log.Info("sieve: listscripts: complete", "accountID", cfg.AccountID, "count", len(out))
	return out, nil
}

// GetScript implements Manager by issuing GETSCRIPT (RFC 5804 §2.8). An
// unknown script name comes back from the server as a NO response, which
// this method surfaces as ScriptRejected (the REST layer, G020, further
// maps this to 404 not_found for the GET endpoint specifically).
func (c *Client) GetScript(ctx context.Context, cfg SieveConfig, name string) (SieveScript, error) {
	cn, _, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: getscript: connect failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return SieveScript{}, err
	}
	defer closeConn(c.logger(), cn, "sieve: getscript: close", "accountID", cfg.AccountID)

	return getScript(ctx, c.logger(), cn, cfg, name)
}

// getScript issues GETSCRIPT, then LISTSCRIPTS for the active flag, on an open connection.
func getScript(ctx context.Context, log *slog.Logger, cn *conn, cfg SieveConfig, name string) (SieveScript, error) {
	resp, err := runSimpleCommand(ctx, cn, "GETSCRIPT "+quoteString(name))
	if err != nil {
		if isCtxErr(err) {
			log.Info("sieve: getscript: canceled", "accountID", cfg.AccountID, "name", name, "error", err)
			return SieveScript{}, err
		}
		log.Error("sieve: getscript: failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return SieveScript{}, fmt.Errorf("sieve: getscript: %w", &ErrUnavailable{Err: err})
	}
	if resp.Status == "BYE" {
		return SieveScript{}, fmt.Errorf("sieve: getscript: %w", hungUp(log, cfg, resp))
	}
	if resp.Status != "OK" {
		log.Info("sieve: getscript: rejected", "accountID", cfg.AccountID, "name", name, "reason", resp.Human)
		return SieveScript{}, &ScriptRejected{Name: name, Reason: resp.Human, Code: resp.Code}
	}

	content := strings.Join(resp.Data, "")

	// The active script name isn't reported by GETSCRIPT itself; determine
	// it from LISTSCRIPTS so SieveScript.Active is populated.
	active := false
	listResp, listErr := runSimpleCommand(ctx, cn, "LISTSCRIPTS")
	if listErr == nil && listResp.Status == "OK" {
		for _, line := range listResp.Data {
			lname, rest, ok := parseQuotedToken(line)
			if ok && lname == name && strings.EqualFold(strings.TrimSpace(rest), "ACTIVE") {
				active = true
				break
			}
		}
	}

	log.Info("sieve: getscript: complete", "accountID", cfg.AccountID, "name", name)
	return SieveScript{Name: name, Content: content, Active: active}, nil
}

// PutScript implements Manager by issuing PUTSCRIPT (RFC 5804 §2.6) with
// content sent as a synchronizing string literal. The server re-validates
// Sieve syntax on every PUTSCRIPT; content is never parsed or linted
// client-side — a NO response surfaces verbatim as
// ScriptRejected.
func (c *Client) PutScript(ctx context.Context, cfg SieveConfig, name string, content string) error {
	cn, _, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: putscript: connect failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return err
	}
	defer closeConn(c.logger(), cn, "sieve: putscript: close", "accountID", cfg.AccountID)

	return putScript(ctx, c.logger(), cn, cfg, name, content)
}

// putScript issues PUTSCRIPT on an open connection.
func putScript(ctx context.Context, log *slog.Logger, cn *conn, cfg SieveConfig, name, content string) error {
	resp, err := runCommand(ctx, cn, func(cc *conn) (*response, error) {
		if err := cc.writeLiteralLine(fmt.Sprintf("PUTSCRIPT %s {%d+}", quoteString(name), len(content)), content); err != nil {
			return nil, err
		}
		return cc.readResponse()
	})
	if err != nil {
		if isCtxErr(err) {
			log.Info("sieve: putscript: canceled", "accountID", cfg.AccountID, "name", name, "error", err)
			return err
		}
		log.Error("sieve: putscript: failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return fmt.Errorf("sieve: putscript: %w", &ErrUnavailable{Err: err})
	}
	if resp.Status == "BYE" {
		return fmt.Errorf("sieve: putscript: %w", hungUp(log, cfg, resp))
	}
	if resp.Status != "OK" {
		log.Info("sieve: putscript: rejected", "accountID", cfg.AccountID, "name", name, "reason", resp.Human)
		return &ScriptRejected{Name: name, Reason: resp.Human, Code: resp.Code}
	}

	log.Info("sieve: putscript: complete", "accountID", cfg.AccountID, "name", name)
	return nil
}

// DeleteScript implements Manager by issuing DELETESCRIPT (RFC 5804 §2.10).
// Deleting the currently-active script is refused by the server and
// surfaces as ScriptRejected, not a client-side pre-check: the mail server
// is the only validator (docs/api/filters-and-auto-reply.md).
func (c *Client) DeleteScript(ctx context.Context, cfg SieveConfig, name string) error {
	cn, _, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: deletescript: connect failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return err
	}
	defer closeConn(c.logger(), cn, "sieve: deletescript: close", "accountID", cfg.AccountID)

	return deleteScript(ctx, c.logger(), cn, cfg, name)
}

// deleteScript issues DELETESCRIPT on an open connection.
func deleteScript(ctx context.Context, log *slog.Logger, cn *conn, cfg SieveConfig, name string) error {
	resp, err := runSimpleCommand(ctx, cn, "DELETESCRIPT "+quoteString(name))
	if err != nil {
		if isCtxErr(err) {
			log.Info("sieve: deletescript: canceled", "accountID", cfg.AccountID, "name", name, "error", err)
			return err
		}
		log.Error("sieve: deletescript: failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return fmt.Errorf("sieve: deletescript: %w", &ErrUnavailable{Err: err})
	}
	if resp.Status == "BYE" {
		return fmt.Errorf("sieve: deletescript: %w", hungUp(log, cfg, resp))
	}
	if resp.Status != "OK" {
		log.Info("sieve: deletescript: rejected", "accountID", cfg.AccountID, "name", name, "reason", resp.Human)
		return &ScriptRejected{Name: name, Reason: resp.Human, Code: resp.Code}
	}

	log.Info("sieve: deletescript: complete", "accountID", cfg.AccountID, "name", name)
	return nil
}

// SetActive implements Manager by issuing SETACTIVE (RFC 5804 §2.9). An
// empty name issues SETACTIVE "" (the deactivate-all form), leaving every
// script in place but marking none active.
func (c *Client) SetActive(ctx context.Context, cfg SieveConfig, name string) error {
	cn, _, err := connect(ctx, cfg)
	if err != nil {
		c.logger().Error("sieve: setactive: connect failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return err
	}
	defer closeConn(c.logger(), cn, "sieve: setactive: close", "accountID", cfg.AccountID)

	return setActive(ctx, c.logger(), cn, cfg, name)
}

// setActive issues SETACTIVE on an open connection.
func setActive(ctx context.Context, log *slog.Logger, cn *conn, cfg SieveConfig, name string) error {
	resp, err := runSimpleCommand(ctx, cn, "SETACTIVE "+quoteString(name))
	if err != nil {
		if isCtxErr(err) {
			log.Info("sieve: setactive: canceled", "accountID", cfg.AccountID, "name", name, "error", err)
			return err
		}
		log.Error("sieve: setactive: failed", "accountID", cfg.AccountID, "name", name, "error", err)
		return fmt.Errorf("sieve: setactive: %w", &ErrUnavailable{Err: err})
	}
	if resp.Status == "BYE" {
		return fmt.Errorf("sieve: setactive: %w", hungUp(log, cfg, resp))
	}
	if resp.Status != "OK" {
		log.Info("sieve: setactive: rejected", "accountID", cfg.AccountID, "name", name, "reason", resp.Human)
		return &ScriptRejected{Name: name, Reason: resp.Human, Code: resp.Code}
	}

	log.Info("sieve: setactive: complete", "accountID", cfg.AccountID, "name", name)
	return nil
}

// runSimpleCommand writes cmd, then reads the resulting response, honoring
// ctx cancellation and the per-command deadline via runCommand — the common shape shared by every
// no-literal-argument command (LISTSCRIPTS, GETSCRIPT, DELETESCRIPT,
// SETACTIVE). PUTSCRIPT is the one exception, since its content argument
// must be sent as a string literal (see writeLiteralLine / PutScript
// above).
func runSimpleCommand(ctx context.Context, c *conn, cmd string) (*response, error) {
	return runCommand(ctx, c, func(cc *conn) (*response, error) {
		if err := cc.writeLine(cmd); err != nil {
			return nil, err
		}
		return cc.readResponse()
	})
}

// writeLiteralLine writes prefixWithMarker (a command line already ending
// in a trailing `{n+}` synchronizing-literal marker), followed by content's
// raw bytes and a terminating CRLF, flushing once — the client-side
// counterpart to conn.readLine's literal decoding (client.go), needed
// because Sieve script content can itself contain arbitrary bytes
// (including embedded CRLFs) that a quoted string can't safely carry.
func (c *conn) writeLiteralLine(prefixWithMarker string, content string) error {
	if _, err := c.w.WriteString(prefixWithMarker); err != nil {
		return err
	}
	if _, err := c.w.WriteString("\r\n"); err != nil {
		return err
	}
	if _, err := c.w.WriteString(content); err != nil {
		return err
	}
	if _, err := c.w.WriteString("\r\n"); err != nil {
		return err
	}
	return c.w.Flush()
}

// parseQuotedToken extracts the first double-quoted (backslash-escaped)
// token from s and returns it along with the trimmed remainder of the
// string, e.g. `"my-filters" ACTIVE` -> ("my-filters", "ACTIVE", true). Used
// to parse LISTSCRIPTS data lines (RFC 5804 §2.7).
func parseQuotedToken(s string) (token, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, `"`) {
		return "", s, false
	}

	var sb strings.Builder
	i := 1
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			sb.WriteByte(s[i+1])
			i += 2
			continue
		}
		if s[i] == '"' {
			i++
			return sb.String(), strings.TrimSpace(s[i:]), true
		}
		sb.WriteByte(s[i])
		i++
	}
	return "", s, false
}
