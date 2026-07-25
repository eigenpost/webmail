package smtp

import (
	"io"
	"strings"
	"testing"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

// This file assumes S013 implements MIME composition as:
//
//	func composeMIME(msg OutgoingMessage) (io.Reader, []string, error)
//
// in backend/internal/smtp/compose.go, per research.md §10 and data-model.md's
// OutgoingMessage/Bcc notes:
//   - the returned io.Reader is the fully composed RFC 5322 message (headers +
//     body, streamed via go-message/mail.Writer, no full in-memory buffering
//     of attachment content);
//   - the returned []string is the full SMTP envelope recipient list (every
//     address across To/Cc/Bcc) that the caller should RCPT TO — Bcc addresses
//     are present here even though they're excluded from the composed
//     wire-format headers.
//
// Both TextBody and HTMLBody present -> multipart/alternative; only one
// present -> a single (non-multipart) text part, per S009's task description.

func mustParseTopLevel(t *testing.T, r io.Reader) (*message.Entity, []byte) {
	t.Helper()
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("io.ReadAll(composed reader): %v", err)
	}
	entity, err := message.Read(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("message.Read(composed output): %v; raw = %s", err, raw)
	}
	return entity, raw
}

// TestComposeMIME_MultipartAlternative_WhenBothBodiesPresent asserts that
// composing a message with both TextBody and HTMLBody set yields a
// multipart/alternative message carrying both representations.
func TestComposeMIME_MultipartAlternative_WhenBothBodiesPresent(t *testing.T) {
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  "Both bodies",
		TextBody: "hello in plain text",
		HTMLBody: "<p>hello in html</p>",
	}

	r, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil", err)
	}

	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("io.ReadAll(composed reader): %v", err)
	}

	mr, err := mail.CreateReader(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("mail.CreateReader: %v; raw = %s", err, raw)
	}
	defer mr.Close()

	var sawText, sawHTML bool
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("mr.NextPart(): %v", err)
		}
		ih, ok := p.Header.(*mail.InlineHeader)
		if !ok {
			t.Fatalf("part header type = %T, want *mail.InlineHeader (no attachments in this message)", p.Header)
		}
		ct, _, err := ih.ContentType()
		if err != nil {
			t.Fatalf("part ContentType(): %v", err)
		}
		body, err := io.ReadAll(p.Body)
		if err != nil {
			t.Fatalf("io.ReadAll(part body): %v", err)
		}
		switch ct {
		case "text/plain":
			sawText = true
			if !strings.Contains(string(body), "hello in plain text") {
				t.Errorf("text/plain part body = %q, want to contain %q", body, "hello in plain text")
			}
		case "text/html":
			sawHTML = true
			if !strings.Contains(string(body), "hello in html") {
				t.Errorf("text/html part body = %q, want to contain %q", body, "hello in html")
			}
		default:
			t.Errorf("unexpected part content-type %q", ct)
		}
	}

	if !sawText {
		t.Errorf("composed message missing a text/plain part")
	}
	if !sawHTML {
		t.Errorf("composed message missing a text/html part")
	}
}

// TestComposeMIME_SinglePart_WhenOnlyOneBodyPresent asserts that composing a
// message with only TextBody (no HTMLBody) does not produce a
// multipart/alternative structure.
func TestComposeMIME_SinglePart_WhenOnlyOneBodyPresent(t *testing.T) {
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  "Text only",
		TextBody: "only plain text here",
	}

	r, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil", err)
	}

	entity, raw := mustParseTopLevel(t, r)
	ct, _, err := entity.Header.ContentType()
	if err != nil {
		t.Fatalf("entity.Header.ContentType(): %v; raw = %s", err, raw)
	}
	if strings.HasPrefix(ct, "multipart/") {
		t.Errorf("top-level Content-Type = %q, want a single (non-multipart) text part when only one body is set", ct)
	}
	if ct != "text/plain" {
		t.Errorf("top-level Content-Type = %q, want %q", ct, "text/plain")
	}

	body, err := io.ReadAll(entity.Body)
	if err != nil {
		t.Fatalf("io.ReadAll(entity.Body): %v", err)
	}
	if !strings.Contains(string(body), "only plain text here") {
		t.Errorf("body = %q, want to contain %q", body, "only plain text here")
	}
}

// TestComposeMIME_SinglePart_HTMLOnly asserts the mirror case: only HTMLBody
// set (no TextBody) also yields a single non-multipart part, with the HTML
// content-type.
func TestComposeMIME_SinglePart_HTMLOnly(t *testing.T) {
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  "HTML only",
		HTMLBody: "<p>only html here</p>",
	}

	r, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil", err)
	}

	entity, raw := mustParseTopLevel(t, r)
	ct, _, err := entity.Header.ContentType()
	if err != nil {
		t.Fatalf("entity.Header.ContentType(): %v; raw = %s", err, raw)
	}
	if strings.HasPrefix(ct, "multipart/") {
		t.Errorf("top-level Content-Type = %q, want a single (non-multipart) text part when only one body is set", ct)
	}
	if ct != "text/html" {
		t.Errorf("top-level Content-Type = %q, want %q", ct, "text/html")
	}
}

