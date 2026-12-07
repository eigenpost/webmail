package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// TestSendMessage_EmptyBody: a message with no textBody/htmlBody sends when
// it has an attachment or an attachOriginal (a forward as attachment),
// and is still 400 with neither.
func TestSendMessage_EmptyBody(t *testing.T) {
	t.Parallel()
	const send = "/api/v1/accounts/acct1/messages"
	upload := base64.StdEncoding.EncodeToString([]byte("notes"))

	tests := []struct {
		name    string
		body    string
		status  int
		checkFn func(t *testing.T, delivered []byte)
	}{
		{
			name: "attachOriginal",
			body: `{"from":"alice@example.com","to":["carol@example.net"],"subject":"Fwd: Re: Lunch / plans",` +
				`"origin":{"folder":"INBOX","uid":42,"uidValidity":7,"action":"forward"},` +
				`"attachOriginal":{"folder":"INBOX","uid":42,"uidValidity":7}}`,
			status: http.StatusOK,
			checkFn: func(t *testing.T, delivered []byte) {
				name, content := rfc822Attachment(t, delivered)
				if name != attachedOriginalFilename || string(content) != attachedOriginal {
					t.Fatalf("delivered attachment %q = %q, want the original", name, content)
				}
			},
		},
		{
			name: "uploaded attachment",
			body: `{"from":"alice@example.com","to":["carol@example.net"],"subject":"Notes",` +
				`"attachments":[{"filename":"notes.txt","mimeType":"text/plain","contentBase64":"` + upload + `"}]}`,
			status: http.StatusOK,
			checkFn: func(t *testing.T, delivered []byte) {
				if !strings.Contains(string(delivered), `filename=notes.txt`) {
					t.Fatalf("delivered message has no notes.txt attachment:\n%s", delivered)
				}
			},
		},
		{
			name:   "no body and no attachment",
			body:   `{"from":"alice@example.com","to":["carol@example.net"],"subject":"Empty"}`,
			status: http.StatusBadRequest,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := attachOriginalServer(t, attachedOriginal)
			defer srv.Close()
			resolve, _ := poolResolver(t, srv, pool.Config{})
			mta := newCaptureSMTP(t)
			h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

			rec := doDraftRequest(t, h, http.MethodPost, send, tt.body)
			got := decodeBody(t, rec)
			if rec.Code != tt.status {
				t.Fatalf("status %d body %v, want %d", rec.Code, got, tt.status)
			}
			mails, delivered := mta.snapshot()
			if tt.status != http.StatusOK {
				if got["error"] != "invalid_request" || mails != 0 {
					t.Fatalf("body %v, %d MAIL commands; want invalid_request and none", got, mails)
				}
				return
			}
			if len(delivered) != 1 {
				t.Fatalf("SMTP server got %d messages, want 1", len(delivered))
			}
			tt.checkFn(t, delivered[0])
		})
	}
}

// TestDrafts_EmptyBodyAttachOriginal: a draft with only attachOriginal saves
// and carries the original.
func TestDrafts_EmptyBodyAttachOriginal(t *testing.T) {
	t.Parallel()
	srv := attachOriginalServer(t, attachedOriginal)
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	h := NewDraftHandlers(resolve, NewAccountLocks())

	rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts",
		`{"subject":"Fwd: Re: Lunch / plans","attachOriginal":{"folder":"INBOX","uid":42,"uidValidity":7}}`)
	if got := decodeBody(t, rec); rec.Code != http.StatusCreated {
		t.Fatalf("status %d body %v, want 201", rec.Code, got)
	}
	drafts := srv.MessagesIn("Drafts")
	if len(drafts) != 1 {
		t.Fatalf("Drafts holds %d messages, want 1", len(drafts))
	}
	if name, content := rfc822Attachment(t, []byte(drafts[0].Body)); name != attachedOriginalFilename || string(content) != attachedOriginal {
		t.Fatalf("draft attachment %q = %q, want the original", name, content)
	}
}
