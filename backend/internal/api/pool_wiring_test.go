package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/imaptest"
	"github.com/imapio/imapio/backend/internal/imap/pool"
)

// poolResolver is a resolver backed by a real Pool on srv, as main.go
// builds it when pooling is on.
func poolResolver(t *testing.T, srv *imaptest.Server, cfg pool.Config) (ImapResolver, *pool.Pool) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	if cfg.LivenessAfter == 0 {
		cfg.LivenessAfter = time.Hour
	}
	p := pool.New(cfg)
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
		return p.Lease(ctx, "user-1", imap.SessionConfig{
			AccountID: accountID,
			Host:      host,
			Port:      port,
			TLSMode:   imap.TLSModeNone,
			Username:  "user",
			Secret:    "pass",
		})
	}
	return resolve, p
}

func TestPoolWiring_HandlerCloseReturnsLease(t *testing.T) {
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true,
		Messages: []imaptest.Message{{UID: 1, Subject: "hello", Body: "Subject: hello\r\n\r\nhi\r\n"}},
	}}))
	defer srv.Close()
	resolve, p := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(resolve)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages?limit=10", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body %s", i, rec.Code, rec.Body.String())
		}
	}
	if n := srv.Logins(); n != 1 {
		t.Fatalf("logins = %d, want 1: the handler's Close returned the session to the pool", n)
	}
	if idle, inUse, _ := p.Stats("acct1"); idle != 1 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d; want 1, 0", idle, inUse)
	}
}

func TestPoolWiring_BodyErrorReturnsLease(t *testing.T) {
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true}}))
	defer srv.Close()
	resolve, p := poolResolver(t, srv, pool.Config{PerAccount: 2})
	handler := NewImapHandlers(resolve)

	// More failing body fetches than the account has sessions: each must
	// give its session back, or the later ones would wait forever.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/99/parts/-", nil)
		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(ctx))
		cancel()
		if rec.Code == http.StatusOK {
			t.Fatalf("request %d: status 200 for a missing message", i)
		}
	}
	if _, inUse, _ := p.Stats("acct1"); inUse != 0 {
		t.Fatalf("inUse = %d after failed body fetches, want 0", inUse)
	}
}

// TestPoolWiring_ConcurrentDraftReplaces is spec 009's concurrent-replace
// test on real pooled sessions: several leases, one per request, still
// serialize on the per-account draft lock (FR-009).
func TestPoolWiring_ConcurrentDraftReplaces(t *testing.T) {
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 2, RealFetch: true, Attributes: []string{`\Drafts`}, Messages: []imaptest.Message{{
			UID: 812, Subject: "draft", MessageID: "draft-812@imapio", Flags: []string{`\Draft`, `\Seen`},
			Body: "Message-Id: <draft-812@imapio>\r\nSubject: draft\r\n\r\nold\r\n",
		}}},
	}))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{PerAccount: 4})
	h := NewDraftHandlers(resolve, NewAccountLocks())

	const n = 6
	var ok, gone atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doDraftRequest(t, h, http.MethodPut, "/api/v1/accounts/acct1/drafts/812", `{"textBody":"x"}`)
			switch rec.Code {
			case http.StatusOK:
				ok.Add(1)
			case http.StatusConflict:
				gone.Add(1)
			default:
				t.Errorf("unexpected status %d: %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()

	drafts := srv.MessagesIn("Drafts")
	if ok.Load() != 1 || gone.Load() != n-1 || len(drafts) != 1 {
		t.Fatalf("ok=%d gone=%d drafts=%d, want 1/%d/1", ok.Load(), gone.Load(), len(drafts), n-1)
	}
	if drafts[0].UID == 812 {
		t.Fatal("the original draft is still there; the replace did not happen")
	}
}
