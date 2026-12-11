package smtp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

// defaultMaxMessageBytes caps the composed message Send delivers and
// ComposeStored stores. It is the same 35 MiB as the API's compose request
// cap (internal/api maxComposeRequestBytes); that
// constant is unexported and api imports this package, so the value is
// repeated here.
const defaultMaxMessageBytes = 35 << 20

// maxMessageBytes is the cap in force: defaultMaxMessageBytes, lowered only
// by SetMaxMessageBytesForTest. Atomic so a test lowering it cannot race a
// compose still running from an earlier test.
var maxMessageBytes atomic.Int64

func init() {
	maxMessageBytes.Store(defaultMaxMessageBytes)
}

// SetMaxMessageBytesForTest lowers the composed-message cap to n bytes so
// tests (here and in internal/api) can cross it with a few KiB instead of
// composing 35 MiB. It returns a func restoring the previous cap. Never
// call it outside tests.
func SetMaxMessageBytesForTest(n int) (restore func()) {
	prev := maxMessageBytes.Swap(int64(n))
	return func() { maxMessageBytes.Store(prev) }
}

// ErrMessageTooLarge is returned (inside *ErrInvalidMessage from Send, or
// as is from ComposeStored) once a composed message would exceed the cap
// (35 MiB). The API layer maps it to 413 payload_too_large.
var ErrMessageTooLarge = errors.New("composed message exceeds the 35 MiB limit")

// boundedBuffer is a bytes.Buffer that refuses to grow past max bytes.
type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		return 0, ErrMessageTooLarge
	}
	return b.buf.Write(p)
}

// composeOverhead is what newComposeBuffer adds to the attachment sizes
// for headers, text parts and MIME boundaries.
const composeOverhead = 64 << 10

// newComposeBuffer returns the bounded buffer msg is composed into, grown
// up front when its attachments carry a Size: their encoded length (base64
// adds a third plus line breaks; Raw adds nothing) plus the text bodies and
// composeOverhead, never past the cap. Without sizes it starts empty, as
// before.
func newComposeBuffer(msg OutgoingMessage) *boundedBuffer {
	out := &boundedBuffer{max: int(maxMessageBytes.Load())}
	var attached int64
	for _, a := range msg.Attachments {
		switch {
		case a.Size <= 0:
		case a.Raw:
			attached += a.Size
		default:
			attached += a.Size*4/3 + a.Size/38
		}
	}
	if attached == 0 {
		return out
	}
	hint := attached + int64(len(msg.TextBody)+len(msg.HTMLBody)) + composeOverhead
	out.buf.Grow(int(min(hint, int64(out.max))))
	return out
}

// relabelEightBit rewrites the "Content-Transfer-Encoding: 7bit" header
// written between offsets start and end to 8bit. Both values have the
// same length, so nothing after it moves.
func (b *boundedBuffer) relabelEightBit(start, end int) error {
	region := b.buf.Bytes()[start:end]
	i := bytes.Index(region, []byte(rawEncodingHeader))
	if i < 0 {
		return errors.New("compose: attachment transfer encoding header not found")
	}
	copy(region[i+len(rawEncodingHeader)-len("7bit"):], "8bit")
	return nil
}

