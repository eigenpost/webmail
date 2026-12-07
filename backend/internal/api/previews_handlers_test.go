package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

func listEngine() *fakeEngine {
	return &fakeEngine{ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
		m := imap.MessageSummary{UID: 7, Snippet: "hello"}
		if window.DeferPreviews {
			m.Snippet, m.PreviewPending = "", true
		}
		return []imap.MessageSummary{m}, nil
	}}
}

func getMessages(t *testing.T, h http.Handler, query string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages"+query, nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body
}

func TestListMessages_DeferredPreviews(t *testing.T) {
	t.Parallel()
	engine := listEngine()
	rec, body := getMessages(t, NewImapHandlers(fixedImapResolver(engine)), "?previews=deferred")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !engine.gotWindow.DeferPreviews {
		t.Fatal("previews=deferred did not reach the engine")
	}
	m := body["messages"].([]any)[0].(map[string]any)
	if m["previewPending"] != true || m["snippet"] != "" {
		t.Fatalf("message = %v, want previewPending true and an empty snippet", m)
	}
}

func TestListMessages_DefaultResponseUnchanged(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"", "?previews=inline"} {
		engine := listEngine()
		rec, body := getMessages(t, NewImapHandlers(fixedImapResolver(engine)), query)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: status = %d", query, rec.Code)
		}
		m := body["messages"].([]any)[0].(map[string]any)
		if _, ok := m["previewPending"]; ok || m["snippet"] != "hello" || engine.gotWindow.DeferPreviews {
			t.Fatalf("%q: message = %v, want the snippet and no previewPending", query, m)
		}
	}
}

func TestListMessages_BadPreviewsValue(t *testing.T) {
	t.Parallel()
	rec, _ := getMessages(t, NewImapHandlers(fixedImapResolver(listEngine())), "?previews=later")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func postPreviews(t *testing.T, h http.Handler, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/previews", strings.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func uidsJSON(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprint(i + 1)
	}
	return `{"uids":[` + strings.Join(parts, ",") + `]}`
}

