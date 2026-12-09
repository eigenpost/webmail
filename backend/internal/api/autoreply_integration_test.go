//go:build integration

package api

// Integration tests for the auto-reply against the ManageSieve servers of
// backend/compose.test.yaml, Dovecot with Pigeonhole and mox: that the scripts
// Eigenpost writes compile on a real server, that the block stays with the active
// script through the script routes, and that a real vacation answers once per
// interval. On Dovecot they use their own user, EIGENPOST_TEST_AUTOREPLY_USER,
// since internal/sieve's integration test changes the active script of the
// shared one at the same time; mox's one mailbox is held by one test at a
// time. Each server's cases skip without its settings, like the other
// integration suites.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

const autoReplyTestAddress = "alice@example.com"

// sieveServer is a ManageSieve server the tests run against: how to reach it,
// how mail reaches its mailbox, and where the mailbox's replies can be read.
type sieveServer struct {
	cfg sieve.SieveConfig
	// address is the mailbox's own address.
	address string
	// senderDomain is the domain test mail comes from, one the server accepts
	// mail from.
	senderDomain string
	// deliver hands one message to the mailbox and returns once the server's
	// Sieve has run on it; nil when the test network can't deliver to it.
	deliver func(t *testing.T, sender, subject, extraHeaders string)
	// replies returns what the mailbox sent to address; nil when the test
	// network can't see it.
	replies func(t *testing.T, address string) []mailpitReply
	// folder returns the subjects of the messages in a folder of the mailbox,
	// and whether the folder exists; nil when its IMAP isn't reachable.
	folder func(t *testing.T, name string) ([]string, bool)
}

// forEachSieveServer runs test once per ManageSieve server, each a subtest
// that skips without that server's settings.
func forEachSieveServer(t *testing.T, test func(t *testing.T, s sieveServer)) {
	t.Run("dovecot", func(t *testing.T) { test(t, dovecotServer(t)) })
	t.Run("mox", func(t *testing.T) { test(t, moxServer(t)) })
}

// dovecotServer is Dovecot with Pigeonhole: mail arrives over its LMTP and
// replies go out to Mailpit. It has no IMAP here.
func dovecotServer(t *testing.T) sieveServer {
	t.Helper()
	host := os.Getenv("EIGENPOST_TEST_SIEVE_HOST")
	portStr := os.Getenv("EIGENPOST_TEST_SIEVE_PORT")
	user := os.Getenv("EIGENPOST_TEST_AUTOREPLY_USER")
	pass := os.Getenv("EIGENPOST_TEST_SIEVE_PASS")
	if host == "" || portStr == "" || user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_SIEVE_HOST/_PORT/_PASS and EIGENPOST_TEST_AUTOREPLY_USER to run against Dovecot (backend/compose.test.yaml)")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid EIGENPOST_TEST_SIEVE_PORT %q: %v", portStr, err)
	}
	s := sieveServer{
		cfg:          sieve.SieveConfig{AccountID: "integration-auto-reply", Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: user, Secret: pass},
		address:      autoReplyTestAddress,
		senderDomain: "example.com",
	}
	lmtpPort := os.Getenv("EIGENPOST_TEST_LMTP_PORT")
	smtpHost := os.Getenv("EIGENPOST_TEST_SMTP_HOST")
	apiPort := os.Getenv("EIGENPOST_TEST_SMTP_API_PORT")
	if lmtpPort != "" && smtpHost != "" && apiPort != "" {
		apiBase := "http://" + net.JoinHostPort(smtpHost, apiPort)
		s.deliver = func(t *testing.T, sender, subject, extraHeaders string) {
			t.Helper()
			deliver(t, host, lmtpPort, true, sender, s.address, subject, extraHeaders)
		}
		s.replies = func(t *testing.T, address string) []mailpitReply {
			t.Helper()
			return mailpitRepliesTo(t, apiBase, address)
		}
	}
	return s
}