// composeMIME turns msg into a complete RFC 5322/MIME message:
//
//   - The whole message is composed (attachment content read and encoded)
//     before Send issues any SMTP command, so invalid input -- e.g. bad
//     base64 behind an Attachment.Content reader -- fails the send before
//     MAIL FROM instead of truncating a message mid-DATA. Any compose
//     failure is an *ErrInvalidMessage.
//   - Principle I: holding the message in memory is acceptable here only
//     because it is size-bounded by maxMessageBytes; exceeding it is an
//     *ErrInvalidMessage too. Attachment content is still read in chunks.
//   - The returned []string is the full SMTP envelope recipient list
//     (To ∪ Cc ∪ Bcc, bare addresses) the caller should RCPT TO. Bcc addresses are included
//     here but are never written into the composed headers, so recipients
//     can't see each other's Bcc.
//   - Both TextBody and HTMLBody present composes a multipart/alternative
//     message; only one present composes a single non-multipart part.
//
// composeMIME itself performs no OutgoingMessage validation (Send's
// validate does that before composeMIME is ever called) — an otherwise-odd but
// not-invalid message (e.g. no Subject) composes without error.
func composeMIME(msg OutgoingMessage) (io.Reader, []string, error) {
	rcpt, err := parseRecipients(msg)
	if err != nil {
		return nil, nil, &ErrInvalidMessage{Reason: err.Error(), Err: err}
	}
	// The envelope takes the bare addresses: a display name belongs in the
	// header only, and RCPT TO with one is refused or misrouted.
	recipients := make([]string, 0, len(rcpt.to)+len(rcpt.cc)+len(rcpt.bcc))
	for _, list := range [][]*mail.Address{rcpt.to, rcpt.cc, rcpt.bcc} {
		for _, a := range list {
			recipients = append(recipients, a.Address)
		}
	}

	header := buildHeader(msg, rcpt, false)

	out := newComposeBuffer(msg)
	if err := writeMessage(out, header, msg); err != nil {
		return nil, nil, &ErrInvalidMessage{Reason: "compose: " + err.Error(), Err: err}
	}

	return bytes.NewReader(out.buf.Bytes()), recipients, nil
}

