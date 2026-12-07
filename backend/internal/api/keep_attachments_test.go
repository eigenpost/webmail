package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-message"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// planPDF is the attachment draft 812 carries as part 2.
var planPDF = []byte("%PDF-1.7\n fake plan bytes \x00\x01\x02\xff")

// logoPNG is the inline picture of the rich draft, Content-ID logo@example.com.
var logoPNG = []byte("\x89PNG\r\n\x1a\n fake logo")

func b64Lines(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

// draft812 is a stored draft: text body (part 1) and plan.pdf (part 2).
func draft812() string {
	return "From: alice@example.com\r\nTo: bob@example.org\r\nSubject: Plan\r\n" +
		"Message-Id: <draft-812@example.com>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"outer\"\r\n\r\n" +
		"--outer\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee the plan.\r\n" +
		"--outer\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"plan.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + b64Lines(planPDF) + "\r\n" +
		"--outer--\r\n"
}

// draft814 is a rich draft: mixed[related[html, logo inline], plan.pdf],
// so the inline picture is part 1.2 and the attachment part 2.
func draft814() string {
	return "From: alice@example.com\r\nTo: bob@example.org\r\nSubject: Logo\r\n" +
		"Message-Id: <draft-814@example.com>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"outer\"\r\n\r\n" +
		"--outer\r\nContent-Type: multipart/related; boundary=\"rel\"; type=\"text/html\"\r\n\r\n" +
		"--rel\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p><img src=\"cid:logo@example.com\"></p>\r\n" +
		"--rel\r\nContent-Type: image/png\r\nContent-Disposition: inline; filename=\"logo.png\"\r\n" +
		"Content-Id: <logo@example.com>\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64Lines(logoPNG) + "\r\n" +
		"--rel--\r\n" +
		"--outer\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"plan.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + b64Lines(planPDF) + "\r\n" +
		"--outer--\r\n"
}

func keepServer(t *testing.T) *imaptest.Server {
	t.Helper()
	return imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 2, RealFetch: true, Attributes: []string{`\Drafts`}, Messages: []imaptest.Message{
			{UID: 812, Subject: "Plan", MessageID: "draft-812@example.com", Flags: []string{`\Draft`}, Body: draft812()},
			{UID: 814, Subject: "Logo", MessageID: "draft-814@example.com", Flags: []string{`\Draft`}, Body: draft814()},
		}},
		{Name: "Sent", Delimiter: "/", UIDValidity: 3, RealFetch: true, Attributes: []string{`\Sent`}},
	}))
}

// foundPart is one non-multipart part of a message, body decoded.
type foundPart struct {
	Type, Disposition, Filename, ContentID string
	Body                                   []byte
}

// leafParts returns raw's leaf parts in order.
func leafParts(t *testing.T, raw []byte) []foundPart {
	t.Helper()
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	var out []foundPart
	var walk func(e *message.Entity)
	walk = func(e *message.Entity) {
		if mr := e.MultipartReader(); mr != nil {
			for {
				p, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					return
				}
				if err != nil {
					t.Fatalf("next part: %v", err)
				}
				walk(p)
			}
		}
		ct, _, err := e.Header.ContentType()
		if err != nil {
			t.Fatalf("Content-Type: %v", err)
		}
		p := foundPart{Type: ct, ContentID: e.Header.Get("Content-Id")}
		if v := e.Header.Get("Content-Disposition"); v != "" {
			disp, params, err := mime.ParseMediaType(v)
			if err != nil {
				t.Fatalf("Content-Disposition %q: %v", v, err)
			}
			p.Disposition, p.Filename = disp, params["filename"]
		}
		if p.Body, err = io.ReadAll(e.Body); err != nil {
			t.Fatalf("read part: %v", err)
		}
		out = append(out, p)
	}
	walk(e)
	return out
}

// partNamed returns raw's part with filename name.
func partNamed(t *testing.T, raw []byte, name string) foundPart {
	t.Helper()
	for _, p := range leafParts(t, raw) {
		if p.Filename == name {
			return p
		}
	}
	t.Fatalf("no part named %q in:\n%.3000s", name, raw)
	return foundPart{}
}

type draftReply struct {
	UID             uint32            `json:"uid"`
	Folder          string            `json:"folder"`
	PreviousRemoved *bool             `json:"previousRemoved"`
	Attachments     []draftAttachment `json:"attachments"`
}

func decodeDraftReply(t *testing.T, rec interface{ Bytes() []byte }) draftReply {
	t.Helper()
	var r draftReply
	if err := json.Unmarshal(rec.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Bytes(), err)
	}
	return r
}

