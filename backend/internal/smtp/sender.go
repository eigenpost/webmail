// Package smtp is the Go SMTP send engine (replacement for the legacy PHP
// MailSo\Smtp client), sibling to backend/internal/imap. The Sender
// interface below is its contract with the REST layer.
package smtp

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Sender is the SMTP-facing capability this package exposes. Callers obtain
// a Sender per authenticated account; all methods
// respect ctx cancellation the same way internal/imap's Engine does
// (the same pattern applies here — go-smtp's Client is
// likewise not natively context-aware for in-flight commands).
type Sender interface {
	// Send composes msg into a MIME message and relays it via SMTP using cfg.
	// Connects fresh (or reuses a short-lived connection — an implementation
	// detail), authenticates, and issues MAIL FROM/RCPT TO/DATA.
	//
	// Returns a SendResult on any outcome where the server engaged with the
	// message — including a partial-rejection
	// outcome, which is NOT an error. Returns an error
	// (ErrReauthRequired / ErrUnavailable / ErrUnsupported / SendRejected)
	// only when delivery could not proceed at all.
	Send(ctx context.Context, cfg SMTPConfig, msg OutgoingMessage) (SendResult, error)

	// Capabilities returns the cached ESMTP extension set from the last
	// connect (e.g. 8BITMIME, SMTPUTF8, AUTH mechanisms), mirroring
	// internal/imap.Engine.Capabilities for API-layer diagnostics.
	Capabilities(ctx context.Context, cfg SMTPConfig) (map[string]bool, error)
}

// SMTPConfig carries the connection/auth parameters for one account's
// outgoing SMTP relay, structurally parallel to imap.SessionConfig:
// same TLSMode enum, same credential shape, so the
// account-config resolver (cmd/server/main.go) can source both from one
// consistent shape.
type SMTPConfig struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   imap.TLSMode // reused enum, so one account config shape serves every protocol
	Username  string
	Secret    string // never logged; caller owns lifecycle/redaction upstream
	// TokenAuth sends Secret as a bearer token (OAUTHBEARER), for an API key.
	TokenAuth bool
	// Token, when set, gives an OAuth access token for Username, and the
	// connection signs in with XOAUTH2 (Google's and Microsoft's mechanism)
	// instead; Secret and TokenAuth are unused. An error that is an
	// *ErrReauthRequired marks the grant as withdrawn; any other, other than
	// the context's, means the token couldn't be had just now
	// (*ErrUnavailable). Tokens are never logged.
	Token func(ctx context.Context) (string, error)
	// Dial opens the TCP connection to Host:Port. Nil dials directly. The
	// server wiring passes a dialer that refuses private addresses for every
	// host the operator's configuration doesn't name. TLS
	// still verifies the certificate for Host, never the address dialled.
	Dial imap.DialFunc
}

// OutgoingMessage is the caller-supplied message to send, before MIME
// composition.
type OutgoingMessage struct {
	From string
	// FromName is the display name in the From header, optional. From stays the
	// bare address, because it is also the envelope sender.
	FromName string
	// To, Cc and Bcc each hold one address per entry, bare or with a
	// display name (ParseRecipient).
	To, Cc, Bcc []string
	Subject     string
	TextBody    string
	HTMLBody    string // optional
	Attachments []Attachment

	// MessageID optionally fixes the Message-Id header value (without angle
	// brackets). When empty, Send generates one. Either way the composed
	// header and SendResult.MessageID report the same value. Callers set it
	// (with Date) when they also store a copy via ComposeStored, so the
	// delivered message and its Sent copy match.
	MessageID string
	// Date optionally fixes the Date header; the zero value means "now".
	Date time.Time

	// InReplyTo and References are the threading headers of a reply or
	// forward, each a message-id
	// with its angle brackets, written as given and omitted when empty.
	// The API layer validates and trims them; the header writer refuses
	// CR/LF in any value, so they cannot inject another header.
	InReplyTo  string
	References []string

	// AutoSubmitted marks mail a machine wrote (RFC 3834), so auto-replies
	// don't answer it.
	AutoSubmitted bool

	// Calendar, when set, makes the message a calendar message (an
	// invitation, an answer or a cancellation, RFC 6047): a
	// multipart/alternative of TextBody and this part. HTMLBody and
	// Attachments are not written then.
	Calendar *CalendarPart
}

// CalendarPart is the iCalendar object a calendar message carries.
type CalendarPart struct {
	// Method is the object's METHOD (REQUEST, REPLY, CANCEL), repeated as
	// the Content-Type's method parameter, which RFC 6047 requires.
	Method string
	// Body is the iCalendar text.
	Body []byte
}

