package smtp

import (
	"bytes"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
)

func threadedMessage() OutgoingMessage {
	return OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{"bob@example.org"},
		Subject:  "Re: Lunch",
		TextBody: "See you.",
	}
}

// headerBlock returns raw's header section (up to the blank line).
func headerBlock(t *testing.T, raw []byte) string {
	t.Helper()
	head, _, found := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !found {
		t.Fatalf("no header/body separator in:\n%s", raw)
	}
	return string(head) + "\r\n"
}

// TestCompose_ThreadingHeaders: In-Reply-To and References are written
// exactly as given, in delivered and stored messages alike.
func TestCompose_ThreadingHeaders(t *testing.T) {
	msg := threadedMessage()
	msg.InReplyTo = "<a@x>"
	msg.References = []string{"<r1@x>", "<r2@x>", "<a@x>"}

	r, _, err := composeMIME(msg)
	if err != nil {
		t.Fatalf("composeMIME: %v", err)
	}
	delivered, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	stored, err := ComposeStored(msg, "id-1@example.com", time.Unix(0, 0))
	if err != nil {
		t.Fatalf("ComposeStored: %v", err)
	}

	for name, raw := range map[string][]byte{"delivered": delivered, "stored": stored} {
		head := headerBlock(t, raw)
		for _, want := range []string{"\r\nIn-Reply-To: <a@x>\r\n", "\r\nReferences: <r1@x> <r2@x> <a@x>\r\n"} {
			if !strings.Contains("\r\n"+head, want) {
				t.Errorf("%s header lacks %q:\n%s", name, want, head)
			}
		}
	}
}

// TestCompose_NoThreadingHeadersWhenAbsent: a message without the fields
// has neither header.
func TestCompose_NoThreadingHeadersWhenAbsent(t *testing.T) {
	stored, err := ComposeStored(threadedMessage(), "id-1@example.com", time.Unix(0, 0))
	if err != nil {
		t.Fatalf("ComposeStored: %v", err)
	}
	head := headerBlock(t, stored)
	for _, name := range []string{"In-Reply-To:", "References:"} {
		if strings.Contains(head, name) {
			t.Errorf("header has %s:\n%s", name, head)
		}
	}
}

// TestCompose_LongReferencesFolded: 11 long ids are folded at the spaces
// between them (RFC 5322 §2.2.3), every line stays within 78 characters,
// and the ids parse back unchanged.
func TestCompose_LongReferencesFolded(t *testing.T) {
	msg := threadedMessage()
	var want []string
	for i := 1; i <= 11; i++ {
		id := fmt.Sprintf("thread-%02d.%s@mail.example.com", i, strings.Repeat("x", 30))
		want = append(want, id)
		msg.References = append(msg.References, "<"+id+">")
	}

	stored, err := ComposeStored(msg, "id-1@example.com", time.Unix(0, 0))
	if err != nil {
		t.Fatalf("ComposeStored: %v", err)
	}
	head := headerBlock(t, stored)
	for _, line := range strings.Split(strings.TrimSuffix(head, "\r\n"), "\r\n") {
		if len(line) > 78 {
			t.Errorf("line longer than 78 characters (%d): %q", len(line), line)
		}
	}

	mr, err := mail.CreateReader(bytes.NewReader(stored))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := mr.Header.MsgIDList("References")
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("References = %v, want %v", got, want)
	}
}

// TestCompose_ThreadingHeaderInjectionRefused: even if a caller skipped
// the API's validation, a CR/LF in a threading value fails composition
// instead of adding a header.
func TestCompose_ThreadingHeaderInjectionRefused(t *testing.T) {
	for name, mutate := range map[string]func(*OutgoingMessage){
		"in-reply-to": func(m *OutgoingMessage) { m.InReplyTo = "<a@x>\r\nBcc: evil@example.net" },
		"references":  func(m *OutgoingMessage) { m.References = []string{"<a@x>\r\nBcc: evil@example.net"} },
	} {
		t.Run(name, func(t *testing.T) {
			msg := threadedMessage()
			mutate(&msg)
			if raw, err := ComposeStored(msg, "id-1@example.com", time.Unix(0, 0)); err == nil {
				t.Fatalf("ComposeStored succeeded:\n%s", raw)
			}
			if _, _, err := composeMIME(msg); err == nil {
				t.Fatal("composeMIME succeeded")
			}
		})
	}
}
