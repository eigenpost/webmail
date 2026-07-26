package smtp

import (
	"io"
	"time"

	"github.com/emersion/go-message/mail"
)

// composeMIME turns msg into a streamed RFC 5322/MIME message, per S013 and
// research.md §10 / data-model.md's OutgoingMessage notes:
//
//   - The returned io.Reader is the fully composed message (headers + body),
//     produced via go-message/mail.Writer on the other end of an io.Pipe so
//     that draining the reader (e.g. via the SMTP DATA command's writer)
//     pulls Attachment.Content through in whatever chunks the caller reads
//     in — this package never buffers attachment content in memory.
//   - The returned []string is the full SMTP envelope recipient list
//     (To ∪ Cc ∪ Bcc) the caller should RCPT TO. Bcc addresses are included
//     here but are never written into the composed headers, so recipients
//     can't see each other's Bcc (data-model.md).
//   - Both TextBody and HTMLBody present composes a multipart/alternative
//     message; only one present composes a single non-multipart part.
//
// composeMIME itself performs no OutgoingMessage validation (S016's concern,
// enforced by Send before composeMIME is ever called) — an otherwise-odd but
// not-invalid message (e.g. no Subject) composes without error.
func composeMIME(msg OutgoingMessage) (io.Reader, []string, error) {
	recipients := make([]string, 0, len(msg.To)+len(msg.Cc)+len(msg.Bcc))
	recipients = append(recipients, msg.To...)
	recipients = append(recipients, msg.Cc...)
	recipients = append(recipients, msg.Bcc...)

	header := buildHeader(msg)

	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(writeMessage(pw, header, msg))
	}()

	return pr, recipients, nil
}

// buildHeader constructs the top-level mail.Header for msg. Bcc is
// deliberately never set here.
func buildHeader(msg OutgoingMessage) mail.Header {
	var h mail.Header

	if msg.From != "" {
		h.SetAddressList("From", toMailAddresses([]string{msg.From}))
	}
	if len(msg.To) > 0 {
		h.SetAddressList("To", toMailAddresses(msg.To))
	}
	if len(msg.Cc) > 0 {
		h.SetAddressList("Cc", toMailAddresses(msg.Cc))
	}
	if msg.Subject != "" {
		h.SetSubject(msg.Subject)
	}
	h.SetDate(time.Now())

	id := msg.messageID
	if id == "" {
		id = generateMessageID()
	}
	h.SetMessageID(id)

	return h
}

func toMailAddresses(addrs []string) []*mail.Address {
	out := make([]*mail.Address, len(addrs))
	for i, a := range addrs {
		out[i] = &mail.Address{Address: a}
	}
	return out
}

// generateMessageID produces a fresh RFC 2822-style Message-Id value
// (without angle brackets), for use both as the composed header and as
// SendResult.MessageID (Send stashes the same value onto
// OutgoingMessage.messageID before calling composeMIME so both match).
func generateMessageID() string {
	var h mail.Header
	// A fixed hostname avoids depending on os.Hostname() (which can fail or
	// vary by environment); uniqueness comes from the timestamp+nonce that
	// GenerateMessageIDWithHostname mixes in, not from the hostname itself.
	if err := h.GenerateMessageIDWithHostname("imapio.local"); err != nil {
		// Extremely unlikely (only fails if crypto/rand.Read fails); fall
		// back to a timestamp-only id rather than propagating an error from
		// what's otherwise a non-fallible code path.
		return time.Now().UTC().Format("20060102T150405.000000000") + "@imapio.local"
	}
	id, _ := h.MessageID()
	return id
}

// writeMessage streams msg's body (per hasAttachments/hasBoth combination)
// into w using header as the top-level RFC 5322 header.
func writeMessage(w io.Writer, header mail.Header, msg OutgoingMessage) error {
	hasAttachments := len(msg.Attachments) > 0
	hasBoth := msg.TextBody != "" && msg.HTMLBody != ""

	if !hasAttachments {
		if hasBoth {
			iw, err := mail.CreateInlineWriter(w, header)
			if err != nil {
				return err
			}
			if err := writeAlternativeParts(iw, msg); err != nil {
				return err
			}
			return iw.Close()
		}
		return writeSinglePart(w, header, msg)
	}

	mw, err := mail.CreateWriter(w, header)
	if err != nil {
		return err
	}

	if hasBoth {
		iw, err := mw.CreateInline()
		if err != nil {
			return err
		}
		if err := writeAlternativeParts(iw, msg); err != nil {
			return err
		}
		if err := iw.Close(); err != nil {
			return err
		}
	} else {
		if err := writeSingleInlinePart(mw, msg); err != nil {
			return err
		}
	}

	for _, att := range msg.Attachments {
		if err := writeAttachment(mw, att); err != nil {
			return err
		}
	}

	return mw.Close()
}

// writeAlternativeParts writes the text/plain and text/html parts of a
// multipart/alternative message.
func writeAlternativeParts(iw *mail.InlineWriter, msg OutgoingMessage) error {
	if msg.TextBody != "" {
		var ih mail.InlineHeader
		ih.Set("Content-Type", "text/plain; charset=utf-8")
		pw, err := iw.CreatePart(ih)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(pw, msg.TextBody); err != nil {
			pw.Close()
			return err
		}
		if err := pw.Close(); err != nil {
			return err
		}
	}
	if msg.HTMLBody != "" {
		var ih mail.InlineHeader
		ih.Set("Content-Type", "text/html; charset=utf-8")
		pw, err := iw.CreatePart(ih)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(pw, msg.HTMLBody); err != nil {
			pw.Close()
			return err
		}
		if err := pw.Close(); err != nil {
			return err
		}
	}
	return nil
}

// writeSinglePart writes msg's sole body representation (TextBody xor
// HTMLBody) as the entire top-level (non-multipart) entity, using header as
// the top-level header with an added Content-Type.
func writeSinglePart(w io.Writer, header mail.Header, msg OutgoingMessage) error {
	body := msg.TextBody
	contentType := "text/plain; charset=utf-8"
	if body == "" {
		body = msg.HTMLBody
		contentType = "text/html; charset=utf-8"
	}
	header.Set("Content-Type", contentType)

	pw, err := mail.CreateSingleInlineWriter(w, header)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(pw, body); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}

// writeSingleInlinePart writes msg's sole body representation as a single
// inline part of a multipart/mixed message that also carries attachments.
func writeSingleInlinePart(mw *mail.Writer, msg OutgoingMessage) error {
	body := msg.TextBody
	contentType := "text/plain; charset=utf-8"
	if body == "" {
		body = msg.HTMLBody
		contentType = "text/html; charset=utf-8"
	}

	var ih mail.InlineHeader
	ih.Set("Content-Type", contentType)
	pw, err := mw.CreateSingleInline(ih)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(pw, body); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}

// writeAttachment streams att.Content into a new attachment part of mw,
// never buffering the content fully in memory (io.Copy pulls bytes through
// in whatever chunks att.Content.Read hands back).
func writeAttachment(mw *mail.Writer, att Attachment) error {
	var ah mail.AttachmentHeader
	ah.SetFilename(att.Filename)
	if att.MIMEType != "" {
		ah.Set("Content-Type", att.MIMEType)
	}

	pw, err := mw.CreateAttachment(ah)
	if err != nil {
		return err
	}
	if _, err := io.Copy(pw, att.Content); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}
