//go:build provider

package providertest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/api"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// provider is one real mail account, read from IMAPIO_PROVIDER_<NAME>_*
// (see backend/providers.env.example).
type provider struct {
	name    string
	imap    imap.SessionConfig
	smtp    smtp.SMTPConfig
	address string // From and To of test sends
	bcc     string // Bcc of test sends; must deliver to a mailbox we can't confuse with To

	// expectServerFilesSent is what ServerFilesSentMail should report for
	// this provider (true for Gmail / Microsoft 365), so a wrong detection
	// fails the run instead of silently duplicating or dropping Sent copies.
	expectServerFilesSent bool
	// checkInbox is false only for a local stand-in (Greenmail + Mailpit),
	// where sent mail is never delivered back into the IMAP inbox.
	checkInbox bool
}

func loadProviders(t *testing.T) []provider {
	t.Helper()
	names := os.Getenv("IMAPIO_PROVIDERS")
	if names == "" {
		names = "GMAIL,STALWART"
	}

	var out []provider
	for _, name := range strings.Split(names, ",") {
		name = strings.ToUpper(strings.TrimSpace(name))
		env := func(key, fallback string) string {
			if v := os.Getenv("IMAPIO_PROVIDER_" + name + "_" + key); v != "" {
				return v
			}
			return fallback
		}
		host := env("IMAP_HOST", "")
		if host == "" {
			t.Logf("provider %s: IMAPIO_PROVIDER_%s_IMAP_HOST not set, skipping", name, name)
			continue
		}

		user, pass := env("USER", ""), env("PASS", "")
		if user == "" || pass == "" {
			t.Fatalf("provider %s: IMAPIO_PROVIDER_%s_USER and _PASS are required", name, name)
		}
		address := env("ADDRESS", user)

		out = append(out, provider{
			name: strings.ToLower(name),
			imap: imap.SessionConfig{
				AccountID: "provider-" + strings.ToLower(name),
				Host:      host,
				Port:      atoi(t, env("IMAP_PORT", "993")),
				TLSMode:   imap.TLSMode(env("IMAP_TLS", "tls")),
				Username:  user,
				Secret:    pass,
			},
			smtp: smtp.SMTPConfig{
				AccountID: "provider-" + strings.ToLower(name),
				Host:      env("SMTP_HOST", ""),
				Port:      atoi(t, env("SMTP_PORT", "465")),
				TLSMode:   imap.TLSMode(env("SMTP_TLS", "tls")),
				Username:  env("SMTP_USER", user),
				Secret:    env("SMTP_PASS", pass),
			},
			address:               address,
			bcc:                   env("BCC", plusAddress(address, "imapio-bcc")),
			expectServerFilesSent: env("EXPECT_SERVER_FILES_SENT", "false") == "true",
			checkInbox:            env("CHECK_INBOX", "true") == "true",
		})
	}
	if len(out) == 0 {
		t.Skip("no provider configured: copy backend/providers.env.example to backend/.env.providers and fill it in")
	}
	return out
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("invalid port %q: %v", s, err)
	}
	return n
}

// plusAddress turns user@host into user+tag@host (sub-addressing, supported
// by Gmail and Stalwart), so the Bcc copy lands in the same mailbox under a
// recipient address that never appears in To/Cc.
func plusAddress(address, tag string) string {
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return address
	}
	return address[:at] + "+" + tag + address[at:]
}

func TestProviders(t *testing.T) {
	providers := loadProviders(t)
	for i, p := range providers {
		// Each provider sends its test mail to the next one, so the check
		// that recipients can't see the Bcc reads a real recipient's copy.
		// Sending to yourself can't show that on Gmail: it stores the
		// delivered and sent copies as one message, the sender's view,
		// which Gmail stamps with a Bcc header.
		recipient := providers[(i+1)%len(providers)]
		t.Run(p.name, func(t *testing.T) {
			h := newHarness(t, p, recipient)
			t.Run("folders resolve", h.testFoldersResolve)
			t.Run("folder list", h.testFolderList)
			t.Run("inbox pages", h.testInboxPages)
			t.Run("sent-mail detection", h.testSentMailDetection)
			t.Run("draft lifecycle", h.testDraftLifecycle)
			t.Run("concurrent autosave", h.testConcurrentAutosave)
			t.Run("send resumed draft", h.testSendResumedDraft)
		})
	}
}

