package sieve

import (
	"context"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Manager is the ManageSieve-facing capability this package exposes. Callers
// obtain a Manager per authenticated account; all methods
// respect ctx cancellation the same way internal/imap.Engine and
// internal/smtp.Sender do (the hand-rolled client applies the identical
// blocking-call-in-goroutine, select-on-ctx.Done() pattern, since
// ManageSieve, like SMTP, has no native context support).
type Manager interface {
	// ListScripts returns every script name and its active flag for the
	// account, without fetching content.
	ListScripts(ctx context.Context, cfg SieveConfig) ([]ScriptSummary, error)

	// GetScript fetches one script's full content by name.
	GetScript(ctx context.Context, cfg SieveConfig, name string) (SieveScript, error)

	// PutScript uploads (creates or overwrites) a script under name. The
	// server re-validates Sieve syntax on every PUTSCRIPT;
	// a syntactically invalid script returns ScriptRejected, not a generic
	// error.
	PutScript(ctx context.Context, cfg SieveConfig, name string, content string) error

	// DeleteScript removes a script by name. Deleting the currently-active
	// script is refused by the server (RFC 5804 §2.10) and surfaces as
	// ScriptRejected.
	DeleteScript(ctx context.Context, cfg SieveConfig, name string) error

	// SetActive marks name as the account's one active script. An empty
	// name deactivates Sieve processing entirely for the account (RFC 5804
	// §2.9's SETACTIVE "" form) without deleting any script.
	SetActive(ctx context.Context, cfg SieveConfig, name string) error

	// Capabilities returns the cached ManageSieve capability set from the
	// last connect (e.g. SASL mechanisms, SIEVE extension list), mirroring
	// internal/imap.Engine.Capabilities / internal/smtp.Sender.Capabilities
	// for API-layer diagnostics and for detecting "no ManageSieve support at
	// all" before any script operation is attempted.
	Capabilities(ctx context.Context, cfg SieveConfig) (map[string]bool, error)
}

// SieveConfig carries the connection/auth parameters for one account's
// ManageSieve endpoint, structurally parallel to imap.SessionConfig/
// smtp.SMTPConfig: same TLSMode enum, same credential
// shape, so the account-config resolver (cmd/server/main.go) can source all
// three from one consistent shape.
type SieveConfig struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   imap.TLSMode // reused enum, so one account config shape serves every protocol
	Username  string
	Secret    string // never logged; caller owns lifecycle/redaction upstream
	// AuthzID, when set, goes as SASL PLAIN's authorization identity: a
	// master user (Username) signing in as another mailbox.
	AuthzID string
	// Token, when set, gives an access token for Username, and the
	// connection signs in with XOAUTH2 instead of PLAIN; Secret and AuthzID
	// are unused. It is called for every connection, so it should hand out
	// a cached token while one is valid. An error that is an
	// *ErrReauthRequired marks the sign-in as withdrawn; any other, other
	// than the context's, means the token couldn't be had just now
	// (*ErrUnavailable). Tokens are never logged.
	Token func(ctx context.Context) (string, error)
	// Dial opens the TCP connection to Host:Port. Nil dials directly. The
	// server wiring passes a dialer that refuses private addresses for every
	// host the operator's configuration doesn't name. TLS
	// still verifies the certificate for Host, never the address dialled.
	Dial imap.DialFunc
}

// SieveScript is a named script as stored on the server (opaque content, no
// client-side parsing).
type SieveScript struct {
	Name    string
	Content string
	Active  bool
}

// ScriptSummary is a lightweight listing entry (RFC 5804 LISTSCRIPTS returns
// name + active flag, not content) — avoids fetching every script's full
// body just to render a list.
type ScriptSummary struct {
	Name   string
	Active bool
}
