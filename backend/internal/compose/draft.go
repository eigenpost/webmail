package compose

import (
	"time"

	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// Draft is a message as its author wrote it, before it is composed. The
// threading fields and recipients are expected to have passed
// ThreadingProblem, TrimReferences and RecipientProblem; composing does not
// check them again beyond what the MIME writer refuses.
type Draft struct {
	// From is the bare sender address; FromName, optional, is the display
	// name written beside it.
	From     string
	FromName string
	// To, Cc and Bcc hold one address per entry, bare or with a display
	// name.
	To, Cc, Bcc []string
	Subject     string
	TextBody    string
	// HTMLBody is the rich body, "" for a plain-text message.
	HTMLBody string
	// InReplyTo and References are message-ids with their angle brackets;
	// empty means none.
	InReplyTo  string
	References []string
	// Attachments are read once, while the message is composed.
	Attachments []smtp.Attachment
}

// Message is d as the smtp package's outgoing message. Callers that add
// parts streamed from the mail server append them to its Attachments
// before composing.
func (d Draft) Message() smtp.OutgoingMessage {
	return smtp.OutgoingMessage{
		From:        d.From,
		FromName:    d.FromName,
		To:          d.To,
		Cc:          d.Cc,
		Bcc:         d.Bcc,
		Subject:     d.Subject,
		TextBody:    d.TextBody,
		HTMLBody:    d.HTMLBody,
		Attachments: d.Attachments,
		InReplyTo:   d.InReplyTo,
		References:  d.References,
	}
}

// Build composes d as a stored message; see Stored.
func (d Draft) Build(now time.Time) (messageID string, raw []byte, err error) {
	return Stored(d.Message(), now)
}

// Stored composes msg for keeping in a mail folder, Bcc included, under a
// fresh Message-ID from the sender's domain, dated now. The id comes back
// without angle brackets, as the Message-Id header carries it inside them.
// Errors are the smtp package's: an *smtp.ErrInvalidMessage for a
// recipient that does not parse, one wrapping smtp.ErrMessageTooLarge past
// the size cap, or the failure of an attachment's reader.
func Stored(msg smtp.OutgoingMessage, now time.Time) (messageID string, raw []byte, err error) {
	messageID = smtp.GenerateMessageID(msg.From)
	raw, err = smtp.ComposeStored(msg, messageID, now)
	if err != nil {
		return "", nil, err
	}
	return messageID, raw, nil
}