// harness drives the real HTTP handlers (the same ones cmd/server mounts,
// minus auth) against one provider, and keeps a separate "observer" IMAP
// session to check what actually landed in the mailbox.
type harness struct {
	p         provider
	recipient provider // whose mailbox receives test sends; p itself when only one provider is configured
	srv       *httptest.Server
	observer  *imap.Session
	runTag    string
	ctx       context.Context
}

func newHarness(t *testing.T, p, recipient provider) *harness {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	resolve := func(ctx context.Context, _ string) (imap.Engine, error) {
		s := &imap.Session{}
		if err := s.Connect(ctx, p.imap); err != nil {
			return nil, err
		}
		return s, nil
	}
	resolveSMTP := func(string) (smtp.SMTPConfig, error) {
		if p.smtp.Host == "" {
			return smtp.SMTPConfig{}, fmt.Errorf("IMAPIO_PROVIDER_%s_SMTP_HOST not set", strings.ToUpper(p.name))
		}
		return p.smtp, nil
	}

	locks := api.NewAccountLocks()
	drafts := api.NewDraftHandlers(resolve, locks)
	mux := http.NewServeMux()
	mux.Handle("/api/v1/accounts/", api.NewImapHandlers(resolve))
	mux.Handle("POST /api/v1/accounts/{accountID}/drafts", drafts)
	mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", drafts)
	mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", drafts)
	mux.Handle("POST /api/v1/accounts/{accountID}/messages", api.NewSmtpHandlers(&smtp.Client{}, resolveSMTP, resolve, locks))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	observer := &imap.Session{}
	if err := observer.Connect(ctx, p.imap); err != nil {
		t.Fatalf("connect to %s IMAP: %v", p.name, err)
	}
	t.Cleanup(func() { observer.Close(context.Background()) })

	var b [4]byte
	_, _ = rand.Read(b[:])
	h := &harness{p: p, recipient: recipient, srv: srv, observer: observer, runTag: "imapio-provider-test-" + hex.EncodeToString(b[:]), ctx: ctx}
	t.Logf("run tag %s", h.runTag)
	t.Cleanup(func() { h.cleanup(t) })
	return h
}

func (h *harness) testFoldersResolve(t *testing.T) {
	for _, kind := range []imap.SpecialFolder{imap.SpecialFolderDrafts, imap.SpecialFolderSent, imap.SpecialFolderTrash} {
		folder, err := h.observer.ResolveSpecialFolder(h.ctx, kind)
		if err != nil {
			t.Errorf("%s does not resolve: %v", kind, err)
			continue
		}
		t.Logf("%s -> %q", kind, folder)
	}
}

// testFolderList: the folder pane loads in reasonable time even on a large
// account (Gmail took a STATUS round trip per folder before LIST-STATUS).
func (h *harness) testFolderList(t *testing.T) {
	start := time.Now()
	st, body := h.call(t, "GET", "/folders", nil)
	took := time.Since(start)
	if st != http.StatusOK {
		t.Fatalf("list folders: %d %v", st, body)
	}
	t.Logf("folder list took %v", took.Round(time.Millisecond))
	if took > 10*time.Second {
		t.Errorf("folder list took %v, want under 10s", took)
	}
}

// testInboxPages: the first two inbox pages load quickly and don't overlap,
// however large the inbox (Gmail has no SORT; the old fallback fetched the
// whole folder and never finished on a ~12,000-message inbox).
func (h *harness) testInboxPages(t *testing.T) {
	page := func(query string) []any {
		start := time.Now()
		st, body := h.call(t, "GET", "/folders/INBOX/messages?limit=50"+query, nil)
		took := time.Since(start)
		if st != http.StatusOK {
			t.Fatalf("list INBOX%s: %d %v", query, st, body)
		}
		msgs, _ := body["messages"].([]any)
		t.Logf("INBOX page (%d messages) took %v", len(msgs), took.Round(time.Millisecond))
		if took > 10*time.Second {
			t.Errorf("INBOX page took %v, want under 10s", took)
		}
		return msgs
	}

	first := page("")
	if len(first) == 0 {
		t.Skip("INBOX is empty")
	}
	last := first[len(first)-1].(map[string]any)
	envelope := last["envelope"].(map[string]any)
	second := page(fmt.Sprintf("&before=%d&beforeDate=%s", int(last["uid"].(float64)), url.QueryEscape(envelope["date"].(string))))

	seen := map[float64]bool{}
	for _, m := range first {
		seen[m.(map[string]any)["uid"].(float64)] = true
	}
	for _, m := range second {
		if uid := m.(map[string]any)["uid"].(float64); seen[uid] {
			t.Errorf("UID %v appears on both pages", uid)
		}
	}
}

