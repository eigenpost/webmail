package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/smtp"
)

const sendWithBccJSON = `{"from":"me@example.com","to":["to@example.com"],"bcc":["hidden@example.com"],"subject":"Hi","textBody":"Hello"}`

func acceptingSender() *fakeSender {
	return &fakeSender{
		SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{Accepted: []string{"to@example.com", "hidden@example.com"}, Rejected: map[string]string{}, MessageID: msg.MessageID}, nil
		},
	}
}

func rejectingSender() *fakeSender {
	return &fakeSender{
		SendFunc: func(smtp.SMTPConfig, smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{}, &smtp.SendRejected{Rejected: map[string]string{"to@example.com": "550 no such user"}}
		},
	}
}

func sendHandler(sender *fakeSender, resolve ImapResolver) http.Handler {
	return NewSmtpHandlers(sender, fixedConfigResolver(testAccountSMTPConfig), resolve, NewAccountLocks())
}

// TestSendMessage_SentCopy covers User Story 5 (FR-016–FR-019, tasks.md
// T038).
func TestSendMessage_SentCopy(t *testing.T) {
	t.Run("saved: copy has Bcc and the delivered Message-Id", func(t *testing.T) {
		sender := acceptingSender()
		engine := &fakeEngine{
			ServerFilesSentMailFunc: func() (bool, error) { return false, nil },
			SaveSentCopyFunc:        func([]byte) error { return nil },
		}
		rec := doDraftRequest(t, sendHandler(sender, fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", sendWithBccJSON)

		got := decodeBody(t, rec)
		if rec.Code != http.StatusOK || got["sentCopy"] != "saved" {
			t.Fatalf("status %d body %v, want 200 sentCopy=saved", rec.Code, got)
		}
		if _, present := got["sentCopyError"]; present {
			t.Fatal("sentCopyError present on success")
		}
		if got["draftRemoved"] != nil {
			t.Fatalf("draftRemoved = %v, want null without draftUid", got["draftRemoved"])
		}
		if !bytes.Contains(engine.gotRaw, []byte("Bcc: <hidden@example.com>")) {
			t.Fatalf("Sent copy missing Bcc:\n%s", engine.gotRaw)
		}
		wantID := "<" + sender.gotMsg.MessageID + ">"
		if sender.gotMsg.MessageID == "" || got["messageId"] != sender.gotMsg.MessageID || !bytes.Contains(engine.gotRaw, []byte("Message-Id: "+wantID)) {
			t.Fatalf("Sent copy / response Message-Id do not match the delivered %s", wantID)
		}
		if sender.gotMsg.Date.IsZero() {
			t.Fatal("delivered message Date not fixed by the handler")
		}
	})

	t.Run("server files sent mail: no copy", func(t *testing.T) {
		engine := serverFilingEngine() // SaveSentCopyFunc unset: a call panics
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", sendWithBccJSON)
		if got := decodeBody(t, rec); got["sentCopy"] != "server" {
			t.Fatalf("sentCopy = %v, want server", got["sentCopy"])
		}
	})

	t.Run("save fails: send still 200 with reason", func(t *testing.T) {
		engine := &fakeEngine{
			ServerFilesSentMailFunc: func() (bool, error) { return false, nil },
			SaveSentCopyFunc:        func([]byte) error { return errors.New("imap: save sent copy: NO [OVERQUOTA] APPEND refused") },
		}
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", sendWithBccJSON)
		got := decodeBody(t, rec)
		if rec.Code != http.StatusOK || got["sentCopy"] != "failed" {
			t.Fatalf("status %d body %v, want 200 sentCopy=failed", rec.Code, got)
		}
		if reason, _ := got["sentCopyError"].(string); reason == "" || !bytes.Contains([]byte(reason), []byte("OVERQUOTA")) {
			t.Fatalf("sentCopyError = %q, want the server's refusal text", reason)
		}
	})

	t.Run("IMAP unavailable after send: failed with reason", func(t *testing.T) {
		resolve := func(context.Context, string) (imap.Engine, error) {
			return nil, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		}
		rec := doDraftRequest(t, sendHandler(acceptingSender(), resolve), http.MethodPost, "/api/v1/accounts/acct1/messages", sendWithBccJSON)
		got := decodeBody(t, rec)
		reason, _ := got["sentCopyError"].(string)
		if rec.Code != http.StatusOK || got["sentCopy"] != "failed" || !bytes.HasPrefix([]byte(reason), []byte("mail server unavailable")) {
			t.Fatalf("status %d body %v, want 200 failed with 'mail server unavailable' reason", rec.Code, got)
		}
	})

	t.Run("all recipients rejected: no IMAP work at all", func(t *testing.T) {
		resolve := func(context.Context, string) (imap.Engine, error) {
			t.Fatal("IMAP resolved after a rejected send")
			return nil, nil
		}
		rec := doDraftRequest(t, sendHandler(rejectingSender(), resolve), http.MethodPost, "/api/v1/accounts/acct1/messages", sendWithBccJSON)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", rec.Code)
		}
	})
}

// TestSendMessage_DraftRemoval covers User Story 4's send path (FR-012,
// FR-013, tasks.md T032).
func TestSendMessage_DraftRemoval(t *testing.T) {
	const withDraft = `{"from":"me@example.com","to":["to@example.com"],"textBody":"Hello","draftUid":813}`

	t.Run("removed after send", func(t *testing.T) {
		engine := serverFilingEngine()
		engine.DeleteDraftFunc = func(uint32) error { return nil }
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", withDraft)
		if got := decodeBody(t, rec); got["draftRemoved"] != true || engine.gotUID != 813 {
			t.Fatalf("draftRemoved = %v, DeleteDraft uid = %d; want true, 813", got["draftRemoved"], engine.gotUID)
		}
	})

	t.Run("removal fails: send still 200", func(t *testing.T) {
		engine := serverFilingEngine()
		engine.DeleteDraftFunc = func(uint32) error { return errors.New("gone") }
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", withDraft)
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["draftRemoved"] != false {
			t.Fatalf("status %d draftRemoved %v, want 200 false", rec.Code, got["draftRemoved"])
		}
	})

	t.Run("rejected send leaves the draft", func(t *testing.T) {
		engine := &fakeEngine{} // DeleteDraftFunc unset: a call panics
		rec := doDraftRequest(t, sendHandler(rejectingSender(), fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages", withDraft)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", rec.Code)
		}
	})

	t.Run("over the size cap is 413", func(t *testing.T) {
		huge := `{"textBody":"` + string(bytes.Repeat([]byte("a"), maxComposeRequestBytes)) + `"}`
		rec := doDraftRequest(t, sendHandler(&fakeSender{}, fixedImapResolver(&fakeEngine{})), http.MethodPost, "/api/v1/accounts/acct1/messages", huge)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})
}
