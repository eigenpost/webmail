package sieve

import (
	"fmt"

	"github.com/imapio/imapio/backend/internal/imap"
)

// ErrReauthRequired, ErrUnavailable, and ErrUnsupported are re-exported (via
// type alias, not a new definition) from internal/imap's error taxonomy, per
// research.md §17-§18 and data-model.md's "Error types (Sieve addition)":
// connection/auth/capability failures mean exactly the same thing on the
// Sieve side as they do on the IMAP/SMTP side, so the REST layer's
// errors.Is/errors.As branching (contracts/rest-api.md's shared error
// taxonomy) works identically against one canonical set of sentinel types
// instead of needing to check a third independent set. A bare *ErrUnsupported
// (no Capability set beyond "ManageSieve") at connect time means the server
// has no ManageSieve support at all (research.md §17). Type aliases (rather
// than `var ErrX = imap.ErrX`, which isn't valid for these struct types
// anyway) keep errors.As matching against *imap.ErrReauthRequired etc.
// working unchanged for callers on either side.
type (
	ErrReauthRequired = imap.ErrReauthRequired
	ErrUnavailable    = imap.ErrUnavailable
	ErrUnsupported    = imap.ErrUnsupported
)

// ScriptRejected indicates the ManageSieve server understood a
// PUTSCRIPT/SETACTIVE/DELETESCRIPT request but refused it with a NO response
// for a per-operation reason (bad Sieve syntax, quota exceeded, name
// conflict, "cannot delete the active script" per RFC 5804 §2.10) — neither
// an auth nor an availability failure, per research.md §18 and data-model.md
// "Error types (Sieve addition)". Directly parallel to internal/smtp's
// SendRejected.
type ScriptRejected struct {
	// Name is the script name the operation targeted (empty for the
	// SETACTIVE "" deactivate-all form).
	Name string
	// Reason is the server's own human-readable NO response text, passed
	// through verbatim — never client-reparsed (research.md §15).
	Reason string
	// Code is the NO response's code, upper-cased, if the server sent one
	// (RFC 5804 §1.3), e.g. "NONEXISTENT" for a script that does not
	// exist, which the API layer maps to 404 not_found.
	Code string
	// Err is the underlying protocol error, when present.
	Err error
}

func (e *ScriptRejected) Error() string {
	if e.Name != "" {
		return fmt.Sprintf("sieve: script %q rejected: %s", e.Name, e.Reason)
	}
	return fmt.Sprintf("sieve: rejected: %s", e.Reason)
}

// Unwrap allows errors.Is/errors.As to reach the wrapped protocol error, when
// present.
func (e *ScriptRejected) Unwrap() error {
	return e.Err
}