func (h *harness) testSentMailDetection(t *testing.T) {
	got, err := h.observer.ServerFilesSentMail(h.ctx)
	if err != nil {
		t.Fatalf("ServerFilesSentMail: %v", err)
	}
	if got != h.p.expectServerFilesSent {
		t.Fatalf("ServerFilesSentMail = %v, want %v (IMAPIO_PROVIDER_%s_EXPECT_SERVER_FILES_SENT)", got, h.p.expectServerFilesSent, strings.ToUpper(h.p.name))
	}
}

// testDraftLifecycle: save, autosave three times, stale replace, load raw,
// discard (US1–US4, FR-001–FR-011).
func (h *harness) testDraftLifecycle(t *testing.T) {
	subject := h.runTag + " lifecycle"
	body := h.draftBody(subject)

	st, saved := h.call(t, "POST", "/drafts", body)
	if st != http.StatusCreated {
		t.Fatalf("save: %d %v", st, saved)
	}
	uid, drafts := uint32(saved["uid"].(float64)), saved["folder"].(string)

	msgs := h.waitFor(t, drafts, subject, 1)
	if !hasFlag(msgs[0], `\Draft`) {
		t.Errorf("saved draft flags = %v, want \\Draft", msgs[0].Flags)
	}

	for i := range 3 {
		body["textBody"] = fmt.Sprintf("version %d", i)
		start := time.Now()
		st, r := h.call(t, "PUT", fmt.Sprintf("/drafts/%d", uid), body)
		if st != http.StatusOK || r["previousRemoved"] != true {
			t.Fatalf("replace %d: %d %v", i, st, r)
		}
		t.Logf("replace %d took %v", i, time.Since(start).Round(time.Millisecond))
		stale := uid
		uid = uint32(r["uid"].(float64))

		if i == 0 {
			st, r := h.call(t, "PUT", fmt.Sprintf("/drafts/%d", stale), body)
			if st != http.StatusConflict || r["error"] != "draft_gone" {
				t.Fatalf("stale replace: %d %v, want 409 draft_gone", st, r)
			}
		}
	}
	h.expectCount(t, drafts, subject, 1)
	allMail := h.allMailFolder(t)
	if allMail != "" {
		// Replaced versions must really be gone, not archived (Gmail keeps
		// messages expunged from a label in All Mail unless told otherwise).
		h.expectCount(t, allMail, subject, 1)
	}

	raw := h.rawMessage(t, drafts, uid)
	for _, want := range []string{"Bcc: <" + h.p.bcc + ">", "version 2", "notes.txt"} {
		if !strings.Contains(raw, want) {
			t.Errorf("loaded draft missing %q", want)
		}
	}

	st, r := h.call(t, "DELETE", fmt.Sprintf("/drafts/%d", uid), nil)
	if st != http.StatusNoContent {
		t.Fatalf("discard: %d %v", st, r)
	}
	h.expectCount(t, drafts, subject, 0)
	if trash, err := h.observer.ResolveSpecialFolder(h.ctx, imap.SpecialFolderTrash); err == nil {
		h.expectCount(t, trash, subject, 0)
	}
	if allMail != "" {
		h.expectCount(t, allMail, subject, 0)
	}
}

