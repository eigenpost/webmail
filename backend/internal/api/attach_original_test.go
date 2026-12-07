package api

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// attachedOriginal is INBOX uid 42's stored message (UIDVALIDITY 7): CRLF
// lines, 8-bit text, and its own transfer-encoding header.
const attachedOriginal = "From: bob@example.org\r\nTo: alice@example.com\r\nSubject: Re: Lunch / plans\r\n" +
	"Message-Id: <orig-42@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: 8bit\r\n\r\nBis später.\r\n.\r\nA line with a lone dot above.\r\n"

const attachedOriginalFilename = "Re Lunch plans.eml"

// attachOriginalServer is imaptest with the original in INBOX and empty
// Drafts and Sent folders.
func attachOriginalServer(t *testing.T, original string, opts ...imaptest.Option) *imaptest.Server {
	t.Helper()
	opts = append([]imaptest.Option{imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			{UID: 42, Subject: "Re: Lunch / plans", MessageID: "orig-42@example.org", Body: original},
		}},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 2, RealFetch: true, Attributes: []string{`\Drafts`}},
		{Name: "Sent", Delimiter: "/", UIDValidity: 3, RealFetch: true, Attributes: []string{`\Sent`}},
	})}, opts...)
	return imaptest.NewServer(t, opts...)
}

func forwardBody(uid, uidValidity uint32) string {
	return `{"from":"alice@example.com","to":["carol@example.net"],"subject":"Fwd: Re: Lunch / plans","textBody":"See attached.",` +
		`"origin":{"folder":"INBOX","uid":42,"uidValidity":7,"action":"forward"},` +
		`"attachOriginal":{"folder":"INBOX","uid":` + strconv.FormatUint(uint64(uid), 10) + `,"uidValidity":` + strconv.FormatUint(uint64(uidValidity), 10) + `}}`
}

func draftForwardBody(uid, uidValidity uint32) string {
	return `{"subject":"Fwd: Re: Lunch / plans","textBody":"See attached.",` +
		`"attachOriginal":{"folder":"INBOX","uid":` + strconv.FormatUint(uint64(uid), 10) + `,"uidValidity":` + strconv.FormatUint(uint64(uidValidity), 10) + `}}`
}

// rfc822Attachment returns the file name and decoded content of raw's
// message/rfc822 attachment.
func rfc822Attachment(t *testing.T, raw []byte) (string, []byte) {
	t.Helper()
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			t.Fatalf("no message/rfc822 attachment in:\n%.2000s", raw)
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		h, ok := p.Header.(*mail.AttachmentHeader)
		if !ok {
			continue
		}
		if ct, _, _ := h.ContentType(); ct != "message/rfc822" {
			continue
		}
		if enc := h.Get("Content-Transfer-Encoding"); enc != "7bit" && enc != "8bit" {
			t.Errorf("attachment Content-Transfer-Encoding = %q, want 7bit or 8bit", enc)
		}
		name, err := h.Filename()
		if err != nil {
			t.Fatalf("attachment filename: %v", err)
		}
		content, err := io.ReadAll(p.Body)
		if err != nil {
			t.Fatalf("read attachment: %v", err)
		}
		return name, content
	}
}

// captureSMTP is a go-smtp server recording every message's DATA.
type captureSMTP struct {
	addr string

	mu       sync.Mutex
	mails    int
	messages [][]byte
}

func newCaptureSMTP(t *testing.T) *captureSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &captureSMTP{addr: ln.Addr().String()}
	srv := gosmtp.NewServer(captureBackend{c})
	srv.Domain = "localhost"
	srv.ReadTimeout = 10 * time.Second
	srv.WriteTimeout = 10 * time.Second
	srv.MaxMessageBytes = 40 << 20
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Errorf("close SMTP server: %v", err)
		}
		// srv.Close only closes listeners Serve has registered; a test with no
		// SMTP traffic can get here before the goroutine above has run.
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close SMTP listener: %v", err)
		}
		if err := <-done; err != nil && !errors.Is(err, gosmtp.ErrServerClosed) {
			t.Errorf("SMTP server: %v", err)
		}
	})
	return c
}

