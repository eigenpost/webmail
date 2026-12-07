package api

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/emersion/go-message/mail"
)

// A reply's recipient arrives with the sender's display name; the draft
// stores that name and address, not the whole string as an address.
func TestSaveDraftHandler_RecipientDisplayName(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{SaveDraftFunc: func([]byte, string) (string, uint32, error) { return "Drafts", 1, nil }}
	h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
	body := `{"from":"alice@example.com","to":["\"Release Bot\" <ci@builds.example.com>","Bob <bob@example.org>"]}`
	rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	mr, err := mail.CreateReader(bytes.NewReader(engine.gotRaw))
	if err != nil {
		t.Fatalf("mail.CreateReader: %v", err)
	}
	to, err := mr.Header.AddressList("To")
	if err != nil {
		t.Fatalf("To: %v", err)
	}
	if len(to) != 2 || to[0].Name != "Release Bot" || to[0].Address != "ci@builds.example.com" ||
		to[1].Name != "Bob" || to[1].Address != "bob@example.org" {
		t.Fatalf("To = %v, want Release Bot <ci@builds.example.com>, Bob <bob@example.org>", to)
	}
}

// An entry that is not an address is refused with the field named, and
// nothing reaches the mail server.
func TestComposeHandlers_InvalidRecipient(t *testing.T) {
	t.Parallel()
	body := `{"from":"alice@example.com","to":["bob@example.org"],"bcc":["\"Release Bot <ci\"@builds.example.com>>"],"textBody":"hi"}`
	engine := &fakeEngine{}
	drafts := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
	rec := doDraftRequest(t, drafts, http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("draft status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	if got["error"] != "invalid_request" || got["field"] != "bcc[0]" {
		t.Fatalf("draft body = %v, want invalid_request on bcc[0]", got)
	}
	if engine.gotRaw != nil {
		t.Fatal("an invalid draft was saved")
	}

	// fakeSender panics if Send is called.
	send := NewSmtpHandlers(&fakeSender{}, fixedConfigResolver(testAccountSMTPConfig), fixedImapResolver(engine), NewAccountLocks())
	rec = postMessage(t, send, "acct1", []byte(body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("send status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec); got["error"] != "invalid_request" || got["field"] != "bcc[0]" {
		t.Fatalf("send body = %v, want invalid_request on bcc[0]", got)
	}
}