// testConcurrentAutosave: two simultaneous replaces of one draft leave one
// copy (FR-007, SC-004) against a real server's latency.
func (h *harness) testConcurrentAutosave(t *testing.T) {
	subject := h.runTag + " concurrent"
	st, saved := h.call(t, "POST", "/drafts", h.draftBody(subject))
	if st != http.StatusCreated {
		t.Fatalf("save: %d %v", st, saved)
	}
	uid, drafts := uint32(saved["uid"].(float64)), saved["folder"].(string)

	var mu sync.Mutex
	var statuses []int
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, _ := h.call(t, "PUT", fmt.Sprintf("/drafts/%d", uid), h.draftBody(subject))
			mu.Lock()
			statuses = append(statuses, st)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Ints(statuses)
	if fmt.Sprint(statuses) != fmt.Sprint([]int{200, 409}) {
		t.Fatalf("concurrent replace statuses = %v, want [200 409]", statuses)
	}
	h.expectCount(t, drafts, subject, 1)
}

// testSendResumedDraft: send a saved draft with a Bcc. The draft goes away,
// Sent holds exactly one copy (whether Imapio or the provider files it), and
// no delivered copy exposes the Bcc (US4, US5, FR-012–FR-019, SC-007, SC-008).
func (h *harness) testSendResumedDraft(t *testing.T) {
	if h.p.smtp.Host == "" {
		t.Skip("SMTP not configured")
	}
	subject := h.runTag + " send"
	body := h.draftBody(subject)
	body["to"] = []string{h.recipient.address}
	st, saved := h.call(t, "POST", "/drafts", body)
	if st != http.StatusCreated {
		t.Fatalf("save: %d %v", st, saved)
	}
	drafts := saved["folder"].(string)

	body["draftUid"] = saved["uid"]
	st, sent := h.call(t, "POST", "/messages", body)
	if st != http.StatusOK {
		t.Fatalf("send: %d %v", st, sent)
	}
	wantCopy := "saved"
	if h.p.expectServerFilesSent {
		wantCopy = "server"
	}
	if sent["sentCopy"] != wantCopy || sent["draftRemoved"] != true {
		t.Fatalf("send result = %v, want sentCopy=%s draftRemoved=true", sent, wantCopy)
	}
	h.expectCount(t, drafts, subject, 0)

	sentFolder, err := h.observer.ResolveSpecialFolder(h.ctx, imap.SpecialFolderSent)
	if err != nil {
		t.Fatalf("resolve Sent: %v", err)
	}
	copies := h.waitFor(t, sentFolder, subject, 1)
	// Providers that file sent mail do it asynchronously; give a duplicate
	// time to show up before declaring "exactly one".
	time.Sleep(10 * time.Second)
	h.expectCount(t, sentFolder, subject, 1)
	if wantCopy == "saved" {
		if raw := h.rawMessage(t, sentFolder, copies[0].UID); !strings.Contains(raw, "Bcc: <"+h.p.bcc+">") {
			t.Errorf("Imapio's Sent copy is missing the Bcc header")
		}
	}

	if !h.p.checkInbox || !h.recipient.checkInbox {
		return
	}
	if h.recipient.name == h.p.name {
		t.Log("only one provider configured: skipping the recipient-side Bcc check (it needs a second mailbox to receive the mail)")
		return
	}

	// The To recipient's copy must not reveal the Bcc address anywhere --
	// not as a Bcc header, not in any other header (SC-007).
	folders := []string{"INBOX"}
	if junk := h.folderWithAttr(t, h.recipient.imap, `\Junk`); junk != "" {
		folders = append(folders, junk) // a first-time sender may be filtered as spam
	}
	folder, delivered := h.waitForAny(t, h.recipient.imap, folders, subject)
	for _, m := range delivered {
		headers, _, _ := strings.Cut(h.rawIn(t, h.recipient.imap, folder, m.UID), "\r\n\r\n")
		for _, line := range unfoldHeaders(headers) {
			if strings.Contains(strings.ToLower(line), strings.ToLower(h.p.bcc)) {
				t.Errorf("%s's copy (%s uid %d) reveals the Bcc address: %s", h.recipient.name, folder, m.UID, line)
			}
		}
	}
}

func (h *harness) draftBody(subject string) map[string]any {
	return map[string]any{
		"from":     h.p.address,
		"to":       []string{h.p.address},
		"bcc":      []string{h.p.bcc},
		"subject":  subject,
		"textBody": "Imapio provider test. Safe to delete.",
		"htmlBody": "<p>Imapio provider test. Safe to delete.</p>",
		"attachments": []map[string]string{{
			"filename": "notes.txt", "mimeType": "text/plain",
			"contentBase64": base64.StdEncoding.EncodeToString([]byte("attached notes")),
		}},
	}
}