// countingReader wraps an io.Reader and caps each individual Read() call at
// maxChunk bytes regardless of the caller-supplied buffer size, so a several-
// KB source forces multiple Read calls no matter how large the composer's
// internal copy buffer is. It also records how many times Read was called,
// so the test can assert the composer streamed the attachment (many small
// reads) rather than slurping it in one shot (io.ReadAll-style).
type countingReader struct {
	r         io.Reader
	maxChunk  int
	readCalls int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.readCalls++
	if len(p) > c.maxChunk {
		p = p[:c.maxChunk]
	}
	return c.r.Read(p)
}

// TestComposeMIME_AttachmentContentIsStreamed asserts that Attachment.Content
// is read incrementally (multiple Read calls) rather than being fully
// buffered by composeMIME in one large read, per data-model.md's Attachment
// notes and research.md §10.
func TestComposeMIME_AttachmentContentIsStreamed(t *testing.T) {
	const attachmentSize = 8 * 1024 // several KB
	payload := strings.Repeat("A", attachmentSize)

	cr := &countingReader{r: strings.NewReader(payload), maxChunk: 512}

	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  "With attachment",
		TextBody: "see attached",
		Attachments: []Attachment{
			{
				Filename: "notes.txt",
				MIMEType: "text/plain",
				Content:  cr,
			},
		},
	}

	r, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil", err)
	}

	// Draining the returned reader is what should actually pull bytes
	// through cr, mirroring how Send() would stream the composed message
	// into the SMTP DATA command's io.WriteCloser.
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatalf("io.Copy(io.Discard, composed reader): %v", err)
	}

	if cr.readCalls <= 1 {
		t.Errorf("countingReader.readCalls = %d, want > 1 (attachment content should be streamed in chunks, not read in one shot)", cr.readCalls)
	}
}

// TestComposeMIME_BccExcludedFromHeadersButPresentInRecipients asserts that
// Bcc addresses never appear in the composed wire-format headers (so
// recipients can't see each other's Bcc), but every Bcc address still ends
// up in the full envelope-recipient list composeMIME returns, since the
// caller needs it for RCPT TO (data-model.md OutgoingMessage notes).
func TestComposeMIME_BccExcludedFromHeadersButPresentInRecipients(t *testing.T) {
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"to1@example.com"},
		Cc:       []string{"cc1@example.com"},
		Bcc:      []string{"bcc1@example.com", "bcc2@example.com"},
		Subject:  "Bcc handling",
		TextBody: "body",
	}

	r, recipients, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil", err)
	}

	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("io.ReadAll(composed reader): %v", err)
	}
	rawStr := string(raw)

	if strings.Contains(rawStr, "bcc1@example.com") || strings.Contains(rawStr, "bcc2@example.com") {
		t.Errorf("composed headers/body contain a Bcc address; want Bcc fully excluded from the wire format:\n%s", rawStr)
	}

	mr, err := mail.CreateReader(strings.NewReader(rawStr))
	if err != nil {
		t.Fatalf("mail.CreateReader: %v", err)
	}
	defer mr.Close()
	if addrs, err := mr.Header.AddressList("Bcc"); err == nil && len(addrs) > 0 {
		t.Errorf("mail.Header has a Bcc address list %v, want none", addrs)
	}

	wantRecipients := map[string]bool{
		"to1@example.com":  true,
		"cc1@example.com":  true,
		"bcc1@example.com": true,
		"bcc2@example.com": true,
	}
	if len(recipients) < len(wantRecipients) {
		t.Fatalf("recipients = %v, want at least %d addresses covering %v", recipients, len(wantRecipients), wantRecipients)
	}
	got := make(map[string]bool, len(recipients))
	for _, addr := range recipients {
		got[addr] = true
	}
	for want := range wantRecipients {
		if !got[want] {
			t.Errorf("recipients = %v, missing expected envelope recipient %q", recipients, want)
		}
	}
}

// TestComposeMIME_ValidationErrorsAreNotThisPackagesConcernHere is a
// documentation-only guard: composeMIME is not responsible for
// From/recipient/body validation (that's S016's OutgoingMessage validation,
// invoked by Send before composeMIME is ever called) — composing an
// otherwise-odd-but-not-invalid message (e.g. no Subject) should not itself
// error.
func TestComposeMIME_NoSubjectStillComposes(t *testing.T) {
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		TextBody: "no subject set",
	}

	_, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME() error = %v, want nil (missing Subject alone should not be a composition error)", err)
	}
}