// moxServer is the test network's mox, held by this test alone until it ends:
// mail arrives over its SMTP, and its local mode delivers what it sends back to
// its own mailbox, where IMAP reads the replies.
func moxServer(t *testing.T) sieveServer {
	t.Helper()
	sievePort, smtpPort := os.Getenv("EIGENPOST_TEST_MOX_SIEVE_PORT"), os.Getenv("EIGENPOST_TEST_MOX_SMTP_PORT")
	user, pass := os.Getenv("EIGENPOST_TEST_MOX_USER"), os.Getenv("EIGENPOST_TEST_MOX_PASS")
	if sievePort == "" || smtpPort == "" || user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_MOX_SIEVE_PORT, _SMTP_PORT, _USER and _PASS to run against mox (backend/compose.test.yaml)")
	}
	live := moxtest.Real(t)
	port, err := strconv.Atoi(sievePort)
	if err != nil {
		t.Fatalf("invalid EIGENPOST_TEST_MOX_SIEVE_PORT %q: %v", sievePort, err)
	}
	m := &moxMailbox{live: live, user: user, pass: pass}
	m.session(t)
	s := sieveServer{
		cfg:     sieve.SieveConfig{AccountID: "integration-auto-reply-mox", Host: live.Host, Port: port, TLSMode: imap.TLSModeStartTLS, Username: user, Secret: pass},
		address: user,
		// mox's local mode resolves no DNS, so it takes mail only from its own
		// domain; other local parts there aren't the mailbox's own.
		senderDomain: "localhost",
		folder:       m.folder,
	}
	s.deliver = func(t *testing.T, sender, subject, extraHeaders string) {
		t.Helper()
		// Plain SMTP on purpose: this is mail arriving as from the internet,
		// not a connection of the webmail's own.
		deliver(t, live.Host, smtpPort, false, sender, s.address, subject, extraHeaders)
	}
	s.replies = m.repliesTo
	return s
}

// sieveRoutes serves the auto-reply and script routes over a real ManageSieve
// connection, for one signed-in user.
type sieveRoutes struct {
	server    sieveServer
	cfg       sieve.SieveConfig
	client    *sieve.Client
	autoReply http.Handler
	scripts   http.Handler
	filters   http.Handler
}

func newSieveRoutes(t *testing.T, s sieveServer) *sieveRoutes {
	t.Helper()
	client := &sieve.Client{}
	resolve := fixedSieveConfigResolver(s.cfg)
	r := &sieveRoutes{
		server:    s,
		cfg:       s.cfg,
		client:    client,
		autoReply: NewAutoReplyHandlers(client, resolve, fakeUserReader{}),
		scripts:   NewSieveHandlers(client, resolve),
		// No rule here deletes, so the filters never look for Trash over IMAP.
		filters: NewFiltersHandlers(client, resolve, nil),
	}
	r.clear(t)
	t.Cleanup(func() { r.clear(t) })
	return r
}

// clear leaves the user with no scripts.
func (r *sieveRoutes) clear(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.client.SetActive(ctx, r.cfg, ""); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	scripts, err := r.client.ListScripts(ctx, r.cfg)
	if err != nil {
		t.Fatalf("ListScripts: %v", err)
	}
	for _, s := range scripts {
		if err := r.client.DeleteScript(ctx, r.cfg, s.Name); err != nil {
			t.Fatalf("DeleteScript(%s): %v", s.Name, err)
		}
	}
}