func (h *harness) call(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(h.ctx, method, h.srv.URL+"/api/v1/accounts/"+h.p.imap.AccountID+path, reader)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (h *harness) rawMessage(t *testing.T, folder string, uid uint32) string {
	t.Helper()
	path := fmt.Sprintf("/api/v1/accounts/%s/folders/%s/messages/%d/parts/", h.p.imap.AccountID, url.PathEscape(folder), uid)
	resp, err := http.Get(h.srv.URL + path)
	if err != nil {
		t.Fatalf("load %s/%d: %v", folder, uid, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("load %s/%d: %d %s", folder, uid, resp.StatusCode, b)
	}
	return string(b)
}

// find returns the messages in folder whose subject contains subject.
//
// Each call uses a fresh IMAP session, like every Imapio request does: a
// long-lived session may keep a stale view of a folder other sessions just
// wrote to (seen live on Stalwart). It uses search, which is fast on large
// real mailboxes, and falls back to listing the newest 100 messages when
// the server rejects the search (local Greenmail rejects hyphenated
// keywords).
func (h *harness) find(t *testing.T, folder, subject string) []imap.MessageSummary {
	t.Helper()
	return h.findIn(t, h.p.imap, folder, subject)
}

// findIn is find against any configured mailbox (e.g. the recipient's).
func (h *harness) findIn(t *testing.T, cfg imap.SessionConfig, folder, subject string) []imap.MessageSummary {
	t.Helper()
	s := &imap.Session{}
	if err := s.Connect(h.ctx, cfg); err != nil {
		t.Fatalf("connect observer: %v", err)
	}
	defer s.Close(context.Background())

	var candidates []imap.MessageSummary
	results, err := s.Search(h.ctx, folder, imap.SearchQuery{
		Keyword: subject,
		Scope:   imap.SearchScopeFolder,
		Window:  imap.FetchWindow{Limit: 50},
	})
	if err == nil {
		for _, r := range results {
			candidates = append(candidates, r.Message)
		}
	} else {
		candidates, err = s.ListMessages(h.ctx, folder, imap.FetchWindow{Limit: 100})
		if err != nil {
			t.Fatalf("find in %s: %v", folder, err)
		}
	}

	var out []imap.MessageSummary
	for _, m := range candidates {
		if strings.Contains(m.Envelope.Subject, subject) {
			out = append(out, m)
		}
	}
	return out
}

// allMailFolder returns the folder carrying \All (Gmail's "[Gmail]/All
// Mail"), where Gmail may keep messages expunged from a label, or "".
func (h *harness) allMailFolder(t *testing.T) string {
	t.Helper()
	return h.folderWithAttr(t, h.p.imap, `\All`)
}

// folderWithAttr returns the first folder in cfg's mailbox carrying attr
// (e.g. \All, \Junk), or "".
func (h *harness) folderWithAttr(t *testing.T, cfg imap.SessionConfig, attr string) string {
	t.Helper()
	s := &imap.Session{}
	if err := s.Connect(h.ctx, cfg); err != nil {
		t.Fatalf("connect %s: %v", cfg.AccountID, err)
	}
	defer s.Close(context.Background())
	folders, err := s.ListFolders(h.ctx)
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	for _, f := range folders {
		for _, a := range f.Attributes {
			if strings.EqualFold(a, attr) {
				return f.Name
			}
		}
	}
	return ""
}

// rawIn loads a whole message straight from cfg's mailbox (the HTTP
// handlers only serve this run's own account).
func (h *harness) rawIn(t *testing.T, cfg imap.SessionConfig, folder string, uid uint32) string {
	t.Helper()
	s := &imap.Session{}
	if err := s.Connect(h.ctx, cfg); err != nil {
		t.Fatalf("connect %s: %v", cfg.AccountID, err)
	}
	defer s.Close(context.Background())
	rc, _, err := s.FetchBodyPart(h.ctx, folder, uid, "")
	if err != nil {
		t.Fatalf("load %s/%d: %v", folder, uid, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s/%d: %v", folder, uid, err)
	}
	return string(b)
}

// waitForAny polls folders in cfg's mailbox until one holds a message
// matching subject, returning that folder and its matches.
func (h *harness) waitForAny(t *testing.T, cfg imap.SessionConfig, folders []string, subject string) (string, []imap.MessageSummary) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		for _, f := range folders {
			if msgs := h.findIn(t, cfg, f, subject); len(msgs) > 0 {
				return f, msgs
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: no message matching %q in %v after 90s", cfg.AccountID, subject, folders)
		}
		time.Sleep(3 * time.Second)
	}
}

// waitFor polls until folder holds at least n messages matching subject
// (delivery and provider-side filing are asynchronous).
func (h *harness) waitFor(t *testing.T, folder, subject string, n int) []imap.MessageSummary {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		msgs := h.find(t, folder, subject)
		if len(msgs) >= n {
			return msgs
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d message(s) matching %q after 60s, want %d", folder, len(msgs), subject, n)
		}
		time.Sleep(2 * time.Second)
	}
}

func (h *harness) expectCount(t *testing.T, folder, subject string, n int) {
	t.Helper()
	if got := len(h.find(t, folder, subject)); got != n {
		t.Errorf("%s holds %d message(s) matching %q, want %d", folder, got, subject, n)
	}
}

// cleanup removes every message carrying this run's tag from this
// provider's mailbox and, if different, the recipient's: moved to Trash,
// then permanently deleted there. On Gmail, moving to Trash is what
// actually removes a message (expunging from a label only drops the label).
func (h *harness) cleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	h.ctx = ctx

	h.cleanupIn(t, h.p.imap)
	if h.recipient.name != h.p.name {
		h.cleanupIn(t, h.recipient.imap)
	}
}

