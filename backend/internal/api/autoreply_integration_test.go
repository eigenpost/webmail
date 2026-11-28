//go:build integration

package api

// Integration tests for the auto-reply against Dovecot and Pigeonhole
// (backend/compose.test.yaml): that the scripts Imapio writes compile on a
// real server, that the block stays with the active script through the script
// routes, and that a real vacation answers once per interval. They use their
// own Dovecot user, IMAPIO_TEST_AUTOREPLY_USER, since internal/sieve's
// integration test changes the active script of the shared one at the same
// time. They skip without those settings, like the other integration suites.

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
	"strconv"
	"strings"
	"testing"
	"time"

	gosmtp "github.com/emersion/go-smtp"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/sieve"
)

const autoReplyTestAddress = "alice@example.com"

// sieveRoutes serves the auto-reply and script routes over a real ManageSieve
// connection, for one signed-in user.
type sieveRoutes struct {
	cfg       sieve.SieveConfig
	client    *sieve.Client
	autoReply http.Handler
	scripts   http.Handler
}

func newSieveRoutes(t *testing.T) *sieveRoutes {
	t.Helper()
	host := os.Getenv("IMAPIO_TEST_SIEVE_HOST")
	portStr := os.Getenv("IMAPIO_TEST_SIEVE_PORT")
	user := os.Getenv("IMAPIO_TEST_AUTOREPLY_USER")
	pass := os.Getenv("IMAPIO_TEST_SIEVE_PASS")
	if host == "" || portStr == "" || user == "" || pass == "" {
		t.Skip("set IMAPIO_TEST_SIEVE_HOST/_PORT/_PASS and IMAPIO_TEST_AUTOREPLY_USER to run against Dovecot (backend/compose.test.yaml)")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid IMAPIO_TEST_SIEVE_PORT %q: %v", portStr, err)
	}
	cfg := sieve.SieveConfig{AccountID: "integration-auto-reply", Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: user, Secret: pass}
	client := &sieve.Client{}
	resolve := fixedSieveConfigResolver(cfg)
	r := &sieveRoutes{
		cfg:       cfg,
		client:    client,
		autoReply: NewAutoReplyHandlers(client, resolve, fakeUserReader{}),
		scripts:   NewSieveHandlers(client, resolve),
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
	ctx = withAccountContext(withUserContext(ctx, auth.User{ID: "user1"}), auth.MailAccount{ID: "acct1", IMAPUsername: autoReplyTestAddress})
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
	r := newSieveRoutes(t)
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

// deliver hands one message from sender to the auto-reply user over LMTP.
// The answer to DATA comes after Sieve has run, and with it any reply has been
// handed to Mailpit.
func deliver(t *testing.T, host, port, sender, subject, extraHeaders string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		t.Fatalf("dial LMTP: %v", err)
	}
	c := gosmtp.NewClientLMTP(conn)
	defer func() {
		// QUIT has already closed it on the way out of a normal delivery.
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Logf("close LMTP: %v", err)
		}
	}()
	if err := c.Hello("tests.example.com"); err != nil {
		t.Fatalf("LHLO: %v", err)
	}
	if err := c.Mail(sender, nil); err != nil {
		t.Fatalf("MAIL FROM: %v", err)
	}
	if err := c.Rcpt(autoReplyTestAddress, nil); err != nil {
		t.Fatalf("RCPT TO: %v", err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatalf("DATA: %v", err)
	}
	message := fmt.Sprintf("From: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMessage-ID: <%d@example.com>\r\nDate: %s\r\n%s\r\nHello.\r\n",
		sender, autoReplyTestAddress, subject, time.Now().UnixNano(), time.Now().UTC().Format(time.RFC1123Z), extraHeaders)
	if _, err := io.WriteString(w, message); err != nil {
		t.Fatalf("write message: %v", err)
	}
	if _, err := w.CloseWithLMTPResponse(); err != nil {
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

// repliesTo is what Mailpit caught for address.
func repliesTo(t *testing.T, apiBase, address string) []mailpitReply {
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

// waitForReply waits for Mailpit to hold a reply to address: the mark that
// everything delivered earlier has been answered, or never will be.
func waitForReply(t *testing.T, apiBase, address string) []mailpitReply {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := repliesTo(t, apiBase, address)
		if len(got) > 0 {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("no reply to %s within 20 s", address)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestAutoReply_Integration_AnswersOncePerInterval delivers real mail through
// Dovecot's LMTP, so Pigeonhole runs the block Imapio wrote: one sender gets
// one reply however much they send, and each case that must not answer is
// checked against a later delivery that must.
func TestAutoReply_Integration_AnswersOncePerInterval(t *testing.T) {
	r := newSieveRoutes(t)
	lmtpPort := os.Getenv("IMAPIO_TEST_LMTP_PORT")
	smtpHost := os.Getenv("IMAPIO_TEST_SMTP_HOST")
	apiPort := os.Getenv("IMAPIO_TEST_SMTP_API_PORT")
	if lmtpPort == "" || smtpHost == "" || apiPort == "" {
		t.Skip("set IMAPIO_TEST_LMTP_PORT, IMAPIO_TEST_SMTP_HOST and IMAPIO_TEST_SMTP_API_PORT (backend/compose.test.yaml)")
	}
	apiBase := "http://" + net.JoinHostPort(smtpHost, apiPort)
	run := time.Now().UnixNano()
	bob := func(who string) string { return fmt.Sprintf("bob-%s-%d@example.com", who, run) }
	send := func(t *testing.T, sender, subject, headers string) {
		t.Helper()
		deliver(t, r.cfg.Host, lmtpPort, sender, subject, headers)
	}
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
		send(t, bob("once"), "first", "")
		send(t, bob("once"), "second", "")

		// Another sender's reply comes after both of those were handled.
		send(t, bob("mark-once"), "mark", "")
		waitForReply(t, apiBase, bob("mark-once"))

		got := repliesTo(t, apiBase, bob("once"))
		if len(got) != 1 {
			t.Fatalf("%d replies to %s, want one: %+v", len(got), bob("once"), got)
		}
		if got[0].Subject != on.Subject || !strings.EqualFold(got[0].From.Address, autoReplyTestAddress) {
			t.Fatalf("reply = %+v, want subject %q from %s", got[0], on.Subject, autoReplyTestAddress)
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
			send(t, bob(who), "automatic", header)
		}
		send(t, bob("mark-guards"), "mark", "")
		waitForReply(t, apiBase, bob("mark-guards"))
		for who := range guards {
			if got := repliesTo(t, apiBase, bob(who)); len(got) != 0 {
				t.Errorf("%s: %d replies, want none", who, len(got))
			}
		}
	})

	t.Run("off, or outside its dates, gets no reply", func(t *testing.T) {
		off := on
		off.On = false
		r.saveAutoReply(t, off)
		send(t, bob("off"), "off", "")

		ended := on
		ended.Start, ended.End = "", today.AddDate(0, 0, -1).Format(time.DateOnly)
		r.saveAutoReply(t, ended)
		send(t, bob("ended"), "ended", "")

		later := on
		later.Start, later.End = today.AddDate(0, 0, 2).Format(time.DateOnly), ""
		r.saveAutoReply(t, later)
		send(t, bob("later"), "later", "")

		r.saveAutoReply(t, on)
		send(t, bob("mark-off"), "mark", "")
		waitForReply(t, apiBase, bob("mark-off"))
		for _, who := range []string{"off", "ended", "later"} {
			if got := repliesTo(t, apiBase, bob(who)); len(got) != 0 {
				t.Errorf("%s: %d replies, want none", who, len(got))
			}
		}
	})
}