// Attachment is one file attached to an OutgoingMessage. Content is read in
// chunks into the MIME writer. Send composes the whole message before MAIL
// FROM into a buffer capped at 35 MiB (composeMIME), so a read error fails
// the send before anything is delivered.
type Attachment struct {
	Filename string
	MIMEType string
	Content  io.Reader

	// Raw writes Content unencoded, labelled 7bit, or 8bit when it holds
	// an octet over 127, instead of base64. It is for a message/rfc822
	// attachment (a forwarded original), which
	// RFC 2046 §5.2.1 allows no other encoding, so the attachment decodes
	// to the original's bytes. The one change made is go-message's: a line
	// over SMTP's 998 octets is broken, as delivery requires.
	Raw bool
	// Size is Content's length in bytes when known, else 0. It sizes the
	// compose buffer up front, so a large attachment is copied into it
	// once rather than through repeated regrowth.
	Size int64
	// ContentID, when set, makes this an inline part (a picture the HTML
	// body references as cid:ContentID): it is written with
	// Content-Disposition inline and a Content-ID header inside a
	// multipart/related around the body. Without an HTMLBody it is written
	// as an ordinary attachment.
	ContentID string
}

// ErrInvalidMessage indicates msg failed OutgoingMessage's pre-flight
// validation rules (non-empty From, at least one of To/Cc/Bcc, at least
// one of TextBody/HTMLBody unless the message has an attachment)
// before any SMTP connection was attempted. The REST layer maps this
// to 400 invalid_request (docs/api/compose-and-drafts.md#send), or to 413
// payload_too_large when Err is ErrMessageTooLarge.
type ErrInvalidMessage struct {
	Reason string
	// Err is the compose failure behind Reason, if any (e.g.
	// ErrMessageTooLarge); nil for a validation failure.
	Err error
}

func (e *ErrInvalidMessage) Error() string {
	return "smtp: invalid message: " + e.Reason
}

// Unwrap allows errors.Is/errors.As to reach the compose failure.
func (e *ErrInvalidMessage) Unwrap() error {
	return e.Err
}

// Validate checks msg as Send does before connecting, for a message
// composed now and sent later: the same *ErrInvalidMessage.
func (msg OutgoingMessage) Validate() error {
	return msg.validate()
}

// validate checks msg against OutgoingMessage's validation
// rules, returning a *ErrInvalidMessage describing every violated rule (not
// just the first) when invalid, or nil when msg is valid.
func (msg OutgoingMessage) validate() error {
	var reasons []string

	if strings.TrimSpace(msg.From) == "" {
		reasons = append(reasons, "from is required")
	}
	if len(msg.To) == 0 && len(msg.Cc) == 0 && len(msg.Bcc) == 0 {
		reasons = append(reasons, "at least one of to/cc/bcc is required")
	} else if _, err := parseRecipients(msg); err != nil {
		reasons = append(reasons, err.Error())
	}
	// A message of attachments only (a forward as attachment) is valid;
	// one with neither body nor attachment is not.
	if msg.TextBody == "" && msg.HTMLBody == "" && len(msg.Attachments) == 0 {
		reasons = append(reasons, "at least one of textBody/htmlBody is required")
	}

	if len(reasons) == 0 {
		return nil
	}
	return &ErrInvalidMessage{Reason: strings.Join(reasons, "; ")}
}

// ParseRecipient parses one To, Cc or Bcc entry of an OutgoingMessage: a
// bare address ("alice@example.com") or one with a display name
// ("Alice <alice@example.com>", "\"Alice\" <alice@example.com>"). Anything
// else, a list or a group included, is an error: an entry taken as a bare
// address without parsing turns a display name into a mangled address
// that grows with every save of a draft.
func ParseRecipient(s string) (*mail.Address, error) {
	return mail.ParseAddress(s)
}

// InvalidRecipientError is an OutgoingMessage recipient ParseRecipient
// refuses. Field names it as the request does, e.g. "cc[1]".
type InvalidRecipientError struct {
	Field string
	Err   error
}

func (e *InvalidRecipientError) Error() string {
	return e.Field + " is not a valid address"
}

func (e *InvalidRecipientError) Unwrap() error {
	return e.Err
}

// SendResult is returned on a successful (possibly partial) send, with
// each recipient's outcome.
type SendResult struct {
	// Accepted lists recipient addresses the server accepted (250 to RCPT
	// TO, and the message body accepted via DATA).
	Accepted []string
	// Rejected maps recipient address -> server-reported rejection reason,
	// for recipients the server refused individually; empty when every
	// recipient was accepted.
	Rejected map[string]string
	// MessageID is the Message-Id header value this package generated and
	// sent, for caller-side correlation/logging (SMTP itself does not echo
	// it back).
	MessageID string
}
