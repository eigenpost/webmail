package smtp

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
)

var update = flag.Bool("update", false, "rewrite golden files")

var fixedDate = time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)

func fullDraft() OutgoingMessage {
	return OutgoingMessage{
		From:     "me@example.com",
		To:       []string{"to@example.com"},
		Cc:       []string{"cc@example.com"},
		Bcc:      []string{"bcc1@example.com", "bcc2@example.com"},
		Subject:  "Quarterly plan",
		TextBody: "plain body",
		HTMLBody: "<p>html body</p>",
		Attachments: []Attachment{
			{Filename: "notes.txt", MIMEType: "text/plain", Content: strings.NewReader("attached notes")},
		},
	}
}

// TestComposeStored covers specs/009 research.md §7: stored copies keep Bcc
// and use the caller's Message-Id/Date; empty drafts compose.
func TestComposeStored(t *testing.T) {
	t.Run("writes Bcc and fixed Message-Id/Date", func(t *testing.T) {
		raw, err := ComposeStored(fullDraft(), "fixed-id@imapio.local", fixedDate)
		if err != nil {
			t.Fatalf("ComposeStored() error = %v", err)
		}
		mr, err := mail.CreateReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("mail.CreateReader: %v", err)
		}
		bcc, err := mr.Header.AddressList("Bcc")
		if err != nil || len(bcc) != 2 || bcc[0].Address != "bcc1@example.com" || bcc[1].Address != "bcc2@example.com" {
			t.Fatalf("Bcc = %v (err %v), want both Bcc addresses", bcc, err)
		}
		if id, _ := mr.Header.MessageID(); id != "fixed-id@imapio.local" {
			t.Fatalf("Message-Id = %q, want fixed-id@imapio.local", id)
		}
		if d, _ := mr.Header.Date(); !d.Equal(fixedDate) {
			t.Fatalf("Date = %v, want %v", d, fixedDate)
		}
	})

	t.Run("composeMIME for the same message has no Bcc", func(t *testing.T) {
		r, _, err := composeMIME(fullDraft())
		if err != nil {
			t.Fatalf("composeMIME() error = %v", err)
		}
		entity, raw := mustParseTopLevel(t, r)
		if entity.Header.Get("Bcc") != "" || bytes.Contains(bytes.ToLower(raw), []byte("\nbcc:")) {
			t.Fatal("delivered message carries a Bcc header")
		}
	})

	t.Run("empty draft composes", func(t *testing.T) {
		raw, err := ComposeStored(OutgoingMessage{}, "empty@imapio.local", fixedDate)
		if err != nil {
			t.Fatalf("ComposeStored(empty) error = %v", err)
		}
		if !bytes.Contains(raw, []byte("Message-Id: <empty@imapio.local>")) {
			t.Fatalf("empty draft missing Message-Id:\n%s", raw)
		}
	})

	t.Run("same body structure as composeMIME", func(t *testing.T) {
		stored, err := ComposeStored(fullDraft(), "x@imapio.local", fixedDate)
		if err != nil {
			t.Fatalf("ComposeStored() error = %v", err)
		}
		msg := fullDraft()
		msg.MessageID, msg.Date = "x@imapio.local", fixedDate
		r, _, err := composeMIME(msg)
		if err != nil {
			t.Fatalf("composeMIME() error = %v", err)
		}
		_, delivered := mustParseTopLevel(t, r)
		if got, want := normalizeBoundaries(withoutBcc(stored)), normalizeBoundaries(string(delivered)); got != want {
			t.Fatalf("stored copy (minus Bcc) differs from delivered message:\n--- stored\n%s\n--- delivered\n%s", got, want)
		}
	})
}

// TestComposeStored_Golden writes the stored form of a full draft to
// testdata/stored_draft.eml so the frontend's parseMimeMessage can be tested
// against the exact bytes this package produces (specs/009 tasks.md T029).
// Regenerate with: go test ./internal/smtp -run Golden -update
func TestComposeStored_Golden(t *testing.T) {
	raw, err := ComposeStored(fullDraft(), "golden@imapio.local", fixedDate)
	if err != nil {
		t.Fatalf("ComposeStored() error = %v", err)
	}
	got := normalizeBoundaries(string(raw))
	path := filepath.Join("testdata", "stored_draft.eml")

	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("stored draft differs from %s (run with -update if the change is intended):\n%s", path, got)
	}
}

// TestSend_DeliveredMessageHasNoBccButStoredCopyDoes covers SC-007 at the
// wire: what the SMTP server receives never names Bcc recipients, while
// the stored copy for the same Message-Id does (tasks.md T039).
func TestSend_DeliveredMessageHasNoBccButStoredCopyDoes(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msg := fullDraft()
	msg.MessageID, msg.Date = GenerateMessageID(), fixedDate
	result, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), msg)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.MessageID != msg.MessageID {
		t.Fatalf("SendResult.MessageID = %q, want caller-fixed %q", result.MessageID, msg.MessageID)
	}

	srv.mu.Lock()
	delivered := srv.lastData
	srv.mu.Unlock()
	// Match the header line and the addresses, not the bare letters "bcc",
	// which random hex MIME boundaries can contain.
	lower := bytes.ToLower(delivered)
	if bytes.HasPrefix(lower, []byte("bcc:")) || bytes.Contains(lower, []byte("\nbcc:")) ||
		bytes.Contains(lower, []byte("bcc1@example.com")) || bytes.Contains(lower, []byte("bcc2@example.com")) {
		t.Fatalf("delivered DATA mentions Bcc:\n%s", delivered)
	}
	if !bytes.Contains(delivered, []byte("<"+msg.MessageID+">")) {
		t.Fatal("delivered DATA does not carry the caller-fixed Message-Id")
	}

	stored, err := ComposeStored(fullDraft(), msg.MessageID, fixedDate)
	if err != nil {
		t.Fatalf("ComposeStored() error = %v", err)
	}
	if !bytes.Contains(stored, []byte("Bcc: <bcc1@example.com>, <bcc2@example.com>")) {
		t.Fatalf("stored copy missing Bcc:\n%s", stored)
	}
}

var boundaryRe = regexp.MustCompile(`[0-9a-f]{20,}`)

// normalizeBoundaries replaces go-message's random multipart boundaries
// with BOUNDARY1, BOUNDARY2, ... in order of first appearance, so two
// compositions of the same message compare equal while nested multiparts
// keep distinct boundaries (the golden file must stay parseable MIME).
func normalizeBoundaries(s string) string {
	names := map[string]string{}
	return boundaryRe.ReplaceAllStringFunc(strings.ReplaceAll(s, "\r\n", "\n"), func(b string) string {
		if _, ok := names[b]; !ok {
			names[b] = fmt.Sprintf("BOUNDARY%d", len(names)+1)
		}
		return names[b]
	})
}

func withoutBcc(raw []byte) string {
	var out []string
	for _, line := range strings.Split(string(raw), "\r\n") {
		if !strings.HasPrefix(line, "Bcc:") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\r\n")
}
