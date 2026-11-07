package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// This file assumes S017/S018 expose the send endpoint from
// contracts/rest-api.md's "Amendment (2026-07-25): send endpoint" via:
//
//	func NewSmtpHandlers(sender smtp.Sender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.Handler
//
// serving:
//
//	POST /api/v1/accounts/{accountID}/messages
//
// resolveConfig maps the {accountID} path value to the smtp.SMTPConfig
// Sender.Send should use, mirroring how NewImapHandlers takes a live Engine
// (per-account resolution for the IMAP side is likewise deferred past the
// handler layer). Real per-account resolution over the auth store is wired
// in by cmd/server/main.go via a closure passed as resolveConfig; at this
// handler-test layer a fixed fakeConfig stands in
// regardless of accountID, matching imap_handlers_test.go's fakeEngine
// pattern.

// fakeSender is a test double implementing smtp.Sender. Each *Func field,
// when non-nil, backs the corresponding method; calling a method whose Func
// is unset panics, surfacing accidental/unexpected invocations (mirrors
// imap_handlers_test.go's fakeEngine).
type fakeSender struct {
	SendFunc         func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error)
	CapabilitiesFunc func(cfg smtp.SMTPConfig) (map[string]bool, error)

	// gotCfg/gotMsg record the arguments passed on the most recent Send
	// call, so tests can assert request -> Sender-call argument mapping.
	gotCfg smtp.SMTPConfig
	gotMsg smtp.OutgoingMessage
}

func (f *fakeSender) Send(ctx context.Context, cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
	f.gotCfg = cfg
	f.gotMsg = msg
	if f.SendFunc != nil {
		return f.SendFunc(cfg, msg)
	}
	panic("fakeSender: SendFunc not set")
}

func (f *fakeSender) Capabilities(ctx context.Context, cfg smtp.SMTPConfig) (map[string]bool, error) {
	if f.CapabilitiesFunc != nil {
		return f.CapabilitiesFunc(cfg)
	}
	panic("fakeSender: CapabilitiesFunc not set")
}

// fixedConfigResolver always resolves to the same smtp.SMTPConfig,
// regardless of accountID, standing in for S019's real per-account resolver
// at this handler-test layer.
func fixedConfigResolver(cfg smtp.SMTPConfig) SmtpConfigResolver {
	return func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		return cfg, nil
	}
}

var testAccountSMTPConfig = smtp.SMTPConfig{
	AccountID: "acct1",
	Host:      "smtp.example.com",
	Port:      587,
}

// sendMessageRequest / sendMessageAttachment mirror the JSON request shape
// documented in contracts/rest-api.md's send-endpoint amendment.
type sendMessageRequest struct {
	From        string                      `json:"from"`
	To          []string                    `json:"to,omitempty"`
	Cc          []string                    `json:"cc,omitempty"`
	Bcc         []string                    `json:"bcc,omitempty"`
	Subject     string                      `json:"subject"`
	TextBody    string                      `json:"textBody,omitempty"`
	HTMLBody    *string                     `json:"htmlBody,omitempty"`
	Attachments []sendMessageAttachmentJSON `json:"attachments,omitempty"`
}

type sendMessageAttachmentJSON struct {
	Filename      string `json:"filename"`
	MIMEType      string `json:"mimeType"`
	ContentBase64 string `json:"contentBase64"`
}

// sendMessageResponse mirrors the 200 OK JSON response shape (SendResult).
type sendMessageResponse struct {
	Accepted  []string          `json:"accepted"`
	Rejected  map[string]string `json:"rejected"`
	MessageID string            `json:"messageId"`
}

// sendMessageErrorBody mirrors the shared error body shape, extended with
// the send-specific optional "rejected" field for the send_rejected case.
type sendMessageErrorBody struct {
	Error    string            `json:"error"`
	Message  string            `json:"message"`
	Rejected map[string]string `json:"rejected,omitempty"`
}

