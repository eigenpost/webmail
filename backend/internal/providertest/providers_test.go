//go:build provider

package providertest

import (
	"bufio"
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
	"github.com/imapio/imapio/backend/internal/imap/pool"
	"github.com/imapio/imapio/backend/internal/live"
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
			t.Run("fresh after outside change", h.testFreshAfterOutsideChange)
			t.Run("connection limit", h.testConnectionLimit)
			t.Run("live new mail", h.testLiveNewMail)
			t.Run("live changes", h.testLiveChanges)
			t.Run("recovery", h.testRecovery)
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
	// pool lends the handlers' sessions, as in cmd/server; nil with
	// IMAPIO_IMAP_POOL=off (one connection per request, specs/010 FR-010).
	pool     *pool.Pool
	observer *imap.Session
	runTag   string
	ctx      context.Context
}

func newHarness(t *testing.T, p, recipient provider) *harness {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	// The same switch cmd/server reads, so the suite checks both modes.
	poolCfg, err := pool.ConfigFromEnv()
	if err != nil {
		t.Fatalf("pool settings: %v", err)
	}
	var imapPool *pool.Pool
	if poolCfg.Enabled {
		imapPool = pool.New(poolCfg)
		t.Cleanup(func() { _ = imapPool.Close(context.Background()) })
		t.Logf("IMAP pool on (%d per account)", poolCfg.PerAccount)
	} else {
		t.Log("IMAP pool off: one connection per request")
	}
	resolve := func(ctx context.Context, _ string) (imap.Engine, error) {
		if imapPool != nil {
			l, err := imapPool.Lease(ctx, "provider-test", p.imap)
			if err != nil {
				return nil, err
			}
			return l, nil
		}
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
	var imapOpts []api.ImapHandlersOption
	if imapPool != nil {
		imapOpts = append(imapOpts, api.WithPreviewParallelism(api.PoolPreviewParallelism(imapPool)))
	}
	mux.Handle("/api/v1/accounts/", api.NewImapHandlers(resolve, imapOpts...))
	mux.Handle("POST /api/v1/accounts/{accountID}/drafts", drafts)
	mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", drafts)
	mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", drafts)
	mux.Handle("POST /api/v1/accounts/{accountID}/messages", api.NewSmtpHandlers(&smtp.Client{}, resolveSMTP, resolve, locks))
	// Live events, as cmd/server mounts them (without auth).
	var liveEvents api.LiveEvents
	if imapPool != nil {
		liveCfg, err := live.ConfigFromEnv()
		if err != nil {
			t.Fatalf("live settings: %v", err)
		}
		hub := live.NewHub(liveCfg, imapPool, nil)
		t.Cleanup(hub.Close) // runs before the pool's cleanup
		liveEvents = hub
	}
	mux.Handle("GET /api/v1/accounts/{accountID}/events", api.NewEventsHandler(liveEvents, func(context.Context, string) (string, imap.SessionConfig, error) {
		return "provider-test", p.imap, nil
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	observer := &imap.Session{}
	if err := observer.Connect(ctx, p.imap); err != nil {
		t.Fatalf("connect to %s IMAP: %v", p.name, err)
	}
	t.Cleanup(func() { observer.Close(context.Background()) })

	var b [4]byte
	_, _ = rand.Read(b[:])
	h := &harness{p: p, recipient: recipient, srv: srv, pool: imapPool, observer: observer, runTag: "imapio-provider-test-" + hex.EncodeToString(b[:]), ctx: ctx}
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
// whole folder and never finished on a ~12,000-message inbox). Rows come
// first (previews=deferred) and the previews follow; with kept-open
// connections each is timed against specs/010 SC-001, and a cold load (a new
// pool) must be no slower than a connection-per-request load (SC-003).
func (h *harness) testInboxPages(t *testing.T) {
	type page struct {
		msgs           []any
		rows, previews time.Duration
	}
	load := func(query string) page {
		t.Helper()
		var p page
		start := time.Now()
		st, body := h.call(t, "GET", "/folders/INBOX/messages?limit=50&previews=deferred"+query, nil)
		p.rows = time.Since(start)
		if st != http.StatusOK {
			t.Fatalf("list INBOX%s: %d %v", query, st, body)
		}
		p.msgs, _ = body["messages"].([]any)
		if uids := uidsOf(p.msgs); len(uids) > 0 {
			start = time.Now()
			st, body := h.call(t, "POST", "/folders/INBOX/previews", map[string]any{"uids": uids})
			p.previews = time.Since(start)
			if st != http.StatusOK {
				t.Fatalf("previews for INBOX%s: %d %v", query, st, body)
			}
		}
		t.Logf("INBOX page (%d messages): rows %v, previews %v", len(p.msgs), p.rows.Round(time.Millisecond), p.previews.Round(time.Millisecond))
		if total := p.rows + p.previews; total > 10*time.Second {
			t.Errorf("INBOX page took %v, want under 10s", total)
		}
		return p
	}

	first := load("")
	if len(first.msgs) == 0 {
		t.Skip("INBOX is empty")
	}
	if h.pool != nil {
		// Page 1's preview fetch asked the pool for more sessions; let them
		// open, as they would while the user reads page 1.
		limit := h.pool.Config().PerAccount - 1
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if idle, _, _ := h.pool.Stats(h.p.imap.AccountID); idle >= limit {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	last := first.msgs[len(first.msgs)-1].(map[string]any)
	envelope := last["envelope"].(map[string]any)
	second := load(fmt.Sprintf("&before=%d&beforeDate=%s", int(last["uid"].(float64)), url.QueryEscape(envelope["date"].(string))))

	seen := map[float64]bool{}
	for _, m := range first.msgs {
		seen[m.(map[string]any)["uid"].(float64)] = true
	}
	for _, m := range second.msgs {
		if uid := m.(map[string]any)["uid"].(float64); seen[uid] {
			t.Errorf("UID %v appears on both pages", uid)
		}
	}

	if h.pool == nil {
		return // the targets below are for kept-open connections
	}
	// Earlier checks already used the pool, so rows come from a kept-open
	// connection on both pages (SC-001). Page 1's previews may still run on
	// a single session while the pool opens more; page 2's run warm.
	for i, p := range []page{first, second} {
		if p.rows >= 1500*time.Millisecond {
			t.Errorf("page %d rows took %v, want under 1.5s (SC-001)", i+1, p.rows)
		}
	}
	if second.previews >= 3*time.Second {
		t.Errorf("warm page previews took %v, want under 3s (SC-001)", second.previews)
	}

	cold := h.coldPageTime(t, true)
	baseline := h.coldPageTime(t, false)
	t.Logf("cold inbox page with previews: new pool %v, connection per request %v", cold.Round(time.Millisecond), baseline.Round(time.Millisecond))
	// Allow for network noise between two single samples.
	if cold > baseline+baseline/4+500*time.Millisecond {
		t.Errorf("cold page with a new pool took %v, want no slower than connection per request (%v) (SC-003)", cold, baseline)
	}
}

// coldPageTime times one inbox page, rows and previews, on a handler that
// has never connected: with a brand-new pool (rows, then previews), or with
// a connection per request and previews inline -- the behavior before
// specs/010.
func (h *harness) coldPageTime(t *testing.T, pooled bool) time.Duration {
	t.Helper()
	var (
		resolve api.ImapResolver
		opts    []api.ImapHandlersOption
	)
	if pooled {
		cfg := h.pool.Config()
		cold := pool.New(cfg)
		defer cold.Close(context.Background())
		resolve = func(ctx context.Context, _ string) (imap.Engine, error) {
			l, err := cold.Lease(ctx, "provider-test", h.p.imap)
			if err != nil {
				return nil, err
			}
			return l, nil
		}
		opts = append(opts, api.WithPreviewParallelism(api.PoolPreviewParallelism(cold)))
	} else {
		resolve = func(ctx context.Context, _ string) (imap.Engine, error) {
			s := &imap.Session{}
			if err := s.Connect(ctx, h.p.imap); err != nil {
				return nil, err
			}
			return s, nil
		}
	}
	srv := httptest.NewServer(api.NewImapHandlers(resolve, opts...))
	defer srv.Close()

	query := ""
	if pooled {
		query = "&previews=deferred"
	}
	start := time.Now()
	st, body := h.callAt(t, srv.URL, "GET", "/folders/INBOX/messages?limit=50"+query, nil)
	if st != http.StatusOK {
		t.Fatalf("cold list: %d %v", st, body)
	}
	if pooled {
		msgs, _ := body["messages"].([]any)
		if uids := uidsOf(msgs); len(uids) > 0 {
			if st, body := h.callAt(t, srv.URL, "POST", "/folders/INBOX/previews", map[string]any{"uids": uids}); st != http.StatusOK {
				t.Fatalf("cold previews: %d %v", st, body)
			}
		}
	}
	return time.Since(start)
}

// uidsOf returns the "uid" of each message in a list response.
func uidsOf(msgs []any) []uint32 {
	uids := make([]uint32, 0, len(msgs))
	for _, m := range msgs {
		uids = append(uids, uint32(m.(map[string]any)["uid"].(float64)))
	}
	return uids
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

	// With kept-open connections, autosave is timed over 20 replaces
	// against specs/010 SC-002.
	replaces := 3
	if h.pool != nil {
		replaces = 20
	}
	var took []time.Duration
	for i := range replaces {
		body["textBody"] = fmt.Sprintf("version %d", i)
		start := time.Now()
		st, r := h.call(t, "PUT", fmt.Sprintf("/drafts/%d", uid), body)
		if st != http.StatusOK || r["previousRemoved"] != true {
			t.Fatalf("replace %d: %d %v", i, st, r)
		}
		took = append(took, time.Since(start))
		stale := uid
		uid = uint32(r["uid"].(float64))

		if i == 0 {
			st, r := h.call(t, "PUT", fmt.Sprintf("/drafts/%d", stale), body)
			if st != http.StatusConflict || r["error"] != "draft_gone" {
				t.Fatalf("stale replace: %d %v, want 409 draft_gone", st, r)
			}
		}
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	median := took[len(took)/2]
	t.Logf("%d replaces: median %v, fastest %v, slowest %v", len(took), median.Round(time.Millisecond), took[0].Round(time.Millisecond), took[len(took)-1].Round(time.Millisecond))
	// Gmail's own APPEND and EXPUNGE take ~0.8 s; it is held to 2 s instead
	// of 1 s (specs/010 SC-002).
	target := time.Second
	if strings.Contains(h.p.imap.Host, "gmail") {
		target = 2 * time.Second
	}
	if h.pool != nil && median >= target {
		t.Errorf("median autosave %v, want under %v (specs/010 SC-002)", median, target)
	}

	h.expectCount(t, drafts, subject, 1)
	allMail := h.allMailFolder(t)
	if allMail != "" {
		// Replaced versions must really be gone, not archived (Gmail keeps
		// messages expunged from a label in All Mail unless told otherwise).
		h.expectCount(t, allMail, subject, 1)
	}

	raw := h.rawMessage(t, drafts, uid)
	for _, want := range []string{"Bcc: <" + h.p.bcc + ">", fmt.Sprintf("version %d", replaces-1), "notes.txt"} {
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
	return h.callAt(t, h.srv.URL, method, path, body)
}

// callAt is call against the server at base.
func (h *harness) callAt(t *testing.T, base, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(h.ctx, method, base+"/api/v1/accounts/"+h.p.imap.AccountID+path, reader)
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

// testFreshAfterOutsideChange: with kept-open connections, a list sees what
// another connection changed since the previous list -- a saved draft, a
// flag, a delete (specs/010 US2, SC-004; the stale view seen on Stalwart
// in specs/009).
func (h *harness) testFreshAfterOutsideChange(t *testing.T) {
	drafts, err := h.observer.EnsureSpecialFolder(h.ctx, imap.SpecialFolderDrafts)
	if err != nil {
		t.Fatalf("resolve Drafts: %v", err)
	}
	list := func() map[string]map[string]any {
		t.Helper()
		st, body := h.call(t, "GET", "/folders/"+url.PathEscape(drafts)+"/messages?limit=50", nil)
		if st != http.StatusOK {
			t.Fatalf("list %s: %d %v", drafts, st, body)
		}
		out := map[string]map[string]any{}
		msgs, _ := body["messages"].([]any)
		for _, m := range msgs {
			msg := m.(map[string]any)
			subject, _ := msg["envelope"].(map[string]any)["subject"].(string)
			out[subject] = msg
		}
		return out
	}
	list() // the pooled session now has Drafts selected

	subject := h.runTag + " outside"
	messageID := strings.TrimPrefix(h.runTag, "imapio-provider-test-") + ".outside@imapio.test"
	raw := "From: <" + h.p.address + ">\r\nTo: <" + h.p.address + ">\r\nSubject: " + subject +
		"\r\nMessage-Id: <" + messageID + ">\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nContent-Type: text/plain\r\n\r\nImapio provider test. Safe to delete.\r\n"
	_, uid, err := h.observer.SaveDraft(h.ctx, []byte(raw), messageID)
	if err != nil {
		t.Fatalf("save draft through the observer: %v", err)
	}

	got, ok := list()[subject]
	if !ok {
		t.Fatalf("a draft saved through another connection is missing from the next list")
	}
	if uint32(got["uid"].(float64)) != uid {
		t.Fatalf("listed uid %v, want %d", got["uid"], uid)
	}

	if err := h.observer.SetFlags(h.ctx, drafts, uid, []string{`\Flagged`}, nil); err != nil {
		t.Fatalf("flag through the observer: %v", err)
	}
	flagged := false
	if m, ok := list()[subject]; ok {
		flags, _ := m["flags"].([]any)
		for _, f := range flags {
			flagged = flagged || f == `\Flagged`
		}
	}
	if !flagged {
		t.Fatalf("a flag set through another connection is missing from the next list")
	}

	// Unstar first: Gmail leaves a starred draft in Drafts after UID EXPUNGE
	// (seen 2026-10-11; a drafts bug of its own, not a freshness one).
	if err := h.observer.SetFlags(h.ctx, drafts, uid, nil, []string{`\Flagged`}); err != nil {
		t.Fatalf("unflag through the observer: %v", err)
	}
	if err := h.observer.DeleteDraft(h.ctx, uid); err != nil {
		t.Fatalf("delete through the observer: %v", err)
	}
	if _, ok := list()[subject]; ok {
		t.Fatalf("a draft deleted through another connection is still listed")
	}
}

// testConnectionLimit: a burst of 30 requests for one account all succeed
// on at most the per-account number of connections (specs/010 SC-005).
func (h *harness) testConnectionLimit(t *testing.T) {
	if h.pool == nil {
		t.Skip("IMAP pool off")
	}
	limit := h.pool.Config().PerAccount
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		failures []string
		maxSeen  int
	)
	sample := func() {
		idle, inUse, watching := h.pool.Stats(h.p.imap.AccountID)
		mu.Lock()
		maxSeen = max(maxSeen, idle+inUse+watching)
		mu.Unlock()
	}
	stopSampling := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			select {
			case <-stopSampling:
				return
			case <-time.After(5 * time.Millisecond):
				sample()
			}
		}
	}()
	start := time.Now()
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(h.ctx, "GET", h.srv.URL+"/api/v1/accounts/"+h.p.imap.AccountID+"/folders/INBOX/messages?limit=10", nil)
			resp, err := http.DefaultClient.Do(req)
			sample()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures = append(failures, err.Error())
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				failures = append(failures, resp.Status)
			}
		}()
	}
	wg.Wait()
	close(stopSampling)
	<-sampled
	t.Logf("30 concurrent inbox pages took %v, at most %d connections", time.Since(start).Round(time.Millisecond), maxSeen)
	if len(failures) > 0 {
		t.Fatalf("%d of 30 requests failed: %v", len(failures), failures)
	}
	if maxSeen > limit {
		t.Fatalf("account held %d connections, want at most %d", maxSeen, limit)
	}
}

// sseEvent is one event read from the live-events stream.
type sseEvent struct {
	id, event string
	data      map[string]any
	at        time.Time
}

// eventStream is an open GET .../events stream.
type eventStream struct {
	events chan sseEvent
	close  func()
}

// openEvents opens the live-events stream on folder, failing the test on an
// error response.
func (h *harness) openEvents(t *testing.T, folder, lastEventID string) *eventStream {
	t.Helper()
	ctx, cancel := context.WithCancel(h.ctx)
	req, _ := http.NewRequestWithContext(ctx, "GET", h.srv.URL+"/api/v1/accounts/"+h.p.imap.AccountID+"/events?folder="+url.QueryEscape(folder), nil)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		t.Fatalf("open events: %d %s", resp.StatusCode, b)
	}
	s := &eventStream{events: make(chan sseEvent, 64)}
	s.close = func() { cancel(); resp.Body.Close() }
	t.Cleanup(s.close)
	go func() {
		defer close(s.events)
		r := bufio.NewReader(resp.Body)
		var cur sseEvent
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if cur.event != "" {
					cur.at = time.Now()
					s.events <- cur
				}
				cur = sseEvent{}
			case strings.HasPrefix(line, "id: "):
				cur.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				cur.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.data)
			}
		}
	}()
	return s
}

