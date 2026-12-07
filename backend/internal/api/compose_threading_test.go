package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/emersion/go-message/mail"

	"github.com/eigenpost/webmail/backend/internal/compose"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// threadingBody is a minimal valid send/draft body with the given threading
// fields merged in (extra is raw JSON object members, or "").
func threadingBody(extra string) string {
	body := `{"from":"alice@example.com","to":["bob@example.org"],"subject":"Re: Lunch","textBody":"See you."`
	if extra != "" {
		body += "," + extra
	}
	return body + "}"
}

func refsJSON(ids []string) string {
	b, err := json.Marshal(ids)
	if err != nil {
		panic(err)
	}
	return `"references":` + string(b)
}

func numberedIDs(prefix string, from, to int) []string {
	var ids []string
	for i := from; i <= to; i++ {
		ids = append(ids, fmt.Sprintf("<%s%d@x>", prefix, i))
	}
	return ids
}

// TestThreading_InvalidRejected: every malformed inReplyTo/references is 400
// invalid_request naming the field, on send and on both draft endpoints,
// and nothing is sent or saved (the fakes panic if reached).
func TestThreading_InvalidRejected(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, extra, field string
	}{
		{"header injection", `"inReplyTo":"<a@x>\r\nBcc: evil@example.net"`, "inReplyTo"},
		{"bare LF", `"inReplyTo":"<a@x>\nX: y"`, "inReplyTo"},
		{"space inside", `"inReplyTo":"<a b@x>"`, "inReplyTo"},
		{"tab inside", `"inReplyTo":"<a\t@x>"`, "inReplyTo"},
		{"leading space", `"inReplyTo":" <a@x>"`, "inReplyTo"},
		{"missing brackets", `"inReplyTo":"a@x"`, "inReplyTo"},
		{"missing closing bracket", `"inReplyTo":"<a@x"`, "inReplyTo"},
		{"two ids in one string", `"inReplyTo":"<a@x><b@x>"`, "inReplyTo"},
		{"two ids with space", `"inReplyTo":"<a@x> <b@x>"`, "inReplyTo"},
		{"no at", `"inReplyTo":"<ax>"`, "inReplyTo"},
		{"two ats", `"inReplyTo":"<a@b@x>"`, "inReplyTo"},
		{"empty local", `"inReplyTo":"<@x>"`, "inReplyTo"},
		{"empty domain", `"inReplyTo":"<a@>"`, "inReplyTo"},
		{"empty brackets", `"inReplyTo":"<>"`, "inReplyTo"},
		{"empty string", `"inReplyTo":""`, "inReplyTo"},
		{"non-ASCII", `"inReplyTo":"<café@example.com>"`, "inReplyTo"},
		{"control char", `"inReplyTo":"<a\u0000@x>"`, "inReplyTo"},
		{"too long", `"inReplyTo":"<` + strings.Repeat("a", compose.MaxMessageIDLen) + `@x>"`, "inReplyTo"},
		{"reference injection", `"references":["<r1@x>","<a@x>\r\nBcc: evil@example.net"]`, "references[1]"},
		{"reference without brackets", `"references":["r1@x"]`, "references[0]"},
		{"references over the cap", refsJSON(numberedIDs("r", 1, compose.MaxReferencesInput+1)), "references"},
	}

	endpoints := []struct {
		name    string
		method  string
		path    string
		handler func() http.Handler
	}{
		{"send", http.MethodPost, "/api/v1/accounts/acct1/messages", func() http.Handler { return newTestSmtpHandler(&fakeSender{}) }},
		{"save draft", http.MethodPost, "/api/v1/accounts/acct1/drafts", func() http.Handler {
			return NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())
		}},
		{"replace draft", http.MethodPut, "/api/v1/accounts/acct1/drafts/7", func() http.Handler {
			return NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())
		}},
	}

	for _, ep := range endpoints {
		for _, tt := range tests {
			t.Run(ep.name+"/"+tt.name, func(t *testing.T) {
				rec := doDraftRequest(t, ep.handler(), ep.method, ep.path, threadingBody(tt.extra))
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
				}
				got := decodeBody(t, rec)
				if got["error"] != "invalid_request" {
					t.Errorf("error = %v, want invalid_request", got["error"])
				}
				msg, _ := got["message"].(string)
				if !strings.HasPrefix(msg, tt.field+":") {
					t.Errorf("message = %q, want it to name %q", msg, tt.field)
				}
			})
		}
	}
}