func (c *captureSMTP) config(t *testing.T) smtp.SMTPConfig {
	host, port, err := net.SplitHostPort(c.addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return smtp.SMTPConfig{AccountID: "acct1", Host: host, Port: n, TLSMode: imap.TLSModeNone}
}

func (c *captureSMTP) snapshot() (mails int, messages [][]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mails, slices.Clone(c.messages)
}

type captureBackend struct{ c *captureSMTP }

func (b captureBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &captureSession{c: b.c}, nil
}

type captureSession struct{ c *captureSMTP }

func (s *captureSession) Mail(string, *gosmtp.MailOptions) error {
	s.c.mu.Lock()
	s.c.mails++
	s.c.mu.Unlock()
	return nil
}

func (s *captureSession) Rcpt(string, *gosmtp.RcptOptions) error { return nil }

func (s *captureSession) Data(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.c.mu.Lock()
	s.c.messages = append(s.c.messages, data)
	s.c.mu.Unlock()
	return nil
}

func (s *captureSession) Reset()        {}
func (s *captureSession) Logout() error { return nil }

// TestSendMessage_AttachOriginal covers forward as attachment on send, through
// imaptest and a real SMTP exchange: the delivered message and its Sent
// copy carry the original byte for byte, and a stale or missing original
// stops the send before any SMTP command.
func TestSendMessage_AttachOriginal(t *testing.T) {
	t.Parallel()
	const send = "/api/v1/accounts/acct1/messages"

	t.Run("delivered and Sent copy carry the original", func(t *testing.T) {
		srv := attachOriginalServer(t, attachedOriginal)
		defer srv.Close()
		resolve, _ := poolResolver(t, srv, pool.Config{})
		mta := newCaptureSMTP(t)
		h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

		rec := doDraftRequest(t, h, http.MethodPost, send, forwardBody(42, 7))
		got := decodeBody(t, rec)
		if rec.Code != http.StatusOK || got["sentCopy"] != "saved" || got["originMarked"] != true {
			t.Fatalf("status %d body %v, want 200 sentCopy=saved originMarked=true", rec.Code, got)
		}

		_, delivered := mta.snapshot()
		if len(delivered) != 1 {
			t.Fatalf("SMTP server got %d messages, want 1", len(delivered))
		}
		name, content := rfc822Attachment(t, delivered[0])
		if name != attachedOriginalFilename || string(content) != attachedOriginal {
			t.Fatalf("delivered attachment %q = %q, want %q = the original", name, content, attachedOriginalFilename)
		}

		sent := srv.MessagesIn("Sent")
		if len(sent) != 1 {
			t.Fatalf("Sent holds %d messages, want 1", len(sent))
		}
		if name, content := rfc822Attachment(t, []byte(sent[0].Body)); name != attachedOriginalFilename || string(content) != attachedOriginal {
			t.Fatalf("Sent copy attachment %q = %q, want the original", name, content)
		}
		if flags := srv.MessagesIn("INBOX")[0].Flags; !slices.Contains(flags, "$Forwarded") {
			t.Fatalf("original flags = %v, want $Forwarded", flags)
		}
	})

	refused := []struct {
		name             string
		uid, uidValidity uint32
		status           int
		code             string
	}{
		{"stale uidValidity", 42, 8, http.StatusConflict, "uid_validity_changed"},
		{"missing uid", 99, 7, http.StatusNotFound, "not_found"},
	}
	for _, tt := range refused {
		t.Run(tt.name+": nothing sent or saved", func(t *testing.T) {
			srv := attachOriginalServer(t, attachedOriginal)
			defer srv.Close()
			resolve, _ := poolResolver(t, srv, pool.Config{})
			mta := newCaptureSMTP(t)
			h := NewSmtpHandlers(&smtp.Client{}, fixedConfigResolver(mta.config(t)), resolve, NewAccountLocks())

			rec := doDraftRequest(t, h, http.MethodPost, send, forwardBody(tt.uid, tt.uidValidity))
			if got := decodeBody(t, rec); rec.Code != tt.status || got["error"] != tt.code {
				t.Fatalf("status %d body %v, want %d %s", rec.Code, got, tt.status, tt.code)
			}
			if mails, _ := mta.snapshot(); mails != 0 {
				t.Fatalf("SMTP server saw %d MAIL commands, want 0", mails)
			}
			if n := len(srv.MessagesIn("Sent")); n != 0 {
				t.Fatalf("Sent holds %d messages, want 0", n)
			}
			if flags := srv.MessagesIn("INBOX")[0].Flags; len(flags) != 0 {
				t.Fatalf("original flags = %v, want none", flags)
			}
		})
	}
}

// TestDrafts_AttachOriginal: a saved draft carries the original, a
// replaced one keeps it, and a stale or missing original saves nothing.
func TestDrafts_AttachOriginal(t *testing.T) {
	t.Parallel()
	srv := attachOriginalServer(t, attachedOriginal)
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	h := NewDraftHandlers(resolve, NewAccountLocks())

	checkDraft := func(t *testing.T, uid uint32) {
		t.Helper()
		drafts := srv.MessagesIn("Drafts")
		if len(drafts) != 1 || drafts[0].UID != uid {
			t.Fatalf("Drafts holds %d messages, want only uid %d", len(drafts), uid)
		}
		if name, content := rfc822Attachment(t, []byte(drafts[0].Body)); name != attachedOriginalFilename || string(content) != attachedOriginal {
			t.Fatalf("draft attachment %q = %q, want the original", name, content)
		}
	}

	rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/drafts", draftForwardBody(42, 7))
	got := decodeBody(t, rec)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST status %d body %v, want 201", rec.Code, got)
	}
	first := uint32(got["uid"].(float64))
	checkDraft(t, first)

	put := "/api/v1/accounts/acct1/drafts/" + strconv.FormatUint(uint64(first), 10)
	rec = doDraftRequest(t, h, http.MethodPut, put, draftForwardBody(42, 7))
	got = decodeBody(t, rec)
	if rec.Code != http.StatusOK || got["previousRemoved"] != true {
		t.Fatalf("PUT status %d body %v, want 200 previousRemoved=true", rec.Code, got)
	}
	second := uint32(got["uid"].(float64))
	checkDraft(t, second)

	for _, tt := range []struct {
		name             string
		method, path     string
		uid, uidValidity uint32
		status           int
		code             string
	}{
		{"POST stale uidValidity", http.MethodPost, "/api/v1/accounts/acct1/drafts", 42, 8, http.StatusConflict, "uid_validity_changed"},
		{"POST missing uid", http.MethodPost, "/api/v1/accounts/acct1/drafts", 99, 7, http.StatusNotFound, "not_found"},
		{"PUT stale uidValidity", http.MethodPut, "/api/v1/accounts/acct1/drafts/" + strconv.FormatUint(uint64(second), 10), 42, 8, http.StatusConflict, "uid_validity_changed"},
		{"PUT missing uid", http.MethodPut, "/api/v1/accounts/acct1/drafts/" + strconv.FormatUint(uint64(second), 10), 99, 7, http.StatusNotFound, "not_found"},
	} {
		t.Run(tt.name+": nothing saved", func(t *testing.T) {
			rec := doDraftRequest(t, h, tt.method, tt.path, draftForwardBody(tt.uid, tt.uidValidity))
			if got := decodeBody(t, rec); rec.Code != tt.status || got["error"] != tt.code {
				t.Fatalf("status %d body %v, want %d %s", rec.Code, got, tt.status, tt.code)
			}
			checkDraft(t, second)
		})
	}
}