func (h *harness) cleanupIn(t *testing.T, cfg imap.SessionConfig) {
	s := &imap.Session{}
	if err := s.Connect(h.ctx, cfg); err != nil {
		t.Logf("cleanup %s: connect: %v; tagged messages left behind: search %q", cfg.AccountID, err, h.runTag)
		return
	}
	defer s.Close(context.Background())

	trash, err := s.ResolveSpecialFolder(h.ctx, imap.SpecialFolderTrash)
	if err != nil {
		t.Logf("cleanup %s: no Trash folder (%v); tagged messages left behind: search %q", cfg.AccountID, err, h.runTag)
		return
	}
	folders := []string{"INBOX"}
	for _, kind := range []imap.SpecialFolder{imap.SpecialFolderDrafts, imap.SpecialFolderSent} {
		if f, err := s.ResolveSpecialFolder(h.ctx, kind); err == nil {
			folders = append(folders, f)
		}
	}
	for _, attr := range []string{`\Junk`, `\All`} {
		if f := h.folderWithAttr(t, cfg, attr); f != "" {
			folders = append(folders, f)
		}
	}
	for _, folder := range folders {
		for _, m := range h.findIn(t, cfg, folder, h.runTag) {
			if _, _, err := s.Move(h.ctx, folder, m.UID, trash); err != nil {
				t.Logf("cleanup %s: move %s/%d to %s: %v", cfg.AccountID, folder, m.UID, trash, err)
			}
		}
	}

	for _, m := range h.findIn(t, cfg, trash, h.runTag) {
		if err := s.PermanentDelete(h.ctx, m.UID); err != nil {
			t.Logf("cleanup %s: permanent delete %d in %s: %v", cfg.AccountID, m.UID, trash, err)
		}
	}
	if left := h.findIn(t, cfg, trash, h.runTag); len(left) > 0 {
		t.Logf("cleanup %s: %d tagged message(s) still in %s; search %q to remove them", cfg.AccountID, len(left), trash, h.runTag)
	}
}

// unfoldHeaders splits an RFC 5322 header block into one line per header.
func unfoldHeaders(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\r\n") {
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(out) > 0 {
			out[len(out)-1] += " " + strings.TrimSpace(line)
			continue
		}
		out = append(out, line)
	}
	return out
}

func hasFlag(m imap.MessageSummary, flag string) bool {
	for _, f := range m.Flags {
		if strings.EqualFold(f, flag) {
			return true
		}
	}
	return false
}