// ComposeStored composes msg as a complete message for storing in a mail
// folder -- a draft or a Sent copy -- rather
// than delivering it. It differs from composeMIME in three ways:
//
//   - the Bcc header IS written, so a resumed draft keeps its Bcc and the
//     sender's Sent copy records who it went to (delivered mail
//     never carries it);
//   - messageID and date are fixed by the caller, so a Sent copy matches the
//     delivered message exactly;
//   - msg is not validated: a draft may have every field empty. Each
//     recipient given must still parse (ParseRecipient), or the result is
//     an *ErrInvalidMessage wrapping *InvalidRecipientError.
//
// The result is a []byte because IMAP APPEND needs the literal's length up
// front. It is bounded like a delivered message: past maxMessageBytes the
// error wraps ErrMessageTooLarge.
func ComposeStored(msg OutgoingMessage, messageID string, date time.Time) ([]byte, error) {
	msg.MessageID = messageID
	msg.Date = date

	rcpt, err := parseRecipients(msg)
	if err != nil {
		return nil, &ErrInvalidMessage{Reason: err.Error(), Err: err}
	}

	out := newComposeBuffer(msg)
	if err := writeMessage(out, buildHeader(msg, rcpt, true), msg); err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

// buildHeader constructs the top-level mail.Header for msg, with rcpt
// (parseRecipients) as its recipients. Bcc is written only when includeBcc
// is set (stored copies); composeMIME, which builds the delivered message,
// always passes false.
func buildHeader(msg OutgoingMessage, rcpt recipientLists, includeBcc bool) mail.Header {
	var h mail.Header

	if msg.From != "" {
		h.SetAddressList("From", []*mail.Address{{Name: msg.FromName, Address: msg.From}})
	}
	if len(rcpt.to) > 0 {
		h.SetAddressList("To", rcpt.to)
	}
	if len(rcpt.cc) > 0 {
		h.SetAddressList("Cc", rcpt.cc)
	}
	if includeBcc && len(rcpt.bcc) > 0 {
		h.SetAddressList("Bcc", rcpt.bcc)
	}
	if msg.Subject != "" {
		h.SetSubject(msg.Subject)
	}
	date := msg.Date
	if date.IsZero() {
		date = time.Now()
	}
	h.SetDate(date)

	id := msg.MessageID
	if id == "" {
		id = GenerateMessageID(msg.From)
	}
	h.SetMessageID(id)

	if msg.AutoSubmitted {
		h.Set("Auto-Submitted", "auto-generated")
	}
	if msg.InReplyTo != "" {
		h.Set("In-Reply-To", msg.InReplyTo)
	}
	if len(msg.References) > 0 {
		// Space-separated; the header writer folds the line at those spaces
		// once it passes 76 characters (RFC 5322 §2.2.3).
		h.Set("References", strings.Join(msg.References, " "))
	}

	return h
}

// recipientLists is an OutgoingMessage's To, Cc and Bcc, parsed.
type recipientLists struct {
	to, cc, bcc []*mail.Address
}

// parseRecipients parses msg's To, Cc and Bcc with ParseRecipient. The
// error names the first entry that is not an address.
func parseRecipients(msg OutgoingMessage) (recipientLists, error) {
	var out recipientLists
	var err error
	if out.to, err = parseRecipientList("to", msg.To); err != nil {
		return recipientLists{}, err
	}
	if out.cc, err = parseRecipientList("cc", msg.Cc); err != nil {
		return recipientLists{}, err
	}
	if out.bcc, err = parseRecipientList("bcc", msg.Bcc); err != nil {
		return recipientLists{}, err
	}
	return out, nil
}

func parseRecipientList(field string, list []string) ([]*mail.Address, error) {
	out := make([]*mail.Address, 0, len(list))
	for i, s := range list {
		a, err := ParseRecipient(s)
		if err != nil {
			return nil, &InvalidRecipientError{Field: fmt.Sprintf("%s[%d]", field, i), Err: err}
		}
		out = append(out, a)
	}
	return out, nil
}

// GenerateMessageID produces a fresh RFC 2822-style Message-Id value
// (without angle brackets), for use both as the composed header and as
// SendResult.MessageID (Send stores the same value in
// OutgoingMessage.MessageID before calling composeMIME so both match).
// Exported so callers storing a copy (drafts, Sent) can fix the ID up front.
// It carries the sender's domain: spam filters look at it, and a made-up one
// that doesn't match the sender counts against the mail.
func GenerateMessageID(from string) string {
	domain := messageIDDomain(from)
	var h mail.Header
	// Uniqueness comes from the timestamp+nonce that
	// GenerateMessageIDWithHostname mixes in, not from the domain.
	if err := h.GenerateMessageIDWithHostname(domain); err != nil {
		// Extremely unlikely (only fails if crypto/rand.Read fails); fall
		// back to a timestamp-only id rather than propagating an error from
		// what's otherwise a non-fallible code path.
		return time.Now().UTC().Format("20060102T150405.000000000") + "@" + domain
	}
	id, _ := h.MessageID()
	return id
}

// messageIDDomain is the domain of a sender address, or "localhost" for a draft
// with no usable sender yet.
func messageIDDomain(from string) string {
	_, domain, ok := strings.Cut(strings.TrimSpace(from), "@")
	valid := ok && domain != "" && strings.IndexFunc(domain, func(r rune) bool {
		return !(r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) < 0
	if !valid {
		return "localhost"
	}
	return strings.ToLower(domain)
}

// writeMessage streams msg's body (per hasAttachments/hasBoth combination)
// into w using header as the top-level RFC 5322 header.
func writeMessage(w *boundedBuffer, header mail.Header, msg OutgoingMessage) error {
	if msg.Calendar != nil {
		return writeCalendarMessage(w, header, msg)
	}
	if inline, regular := splitInline(msg); len(inline) > 0 {
		return writeRelatedMessage(w, header, msg, inline, regular)
	}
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

	switch {
	case msg.TextBody == "" && msg.HTMLBody == "":
		// Attachments only (a forward as attachment): no
		// empty body part, just the attachments in the multipart/mixed.
	case hasBoth:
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
	default:
		if err := writeSingleInlinePart(mw, msg); err != nil {
			return err
		}
	}

	for _, att := range msg.Attachments {
		if err := writeAttachment(w, mw.CreateAttachment, att); err != nil {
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
// in whatever chunks att.Content.Read hands back). out is the buffer mw
// writes to: a Raw attachment's header is written as 7bit and relabelled
// there once the content turns out to hold 8-bit octets, so the content is
// read once and never held apart from the composed message.
func writeAttachment(out *boundedBuffer, create func(mail.AttachmentHeader) (io.WriteCloser, error), att Attachment) error {
	var ah mail.AttachmentHeader
	ah.SetFilename(att.Filename)
	if att.MIMEType != "" {
		ah.Set("Content-Type", att.MIMEType)
	}

	content := att.Content
	var scan *eightBitScanner
	if att.Raw {
		ah.Set("Content-Transfer-Encoding", "7bit")
		scan = &eightBitScanner{r: att.Content}
		content = scan
	}

	start := out.buf.Len()
	pw, err := create(ah)
	if err != nil {
		return err
	}
	headerEnd := out.buf.Len()
	if _, err := io.Copy(pw, content); err != nil {
		pw.Close()
		return err
	}
	if err := pw.Close(); err != nil {
		return err
	}
	if scan != nil && scan.found {
		return out.relabelEightBit(start, headerEnd)
	}
	return nil
}

// rawEncodingHeader is the header line writeAttachment gives a Raw
// attachment, as go-message's header writer formats it.
const rawEncodingHeader = "Content-Transfer-Encoding: 7bit"

// eightBitScanner passes r through, noting whether any octet over 127
// went by.
type eightBitScanner struct {
	r     io.Reader
	found bool
}

func (s *eightBitScanner) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if !s.found {
		for _, c := range p[:n] {
			if c >= 0x80 {
				s.found = true
				break
			}
		}
	}
	return n, err
}

// splitInline separates msg's inline attachments (those with a ContentID)
// from the rest. Inline parts only exist next to an HTML body; without one
// every attachment is ordinary.
func splitInline(msg OutgoingMessage) (inline, regular []Attachment) {
	if msg.HTMLBody == "" {
		return nil, msg.Attachments
	}
	for _, att := range msg.Attachments {
		if att.ContentID != "" {
			inline = append(inline, att)
		} else {
			regular = append(regular, att)
		}
	}
	return inline, regular
}

// writeRelatedMessage writes a message whose HTML body references inline
// parts (RFC 2387): multipart/related holding the body (the alternative,
// or the HTML alone) and then the inline parts, itself inside
// multipart/mixed when there are ordinary attachments too.
func writeRelatedMessage(w *boundedBuffer, header mail.Header, msg OutgoingMessage, inline, regular []Attachment) error {
	if len(regular) == 0 {
		h := header.Copy()
		setRelatedType(&h.Header, msg)
		rel, err := message.CreateWriter(w, h.Header)
		if err != nil {
			return err
		}
		if err := writeRelatedParts(w, rel, msg, inline); err != nil {
			return err
		}
		return rel.Close()
	}

	h := header.Copy()
	h.Set("Content-Type", "multipart/mixed")
	mixed, err := message.CreateWriter(w, h.Header)
	if err != nil {
		return err
	}
	var rh message.Header
	setRelatedType(&rh, msg)
	rel, err := mixed.CreatePart(rh)
	if err != nil {
		return err
	}
	if err := writeRelatedParts(w, rel, msg, inline); err != nil {
		return err
	}
	if err := rel.Close(); err != nil {
		return err
	}
	createAttachment := func(ah mail.AttachmentHeader) (io.WriteCloser, error) {
		ah = mail.AttachmentHeader{Header: ah.Header.Copy()}
		ah.Set("Content-Disposition", mimeDisposition("attachment", ah.Header))
		if !ah.Has("Content-Transfer-Encoding") {
			ah.Set("Content-Transfer-Encoding", "base64")
		}
		return mixed.CreatePart(ah.Header)
	}
	for _, att := range regular {
		if err := writeAttachment(w, createAttachment, att); err != nil {
			return err
		}
	}
	return mixed.Close()
}

// setRelatedType gives h the multipart/related Content-Type, naming the
// root part's type as RFC 2387 §3.1 requires.
func setRelatedType(h *message.Header, msg OutgoingMessage) {
	root := "text/html"
	if msg.TextBody != "" {
		root = "multipart/alternative"
	}
	h.SetContentType("multipart/related", map[string]string{"type": root})
}

// mimeDisposition keeps the filename parameter the attachment header
// already carries while setting the disposition type.
func mimeDisposition(disposition string, h message.Header) string {
	_, params, _ := h.ContentDisposition()
	var d message.Header
	d.SetContentDisposition(disposition, params)
	return d.Get("Content-Disposition")
}

// writeRelatedParts writes the related body's root (the alternative, or
// the HTML part alone) and then each inline part.
func writeRelatedParts(out *boundedBuffer, rel *message.Writer, msg OutgoingMessage, inline []Attachment) error {
	if msg.TextBody != "" {
		var ah message.Header
		ah.Set("Content-Type", "multipart/alternative")
		alt, err := rel.CreatePart(ah)
		if err != nil {
			return err
		}
		if err := writeTextPart(alt, "text/plain; charset=utf-8", msg.TextBody); err != nil {
			return err
		}
		if err := writeTextPart(alt, "text/html; charset=utf-8", msg.HTMLBody); err != nil {
			return err
		}
		if err := alt.Close(); err != nil {
			return err
		}
	} else if err := writeTextPart(rel, "text/html; charset=utf-8", msg.HTMLBody); err != nil {
		return err
	}

	createInline := func(cid string) func(mail.AttachmentHeader) (io.WriteCloser, error) {
		return func(ah mail.AttachmentHeader) (io.WriteCloser, error) {
			ah = mail.AttachmentHeader{Header: ah.Header.Copy()}
			ah.Set("Content-Disposition", mimeDisposition("inline", ah.Header))
			ah.Set("Content-Id", "<"+cid+">")
			if !ah.Has("Content-Transfer-Encoding") {
				ah.Set("Content-Transfer-Encoding", "base64")
			}
			return rel.CreatePart(ah.Header)
		}
	}
	for _, att := range inline {
		if err := writeAttachment(out, createInline(att.ContentID), att); err != nil {
			return err
		}
	}
	return nil
}

// writeTextPart writes one quoted-printable inline text part of mw.
func writeTextPart(mw *message.Writer, contentType, body string) error {
	var h message.Header
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", "inline")
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(pw, body); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}

// writeCalendarMessage writes a calendar message as RFC 6047 lays it out: a
// multipart/alternative of the short text and the text/calendar part, whose
// method parameter names the object's METHOD so mail clients offer to act
// on it.
func writeCalendarMessage(w io.Writer, header mail.Header, msg OutgoingMessage) error {
	iw, err := mail.CreateInlineWriter(w, header)
	if err != nil {
		return err
	}
	if msg.TextBody != "" {
		if err := writeInlinePart(iw, "text/plain; charset=utf-8", []byte(msg.TextBody)); err != nil {
			return err
		}
	}
	var h message.Header
	h.SetContentType("text/calendar", map[string]string{"charset": "utf-8", "method": strings.ToUpper(msg.Calendar.Method)})
	if err := writeInlinePart(iw, h.Get("Content-Type"), msg.Calendar.Body); err != nil {
		return err
	}
	return iw.Close()
}

// writeInlinePart writes one part of a multipart/alternative.
func writeInlinePart(iw *mail.InlineWriter, contentType string, body []byte) error {
	var ih mail.InlineHeader
	ih.Set("Content-Type", contentType)
	pw, err := iw.CreatePart(ih)
	if err != nil {
		return err
	}
	if _, err := pw.Write(body); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}
