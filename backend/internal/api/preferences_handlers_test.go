package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
)

// memPreferences is an in-memory PreferencesStore with the Store
// contract's behaviour (internal/auth/preferences_test.go): merge with
// auth.MergePreferences, a refused patch changes nothing, an empty patch
// writes nothing.
type memPreferences struct {
	mu      sync.Mutex
	docs    map[string]auth.Preferences
	updated map[string]time.Time
	now     time.Time
}

func newMemPreferences() *memPreferences {
	return &memPreferences{
		docs:    map[string]auth.Preferences{},
		updated: map[string]time.Time{},
		now:     time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC),
	}
}

func (m *memPreferences) GetPreferences(ctx context.Context, userID string) (auth.Preferences, *time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	doc, ok := m.docs[userID]
	if !ok {
		return auth.Preferences{}, nil, nil
	}
	updated := m.updated[userID]
	return copyPrefs(doc), &updated, nil
}

func (m *memPreferences) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (auth.Preferences, *time.Time, error) {
	if len(patch) == 0 {
		return m.GetPreferences(ctx, userID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	merged, err := auth.MergePreferences(m.docs[userID], patch)
	if err != nil {
		return nil, nil, err
	}
	m.now = m.now.Add(time.Second)
	m.docs[userID] = merged
	m.updated[userID] = m.now
	updated := m.now
	return copyPrefs(merged), &updated, nil
}

func copyPrefs(p auth.Preferences) auth.Preferences {
	out := make(auth.Preferences, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

// failingPreferences fails every call with an error whose text must not
// reach the client.
type failingPreferences struct{}

var errPreferencesDB = errors.New("pq: connection to 10.0.0.1 refused")

func (failingPreferences) GetPreferences(ctx context.Context, userID string) (auth.Preferences, *time.Time, error) {
	return nil, nil, errPreferencesDB
}

func (failingPreferences) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (auth.Preferences, *time.Time, error) {
	return nil, nil, errPreferencesDB
}

// preferencesServer mounts the routes as cmd/server/main.go does, behind
// RequireAccessToken, and returns a request helper for a token.
func preferencesServer(t *testing.T, store PreferencesStore) (*auth.Encryptor, func(token, method, body string) *httptest.ResponseRecorder) {
	t.Helper()
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	h := RequireAccessToken(enc, AccessCheck{})(NewPreferencesHandlers(store))
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/preferences", h)
	mux.Handle("PATCH /api/v1/preferences", h)
	do := func(token, method, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/preferences", strings.NewReader(body))
		if body != "" {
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

type preferencesReplyBody struct {
	Preferences map[string]json.RawMessage `json:"preferences"`
	UpdatedAt   *string                    `json:"updatedAt"`
}

type errorReplyBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// canonicalJSON re-encodes a JSON document so two documents compare equal
// whatever their key order or spacing.
func canonicalJSON(t *testing.T, doc string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("canonicalJSON(%s): %v", doc, err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("canonicalJSON(%s): %v", doc, err)
	}
	return string(out)
}

func decodePreferencesReply(t *testing.T, rec *httptest.ResponseRecorder) (string, *string) {
	t.Helper()
	var body preferencesReplyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if body.Preferences == nil {
		t.Fatalf("preferences missing or null: %s", rec.Body.String())
	}
	doc, err := json.Marshal(body.Preferences)
	if err != nil {
		t.Fatalf("encode preferences: %v", err)
	}
	return canonicalJSON(t, string(doc)), body.UpdatedAt
}

func TestPreferences_GetNothingSaved(t *testing.T) {
	enc, do := preferencesServer(t, newMemPreferences())
	rec := do(accessTokenFor(t, enc, "user-1", "alice@example.com"), http.MethodGet, "")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"preferences":{},"updatedAt":null}` {
		t.Fatalf("body = %s, want {\"preferences\":{},\"updatedAt\":null}", got)
	}
}

func TestPreferences_SignedOut(t *testing.T) {
	_, do := preferencesServer(t, newMemPreferences())
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		body := ""
		if method == http.MethodPatch {
			body = `{"theme":"dark"}`
		}
		wantStatus(t, do("", method, body), http.StatusUnauthorized)
	}
}

// TestPreferences_ContractVectors runs every vector in
// contracts/preferences.md "Test vectors" through PATCH, each from its
// stored-before document.
func TestPreferences_ContractVectors(t *testing.T) {
	big := `{"future":"` + strings.Repeat("x", auth.MaxPreferencesBytes) + `"}`
	overBody := `{"theme":"dark"` + strings.Repeat(" ", maxPreferencesBodyBytes) + `}`

	for _, tc := range []struct {
		name      string
		stored    string // stored before; "" for nothing saved
		patch     string
		status    int
		want      string // merged document on 200
		wantField string // field the 400 message names, if any
	}{
		{name: "set theme", patch: `{"theme":"dark"}`, status: 200, want: `{"theme":"dark"}`},
		{name: "add clock", stored: `{"theme":"dark"}`, patch: `{"clock":"24h"}`, status: 200, want: `{"theme":"dark","clock":"24h"}`},
		{name: "null removes", stored: `{"theme":"dark","clock":"24h"}`, patch: `{"theme":null}`, status: 200, want: `{"clock":"24h"}`},
		{name: "bad theme", patch: `{"theme":"blue"}`, status: 400, wantField: "theme"},
		{name: "bad density", patch: `{"density":"cozy"}`, status: 400, wantField: "density"},
		{name: "sidebar too narrow", patch: `{"sidebarWidth":191}`, status: 400, wantField: "sidebarWidth"},
		{name: "sidebar too wide", patch: `{"sidebarWidth":321}`, status: 400, wantField: "sidebarWidth"},
		{name: "list lowest", patch: `{"listWidth":288}`, status: 200, want: `{"listWidth":288}`},
		{name: "list highest", patch: `{"listWidth":640}`, status: 200, want: `{"listWidth":640}`},
		{name: "list fractional", patch: `{"listWidth":400.5}`, status: 400, wantField: "listWidth"},
		{name: "unknown kept", stored: `{"theme":"dark"}`, patch: `{"future":{"x":1}}`, status: 200, want: `{"theme":"dark","future":{"x":1}}`},
		{name: "text size and pictures", patch: `{"textSize":"large","senderPictures":false}`, status: 200, want: `{"textSize":"large","senderPictures":false}`},
		{name: "bad text size", patch: `{"textSize":"huge"}`, status: 400, wantField: "textSize"},
		{name: "boolean as string", patch: `{"previewLine":"no"}`, status: 400, wantField: "previewLine"},
		{name: "bad undo seconds", patch: `{"undoSeconds":7}`, status: 400, wantField: "undoSeconds"},
		{name: "swipes", patch: `{"swipeLeft":"delete","swipeRight":"none"}`, status: 200, want: `{"swipeLeft":"delete","swipeRight":"none"}`},
		{name: "bad confirm delete", patch: `{"confirmDelete":"sometimes"}`, status: 400, wantField: "confirmDelete"},
		{name: "compose format", patch: `{"composeFormat":"plain"}`, status: 200, want: `{"composeFormat":"plain"}`},
		{name: "bad compose format", patch: `{"composeFormat":"html"}`, status: 400, wantField: "composeFormat"},
		{name: "conversations", patch: `{"conversations":false}`, status: 200, want: `{"conversations":false}`},
		{name: "bad conversations", patch: `{"conversations":"yes"}`, status: 400, wantField: "conversations"},
		{name: "array body", patch: `[]`, status: 400},
		{name: "string body", patch: `"x"`, status: 400},
		{name: "document over the cap", patch: big, status: 400},
		{name: "body over the cap", patch: overBody, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemPreferences()
			enc, do := preferencesServer(t, store)
			token := accessTokenFor(t, enc, "user-1", "alice@example.com")
			if tc.stored != "" {
				wantStatus(t, do(token, http.MethodPatch, tc.stored), http.StatusOK)
			}
			before := strings.TrimSpace(do(token, http.MethodGet, "").Body.String())

			rec := do(token, http.MethodPatch, tc.patch)
			wantStatus(t, rec, tc.status)

			if tc.status == http.StatusOK {
				doc, updatedAt := decodePreferencesReply(t, rec)
				if want := canonicalJSON(t, tc.want); doc != want {
					t.Fatalf("preferences = %s, want %s", doc, want)
				}
				if updatedAt == nil {
					t.Fatalf("updatedAt is null after a change: %s", rec.Body.String())
				}
				if _, err := time.Parse(time.RFC3339, *updatedAt); err != nil {
					t.Fatalf("updatedAt %q is not RFC 3339: %v", *updatedAt, err)
				}
				// The next GET returns the same document.
				got, _ := decodePreferencesReply(t, do(token, http.MethodGet, ""))
				if got != doc {
					t.Fatalf("GET after PATCH = %s, PATCH returned %s", got, doc)
				}
				return
			}

			var e errorReplyBody
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "invalid_request" {
				t.Fatalf("body = %s, want error invalid_request", rec.Body.String())
			}
			if e.Message == "" {
				t.Fatalf("400 without a message: %s", rec.Body.String())
			}
			if tc.wantField != "" && !strings.HasPrefix(e.Message, tc.wantField+":") {
				t.Fatalf("message = %q, want it to name %s", e.Message, tc.wantField)
			}
			if after := strings.TrimSpace(do(token, http.MethodGet, "").Body.String()); after != before {
				t.Fatalf("refused patch changed the document: before %s, after %s", before, after)
			}
		})
	}
}

// TestPreferences_BodyLimitBoundary: a body of exactly the cap is read;
// one byte more is refused.
func TestPreferences_BodyLimitBoundary(t *testing.T) {
	enc, do := preferencesServer(t, newMemPreferences())
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")

	head := `{"theme":"dark"`
	exact := head + strings.Repeat(" ", maxPreferencesBodyBytes-len(head)-1) + `}`
	if len(exact) != maxPreferencesBodyBytes {
		t.Fatalf("test body is %d bytes, want %d", len(exact), maxPreferencesBodyBytes)
	}
	wantStatus(t, do(token, http.MethodPatch, exact), http.StatusOK)

	over := head + strings.Repeat(" ", maxPreferencesBodyBytes-len(head)) + `}`
	rec := do(token, http.MethodPatch, over)
	wantStatus(t, rec, http.StatusBadRequest)
	var e errorReplyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "invalid_request" {
		t.Fatalf("body = %s, want error invalid_request", rec.Body.String())
	}
}

func TestPreferences_UserIsolation(t *testing.T) {
	enc, do := preferencesServer(t, newMemPreferences())
	alice := accessTokenFor(t, enc, "user-alice", "alice@example.com")
	bob := accessTokenFor(t, enc, "user-bob", "bob@example.com")

	wantStatus(t, do(alice, http.MethodPatch, `{"theme":"dark"}`), http.StatusOK)
	rec := do(bob, http.MethodGet, "")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"preferences":{},"updatedAt":null}` {
		t.Fatalf("bob sees %s, want nothing saved", got)
	}
}

func TestPreferences_StoreFailureIsGeneric(t *testing.T) {
	enc, do := preferencesServer(t, failingPreferences{})
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		body := ""
		if method == http.MethodPatch {
			body = `{"theme":"dark"}`
		}
		rec := do(token, method, body)
		if rec.Code < 500 {
			t.Fatalf("%s status = %d, want 5xx; body = %s", method, rec.Code, rec.Body.String())
		}
		if bytes.Contains(rec.Body.Bytes(), []byte("10.0.0.1")) || bytes.Contains(rec.Body.Bytes(), []byte("pq:")) {
			t.Fatalf("%s 5xx body leaks the store error: %s", method, rec.Body.String())
		}
	}
}
