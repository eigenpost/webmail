package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// memTrustedSenders is an in-memory TrustedSenderStore with the Store
// contract's behaviour (internal/auth/trusted_senders_test.go): sorted
// lists, idempotent add, removing what's missing is fine.
type memTrustedSenders struct {
	mu   sync.Mutex
	byID map[string]map[string]time.Time
	now  time.Time
}

func newMemTrustedSenders() *memTrustedSenders {
	return &memTrustedSenders{byID: map[string]map[string]time.Time{}, now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (m *memTrustedSenders) ListTrustedSenders(ctx context.Context, userID string) ([]auth.TrustedSender, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []auth.TrustedSender{}
	for a, c := range m.byID[userID] {
		out = append(out, auth.TrustedSender{Address: a, CreatedAt: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

func (m *memTrustedSenders) AddTrustedSender(ctx context.Context, userID, address string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID[userID] == nil {
		m.byID[userID] = map[string]time.Time{}
	}
	if _, ok := m.byID[userID][address]; !ok {
		m.now = m.now.Add(time.Second)
		m.byID[userID][address] = m.now
	}
	return nil
}

func (m *memTrustedSenders) RemoveTrustedSender(ctx context.Context, userID, address string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID[userID], address)
	return nil
}

// trustedSendersServer mounts the routes as cmd/server/main.go does,
// behind RequireAccessToken, and returns a request helper for a token.
func trustedSendersServer(t *testing.T, store TrustedSenderStore, check AccessCheck) (*auth.TokenSigner, func(token, method, path, body string) *httptest.ResponseRecorder) {
	t.Helper()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	h := RequireAccessToken(enc, check)(NewTrustedSendersHandlers(store))
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/trusted-senders", h)
	mux.Handle("POST /api/v1/trusted-senders", h)
	mux.Handle("DELETE /api/v1/trusted-senders/{address}", h)
	do := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var req *http.Request
		if body == "" {
			req = httptest.NewRequest(method, path, nil)
		} else {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	return enc, do
}

type trustedSendersBody struct {
	Senders []struct {
		Address   string `json:"address"`
		CreatedAt string `json:"createdAt"`
	} `json:"senders"`
}

func listTrusted(t *testing.T, do func(token, method, path, body string) *httptest.ResponseRecorder, token string) []string {
	t.Helper()
	rec := do(token, http.MethodGet, "/api/v1/trusted-senders", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var body trustedSendersBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if body.Senders == nil {
		t.Fatalf("senders missing or null: %s", rec.Body.String())
	}
	out := []string{}
	for _, s := range body.Senders {
		if _, err := time.Parse(time.RFC3339, s.CreatedAt); err != nil {
			t.Errorf("%s: createdAt %q is not RFC 3339: %v", s.Address, s.CreatedAt, err)
		}
		out = append(out, s.Address)
	}
	return out
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, want, rec.Body.String())
	}
}

func TestTrustedSenders_ListEmpty(t *testing.T) {
	t.Parallel()
	enc, do := trustedSendersServer(t, newMemTrustedSenders(), AccessCheck{})
	rec := do(accessTokenFor(t, enc, "user-1", "alice@example.com"), http.MethodGet, "/api/v1/trusted-senders", "")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"senders":[]}` {
		t.Fatalf("body = %s, want {\"senders\":[]}", got)
	}
}

func TestTrustedSenders_AddListOrderedLowerCasedIdempotent(t *testing.T) {
	t.Parallel()
	enc, do := trustedSendersServer(t, newMemTrustedSenders(), AccessCheck{})
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")

	for _, a := range []string{"Carol@Example.ORG", " bob@example.com ", "alice@example.net", "BOB@example.com"} {
		wantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"`+a+`"}`), http.StatusNoContent)
	}
	got := listTrusted(t, do, token)
	want := []string{"alice@example.net", "bob@example.com", "carol@example.org"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("senders = %v, want %v", got, want)
	}
}

func TestTrustedSenders_AddInvalid(t *testing.T) {
	t.Parallel()
	store := newMemTrustedSenders()
	enc, do := trustedSendersServer(t, store, AccessCheck{})
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")

	for name, body := range map[string]string{
		"no at":         `{"address":"alice.example.com"}`,
		"empty":         `{"address":""}`,
		"missing field": `{}`,
		"no domain":     `{"address":"alice@"}`,
		"two ats":       `{"address":"a@b@example.com"}`,
		"malformed":     `{"address":`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(token, http.MethodPost, "/api/v1/trusted-senders", body)
			wantStatus(t, rec, http.StatusBadRequest)
			var e struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "invalid_request" {
				t.Fatalf("body = %s, want error invalid_request", rec.Body.String())
			}
		})
	}
	if got := listTrusted(t, do, token); len(got) != 0 {
		t.Fatalf("invalid adds stored %v", got)
	}
}