func (r *sieveRoutes) do(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx = withAccountContext(withUserContext(ctx, auth.User{ID: "user1"}), auth.MailAccount{ID: "acct1", IMAPUsername: r.server.address})
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// saveAutoReply is PUT .../auto-reply, which must answer 200.
func (r *sieveRoutes) saveAutoReply(t *testing.T, a sieve.AutoReply) map[string]any {
	t.Helper()
	body, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	rec := r.do(t, r.autoReply, http.MethodPut, autoReplyPath, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT auto-reply: status %d, body %s", rec.Code, rec.Body.String())
	}
	return decodeBody(t, rec)
}

func (r *sieveRoutes) readAutoReply(t *testing.T) map[string]any {
	t.Helper()
	rec := r.do(t, r.autoReply, http.MethodGet, autoReplyPath, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET auto-reply: status %d, body %s", rec.Code, rec.Body.String())
	}
	return decodeBody(t, rec)
}

// stored is the script as the server holds it, block and all.
func (r *sieveRoutes) stored(t *testing.T, name string) sieve.SieveScript {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	script, err := r.client.GetScript(ctx, r.cfg, name)
	if err != nil {
		t.Fatalf("GetScript(%s): %v", name, err)
	}
	return script
}

// TestAutoReply_Integration_ScriptRoutes keeps the block through the script
// routes (docs/api/filters-and-auto-reply.md#test-vectors-script-routes), on a server that compiles
// every script it is given.
func TestAutoReply_Integration_ScriptRoutes(t *testing.T) {
	forEachSieveServer(t, testAutoReplyScriptRoutes)
}

func testAutoReplyScriptRoutes(t *testing.T, s sieveServer) {
	r := newSieveRoutes(t, s)
	const mine = "require [\"fileinto\"];\r\nif header :contains \"subject\" \"x\" { fileinto \"X\"; }\r\n"
	const other = "require [\"imap4flags\"];\r\nkeep;\r\n"

	for name, content := range map[string]string{"mine": mine, "other": other} {
		if rec := r.do(t, r.scripts, http.MethodPut, scriptsPath+name, content); rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s: status %d, body %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := r.do(t, r.scripts, http.MethodPost, scriptsPath+"mine/activate", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("activate mine: status %d, body %s", rec.Code, rec.Body.String())
	}

	a := sieve.AutoReply{On: true, Subject: "Away", Body: "He said \"hi\"\\ ok\r\nBack on the 13th.", Start: "2026-01-01", End: "2099-12-31", Days: 7}
	saved := r.saveAutoReply(t, a)
	if saved["on"] != true || saved["subject"] != "Away" || saved["body"] != a.Body || saved["start"] != a.Start || saved["end"] != a.End || saved["dates"] != true {
		t.Fatalf("PUT read back %v", saved)
	}
	assertBlock := func(t *testing.T, name, without string) {
		t.Helper()
		script := r.stored(t, name)
		got, ok := sieve.ParseAutoReply(script.Content)
		if !ok || got != a {
			t.Fatalf("script %s holds %+v, %v; want %+v:\n%s", name, got, ok, a, script.Content)
		}
		if rest := sieve.RemoveAutoReply(script.Content); rest != without {
			t.Fatalf("script %s without its block =\n%q\nwant\n%q", name, rest, without)
		}
	}
	assertBlock(t, "mine", mine)

	t.Run("GET hides the block", func(t *testing.T) {
		rec := r.do(t, r.scripts, http.MethodGet, scriptsPath+"mine", "")
		var got scriptResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
		if rec.Code != http.StatusOK || got.Content != mine || !got.Active {
			t.Fatalf("status %d, got %+v", rec.Code, got)
		}
	})

	const edited = "require [\"fileinto\"];\r\nif header :contains \"subject\" \"y\" { fileinto \"Y\"; }\r\n"
	t.Run("PUT on the active script keeps the block", func(t *testing.T) {
		if rec := r.do(t, r.scripts, http.MethodPut, scriptsPath+"mine", edited); rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		assertBlock(t, "mine", edited)
		if got := r.readAutoReply(t); got["on"] != true || got["subject"] != "Away" {
			t.Fatalf("GET auto-reply = %v, want still on", got)
		}
	})

	t.Run("a script the server refuses leaves the old one", func(t *testing.T) {
		rec := r.do(t, r.scripts, http.MethodPut, scriptsPath+"mine", "this is not sieve;\r\n")
		if rec.Code != http.StatusUnprocessableEntity || decodeBody(t, rec)["error"] != "script_rejected" {
			t.Fatalf("status %d, body %s, want 422 script_rejected", rec.Code, rec.Body.String())
		}
		assertBlock(t, "mine", edited)
	})

	t.Run("activate moves the block", func(t *testing.T) {
		if rec := r.do(t, r.scripts, http.MethodPost, scriptsPath+"other/activate", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		assertBlock(t, "other", other)
		if !r.stored(t, "other").Active {
			t.Fatal("other is not active")
		}
		if old := r.stored(t, "mine"); old.Content != edited {
			t.Fatalf("old script =\n%q\nwant\n%q", old.Content, edited)
		}
		if got := r.readAutoReply(t); got["on"] != true {
			t.Fatalf("GET auto-reply = %v, want still on", got)
		}
	})

	t.Run("off keeps the text and compiles", func(t *testing.T) {
		off := a
		off.On = false
		got := r.saveAutoReply(t, off)
		if got["on"] != false || got["subject"] != "Away" || got["body"] != a.Body {
			t.Fatalf("read back %v", got)
		}
		if !strings.Contains(r.stored(t, "other").Content, "if false {") {
			t.Fatalf("script:\n%s", r.stored(t, "other").Content)
		}
		r.saveAutoReply(t, a)
	})

	t.Run("deactivating reads as off", func(t *testing.T) {
		if rec := r.do(t, r.scripts, http.MethodPost, scriptsPath+deactivateAllName+"/activate", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		if got := r.readAutoReply(t); got["on"] != false || got["subject"] != "" {
			t.Fatalf("GET auto-reply = %v, want off", got)
		}
	})

	t.Run("with no active script a save creates and activates imapio", func(t *testing.T) {
		r.saveAutoReply(t, a)
		script := r.stored(t, sieve.AutoReplyScriptName)
		if !script.Active {
			t.Fatal("imapio is not active")
		}
		if got, ok := sieve.ParseAutoReply(script.Content); !ok || got != a {
			t.Fatalf("imapio holds %+v, %v", got, ok)
		}
		if rest := sieve.RemoveAutoReply(script.Content); rest != "" {
			t.Fatalf("imapio holds more than the block: %q", rest)
		}
	})
}

// deliver hands one message from sender to recipient over LMTP or SMTP. The
// answer to DATA comes after the server's Sieve has run, and with it any reply
// has been handed on.
func deliver(t *testing.T, host, port string, lmtp bool, sender, recipient, subject, extraHeaders string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		t.Fatalf("dial %s:%s: %v", host, port, err)
	}
	var c *gosmtp.Client
	if lmtp {
		c = gosmtp.NewClientLMTP(conn)
	} else {
		c = gosmtp.NewClient(conn)
	}
	defer func() {
		// QUIT has already closed it on the way out of a normal delivery.
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Logf("close: %v", err)
		}
	}()
	if err := c.Hello("tests.example.com"); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := c.Mail(sender, nil); err != nil {
		t.Fatalf("MAIL FROM: %v", err)
	}
	if err := c.Rcpt(recipient, nil); err != nil {
		t.Fatalf("RCPT TO: %v", err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatalf("DATA: %v", err)
	}
	message := fmt.Sprintf("From: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMessage-ID: <%d@example.com>\r\nDate: %s\r\n%s\r\nHello.\r\n",
		sender, recipient, subject, time.Now().UnixNano(), time.Now().UTC().Format(time.RFC1123Z), extraHeaders)
	if _, err := io.WriteString(w, message); err != nil {
		t.Fatalf("write message: %v", err)
	}
	if lmtp {
		_, err = w.CloseWithLMTPResponse()
	} else {
		err = w.Close()
	}
	if err != nil {
		t.Fatalf("end of DATA: %v", err)
	}
	if err := c.Quit(); err != nil {
		t.Logf("QUIT: %v", err)
	}
}

// mailpitReply is the part of a Mailpit message these tests read.
type mailpitReply struct {
	Subject string
	From    struct{ Address string }
	To      []struct{ Address string }
}

// mailpitRepliesTo is what Mailpit caught for address.
func mailpitRepliesTo(t *testing.T, apiBase, address string) []mailpitReply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/api/v1/messages?limit=1000", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Mailpit: %v", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Logf("close Mailpit response: %v", err)
		}
	}()
	var list struct {
		Messages []mailpitReply `json:"messages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode Mailpit list: %v", err)
	}
	var out []mailpitReply
	for _, m := range list.Messages {
		for _, to := range m.To {
			if strings.EqualFold(to.Address, address) {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

// waitForReply waits for a reply to address: the mark that everything
// delivered earlier has been answered, or never will be.
func waitForReply(t *testing.T, s sieveServer, address string) []mailpitReply {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := s.replies(t, address)
		if len(got) > 0 {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("no reply to %s within 20 s", address)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestAutoReply_Integration_AnswersOncePerInterval delivers real mail, so the
// server's Sieve runs the block Eigenpost wrote: one sender gets one reply
// however much they send, and each case that must not answer is checked
// against a later delivery that must.
func TestAutoReply_Integration_AnswersOncePerInterval(t *testing.T) {
	forEachSieveServer(t, testAutoReplyAnswersOncePerInterval)
}

func testAutoReplyAnswersOncePerInterval(t *testing.T, s sieveServer) {
	if s.deliver == nil || s.replies == nil {
		t.Skip("set EIGENPOST_TEST_LMTP_PORT, EIGENPOST_TEST_SMTP_HOST and EIGENPOST_TEST_SMTP_API_PORT (backend/compose.test.yaml)")
	}
	r := newSieveRoutes(t, s)
	run := time.Now().UnixNano()
	// The run comes first: mox's local mode refuses mail to a local part
	// ending in a number from 400 to 600.
	bob := func(who string) string { return fmt.Sprintf("bob-%d-%s@%s", run, who, s.senderDomain) }
	today := time.Now().UTC()
	on := sieve.AutoReply{
		On:      true,
		Subject: "Away " + strconv.FormatInt(run, 10),
		Body:    "Back on the 13th.",
		Start:   today.AddDate(0, 0, -1).Format(time.DateOnly),
		End:     today.AddDate(0, 0, 1).Format(time.DateOnly),
		Days:    1,
	}
	r.saveAutoReply(t, on)

	t.Run("one sender, two messages, one reply", func(t *testing.T) {
		s.deliver(t, bob("once"), "first", "")
		waitForReply(t, s, bob("once"))
		s.deliver(t, bob("once"), "second", "")

		// Another sender's reply comes after the second was handled.
		s.deliver(t, bob("mark-once"), "mark", "")
		waitForReply(t, s, bob("mark-once"))

		got := s.replies(t, bob("once"))
		if len(got) != 1 {
			t.Fatalf("%d replies to %s, want one: %+v", len(got), bob("once"), got)
		}
		if got[0].Subject != on.Subject || !strings.EqualFold(got[0].From.Address, s.address) {
			t.Fatalf("reply = %+v, want subject %q from %s", got[0], on.Subject, s.address)
		}
	})

	t.Run("automatic mail gets no reply", func(t *testing.T) {
		guards := map[string]string{
			"list":      "List-Id: <news.example.com>\r\n",
			"bulk":      "Precedence: bulk\r\n",
			"junk":      "Precedence: junk\r\n",
			"listprec":  "Precedence: list\r\n",
			"submitted": "Auto-Submitted: auto-generated\r\n",
		}
		for who, header := range guards {
			s.deliver(t, bob(who), "automatic", header)
		}
		s.deliver(t, bob("mark-guards"), "mark", "")
		waitForReply(t, s, bob("mark-guards"))
		for who := range guards {
			if got := s.replies(t, bob(who)); len(got) != 0 {
				t.Errorf("%s: %d replies, want none", who, len(got))
			}
		}
	})

	t.Run("off, or outside its dates, gets no reply", func(t *testing.T) {
		off := on
		off.On = false
		r.saveAutoReply(t, off)
		s.deliver(t, bob("off"), "off", "")

		ended := on
		ended.Start, ended.End = "", today.AddDate(0, 0, -1).Format(time.DateOnly)
		r.saveAutoReply(t, ended)
		s.deliver(t, bob("ended"), "ended", "")

		later := on
		later.Start, later.End = today.AddDate(0, 0, 2).Format(time.DateOnly), ""
		r.saveAutoReply(t, later)
		s.deliver(t, bob("later"), "later", "")

		r.saveAutoReply(t, on)
		s.deliver(t, bob("mark-off"), "mark", "")
		waitForReply(t, s, bob("mark-off"))
		for _, who := range []string{"off", "ended", "later"} {
			if got := s.replies(t, bob(who)); len(got) != 0 {
				t.Errorf("%s: %d replies, want none", who, len(got))
			}
		}
	})
}

// TestFilters_Integration_FilesAtDelivery saves rules through the filters
// routes and delivers real mail: a matching message is filed where the rule
// says, never reaching the inbox, and the rest arrives in the inbox. It
// needs the mailbox's folders, so it runs where IMAP is reachable.
func TestFilters_Integration_FilesAtDelivery(t *testing.T) {
	forEachSieveServer(t, func(t *testing.T, s sieveServer) {
		if s.deliver == nil || s.folder == nil {
			t.Skip("no IMAP to this server's mailbox in the test network")
		}
		r := newSieveRoutes(t, s)
		run := strconv.FormatInt(time.Now().UnixNano(), 10)
		folder := "Shop" + run
		rules := fmt.Sprintf(`{"rules":[{"id":"r1","name":"Shop","on":true,"match":"all",`+
			`"conditions":[{"field":"subject","op":"contains","value":"sale %s"}],`+
			`"actions":[{"type":"read"},{"type":"move","folder":%q}]}]}`, run, folder)
		rec := r.do(t, r.filters, http.MethodPut, "/api/v1/accounts/acct1/filters", rules)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT filters: status %d, body %s", rec.Code, rec.Body.String())
		}
		if decodeBody(t, rec)["active"] != true {
			rec = r.do(t, r.filters, http.MethodPost, "/api/v1/accounts/acct1/filters/activate", "")
			if rec.Code != http.StatusOK || decodeBody(t, rec)["active"] != true {
				t.Fatalf("activate filters: status %d, body %s", rec.Code, rec.Body.String())
			}
		}

		filtered, plain := "The sale "+run+" starts", "Hello "+run
		s.deliver(t, "shop-"+run+"x@"+s.senderDomain, filtered, "")
		s.deliver(t, "bob-"+run+"x@"+s.senderDomain, plain, "")

		got, ok := s.folder(t, folder)
		if !ok || !slices.Contains(got, filtered) || slices.Contains(got, plain) {
			t.Errorf("%s holds %q (exists %v), want only %q", folder, got, ok, filtered)
		}
		inbox, _ := s.folder(t, "INBOX")
		if slices.Contains(inbox, filtered) || !slices.Contains(inbox, plain) {
			t.Errorf("INBOX holds the filtered message or lacks the other: %q", inbox)
		}
	})
}

// moxMailbox reads the test network's mox mailbox over one IMAP connection,
// since mox limits how often one address may connect.
type moxMailbox struct {
	live       *moxtest.Mox
	user, pass string
	client     *imapclient.Client
	// selected is the folder the connection has selected.
	selected string
}

// session is the signed-in IMAP connection, opened at the first call and
// closed when the test ends.
func (m *moxMailbox) session(t *testing.T) *imapclient.Client {
	t.Helper()
	if m.client != nil {
		return m.client
	}
	c, err := m.live.DialIMAP()
	if err != nil {
		t.Fatalf("dial IMAP: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("close IMAP: %v", err)
		}
	})
	if err := c.Login(m.user, m.pass).Wait(); err != nil {
		t.Fatalf("IMAP login: %v", err)
	}
	m.client = c
	return c
}

// envelopes returns the envelope of every message in folder matching
// criteria, and false when the folder doesn't exist.
func (m *moxMailbox) envelopes(t *testing.T, folder string, criteria *goimap.SearchCriteria) ([]*goimap.Envelope, bool) {
	t.Helper()
	c := m.session(t)
	// NOOP takes in what arrived since the last command. mox (v0.0.15) still
	// applies a new message it announced before a SELECT after that SELECT has
	// listed it, and drops the connection over the duplicate, so a folder is
	// selected once and only read again after NOOP.
	if err := c.Noop().Wait(); err != nil {
		t.Fatalf("IMAP NOOP: %v", err)
	}
	if m.selected != folder {
		m.selected = ""
		if _, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return nil, false
		}
		m.selected = folder
	}
	data, err := c.UIDSearch(criteria, nil).Wait()
	if err != nil {
		t.Fatalf("IMAP search in %s: %v", folder, err)
	}
	uids := data.AllUIDs()
	if len(uids) == 0 {
		return nil, true
	}
	msgs, err := c.Fetch(goimap.UIDSetNum(uids...), &goimap.FetchOptions{Envelope: true}).Collect()
	if err != nil {
		t.Fatalf("IMAP fetch in %s: %v", folder, err)
	}
	out := make([]*goimap.Envelope, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Envelope != nil {
			out = append(out, msg.Envelope)
		}
	}
	return out, true
}

// repliesTo is what the mailbox sent to address: mox's local mode delivers
// its outgoing mail back to the mailbox's inbox.
func (m *moxMailbox) repliesTo(t *testing.T, address string) []mailpitReply {
	t.Helper()
	envs, _ := m.envelopes(t, "INBOX", &goimap.SearchCriteria{Header: []goimap.SearchCriteriaHeaderField{{Key: "To", Value: address}}})
	var out []mailpitReply
	for _, e := range envs {
		var r mailpitReply
		r.Subject = e.Subject
		if len(e.From) > 0 {
			r.From.Address = e.From[0].Addr()
		}
		for _, to := range e.To {
			r.To = append(r.To, struct{ Address string }{to.Addr()})
		}
		out = append(out, r)
	}
	return out
}

// folder returns the subjects of the messages in name.
func (m *moxMailbox) folder(t *testing.T, name string) ([]string, bool) {
	t.Helper()
	envs, ok := m.envelopes(t, name, &goimap.SearchCriteria{})
	subjects := make([]string, 0, len(envs))
	for _, e := range envs {
		subjects = append(subjects, e.Subject)
	}
	return subjects, ok
}