func draftsHolding(t *testing.T, srv *imaptest.Server, want ...uint32) {
	t.Helper()
	got := []uint32{}
	for _, m := range srv.MessagesIn("Drafts") {
		got = append(got, m.UID)
	}
	if len(got) != len(want) {
		t.Fatalf("Drafts holds %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Drafts holds %v, want %v", got, want)
		}
	}
}

// TestReplaceDraft_KeepAttachments covers the PUT /drafts/{uid}
// keepAttachments vectors of the compose contract against imaptest.
func TestReplaceDraft_KeepAttachments(t *testing.T) {
	t.Parallel()
	t.Run("kept part 2 is copied with the same bytes and listed", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		h := NewDraftHandlers(resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/812",
			`{"subject":"Plan","textBody":"See the plan, v2.","keepAttachments":["2"]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d body %s, want 200", rec.Code, rec.Body.String())
		}
		reply := decodeDraftReply(t, rec.Body)
		if reply.PreviousRemoved == nil || !*reply.PreviousRemoved {
			t.Fatalf("previousRemoved = %v, want true", reply.PreviousRemoved)
		}
		if len(reply.Attachments) != 1 {
			t.Fatalf("attachments = %+v, want plan.pdf only", reply.Attachments)
		}
		a := reply.Attachments[0]
		if a.Path != "2" || a.Filename != "plan.pdf" || a.MIMEType != "application/pdf" || a.ContentID != nil || a.Size == 0 {
			t.Fatalf("attachments[0] = %+v, want path 2, plan.pdf, application/pdf, no contentId, a size", a)
		}

		draftsHolding(t, srv, 814, reply.UID)
		stored := srv.MessagesIn("Drafts")[1]
		p := partNamed(t, []byte(stored.Body), "plan.pdf")
		if p.Type != "application/pdf" || p.Disposition != "attachment" || !bytes.Equal(p.Body, planPDF) {
			t.Fatalf("kept part = %s %s %q, want application/pdf attachment with the original bytes", p.Type, p.Disposition, p.Body)
		}
		if !strings.Contains(stored.Body, "See the plan, v2.") {
			t.Fatal("new draft lacks its new text")
		}
	})

	t.Run("kept parts follow the uploads in the order named; inline keeps its Content-ID", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		h := NewDraftHandlers(resolve, NewAccountLocks())

		body := `{"subject":"Logo","textBody":"Logo","htmlBody":"<p><img src=\"cid:logo@example.com\"></p>",` +
			`"attachments":[{"filename":"notes.txt","mimeType":"text/plain","contentBase64":"` + b64Lines([]byte("notes")) + `"}],` +
			`"keepAttachments":["2","1.2"]}`
		rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/814", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d body %s, want 200", rec.Code, rec.Body.String())
		}
		reply := decodeDraftReply(t, rec.Body)

		var names []string
		for _, a := range reply.Attachments {
			names = append(names, a.Filename)
		}
		// The inline picture sits in the related part, ahead of the
		// ordinary attachments, which keep their order.
		if strings.Join(names, ",") != "logo.png,notes.txt,plan.pdf" {
			t.Fatalf("attachments = %v, want logo.png, notes.txt, plan.pdf", names)
		}
		if cid := reply.Attachments[0].ContentID; cid == nil || *cid != "logo@example.com" {
			t.Fatalf("logo contentId = %v, want logo@example.com", cid)
		}

		var stored string
		for _, m := range srv.MessagesIn("Drafts") {
			if m.UID == reply.UID {
				stored = m.Body
			}
		}
		parts := leafParts(t, []byte(stored))
		var order []string
		for _, p := range parts {
			if p.Filename != "" {
				order = append(order, p.Filename)
			}
		}
		if strings.Join(order, ",") != "logo.png,notes.txt,plan.pdf" {
			t.Fatalf("stored part order = %v, want logo.png, notes.txt, plan.pdf", order)
		}
		logo := partNamed(t, []byte(stored), "logo.png")
		if logo.Disposition != "inline" || logo.ContentID != "<logo@example.com>" || !bytes.Equal(logo.Body, logoPNG) {
			t.Fatalf("kept inline = %s %q %q, want inline <logo@example.com> with its bytes", logo.Disposition, logo.ContentID, logo.Body)
		}
		if p := partNamed(t, []byte(stored), "plan.pdf"); !bytes.Equal(p.Body, planPDF) {
			t.Fatal("kept plan.pdf bytes differ")
		}
	})

	for _, tt := range []struct {
		name, keep string
	}{
		{"no such part", `["9"]`},
		{"the body", `["1"]`},
	} {
		t.Run(tt.name+": 400 keepAttachments[0], nothing saved", func(t *testing.T) {
			srv := keepServer(t)
			defer srv.Close()
			resolve, _ := poolResolver(t, srv, pool.Config{})
			h := NewDraftHandlers(resolve, NewAccountLocks())

			rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/812",
				`{"subject":"Plan","textBody":"x","keepAttachments":`+tt.keep+`}`)
			got := decodeBody(t, rec)
			if rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" || got["field"] != "keepAttachments[0]" {
				t.Fatalf("status %d body %v, want 400 invalid_request field keepAttachments[0]", rec.Code, got)
			}
			draftsHolding(t, srv, 812, 814)
		})
	}

	t.Run("second path bad names keepAttachments[1]", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		h := NewDraftHandlers(resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/812",
			`{"textBody":"x","keepAttachments":["2","3.1"]}`)
		if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["field"] != "keepAttachments[1]" {
			t.Fatalf("status %d body %v, want 400 field keepAttachments[1]", rec.Code, got)
		}
		draftsHolding(t, srv, 812, 814)
	})

	t.Run("missing draft is 409 draft_gone", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		h := NewDraftHandlers(resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/999",
			`{"textBody":"x","keepAttachments":["2"]}`)
		if got := decodeBody(t, rec); rec.Code != http.StatusConflict || got["error"] != "draft_gone" {
			t.Fatalf("status %d body %v, want 409 draft_gone", rec.Code, got)
		}
		draftsHolding(t, srv, 812, 814)
	})
}

// TestKeepAttachments_WrongEndpoint: keepAttachments is refused with 400
// field keepAttachments where there is no draft to keep from, before any
// IMAP or SMTP work (the fakes panic on any call).
func TestKeepAttachments_WrongEndpoint(t *testing.T) {
	t.Parallel()
	routes := []struct {
		name, method, path string
		handler            http.Handler
	}{
		{"POST /drafts", http.MethodPost, "/api/v1/accounts/acct1/drafts", NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())},
		{"POST /messages without draftUid", http.MethodPost, "/api/v1/accounts/acct1/messages", sendHandler(&fakeSender{}, fixedImapResolver(&fakeEngine{}))},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			body := `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"x","keepAttachments":["2"]}`
			rec := doDraftRequest(t, route.handler, route.method, route.path, body)
			got := decodeBody(t, rec)
			if rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" || got["field"] != "keepAttachments" {
				t.Fatalf("status %d body %v, want 400 invalid_request field keepAttachments", rec.Code, got)
			}
		})
	}
}

// TestSendMessage_KeepAttachments: send with draftUid 812 and
// keepAttachments ["2"] delivers plan.pdf, files it in the Sent copy and
// removes the draft. A bad path sends nothing.
func TestSendMessage_KeepAttachments(t *testing.T) {
	t.Parallel()
	const send = "/api/v1/accounts/acct1/messages"
	body := func(keep string) string {
		return `{"from":"alice@example.com","to":["bob@example.org"],"subject":"Plan","textBody":"See the plan.",` +
			`"draftUid":812,"keepAttachments":` + keep + `}`
	}

	t.Run("delivered and Sent copy carry plan.pdf; draft removed", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		mta := newCaptureSMTP(t)
		h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPost, send, body(`["2"]`))
		got := decodeBody(t, rec)
		if rec.Code != http.StatusOK || got["sentCopy"] != "saved" || got["draftRemoved"] != true {
			t.Fatalf("status %d body %v, want 200 sentCopy=saved draftRemoved=true", rec.Code, got)
		}

		_, delivered := mta.snapshot()
		if len(delivered) != 1 {
			t.Fatalf("SMTP server got %d messages, want 1", len(delivered))
		}
		if p := partNamed(t, delivered[0], "plan.pdf"); !bytes.Equal(p.Body, planPDF) || p.Type != "application/pdf" {
			t.Fatalf("delivered plan.pdf = %s %q, want the draft's bytes", p.Type, p.Body)
		}
		sent := srv.MessagesIn("Sent")
		if len(sent) != 1 {
			t.Fatalf("Sent holds %d messages, want 1", len(sent))
		}
		if p := partNamed(t, []byte(sent[0].Body), "plan.pdf"); !bytes.Equal(p.Body, planPDF) {
			t.Fatal("Sent copy's plan.pdf differs from the draft's")
		}
		draftsHolding(t, srv, 814)
	})

	t.Run("bad path: 400 keepAttachments[0], nothing sent, draft kept", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		mta := newCaptureSMTP(t)
		h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPost, send, body(`["9"]`))
		if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["field"] != "keepAttachments[0]" {
			t.Fatalf("status %d body %v, want 400 field keepAttachments[0]", rec.Code, got)
		}
		if mails, _ := mta.snapshot(); mails != 0 {
			t.Fatalf("SMTP server saw %d MAIL commands, want 0", mails)
		}
		if n := len(srv.MessagesIn("Sent")); n != 0 {
			t.Fatalf("Sent holds %d messages, want 0", n)
		}
		draftsHolding(t, srv, 812, 814)
	})

	t.Run("missing draft: 409 draft_gone, nothing sent", func(t *testing.T) {
		srv := keepServer(t)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		mta := newCaptureSMTP(t)
		h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPost, send, strings.Replace(body(`["2"]`), `"draftUid":812`, `"draftUid":`+strconv.Itoa(999), 1))
		if got := decodeBody(t, rec); rec.Code != http.StatusConflict || got["error"] != "draft_gone" {
			t.Fatalf("status %d body %v, want 409 draft_gone", rec.Code, got)
		}
		if mails, _ := mta.snapshot(); mails != 0 {
			t.Fatalf("SMTP server saw %d MAIL commands, want 0", mails)
		}
	})
}

// TestComposeRequest_ContentID covers the contentId vectors: invalid
// values are 400 with field attachments[i].contentId on every compose
// route, before any IMAP or SMTP work; a valid one is written as an
// inline part.
func TestComposeRequest_ContentID(t *testing.T) {
	t.Parallel()
	invalid := []struct{ name, cid string }{
		{"angle brackets", `"<a@b>"`},
		{"space", `"a b"`},
		{"empty", `""`},
		{"control character", `"a\tb"`},
		{"non-ASCII", `"ä@b"`},
		{"251 characters", `"` + strings.Repeat("a", 251) + `"`},
	}
	routes := []struct {
		method, path string
		handler      http.Handler
	}{
		{http.MethodPost, "/api/v1/accounts/acct1/messages", sendHandler(&fakeSender{}, fixedImapResolver(&fakeEngine{}))},
		{http.MethodPost, "/api/v1/accounts/acct1/drafts", NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())},
		{http.MethodPut, "/api/v1/accounts/acct1/drafts/812", NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())},
	}
	att := func(cid string) string {
		return `{"filename":"logo.png","mimeType":"image/png","contentBase64":"` + b64Lines(logoPNG) + `","contentId":` + cid + `}`
	}
	for _, route := range routes {
		for _, tt := range invalid {
			t.Run(route.method+" "+route.path+": "+tt.name, func(t *testing.T) {
				body := `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"x","htmlBody":"<p>x</p>","attachments":[` + att(tt.cid) + `]}`
				rec := doDraftRequest(t, route.handler, route.method, route.path, body)
				got := decodeBody(t, rec)
				if rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" || got["field"] != "attachments[0].contentId" {
					t.Fatalf("status %d body %v, want 400 invalid_request field attachments[0].contentId", rec.Code, got)
				}
			})
		}
	}

	t.Run("index names the bad attachment", func(t *testing.T) {
		h := NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())
		body := `{"htmlBody":"<p>x</p>","attachments":[` + att(`"a@b"`) + `,` + att(`"a b"`) + `]}`
		rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
		if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["field"] != "attachments[1].contentId" {
			t.Fatalf("status %d body %v, want 400 field attachments[1].contentId", rec.Code, got)
		}
	})

	for _, valid := range []string{`"a@b"`, `"` + strings.Repeat("a", 250) + `"`} {
		t.Run("valid "+valid[:min(len(valid), 8)]+" is written inline", func(t *testing.T) {
			engine := &fakeEngine{SaveDraftFunc: func([]byte, string) (string, uint32, error) { return "Drafts", 1, nil }}
			h := NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks())
			body := `{"textBody":"x","htmlBody":"<p><img src=\"cid:a@b\"></p>","attachments":[` + att(valid) + `]}`
			rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status %d body %s, want 201", rec.Code, rec.Body.String())
			}
			p := partNamed(t, engine.gotRaw, "logo.png")
			var want string
			if err := json.Unmarshal([]byte(valid), &want); err != nil {
				t.Fatal(err)
			}
			if p.Disposition != "inline" || p.ContentID != "<"+want+">" || !bytes.Equal(p.Body, logoPNG) {
				t.Fatalf("part = %s %q, want inline <%s>", p.Disposition, p.ContentID, want)
			}
		})
	}
}