// waitEvent returns the first event for which match is true, within d.
func (s *eventStream) waitEvent(t *testing.T, d time.Duration, what string, match func(sseEvent) bool) sseEvent {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				t.Fatalf("stream ended while waiting for %s", what)
			}
			if match(e) {
				return e
			}
		case <-timeout:
			t.Fatalf("no %s event within %v", what, d)
		}
	}
}

func hasUID(e sseEvent, uid uint32) bool {
	uids, _ := e.data["uids"].([]any)
	for _, u := range uids {
		if uint32(u.(float64)) == uid {
			return true
		}
	}
	return false
}

// testLiveNewMail: with the inbox stream open, mail sent from the other
// provider arrives as a "new" event within 10 s of reaching the mailbox
// (specs/010 SC-008).
func (h *harness) testLiveNewMail(t *testing.T) {
	if h.pool == nil {
		t.Skip("IMAP pool off: no live updates")
	}
	if h.recipient.name == h.p.name || h.recipient.smtp.Host == "" || !h.p.checkInbox {
		t.Skip("needs a second provider to send from")
	}
	stream := h.openEvents(t, "INBOX", "")

	subject := h.runTag + " live"
	if _, err := (&smtp.Client{}).Send(h.ctx, h.recipient.smtp, smtp.OutgoingMessage{
		From:     h.recipient.address,
		To:       []string{h.p.address},
		Subject:  subject,
		TextBody: "Imapio provider test. Safe to delete.",
	}); err != nil {
		t.Fatalf("send from %s: %v", h.recipient.name, err)
	}

	// Delivery between providers takes a while; time the event from when
	// a separate session first sees the message.
	arrived := make(chan struct {
		uid uint32
		at  time.Time
	}, 1)
	go func() {
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) && h.ctx.Err() == nil {
			if msgs := h.find(t, "INBOX", subject); len(msgs) > 0 {
				arrived <- struct {
					uid uint32
					at  time.Time
				}{msgs[0].UID, time.Now()}
				return
			}
			time.Sleep(time.Second)
		}
		close(arrived)
	}()
	a, ok := <-arrived
	if !ok {
		t.Fatal("the message never reached the inbox")
	}
	e := stream.waitEvent(t, 20*time.Second, "new", func(e sseEvent) bool { return e.event == "new" && hasUID(e, a.uid) })
	lag := e.at.Sub(a.at)
	t.Logf("new event %v after the message was visible (polled every 1s)", lag.Round(time.Millisecond))
	if lag > 10*time.Second {
		t.Errorf("new event came %v after the message arrived, want within 10s (SC-008)", lag)
	}
}