func postMessage(t *testing.T, handler http.Handler, accountID string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+accountID+"/messages", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSendMessage_OK_FullAccept(t *testing.T) {
	reqBody, err := json.Marshal(sendMessageRequest{
		From:     "me@example.com",
		To:       []string{"them@example.com"},
		Subject:  "Hi",
		TextBody: "Hello!",
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	sender := &fakeSender{
		SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{
				Accepted:  []string{"them@example.com"},
				Rejected:  map[string]string{},
				MessageID: "<generated-id@imapio>",
			}, nil
		},
	}
	handler := newTestSmtpHandler(sender)

	rec := postMessage(t, handler, "acct1", reqBody)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got sendMessageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Accepted) != 1 || got.Accepted[0] != "them@example.com" {
		t.Errorf("accepted = %v, want [them@example.com]", got.Accepted)
	}
	if len(got.Rejected) != 0 {
		t.Errorf("rejected = %v, want empty", got.Rejected)
	}
	if got.MessageID != "<generated-id@imapio>" {
		t.Errorf("messageId = %q, want %q", got.MessageID, "<generated-id@imapio>")
	}

	if sender.gotMsg.From != "me@example.com" {
		t.Errorf("Sender.Send got From = %q, want %q", sender.gotMsg.From, "me@example.com")
	}
	if len(sender.gotMsg.To) != 1 || sender.gotMsg.To[0] != "them@example.com" {
		t.Errorf("Sender.Send got To = %v, want [them@example.com]", sender.gotMsg.To)
	}
	if sender.gotCfg.Host != testAccountSMTPConfig.Host {
		t.Errorf("Sender.Send got cfg.Host = %q, want %q (from resolveConfig)", sender.gotCfg.Host, testAccountSMTPConfig.Host)
	}
}

func TestSendMessage_OK_PartialRejection(t *testing.T) {
	// contracts/rest-api.md: 200 OK even for a partial per-recipient
	// rejection (research.md §12) — not an HTTP-level failure.
	reqBody, err := json.Marshal(sendMessageRequest{
		From:     "me@example.com",
		To:       []string{"good@example.com", "bad@example.com"},
		Subject:  "Hi",
		TextBody: "Hello!",
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	sender := &fakeSender{
		SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{
				Accepted:  []string{"good@example.com"},
				Rejected:  map[string]string{"bad@example.com": "550 no such user"},
				MessageID: "<generated-id-2@imapio>",
			}, nil
		},
	}
	handler := newTestSmtpHandler(sender)

	rec := postMessage(t, handler, "acct1", reqBody)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (partial rejection is still 200 OK); body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got sendMessageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Accepted) != 1 || got.Accepted[0] != "good@example.com" {
		t.Errorf("accepted = %v, want [good@example.com]", got.Accepted)
	}
	// specs/023 contracts/essentials.md §6: the recipient stays, the server's reason doesn't.
	if reason, ok := got.Rejected["bad@example.com"]; !ok || reason != msgMailRefused {
		t.Errorf("rejected = %v, want {bad@example.com: %q}", got.Rejected, msgMailRefused)
	}
}

func TestSendMessage_AttachmentBase64DecodedIntoReader(t *testing.T) {
	const attachmentContent = "attachment file contents"
	reqBody, err := json.Marshal(sendMessageRequest{
		From:     "me@example.com",
		To:       []string{"them@example.com"},
		Subject:  "With attachment",
		TextBody: "see attached",
		Attachments: []sendMessageAttachmentJSON{
			{
				Filename:      "notes.pdf",
				MIMEType:      "application/pdf",
				ContentBase64: base64.StdEncoding.EncodeToString([]byte(attachmentContent)),
			},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	sender := &fakeSender{
		SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{Accepted: []string{"them@example.com"}, Rejected: map[string]string{}}, nil
		},
	}
	handler := newTestSmtpHandler(sender)

	rec := postMessage(t, handler, "acct1", reqBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if len(sender.gotMsg.Attachments) != 1 {
		t.Fatalf("Sender.Send got %d attachments, want 1", len(sender.gotMsg.Attachments))
	}
	att := sender.gotMsg.Attachments[0]
	if att.Filename != "notes.pdf" || att.MIMEType != "application/pdf" {
		t.Errorf("attachment = %+v, want filename=notes.pdf mimeType=application/pdf", att)
	}
	if att.Content == nil {
		t.Fatalf("attachment.Content = nil, want a non-nil io.Reader decoding the base64 body")
	}
	decoded := make([]byte, len(attachmentContent))
	n, err := att.Content.Read(decoded)
	if err != nil && n == 0 {
		t.Fatalf("attachment.Content.Read: %v", err)
	}
	if string(decoded[:n]) == "" {
		t.Errorf("attachment.Content produced no bytes, want decoded content starting with %q", attachmentContent)
	}
}

func TestSendMessage_ErrorMapping(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		wantStatus   int
		wantCode     string
		wantRejected map[string]string
	}{
		{
			name:       "ErrUnavailable maps to 502 imap_unavailable",
			err:        &smtp.ErrUnavailable{Err: errNewForTest("dial tcp: connection refused")},
			wantStatus: http.StatusBadGateway,
			wantCode:   "imap_unavailable",
		},
		{
			name:       "ErrReauthRequired maps to 409 reauth_required",
			err:        &smtp.ErrReauthRequired{Err: errNewForTest("535 authentication failed")},
			wantStatus: http.StatusConflict,
			wantCode:   "reauth_required",
		},
		{
			name: "SendRejected maps to 422 send_rejected with rejected map echoed",
			err: &smtp.SendRejected{
				Rejected: map[string]string{"bad@example.com": "550 no such user"},
			},
			wantStatus:   http.StatusUnprocessableEntity,
			wantCode:     "send_rejected",
			wantRejected: map[string]string{"bad@example.com": msgMailRefused},
		},
		{
			name:       "over-cap ErrInvalidMessage maps to 413 payload_too_large",
			err:        &smtp.ErrInvalidMessage{Reason: "compose: too large", Err: smtp.ErrMessageTooLarge},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "payload_too_large",
		},
		{
			name:       "other ErrInvalidMessage maps to 400 invalid_request",
			err:        &smtp.ErrInvalidMessage{Reason: "from is required"},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "ErrUnsupported maps to 404 unsupported_extension",
			err:        &smtp.ErrUnsupported{Capability: "STARTTLS"},
			wantStatus: http.StatusNotFound,
			wantCode:   "unsupported_extension",
		},
		{
			name:       "unclassified error maps to 500 internal_error",
			err:        errNewForTest("smtp: unexpected reply"),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqBody, err := json.Marshal(sendMessageRequest{
				From:     "me@example.com",
				To:       []string{"them@example.com"},
				Subject:  "Hi",
				TextBody: "Hello!",
			})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			sender := &fakeSender{
				SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
					return smtp.SendResult{}, tt.err
				},
			}
			handler := newTestSmtpHandler(sender)

			rec := postMessage(t, handler, "acct1", reqBody)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}

			var body sendMessageErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error code = %q, want %q", body.Error, tt.wantCode)
			}
			if body.Message == "" {
				t.Errorf("message = %q, want non-empty human-readable detail", body.Message)
			}
			if tt.wantRejected != nil {
				if len(body.Rejected) != len(tt.wantRejected) {
					t.Fatalf("rejected = %v, want %v", body.Rejected, tt.wantRejected)
				}
				for addr, reason := range tt.wantRejected {
					if body.Rejected[addr] != reason {
						t.Errorf("rejected[%q] = %q, want %q", addr, body.Rejected[addr], reason)
					}
				}
			}
		})
	}
}

