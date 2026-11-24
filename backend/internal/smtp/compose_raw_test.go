package smtp

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
)

// forwardedOriginal is a stored message as IMAP returns it (CRLF lines).
// It carries its own "Content-Transfer-Encoding: 7bit" header, which the
// 8bit relabelling of the attachment part's header must not touch.
func forwardedOriginal(body string) string {
	return strings.ReplaceAll("From: bob@example.org\nTo: alice@example.com\nSubject: Lunch\n"+
		"Message-Id: <orig-1@example.org>\nContent-Type: text/plain; charset=utf-8\n"+
		"Content-Transfer-Encoding: 7bit\n\n"+body+"\n", "\n", "\r\n")
}

// rawAttachment reads the one attachment of composed, returning its
// header and decoded content.
func rawAttachment(t *testing.T, composed []byte) (mail.AttachmentHeader, []byte) {
	t.Helper()
	mr, err := mail.CreateReader(bytes.NewReader(composed))
	if err != nil {
		t.Fatalf("parse composed: %v", err)
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			t.Fatal("composed message has no attachment")
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		if h, ok := p.Header.(*mail.AttachmentHeader); ok {
			content, err := io.ReadAll(p.Body)
			if err != nil {
				t.Fatalf("read attachment: %v", err)
			}
			return *h, content
		}
	}
}

// TestComposeStored_RawAttachment: a Raw message/rfc822 attachment is
// written as is (no base64), labelled 7bit or 8bit by its content, and
// decodes to the original's bytes.
func TestComposeStored_RawAttachment(t *testing.T) {
	tests := []struct {
		name, original, wantEncoding string
	}{
		{"7-bit original", forwardedOriginal("See you at noon."), "7bit"},
		{"8-bit original", forwardedOriginal("Bis später, Grüße."), "8bit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := OutgoingMessage{
				From:     "alice@example.com",
				To:       []string{"carol@example.net"},
				Subject:  "Fwd: Lunch",
				TextBody: "Forwarding.",
				Attachments: []Attachment{{
					Filename: "Lunch.eml",
					MIMEType: "message/rfc822",
					Content:  strings.NewReader(tt.original),
					Raw:      true,
					Size:     int64(len(tt.original)),
				}},
			}
			raw, err := ComposeStored(msg, "fwd-1@example.com", time.Now())
			if err != nil {
				t.Fatalf("ComposeStored() error = %v", err)
			}
			h, content := rawAttachment(t, raw)
			if got := h.Get("Content-Transfer-Encoding"); got != tt.wantEncoding {
				t.Errorf("Content-Transfer-Encoding = %q, want %q", got, tt.wantEncoding)
			}
			if ct, _, _ := h.ContentType(); ct != "message/rfc822" {
				t.Errorf("Content-Type = %q, want message/rfc822", ct)
			}
			if name, _ := h.Filename(); name != "Lunch.eml" {
				t.Errorf("filename = %q, want Lunch.eml", name)
			}
			if !bytes.Equal(content, []byte(tt.original)) {
				t.Fatalf("attachment differs from the original:\n got %q\nwant %q", content, tt.original)
			}
			// Verbatim on the wire too, its own 7bit header included.
			if !bytes.Contains(raw, []byte(tt.original)) {
				t.Error("composed message does not carry the original byte for byte")
			}
		})
	}
}