// saveOutsideDraft saves a tagged draft through the observer (another
// connection) and returns its UID.
func (h *harness) saveOutsideDraft(t *testing.T, label string) (string, uint32) {
	t.Helper()
	drafts, err := h.observer.EnsureSpecialFolder(h.ctx, imap.SpecialFolderDrafts)
	if err != nil {
		t.Fatalf("resolve Drafts: %v", err)
	}
	messageID := strings.TrimPrefix(h.runTag, "imapio-provider-test-") + "." + strings.ReplaceAll(label, " ", "-") + "@imapio.test"
	raw := "From: <" + h.p.address + ">\r\nSubject: " + h.runTag + " " + label +
		"\r\nMessage-Id: <" + messageID + ">\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nContent-Type: text/plain\r\n\r\nImapio provider test. Safe to delete.\r\n"
	_, uid, err := h.observer.SaveDraft(h.ctx, []byte(raw), messageID)
	if err != nil {
		t.Fatalf("save draft through the observer: %v", err)
	}
	return drafts, uid
}

// testLiveChanges: with the stream open, a message added, flagged and
// deleted through another connection arrives as events within 10 s each
// (specs/010 SC-009).
func (h *harness) testLiveChanges(t *testing.T) {
	if h.pool == nil {
		t.Skip("IMAP pool off: no live updates")
	}
	drafts, err := h.observer.EnsureSpecialFolder(h.ctx, imap.SpecialFolderDrafts)
	if err != nil {
		t.Fatal(err)
	}
	stream := h.openEvents(t, drafts, "")

	start := time.Now()
	_, uid := h.saveOutsideDraft(t, "live changes")
	stream.waitEvent(t, 10*time.Second, "new", func(e sseEvent) bool { return e.event == "new" && hasUID(e, uid) })
	t.Logf("new after %v", time.Since(start).Round(time.Millisecond))

	start = time.Now()
	if err := h.observer.SetFlags(h.ctx, drafts, uid, []string{`\Flagged`}, nil); err != nil {
		t.Fatal(err)
	}
	e := stream.waitEvent(t, 10*time.Second, "flags", func(e sseEvent) bool {
		return e.event == "flagsMayHaveChanged" || e.event == "flags"
	})
	t.Logf("%s after %v", e.event, time.Since(start).Round(time.Millisecond))

	// Unstar first: Gmail leaves a starred draft in Drafts (see
	// testFreshAfterOutsideChange).
	if err := h.observer.SetFlags(h.ctx, drafts, uid, nil, []string{`\Flagged`}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if err := h.observer.DeleteDraft(h.ctx, uid); err != nil {
		t.Fatal(err)
	}
	stream.waitEvent(t, 10*time.Second, "removed", func(e sseEvent) bool { return e.event == "removed" && hasUID(e, uid) })
	t.Logf("removed after %v", time.Since(start).Round(time.Millisecond))
}

// testRecovery: a stream that reconnects with Last-Event-ID gets the
// changes it missed within 30 s; an unknown id gets "reload" (specs/010
// SC-010).
func (h *harness) testRecovery(t *testing.T) {
	if h.pool == nil {
		t.Skip("IMAP pool off: no live updates")
	}
	drafts, err := h.observer.EnsureSpecialFolder(h.ctx, imap.SpecialFolderDrafts)
	if err != nil {
		t.Fatal(err)
	}
	// keep holds the watch while the other stream is away, as another open
	// tab would; the watch would otherwise stop after its grace period.
	keep := h.openEvents(t, drafts, "")
	first := h.openEvents(t, drafts, "")
	_, uid1 := h.saveOutsideDraft(t, "recovery one")
	seen := first.waitEvent(t, 10*time.Second, "new", func(e sseEvent) bool { return e.event == "new" && hasUID(e, uid1) })
	first.close()

	_, uid2 := h.saveOutsideDraft(t, "recovery two")
	keep.waitEvent(t, 10*time.Second, "new", func(e sseEvent) bool { return e.event == "new" && hasUID(e, uid2) })
	if err := h.observer.DeleteDraft(h.ctx, uid1); err != nil {
		t.Fatal(err)
	}
	keep.waitEvent(t, 10*time.Second, "removed", func(e sseEvent) bool { return e.event == "removed" && hasUID(e, uid1) })

	start := time.Now()
	again := h.openEvents(t, drafts, seen.id)
	again.waitEvent(t, 30*time.Second, "replayed new", func(e sseEvent) bool { return e.event == "new" && hasUID(e, uid2) })
	again.waitEvent(t, 30*time.Second, "replayed removed", func(e sseEvent) bool { return e.event == "removed" && hasUID(e, uid1) })
	t.Logf("missed changes replayed %v after reconnecting", time.Since(start).Round(time.Millisecond))
	if err := h.observer.DeleteDraft(h.ctx, uid2); err != nil {
		t.Fatal(err)
	}

	unknown := h.openEvents(t, drafts, "0")
	if e := unknown.waitEvent(t, 10*time.Second, "first", func(sseEvent) bool { return true }); e.event != "reload" {
		t.Fatalf("first event after an unknown Last-Event-ID = %q, want reload", e.event)
	}
}