// TestAttachOriginal_Invalid: attachOriginal is validated like origin, on
// send and drafts, before any IMAP or SMTP work.
func TestAttachOriginal_Invalid(t *testing.T) {
	t.Parallel()
	invalid := []struct{ name, ref string }{
		{"missing folder", `{"uid":42,"uidValidity":7}`},
		{"empty folder", `{"folder":"","uid":42,"uidValidity":7}`},
		{"zero uid", `{"folder":"INBOX","uid":0,"uidValidity":7}`},
		{"negative uid", `{"folder":"INBOX","uid":-1,"uidValidity":7}`},
		{"zero uidValidity", `{"folder":"INBOX","uid":42,"uidValidity":0}`},
		{"not an object", `"INBOX/42"`},
	}
	routes := []struct {
		method, path string
		handler      http.Handler
	}{
		// Neither fake answers anything: any call panics.
		{http.MethodPost, "/api/v1/accounts/acct1/messages", sendHandler(&fakeSender{}, fixedImapResolver(&fakeEngine{}))},
		{http.MethodPost, "/api/v1/accounts/acct1/drafts", NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())},
		{http.MethodPut, "/api/v1/accounts/acct1/drafts/812", NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks())},
	}
	for _, route := range routes {
		for _, tt := range invalid {
			t.Run(route.method+" "+route.path+": "+tt.name, func(t *testing.T) {
				body := `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"x","attachOriginal":` + tt.ref + `}`
				rec := doDraftRequest(t, route.handler, route.method, route.path, body)
				if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" {
					t.Fatalf("status %d body %v, want 400 invalid_request", rec.Code, got)
				}
			})
		}
	}
}