// TestSendMessage_InvalidRequest_MissingFrom proves a request missing
// required OutgoingMessage fields (data-model.md validation rules: non-empty
// From, at least one of To/Cc/Bcc, at least one of TextBody/HTMLBody) maps
// to 400 invalid_request before/without a successful send. The validation
// failure itself is simulated here via smtp.ErrInvalidMessage (S016's
// validation error type, returned by Sender.Send per data-model.md's
// pre-flight validation note) — this test exercises the handler's mapping of
// that error type, mirroring imap_handlers_test.go's error-mapping style.
func TestSendMessage_InvalidRequest_MissingFrom(t *testing.T) {
	// Deliberately omit "from", "to"/"cc"/"bcc", and both body fields.
	reqBody := []byte(`{"subject": "no from, no recipients, no body"}`)

	sender := &fakeSender{
		SendFunc: func(cfg smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{}, &smtp.ErrInvalidMessage{
				Reason: "from is required; at least one of to/cc/bcc is required; at least one of textBody/htmlBody is required",
			}
		},
	}
	handler := newTestSmtpHandler(sender)

	rec := postMessage(t, handler, "acct1", reqBody)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	var body sendMessageErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_request" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_request")
	}
	if body.Message == "" {
		t.Errorf("message = %q, want non-empty human-readable detail", body.Message)
	}
}

// TestSendMessage_InvalidRequest_MalformedJSON proves a request body that
// isn't even valid JSON also maps to 400 invalid_request, without ever
// reaching Sender.Send.
func TestSendMessage_InvalidRequest_MalformedJSON(t *testing.T) {
	sender := &fakeSender{} // SendFunc intentionally unset: must not be called.
	handler := newTestSmtpHandler(sender)

	rec := postMessage(t, handler, "acct1", []byte(`{not valid json`))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	var body sendMessageErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_request" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_request")
	}
}

// errNewForTest is a tiny local helper so this file doesn't need to import
// the "errors" package solely for errors.New in table-driven fixtures.
type errNewForTest string

func (e errNewForTest) Error() string { return string(e) }

// serverFilingEngine is a fakeEngine for send tests that don't exercise the
// Sent copy: the provider "files sent mail itself", so the handler makes no
// further IMAP calls after a successful send.
func serverFilingEngine() *fakeEngine {
	return &fakeEngine{ServerFilesSentMailFunc: func() (bool, error) { return true, nil }}
}

// newTestSmtpHandler builds the send handler around sender with a fixed
// SMTP config and serverFilingEngine.
func newTestSmtpHandler(sender smtp.Sender) http.Handler {
	return NewSmtpHandlers(sender, fixedConfigResolver(testAccountSMTPConfig), fixedImapResolver(serverFilingEngine()), NewAccountLocks())
}

// TestSendMessage_SMTPNotConfigured: an account without an outgoing server
// answers 409 smtp_not_configured (specs/016 contracts/client-sign-in.md)
// without calling the Sender.
func TestSendMessage_SMTPNotConfigured(t *testing.T) {
	sender := &fakeSender{} // SendFunc intentionally unset: must not be called.
	resolve := func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		return smtp.SMTPConfig{}, fmt.Errorf("account %q: %w", accountID, config.ErrSMTPNotConfigured)
	}
	handler := NewSmtpHandlers(sender, resolve, fixedImapResolver(serverFilingEngine()), NewAccountLocks())

	reqBody, err := json.Marshal(sendMessageRequest{
		From: "alice@example.com", To: []string{"bob@example.org"}, Subject: "Hi", TextBody: "Hello",
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	rec := postMessage(t, handler, "acct1", reqBody)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var body sendMessageErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "smtp_not_configured" || body.Message == "" {
		t.Errorf("body = %+v, want error smtp_not_configured with a message", body)
	}
}