func TestFetchPreviewsHandler_Validation(t *testing.T) {
	t.Parallel()
	h := NewImapHandlers(fixedImapResolver(&fakeEngine{}))
	for name, body := range map[string]string{
		"no uids":   `{"uids":[]}`,
		"not json":  `uids`,
		"no field":  `{}`,
		"bad types": `{"uids":["a"]}`,
	} {
		if rec, _ := postPreviews(t, h, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	// Over the cap is 413 batch_too_large.
	if rec, out := postPreviews(t, h, uidsJSON(imap.MaxPreviewUIDs+1)); rec.Code != http.StatusRequestEntityTooLarge || out["error"] != "batch_too_large" {
		t.Errorf("too many: %d %v, want 413 batch_too_large", rec.Code, out)
	}
}

func TestFetchPreviewsHandler_OK(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{FetchPreviewsFunc: func(folder string, uids []uint32) (map[uint32]string, error) {
		if folder != "INBOX" {
			t.Errorf("folder = %q", folder)
		}
		return map[uint32]string{3: "three", 5: "five"}, nil
	}}
	rec, body := postPreviews(t, NewImapHandlers(fixedImapResolver(engine)), `{"uids":[3,4,5]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	previews := body["previews"].(map[string]any)
	if len(previews) != 2 || previews["3"] != "three" || previews["5"] != "five" {
		t.Fatalf("previews = %v", previews)
	}
}

func TestFetchPreviewsHandler_EngineError(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{FetchPreviewsFunc: func(string, []uint32) (map[uint32]string, error) {
		return nil, &imap.ErrUnavailable{Err: fmt.Errorf("down")}
	}}
	rec, _ := postPreviews(t, NewImapHandlers(fixedImapResolver(engine)), `{"uids":[1]}`)
	if rec.Code == http.StatusOK {
		t.Fatal("status 200 for a failing engine")
	}
}

// TestFetchPreviewsHandler_ParallelOverPool: with a pool-backed resolver, 50
// UIDs are fetched over up to per-account - 1 leases at once.
func TestFetchPreviewsHandler_ParallelOverPool(t *testing.T) {
	t.Parallel()
	msgs := make([]imaptest.Message, 0, 50)
	for i := uint32(1); i <= 50; i++ {
		msgs = append(msgs, imaptest.Message{UID: i, Subject: "s", Body: fmt.Sprintf("Subject: s\r\nContent-Type: text/plain\r\n\r\nbody %d\r\n", i)})
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true, Messages: msgs}}))
	defer srv.Close()
	resolve, p := poolResolver(t, srv, pool.Config{PerAccount: 4})
	h := NewImapHandlers(resolve, WithPreviewParallelism(func(string) int { return 3 }))

	rec, body := postPreviews(t, h, uidsJSON(50))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if previews := body["previews"].(map[string]any); len(previews) != 50 || !strings.Contains(previews["42"].(string), "body 42") {
		t.Fatalf("got %d previews; uid 42 = %v", len(previews), previews["42"])
	}
	// Two per lease: BODYSTRUCTURE, then the text parts (all path "1").
	if n := srv.CountCommand("UID FETCH"); n != 6 {
		t.Fatalf("UID FETCH count = %d, want 6 (50 UIDs over 3 leases, 2 each)", n)
	}
	if n := srv.Logins(); n < 2 || n > 3 {
		t.Fatalf("logins = %d, want 2 or 3 parallel sessions", n)
	}
	if _, inUse, _ := p.Stats("acct1"); inUse != 0 {
		t.Fatalf("inUse = %d after the request, want 0", inUse)
	}
}

// TestFetchPreviewsHandler_Charset is preview charset decoding end to end: a
// windows-1252 quoted-printable body comes back as UTF-8 text, without
// U+FFFD.
func TestFetchPreviewsHandler_Charset(t *testing.T) {
	t.Parallel()
	// "“Quoted” – priced at €42 — it’s café time…" in windows-1252, QP.
	body := "Subject: Charset: windows-1252\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=windows-1252\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"=93Quoted=94 =96 priced at =8042 =97 it=92s caf=E9 time=85\r\n"
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true,
		Messages: []imaptest.Message{{UID: 9, Subject: "Charset: windows-1252", Body: body}}}}))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{PerAccount: 2})

	rec, out := postPreviews(t, NewImapHandlers(resolve), `{"uids":[9]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := "\u201cQuoted\u201d \u2013 priced at \u20ac42 \u2014 it\u2019s caf\u00e9 time\u2026"
	if got := out["previews"].(map[string]any)["9"]; got != want {
		t.Fatalf("preview = %q, want %q", got, want)
	}
}

type fakePoolStats struct {
	idle, perAccount int
	warmed           *int
}

func (f fakePoolStats) Stats(string) (int, int, int) { return f.idle, 0, 0 }
func (f fakePoolStats) Config() pool.Config          { return pool.Config{PerAccount: f.perAccount} }
func (f fakePoolStats) Warm(_ string, n int)         { *f.warmed = n }

func TestPoolPreviewParallelism(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ idle, perAccount, want int }{
		{idle: 0, perAccount: 4, want: 1}, // nothing idle: one session
		{idle: 1, perAccount: 4, want: 1}, // never waits on a new login
		{idle: 3, perAccount: 4, want: 3},
		{idle: 4, perAccount: 4, want: 3}, // capped at per-account - 1
	} {
		var warmed int
		if got := PoolPreviewParallelism(fakePoolStats{tt.idle, tt.perAccount, &warmed})("acct"); got != tt.want {
			t.Errorf("idle %d, per account %d: got %d, want %d", tt.idle, tt.perAccount, got, tt.want)
		}
		if warmed != tt.perAccount-1 {
			t.Errorf("idle %d: warmed to %d, want %d", tt.idle, warmed, tt.perAccount-1)
		}
	}
}