// TestComposeStored_RawAttachmentWritesThrough: the original goes straight
// into the one compose buffer. Halfway through reading it, the buffer
// already holds at least what was read (no second copy collecting it), and
// the buffer sized from Attachment.Size never regrows (one allocation for
// the whole message).
func TestComposeStored_RawAttachmentWritesThrough(t *testing.T) {
	line := strings.Repeat("x", 76) + "\r\n"
	original := forwardedOriginal(strings.Repeat(line, (5<<20)/len(line)))

	msg := OutgoingMessage{
		TextBody: "Forwarding.",
		Attachments: []Attachment{{
			Filename: "Lunch.eml",
			MIMEType: "message/rfc822",
			Raw:      true,
			Size:     int64(len(original)),
		}},
	}
	out := newComposeBuffer(msg)
	startCap := out.buf.Cap()
	if startCap < len(original) {
		t.Fatalf("compose buffer starts at %d bytes, want room for the %d-byte original", startCap, len(original))
	}

	half := &halfwayReader{r: strings.NewReader(original), at: len(original) / 2, out: out}
	msg.Attachments[0].Content = half
	if err := writeMessage(out, buildHeader(msg, recipientLists{}, true), msg); err != nil {
		t.Fatalf("writeMessage() error = %v", err)
	}
	if !half.checked {
		t.Fatal("halfway point never reached")
	}
	if half.bufferedAtHalf < half.readAtHalf-32<<10 {
		t.Fatalf("at %d bytes read the buffer held %d: the original is collected apart from the message", half.readAtHalf, half.bufferedAtHalf)
	}
	if out.buf.Cap() != startCap {
		t.Fatalf("compose buffer regrew from %d to %d bytes", startCap, out.buf.Cap())
	}
	if _, content := rawAttachment(t, out.buf.Bytes()); !bytes.Equal(content, []byte(original)) {
		t.Fatal("5 MiB attachment differs from the original")
	}
}

// halfwayReader records, once at bytes have been read, how much the
// compose buffer holds.
type halfwayReader struct {
	r   io.Reader
	at  int
	out *boundedBuffer

	read           int
	checked        bool
	readAtHalf     int
	bufferedAtHalf int
}

func (h *halfwayReader) Read(p []byte) (int, error) {
	if !h.checked && h.read >= h.at {
		h.checked = true
		h.readAtHalf = h.read
		h.bufferedAtHalf = h.out.buf.Len()
	}
	n, err := h.r.Read(p)
	h.read += n
	return n, err
}

// TestCompose_AttachmentsOnly: a message with no body and one attachment
// (a forward as attachment, specs/018 US4) is valid and composes as a
// multipart/mixed of the attachment alone, the original byte-identical.
func TestCompose_AttachmentsOnly(t *testing.T) {
	original := forwardedOriginal("Bis später, Grüße.")
	msg := OutgoingMessage{
		From:    "alice@example.com",
		To:      []string{"carol@example.net"},
		Subject: "Fwd: Lunch",
		Attachments: []Attachment{{
			Filename: "Lunch.eml",
			MIMEType: "message/rfc822",
			Content:  strings.NewReader(original),
			Raw:      true,
			Size:     int64(len(original)),
		}},
	}
	if err := msg.validate(); err != nil {
		t.Fatalf("validate() = %v, want nil", err)
	}
	raw, err := ComposeStored(msg, "fwd-2@example.com", time.Now())
	if err != nil {
		t.Fatalf("ComposeStored() error = %v", err)
	}

	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse composed: %v", err)
	}
	if ct, _, err := mr.Header.ContentType(); err != nil || ct != "multipart/mixed" {
		t.Fatalf("Content-Type = %q (%v), want multipart/mixed", ct, err)
	}
	var parts int
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		parts++
		if _, ok := p.Header.(*mail.AttachmentHeader); !ok {
			t.Fatalf("part %d is not an attachment: %v", parts, p.Header)
		}
		content, err := io.ReadAll(p.Body)
		if err != nil {
			t.Fatalf("read attachment: %v", err)
		}
		if string(content) != original {
			t.Fatalf("attachment = %q, want the original", content)
		}
	}
	if parts != 1 {
		t.Fatalf("composed %d parts, want 1", parts)
	}

	empty := OutgoingMessage{From: "alice@example.com", To: []string{"carol@example.net"}}
	var invalid *ErrInvalidMessage
	if err := empty.validate(); !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "textBody/htmlBody") {
		t.Fatalf("validate() of no body, no attachment = %v, want the body rule", err)
	}
}
