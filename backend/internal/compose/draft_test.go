package compose

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"

	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// A built draft carries its sender, every recipient list including Bcc,
// the threading headers and the Message-ID it reports.
func TestDraftBuild(t *testing.T) {
	d := Draft{
		From:       "alice@example.com",
		FromName:   "Alice",
		To:         []string{"Bob <bob@example.org>"},
		Cc:         []string{"carol@example.net"},
		Bcc:        []string{"dave@example.net"},
		Subject:    "Re: Lunch",
		TextBody:   "See you.",
		InReplyTo:  "<a@example.org>",
		References: []string{"<r1@example.org>", "<a@example.org>"},
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	id, raw, err := d.Build(now)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.HasSuffix(id, "@example.com") || strings.ContainsAny(id, "<>") {
		t.Errorf("messageID = %q, want a bare id on the sender's domain", id)
	}

	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	h := mr.Header
	if got, err := h.MessageID(); err != nil || got != id {
		t.Errorf("Message-Id = %q (%v), want %q", got, err, id)
	}
	if got, err := h.Date(); err != nil || !got.Equal(now) {
		t.Errorf("Date = %v (%v), want %v", got, err, now)
	}
	for _, c := range []struct{ key, name, addr string }{
		{"From", "Alice", "alice@example.com"},
		{"To", "Bob", "bob@example.org"},
		{"Cc", "", "carol@example.net"},
		{"Bcc", "", "dave@example.net"},
	} {
		got, err := h.AddressList(c.key)
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		if len(got) != 1 || got[0].Name != c.name || got[0].Address != c.addr {
			t.Errorf("%s = %v, want %q <%s>", c.key, got, c.name, c.addr)
		}
	}
	for _, c := range []struct{ key, want string }{
		{"Subject", "Re: Lunch"},
		{"In-Reply-To", "<a@example.org>"},
		{"References", "<r1@example.org> <a@example.org>"},
	} {
		if got := h.Get(c.key); got != c.want {
			t.Errorf("%s = %q, want %q", c.key, got, c.want)
		}
	}
	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("body: %v", err)
	}
	body, err := io.ReadAll(part.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if strings.TrimSpace(string(body)) != "See you." {
		t.Errorf("body = %q, want %q", body, "See you.")
	}
}

// An empty draft is still a message: drafts may be saved before anything
// is filled in.
func TestDraftBuild_Empty(t *testing.T) {
	id, raw, err := Draft{}.Build(time.Now())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if id == "" || len(raw) == 0 {
		t.Fatalf("id %q, %d bytes; want both", id, len(raw))
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// A failure reading an attachment fails the build and returns no id.
func TestStored_AttachmentError(t *testing.T) {
	boom := errors.New("stream broke")
	msg := Draft{From: "alice@example.com", TextBody: "x"}.Message()
	msg.Attachments = append(msg.Attachments, smtp.Attachment{Filename: "a.txt", MIMEType: "text/plain", Content: failingReader{boom}})
	id, raw, err := Stored(msg, time.Now())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if id != "" || raw != nil {
		t.Fatalf("id %q, %d bytes; want neither on failure", id, len(raw))
	}
}