func TestTrustedSenders_Delete(t *testing.T) {
	t.Parallel()
	enc, do := trustedSendersServer(t, newMemTrustedSenders(), AccessCheck{})
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")
	for _, a := range []string{"alice@example.net", "bob@example.com"} {
		wantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"`+a+`"}`), http.StatusNoContent)
	}

	// Present, given in another case and percent-encoded.
	wantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/Bob%40Example.com", ""), http.StatusNoContent)
	if got := listTrusted(t, do, token); strings.Join(got, ",") != "alice@example.net" {
		t.Fatalf("after delete = %v, want [alice@example.net]", got)
	}

	// Missing, and not an address at all: both 204, nothing changes.
	wantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/bob@example.com", ""), http.StatusNoContent)
	wantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/not-an-address", ""), http.StatusNoContent)
	if got := listTrusted(t, do, token); strings.Join(got, ",") != "alice@example.net" {
		t.Fatalf("after missing deletes = %v, want [alice@example.net]", got)
	}
}

func TestTrustedSenders_UserIsolation(t *testing.T) {
	t.Parallel()
	enc, do := trustedSendersServer(t, newMemTrustedSenders(), AccessCheck{})
	alice := accessTokenFor(t, enc, "user-alice", "alice@example.com")
	bob := accessTokenFor(t, enc, "user-bob", "bob@example.com")

	wantStatus(t, do(alice, http.MethodPost, "/api/v1/trusted-senders", `{"address":"carol@example.org"}`), http.StatusNoContent)
	wantStatus(t, do(bob, http.MethodPost, "/api/v1/trusted-senders", `{"address":"dave@example.net"}`), http.StatusNoContent)

	if got := listTrusted(t, do, bob); strings.Join(got, ",") != "dave@example.net" {
		t.Fatalf("bob sees %v, want only his own [dave@example.net]", got)
	}
	// Bob deleting alice's entry leaves it in place.
	wantStatus(t, do(bob, http.MethodDelete, "/api/v1/trusted-senders/carol@example.org", ""), http.StatusNoContent)
	if got := listTrusted(t, do, alice); strings.Join(got, ",") != "carol@example.org" {
		t.Fatalf("alice sees %v after bob's delete, want [carol@example.org]", got)
	}
}

func TestTrustedSenders_Unauthenticated(t *testing.T) {
	t.Parallel()
	store := newMemTrustedSenders()
	_, do := trustedSendersServer(t, store, AccessCheck{})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/trusted-senders", ""},
		{http.MethodPost, "/api/v1/trusted-senders", `{"address":"alice@example.com"}`},
		{http.MethodDelete, "/api/v1/trusted-senders/alice@example.com", ""},
	} {
		for _, token := range []string{"", "not-a-token"} {
			rec := do(token, tc.method, tc.path, tc.body)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s token %q: status = %d, want 401", tc.method, tc.path, token, rec.Code)
			}
		}
	}
	if len(store.byID) != 0 {
		t.Fatalf("an unauthenticated request changed the store: %v", store.byID)
	}
}

// TestTrustedSenders_SignInListsApply: the routes sit behind the access
// token check, so a User the sign-in lists refuse gets 401.
func TestTrustedSenders_SignInListsApply(t *testing.T) {
	t.Parallel()
	ended := &endedSessions{}
	enc, do := trustedSendersServer(t, newMemTrustedSenders(), AccessCheck{
		Access:  parseLists(t, `signin: {allow: ["example.com"], block: ["alice@example.com"]}`),
		Service: ended.service(),
	})
	rec := do(accessTokenFor(t, enc, "user-1", "alice@example.com"), http.MethodGet, "/api/v1/trusted-senders", "")
	wantStatus(t, rec, http.StatusUnauthorized)
	if got := ended.got(); len(got) != 1 || got[0] != "user-1" {
		t.Errorf("sessions ended for %v, want [user-1]", got)
	}
}