// TestSendMessage_AttachOriginalStreams: a 5 MiB original reaches the
// compose as a live IMAP stream, not a copy the handler read first. The
// server holds the literal at its halfway point; the sender must get over
// a megabyte of it before the server sends the rest. The composed message
// is then the one whole copy (smtp TestComposeStored_RawAttachmentWritesThrough
// shows compose adds none).
func TestSendMessage_AttachOriginalStreams(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(18, 2026))
	var b strings.Builder
	b.WriteString("From: bob@example.org\r\nSubject: Re: Lunch / plans\r\nContent-Type: text/plain\r\n\r\n")
	for b.Len() < 5<<20 {
		for range 76 {
			b.WriteByte(byte('a' + rng.UintN(26)))
		}
		b.WriteString("\r\n")
	}
	original := b.String()

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	srv := attachOriginalServer(t, original, imaptest.WithSectionPause(release))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})

	const before = 1 << 20
	var readEarly int
	var got []byte
	sender := &fakeSender{SendFunc: func(_ smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
		att := msg.Attachments[len(msg.Attachments)-1]
		if att.MIMEType != "message/rfc822" || !att.Raw || att.Filename != attachedOriginalFilename {
			t.Errorf("attachment = %q %q raw=%v, want message/rfc822 %q raw", att.Filename, att.MIMEType, att.Raw, attachedOriginalFilename)
		}
		buf := make([]byte, 32<<10)
		early := make(chan error, 1)
		go func() {
			for len(got) < before {
				n, err := att.Content.Read(buf)
				got = append(got, buf[:n]...)
				if err != nil {
					early <- err
					return
				}
			}
			early <- nil
		}()
		select {
		case err := <-early:
			if err != nil {
				return smtp.SendResult{}, err
			}
		case <-time.After(10 * time.Second):
			srv.Close() // ends the blocked read
			<-early
			return smtp.SendResult{}, errors.New("no bytes of the original while the server held its second half")
		}
		readEarly = len(got)
		releaseAll()
		rest, err := io.ReadAll(att.Content)
		if err != nil {
			return smtp.SendResult{}, err
		}
		got = append(got, rest...)
		return smtp.SendResult{Accepted: msg.To, Rejected: map[string]string{}, MessageID: msg.MessageID}, nil
	}}
	h := NewSmtpHandlers(sender, fixedConfigResolver(testAccountSMTPConfig), resolve, NewAccountLocks())

	rec := doDraftRequest(t, h, http.MethodPost, "/api/v1/accounts/acct1/messages", forwardBody(42, 7))
	if body := decodeBody(t, rec); rec.Code != http.StatusOK || body["sentCopy"] != "saved" {
		t.Fatalf("status %d body %v, want 200 sentCopy=saved", rec.Code, body)
	}
	if readEarly >= len(original) {
		t.Fatalf("read %d bytes before the server sent the second half; the test proves nothing", readEarly)
	}
	if string(got) != original {
		t.Fatalf("streamed original is %d bytes, differs from the %d-byte original", len(got), len(original))
	}
	sent := srv.MessagesIn("Sent")
	if len(sent) != 1 {
		t.Fatalf("Sent holds %d messages, want 1", len(sent))
	}
	if _, content := rfc822Attachment(t, []byte(sent[0].Body)); string(content) != original {
		t.Fatal("Sent copy's attachment differs from the 5 MiB original")
	}
}

// TestOriginalFilename is the file name sanitisation table.
func TestOriginalFilename(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 150)
	tests := []struct{ subject, want string }{
		{"Lunch", "Lunch.eml"},
		{"Re: Lunch", "Re Lunch.eml"},
		{"Fwd: Re: Lunch / plans", "Fwd Re Lunch plans.eml"},
		{`a\b:c*d?e"f<g>h|i/j`, "abcdefghij.eml"},
		{"Line one\r\n line two", "Line one line two.eml"},
		{"tab\there\x00and\x1bcontrol", "tab hereandcontrol.eml"},
		{"spaces    collapse", "spaces collapse.eml"},
		{"  ..hidden.  ", "hidden.eml"},
		{"invoice‮txt.exe", "invoicetxt.exe.eml"},
		{"Grüße aus Köln", "Grüße aus Köln.eml"},
		{"", "message.eml"},
		{"   ", "message.eml"},
		{`:/\*?`, "message.eml"},
		{long, strings.Repeat("a", maxOriginalFilenameRunes) + ".eml"},
		{strings.Repeat("ä", 120), strings.Repeat("ä", maxOriginalFilenameRunes) + ".eml"},
		{strings.Repeat("b", 99) + " c", strings.Repeat("b", 99) + ".eml"},
	}
	for _, tt := range tests {
		if got := originalFilename(tt.subject); got != tt.want {
			t.Errorf("originalFilename(%q) = %q, want %q", tt.subject, got, tt.want)
		}
	}
}
