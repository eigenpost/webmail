package smtp

import (
	"fmt"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// ErrReauthRequired, ErrUnavailable, and ErrUnsupported are re-exported
// (via type alias, not a new definition) from internal/imap's error
// taxonomy, per research.md §13 and data-model.md's "Error types (SMTP
// addition)": connection/auth/extension-negotiation failures mean exactly
// the same thing on the SMTP side as they do on the IMAP side, so the REST
// layer's errors.Is/errors.As branching (contracts/rest-api.md's shared
// error taxonomy) works identically against one canonical set of sentinel
// types instead of needing to check two independent sets. Type aliases
// (rather than `var ErrX = imap.ErrX`, which isn't valid for these struct
// types anyway) keep errors.As matching against *imap.ErrReauthRequired
// etc. working unchanged for callers on either side.
type (
	ErrReauthRequired = imap.ErrReauthRequired
	ErrUnavailable    = imap.ErrUnavailable
	ErrUnsupported    = imap.ErrUnsupported
)

// SendRejected indicates delivery could not proceed at all — either every
// recipient was rejected by the server, or the message itself (a MAIL FROM/
// DATA-level rejection, as opposed to a per-RCPT-TO one) was rejected. This
// is distinct from a SendResult with a non-empty Rejected map alongside a
// non-empty Accepted map, which is a *partial* success and is returned as a
// non-error value (research.md §12, data-model.md "Error types (SMTP
// addition)").
type SendRejected struct {
	// Rejected maps each rejected recipient address to the server-reported
	// rejection reason. May be empty if the rejection was at the message
	// level (e.g. MAIL FROM itself was refused) rather than per-recipient.
	Rejected map[string]string

	// Err is the underlying SMTP protocol error, when the rejection stemmed
	// from a single message-level failure rather than purely per-recipient
	// RCPT TO responses. May be nil when Rejected alone fully describes the
	// failure.
	Err error
}

func (e *SendRejected) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("smtp: message rejected: %v", e.Err)
	}
	return fmt.Sprintf("smtp: message rejected: %d recipient(s) rejected", len(e.Rejected))
}

// Unwrap allows errors.Is/errors.As to reach the wrapped SMTP protocol
// error, when present.
func (e *SendRejected) Unwrap() error {
	return e.Err
}