// TestThreading_SendPassesHeaders: valid fields reach the Sender, with
// references trimmed per docs/api/compose-and-drafts.md#test-vectors-reply-and-forward
// (first + last 10 when more than 11), and without the fields nothing changes.
func TestThreading_SendPassesHeaders(t *testing.T) {
	t.Parallel()
	sixteen := append(numberedIDs("r", 1, 15), "<a@x>")
	trimmed := append(append([]string{"<r1@x>"}, numberedIDs("r", 7, 15)...), "<a@x>")

	tests := []struct {
		name          string
		extra         string
		wantInReplyTo string
		wantRefs      []string
	}{
		{"absent", "", "", nil},
		{"original without references", `"inReplyTo":"<a@x>",` + refsJSON([]string{"<a@x>"}), "<a@x>", []string{"<a@x>"}},
		{"original with two references", `"inReplyTo":"<a@x>",` + refsJSON([]string{"<r1@x>", "<r2@x>", "<a@x>"}), "<a@x>", []string{"<r1@x>", "<r2@x>", "<a@x>"}},
		{"15 references plus parent trimmed to 11", `"inReplyTo":"<a@x>",` + refsJSON(sixteen), "<a@x>", trimmed},
		{"exactly 11 kept", refsJSON(numberedIDs("r", 1, 11)), "", numberedIDs("r", 1, 11)},
		{"12 trimmed", refsJSON(numberedIDs("r", 1, 12)), "", append([]string{"<r1@x>"}, numberedIDs("r", 3, 12)...)},
		{"100 accepted and trimmed", refsJSON(numberedIDs("r", 1, compose.MaxReferencesInput)), "", append([]string{"<r1@x>"}, numberedIDs("r", 91, 100)...)},
		{"in-reply-to alone", `"inReplyTo":"<orig-123@example.com>"`, "<orig-123@example.com>", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &fakeSender{SendFunc: func(_ smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
				return smtp.SendResult{Accepted: []string{"bob@example.org"}, Rejected: map[string]string{}, MessageID: msg.MessageID}, nil
			}}
			rec := postMessage(t, newTestSmtpHandler(sender), "acct1", []byte(threadingBody(tt.extra)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
			}
			if sender.gotMsg.InReplyTo != tt.wantInReplyTo {
				t.Errorf("InReplyTo = %q, want %q", sender.gotMsg.InReplyTo, tt.wantInReplyTo)
			}
			if !reflect.DeepEqual(sender.gotMsg.References, tt.wantRefs) {
				t.Errorf("References = %v, want %v", sender.gotMsg.References, tt.wantRefs)
			}
		})
	}
}

// TestThreading_SentCopyCarriesHeaders: the Sent copy Eigenpost stores has the
// same threading headers as the delivered message.
func TestThreading_SentCopyCarriesHeaders(t *testing.T) {
	t.Parallel()
	var stored []byte
	engine := &fakeEngine{
		ServerFilesSentMailFunc: func() (bool, error) { return false, nil },
		SaveSentCopyFunc:        func(raw []byte) error { stored = raw; return nil },
	}
	sender := &fakeSender{SendFunc: func(_ smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
		return smtp.SendResult{Accepted: []string{"bob@example.org"}, Rejected: map[string]string{}, MessageID: msg.MessageID}, nil
	}}
	h := NewSmtpHandlers(sender, fixedConfigResolver(testAccountSMTPConfig), fixedImapResolver(engine), NewAccountLocks())

	rec := postMessage(t, h, "acct1", []byte(threadingBody(`"inReplyTo":"<a@x>",`+refsJSON([]string{"<r1@x>", "<a@x>"}))))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"In-Reply-To: <a@x>\r\n", "References: <r1@x> <a@x>\r\n"} {
		if !bytes.Contains(stored, []byte(want)) {
			t.Errorf("Sent copy lacks %q:\n%s", want, stored)
		}
	}
}

// TestThreading_DraftRoundTrip: a draft saved with threading fields, loaded
// back as the raw message, carries both headers; replacing it keeps them.
func TestThreading_DraftRoundTrip(t *testing.T) {
	t.Parallel()
	refs := append(numberedIDs("r", 1, 15), "<a@x>")
	wantRefs := append(append([]string{"r1@x"}, idsWithoutBrackets(numberedIDs("r", 7, 15))...), "a@x")

	var stored []byte
	engine := &fakeEngine{
		SaveDraftFunc: func(raw []byte, _ string) (string, uint32, error) {
			stored = raw
			return "Drafts", 812, nil
		},
		FetchBodyPartFunc: func(string, uint32, string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(bytes.NewReader(stored)), imap.BodyPartMeta{MIMEType: "message/rfc822", Size: int64(len(stored))}, nil
		},
	}

	body := threadingBody(`"inReplyTo":"<a@x>",` + refsJSON(refs))
	save := doDraftRequest(t, NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks()), http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
	if save.Code != http.StatusCreated {
		t.Fatalf("save status = %d: %s", save.Code, save.Body.String())
	}

	load := doDraftRequest(t, NewImapHandlers(fixedImapResolver(engine)), http.MethodGet, "/api/v1/accounts/acct1/folders/Drafts/messages/812/parts/", "")
	if load.Code != http.StatusOK {
		t.Fatalf("load status = %d: %s", load.Code, load.Body.String())
	}
	mr, err := mail.CreateReader(bytes.NewReader(load.Body.Bytes()))
	if err != nil {
		t.Fatalf("parse loaded draft: %v", err)
	}
	if got := mr.Header.Get("In-Reply-To"); got != "<a@x>" {
		t.Errorf("In-Reply-To = %q, want <a@x>", got)
	}
	got, err := mr.Header.MsgIDList("References")
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if !reflect.DeepEqual(got, wantRefs) {
		t.Errorf("References = %v, want %v", got, wantRefs)
	}

	var replaced []byte
	engine.ReplaceDraftFunc = func(_ uint32, raw []byte, _ string) (string, uint32, bool, error) {
		replaced = raw
		return "Drafts", 813, true, nil
	}
	put := doDraftRequest(t, NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks()), http.MethodPut, "/api/v1/accounts/acct1/drafts/812", body)
	if put.Code != http.StatusOK {
		t.Fatalf("replace status = %d: %s", put.Code, put.Body.String())
	}
	if !bytes.Contains(replaced, []byte("In-Reply-To: <a@x>\r\n")) || !bytes.Contains(replaced, []byte("References: <r1@x> <r7@x>")) {
		t.Errorf("replaced draft lacks threading headers:\n%s", replaced)
	}
}

func idsWithoutBrackets(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strings.Trim(id, "<>")
	}
	return out
}
