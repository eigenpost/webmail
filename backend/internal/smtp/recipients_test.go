package smtp

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
)

// headerAddresses returns the parsed addresses of field in the message raw.
func headerAddresses(t *testing.T, raw []byte, field string) []*mail.Address {
	t.Helper()
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("mail.CreateReader: %v", err)
	}
	list, err := mr.Header.AddressList(field)
	if err != nil {
		t.Fatalf("%s: %v", field, err)
	}
	return list
}

func sameAddresses(got []*mail.Address, want []mail.Address) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].Name != want[i].Name || got[i].Address != want[i].Address {
			return false
		}
	}
	return true
}

// A recipient with a display name, quoted or not, is written as that name
// and address; saving the result again (as a reopened draft does) gives
// the same header, not one that grows with each save.
func TestComposeStored_RecipientDisplayNames(t *testing.T) {
	msg := OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{`"Release Bot" <ci@builds.example.com>`, "Bob Example <bob@example.org>", "carol@example.net"},
		Cc:       []string{`"Doe, Alice" <alice.doe@example.com>`},
		Bcc:      []string{"Dave <dave@example.net>"},
		TextBody: "draft",
	}
	wantTo := []mail.Address{
		{Name: "Release Bot", Address: "ci@builds.example.com"},
		{Name: "Bob Example", Address: "bob@example.org"},
		{Name: "", Address: "carol@example.net"},
	}

	raw, err := ComposeStored(msg, "id@example.com", fixedDate)
	if err != nil {
		t.Fatalf("ComposeStored() error = %v", err)
	}
	to := headerAddresses(t, raw, "To")
	if !sameAddresses(to, wantTo) {
		t.Fatalf("To = %v, want %v", to, wantTo)
	}
	if cc := headerAddresses(t, raw, "Cc"); !sameAddresses(cc, []mail.Address{{Name: "Doe, Alice", Address: "alice.doe@example.com"}}) {
		t.Fatalf("Cc = %v", cc)
	}
	if bcc := headerAddresses(t, raw, "Bcc"); !sameAddresses(bcc, []mail.Address{{Name: "Dave", Address: "dave@example.net"}}) {
		t.Fatalf("Bcc = %v", bcc)
	}

	// Save again from what the header now says.
	again := msg
	again.To = nil
	for _, a := range to {
		again.To = append(again.To, a.String())
	}
	raw2, err := ComposeStored(again, "id@example.com", fixedDate)
	if err != nil {
		t.Fatalf("second ComposeStored() error = %v", err)
	}
	if to2 := headerAddresses(t, raw2, "To"); !sameAddresses(to2, wantTo) {
		t.Fatalf("To after a second save = %v, want %v", to2, wantTo)
	}
}

// An entry that is not one address is refused, naming it, never written.
func TestComposeStored_InvalidRecipient(t *testing.T) {
	for _, bad := range []string{
		`"Release Bot <ci"@builds.example.com>`,
		"Release Bot <ci@builds.example.com",
		"bob@example.org, carol@example.net",
		"not an address",
		"",
	} {
		t.Run(bad, func(t *testing.T) {
			msg := OutgoingMessage{From: "alice@example.com", To: []string{"bob@example.org"}, Cc: []string{bad}}
			_, err := ComposeStored(msg, "id@example.com", fixedDate)
			var invalid *ErrInvalidMessage
			var rcpt *InvalidRecipientError
			if !errors.As(err, &invalid) || !errors.As(err, &rcpt) {
				t.Fatalf("ComposeStored() error = %v, want *ErrInvalidMessage wrapping *InvalidRecipientError", err)
			}
			if rcpt.Field != "cc[0]" {
				t.Fatalf("Field = %q, want cc[0]", rcpt.Field)
			}
		})
	}
}

// Send puts the bare addresses in the envelope and the names in the header.
func TestSend_RecipientDisplayNames(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msg := OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{`"Release Bot" <ci@builds.example.com>`},
		Cc:       []string{"Bob <bob@example.org>"},
		Bcc:      []string{"carol@example.net"},
		TextBody: "hello",
	}
	result, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), msg)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	want := []string{"ci@builds.example.com", "bob@example.org", "carol@example.net"}
	if !slices.Equal(result.Accepted, want) {
		t.Fatalf("Accepted = %v, want %v", result.Accepted, want)
	}
	srv.mu.Lock()
	delivered := srv.lastData
	srv.mu.Unlock()
	if to := headerAddresses(t, delivered, "To"); !sameAddresses(to, []mail.Address{{Name: "Release Bot", Address: "ci@builds.example.com"}}) {
		t.Fatalf("delivered To = %v", to)
	}
}

// An unparseable recipient fails Send before it connects.
func TestSend_InvalidRecipient(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msg := OutgoingMessage{From: "alice@example.com", To: []string{"bob@example.org", "Release Bot <ci"}, TextBody: "hello"}
	_, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), msg)
	var invalid *ErrInvalidMessage
	if !errors.As(err, &invalid) {
		t.Fatalf("Send() error = %v, want *ErrInvalidMessage", err)
	}
	if srv.mailCount() != 0 {
		t.Fatalf("MAIL FROM sent %d times, want none", srv.mailCount())
	}
}
