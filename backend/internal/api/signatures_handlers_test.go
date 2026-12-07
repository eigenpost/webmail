package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// memSignatures is an in-memory SignatureStore with the Store contract's
// behaviour: every call scoped to its user, oldest first, max enforced on
// create, another user's id is ErrSignatureNotFound.
type memSignatures struct {
	mu    sync.Mutex
	next  int
	owner map[string]string // id -> user
	list  []auth.Signature
	now   time.Time
}

func newMemSignatures() *memSignatures {
	return &memSignatures{owner: map[string]string{}, now: time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)}
}

func (m *memSignatures) ListSignatures(ctx context.Context, userID string) ([]auth.Signature, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []auth.Signature{}
	for _, s := range m.list {
		if m.owner[s.ID] == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memSignatures) CreateSignature(ctx context.Context, userID string, name string, html string, max int) (auth.Signature, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.list {
		if m.owner[s.ID] == userID {
			n++
		}
	}
	if n >= max {
		return auth.Signature{}, auth.ErrTooManySignatures
	}
	m.next++
	m.now = m.now.Add(time.Second)
	s := auth.Signature{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", m.next), Name: name, HTML: html, CreatedAt: m.now, UpdatedAt: m.now}
	m.owner[s.ID] = userID
	m.list = append(m.list, s)
	return s, nil
}

func (m *memSignatures) UpdateSignature(ctx context.Context, userID string, id string, name string, html string) (auth.Signature, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.list {
		if s.ID == id && m.owner[id] == userID {
			m.now = m.now.Add(time.Second)
			m.list[i].Name, m.list[i].HTML, m.list[i].UpdatedAt = name, html, m.now
			return m.list[i], nil
		}
	}
	return auth.Signature{}, auth.ErrSignatureNotFound
}

func (m *memSignatures) DeleteSignature(ctx context.Context, userID string, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.list {
		if s.ID == id && m.owner[id] == userID {
			m.list = append(m.list[:i], m.list[i+1:]...)
			delete(m.owner, id)
			return nil
		}
	}
	return auth.ErrSignatureNotFound
}

// failingSignatures fails every call with an error whose text must not
// reach the client.
type failingSignatures struct{}

var errSignaturesDB = errors.New("pq: connection to 10.0.0.1 refused")

func (failingSignatures) ListSignatures(context.Context, string) ([]auth.Signature, error) {
	return nil, errSignaturesDB
}

func (failingSignatures) CreateSignature(context.Context, string, string, string, int) (auth.Signature, error) {
	return auth.Signature{}, errSignaturesDB
}

func (failingSignatures) UpdateSignature(context.Context, string, string, string, string) (auth.Signature, error) {
	return auth.Signature{}, errSignaturesDB
}

func (failingSignatures) DeleteSignature(context.Context, string, string) error {
	return errSignaturesDB
}

// doSignatures sends one request to h as userID ("" for no user).
func doSignatures(t *testing.T, h http.Handler, userID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	if userID != "" {
		h = withUser(auth.User{ID: userID}, h)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func signatureBody(name, html string) string {
	b, err := json.Marshal(map[string]string{"name": name, "html": html})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func decodeSignature(t *testing.T, rec *httptest.ResponseRecorder) signatureJSON {
	t.Helper()
	var s signatureJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return s
}

func wantFieldError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, field string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
		Field string `json:"field"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if rec.Code != status || body.Error != code || body.Field != field {
		t.Fatalf("status %d body %s, want %d %s field %q", rec.Code, rec.Body.String(), status, code, field)
	}
}

// TestSignatures_Validation covers the POST /signatures vectors of the
// compose contract, and the same rules on PUT.
func TestSignatures_Validation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		body   string
		status int
		field  string
	}{
		{"blank name", signatureBody("  ", ""), http.StatusBadRequest, "name"},
		{"65-character name", signatureBody(strings.Repeat("n", 65), ""), http.StatusBadRequest, "name"},
		{"64-character name", signatureBody(strings.Repeat("n", 64), ""), http.StatusCreated, ""},
		{"64 code points of 2 bytes", signatureBody(strings.Repeat("ä", 64), ""), http.StatusCreated, ""},
		{"65 code points of 2 bytes", signatureBody(strings.Repeat("ä", 65), ""), http.StatusBadRequest, "name"},
		{"name padded to 64 after trimming", signatureBody("  "+strings.Repeat("n", 64)+"  ", ""), http.StatusCreated, ""},
		{"missing name", `{"html":""}`, http.StatusBadRequest, "name"},
		{"html of 524,288 bytes", signatureBody("Full", strings.Repeat("h", 524288)), http.StatusCreated, ""},
		{"html of 524,289 bytes", signatureBody("Full", strings.Repeat("h", 524289)), http.StatusBadRequest, "html"},
		{"html of 524,289 bytes by multibyte", signatureBody("Full", strings.Repeat("h", 524287)+"ä"), http.StatusBadRequest, "html"},
		{"missing html", `{"name":"Full"}`, http.StatusBadRequest, "html"},
		{"empty html", signatureBody("Full", ""), http.StatusCreated, ""},
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for _, tt := range tests {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				store := newMemSignatures()
				h := NewSignaturesHandlers(store)
				path := "/api/v1/signatures"
				status := tt.status
				if method == http.MethodPut {
					created := doSignatures(t, h, "user-1", http.MethodPost, path, signatureBody("Old", "<p>old</p>"))
					wantStatus(t, created, http.StatusCreated)
					path += "/" + decodeSignature(t, created).ID
					if status == http.StatusCreated {
						status = http.StatusOK
					}
				}
				before, _ := store.ListSignatures(context.Background(), "user-1")

				rec := doSignatures(t, h, "user-1", method, path, tt.body)
				if tt.field != "" {
					wantFieldError(t, rec, status, "invalid_request", tt.field)
					after, _ := store.ListSignatures(context.Background(), "user-1")
					if len(after) != len(before) || (len(after) > 0 && after[0] != before[0]) {
						t.Fatalf("refused request changed the signatures: %v -> %v", before, after)
					}
					return
				}
				wantStatus(t, rec, status)
				got := decodeSignature(t, rec)
				var sent struct{ Name, HTML string }
				if err := json.Unmarshal([]byte(tt.body), &sent); err != nil {
					t.Fatal(err)
				}
				if got.ID == "" || got.Name != strings.TrimSpace(sent.Name) || got.HTML != sent.HTML || got.UpdatedAt.IsZero() {
					t.Fatalf("reply = id %q name %q html %d bytes, want the trimmed name and html as sent", got.ID, got.Name, len(got.HTML))
				}
			})
		}
	}

	t.Run("malformed body", func(t *testing.T) {
		rec := doSignatures(t, NewSignaturesHandlers(newMemSignatures()), "user-1", http.MethodPost, "/api/v1/signatures", `{`)
		if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" {
			t.Fatalf("status %d body %v, want 400 invalid_request", rec.Code, got)
		}
	})

	t.Run("body over 768 KiB is 413", func(t *testing.T) {
		body := `{"name":"Full","html":"` + strings.Repeat("h", maxSignatureRequestBytes) + `"}`
		rec := doSignatures(t, NewSignaturesHandlers(newMemSignatures()), "user-1", http.MethodPost, "/api/v1/signatures", body)
		wantStatus(t, rec, http.StatusRequestEntityTooLarge)
	})
}

// TestSignatures_TooMany: the 21st signature is 409 too_many_signatures.
func TestSignatures_TooMany(t *testing.T) {
	t.Parallel()
	store := newMemSignatures()
	h := NewSignaturesHandlers(store)
	for i := range auth.MaxSignatures {
		wantStatus(t, doSignatures(t, h, "user-1", http.MethodPost, "/api/v1/signatures", signatureBody(fmt.Sprintf("S%d", i), "")), http.StatusCreated)
	}
	rec := doSignatures(t, h, "user-1", http.MethodPost, "/api/v1/signatures", signatureBody("S21", ""))
	if got := decodeBody(t, rec); rec.Code != http.StatusConflict || got["error"] != "too_many_signatures" {
		t.Fatalf("status %d body %v, want 409 too_many_signatures", rec.Code, got)
	}
	// Another user's count is their own.
	wantStatus(t, doSignatures(t, h, "user-2", http.MethodPost, "/api/v1/signatures", signatureBody("Bob", "")), http.StatusCreated)
}

// TestSignatures_ListUpdateDelete: oldest first, scoped per user; another
// user's or a malformed id is 404; delete is 204, then 404.
func TestSignatures_ListUpdateDelete(t *testing.T) {
	t.Parallel()
	store := newMemSignatures()
	h := NewSignaturesHandlers(store)

	empty := doSignatures(t, h, "user-1", http.MethodGet, "/api/v1/signatures", "")
	wantStatus(t, empty, http.StatusOK)
	if got := strings.TrimSpace(empty.Body.String()); got != `{"signatures":[]}` {
		t.Fatalf("empty list = %s", got)
	}

	full := decodeSignature(t, doSignatures(t, h, "user-1", http.MethodPost, "/api/v1/signatures", signatureBody("Full", "<p><strong>Alice</strong></p>")))
	short := decodeSignature(t, doSignatures(t, h, "user-1", http.MethodPost, "/api/v1/signatures", signatureBody("Short", "<p>A</p>")))
	bobs := decodeSignature(t, doSignatures(t, h, "user-2", http.MethodPost, "/api/v1/signatures", signatureBody("Bob", "<p>B</p>")))

	var list struct {
		Signatures []signatureJSON `json:"signatures"`
	}
	rec := doSignatures(t, h, "user-1", http.MethodGet, "/api/v1/signatures", "")
	wantStatus(t, rec, http.StatusOK)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Signatures) != 2 || list.Signatures[0].ID != full.ID || list.Signatures[1].ID != short.ID {
		t.Fatalf("list = %+v, want Full then Short only", list.Signatures)
	}

	updated := doSignatures(t, h, "user-1", http.MethodPut, "/api/v1/signatures/"+short.ID, signatureBody("Brief", "<p>A.</p>"))
	wantStatus(t, updated, http.StatusOK)
	if s := decodeSignature(t, updated); s.ID != short.ID || s.Name != "Brief" || s.HTML != "<p>A.</p>" {
		t.Fatalf("updated = %+v", s)
	}

	for _, tt := range []struct{ name, method, id string }{
		{"PUT another user's", http.MethodPut, bobs.ID},
		{"PUT unknown", http.MethodPut, "00000000-0000-4000-8000-999999999999"},
		{"PUT malformed", http.MethodPut, "s1"},
		{"DELETE another user's", http.MethodDelete, bobs.ID},
		{"DELETE malformed", http.MethodDelete, "not-a-uuid"},
	} {
		t.Run(tt.name+" is 404", func(t *testing.T) {
			body := ""
			if tt.method == http.MethodPut {
				body = signatureBody("X", "")
			}
			rec := doSignatures(t, h, "user-1", tt.method, "/api/v1/signatures/"+tt.id, body)
			if got := decodeBody(t, rec); rec.Code != http.StatusNotFound || got["error"] != "not_found" {
				t.Fatalf("status %d body %v, want 404 not_found", rec.Code, got)
			}
		})
	}
	if bob, _ := store.ListSignatures(context.Background(), "user-2"); len(bob) != 1 || bob[0].Name != "Bob" {
		t.Fatalf("bob's signatures = %+v, want untouched", bob)
	}

	del := doSignatures(t, h, "user-1", http.MethodDelete, "/api/v1/signatures/"+full.ID, "")
	wantStatus(t, del, http.StatusNoContent)
	if del.Body.Len() != 0 {
		t.Fatalf("204 with a body: %s", del.Body.String())
	}
	again := doSignatures(t, h, "user-1", http.MethodDelete, "/api/v1/signatures/"+full.ID, "")
	if got := decodeBody(t, again); again.Code != http.StatusNotFound || got["error"] != "not_found" {
		t.Fatalf("second delete: status %d body %v, want 404 not_found", again.Code, got)
	}
}

// TestSignatures_Unauthenticated: every route is 401 without a user.
func TestSignatures_Unauthenticated(t *testing.T) {
	t.Parallel()
	h := NewSignaturesHandlers(newMemSignatures())
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/signatures", ""},
		{http.MethodPost, "/api/v1/signatures", signatureBody("Full", "")},
		{http.MethodPut, "/api/v1/signatures/00000000-0000-4000-8000-000000000001", signatureBody("Full", "")},
		{http.MethodDelete, "/api/v1/signatures/00000000-0000-4000-8000-000000000001", ""},
	} {
		t.Run(tt.method, func(t *testing.T) {
			wantStatus(t, doSignatures(t, h, "", tt.method, tt.path, tt.body), http.StatusUnauthorized)
		})
	}
	t.Run("signature-defaults", func(t *testing.T) {
		rec := doSignatures(t, NewAccountsHandlers(&fakeAuthService{}), "", http.MethodPut,
			"/api/v1/accounts/a1/signature-defaults", `{"newSignatureId":null,"replySignatureId":null}`)
		wantStatus(t, rec, http.StatusUnauthorized)
	})
}

// TestSignatures_StoreFailureIsGeneric: a store failure is 500 without
// the database's text.
func TestSignatures_StoreFailureIsGeneric(t *testing.T) {
	t.Parallel()
	h := NewSignaturesHandlers(failingSignatures{})
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/signatures", ""},
		{http.MethodPost, "/api/v1/signatures", signatureBody("Full", "")},
		{http.MethodPut, "/api/v1/signatures/00000000-0000-4000-8000-000000000001", signatureBody("Full", "")},
		{http.MethodDelete, "/api/v1/signatures/00000000-0000-4000-8000-000000000001", ""},
	} {
		t.Run(tt.method, func(t *testing.T) {
			rec := doSignatures(t, h, "user-1", tt.method, tt.path, tt.body)
			wantStatus(t, rec, http.StatusInternalServerError)
			if strings.Contains(rec.Body.String(), "10.0.0.1") {
				t.Fatalf("500 leaks the store error: %s", rec.Body.String())
			}
		})
	}
}

// TestSetSignatureDefaults covers PUT .../signature-defaults: ids pass
// through to the service, its field error is 400 naming the field, a
// malformed id never reaches it, another user's account is 404.
func TestSetSignatureDefaults(t *testing.T) {
	t.Parallel()
	const s1 = "00000000-0000-4000-8000-000000000001"
	const bobs = "00000000-0000-4000-8000-000000000002"
	const path = "/api/v1/accounts/a1/signature-defaults"

	t.Run("set and cleared", func(t *testing.T) {
		var gotUser, gotAccount string
		var gotNew, gotReply *string
		svc := &fakeAuthService{SetSignatureDefaultsFunc: func(userID, accountID string, newID, replyID *string) (auth.AccountSummary, error) {
			gotUser, gotAccount, gotNew, gotReply = userID, accountID, newID, replyID
			return auth.AccountSummary{ID: accountID, IMAPUsername: "alice@example.com", IsPrimary: true, CredentialStatus: "ok", NewSignatureID: newID, ReplySignatureID: replyID}, nil
		}}
		rec := doSignatures(t, NewAccountsHandlers(svc), "user-1", http.MethodPut, path, `{"newSignatureId":"`+s1+`","replySignatureId":null}`)
		wantStatus(t, rec, http.StatusOK)
		if gotUser != "user-1" || gotAccount != "a1" || gotNew == nil || *gotNew != s1 || gotReply != nil {
			t.Fatalf("service got (%q, %q, %v, %v)", gotUser, gotAccount, gotNew, gotReply)
		}
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got["id"] != "a1" || got["newSignatureId"] != s1 {
			t.Fatalf("reply = %v, want account a1 with newSignatureId %s", got, s1)
		}
		if v, present := got["replySignatureId"]; !present || v != nil {
			t.Fatalf("replySignatureId = %v (present %v), want null", v, present)
		}
	})

	t.Run("another user's signature as newSignatureId is 400 field newSignatureId", func(t *testing.T) {
		svc := &fakeAuthService{SetSignatureDefaultsFunc: func(_, _ string, newID, _ *string) (auth.AccountSummary, error) {
			if newID != nil && *newID == bobs {
				return auth.AccountSummary{}, &auth.SignatureFieldError{Field: "newSignatureId"}
			}
			return auth.AccountSummary{}, errors.New("unexpected")
		}}
		rec := doSignatures(t, NewAccountsHandlers(svc), "user-1", http.MethodPut, path, `{"newSignatureId":"`+bobs+`","replySignatureId":null}`)
		wantFieldError(t, rec, http.StatusBadRequest, "invalid_request", "newSignatureId")
	})

	t.Run("replySignatureId field error", func(t *testing.T) {
		svc := &fakeAuthService{SetSignatureDefaultsFunc: func(_, _ string, _, _ *string) (auth.AccountSummary, error) {
			return auth.AccountSummary{}, &auth.SignatureFieldError{Field: "replySignatureId"}
		}}
		rec := doSignatures(t, NewAccountsHandlers(svc), "user-1", http.MethodPut, path, `{"newSignatureId":null,"replySignatureId":"`+bobs+`"}`)
		wantFieldError(t, rec, http.StatusBadRequest, "invalid_request", "replySignatureId")
	})

	for _, tt := range []struct{ name, body, field string }{
		{"malformed newSignatureId", `{"newSignatureId":"s1","replySignatureId":null}`, "newSignatureId"},
		{"malformed replySignatureId", `{"newSignatureId":null,"replySignatureId":"s1"}`, "replySignatureId"},
	} {
		t.Run(tt.name+" is 400 before the service", func(t *testing.T) {
			// SetSignatureDefaultsFunc unset: a call would answer 500.
			rec := doSignatures(t, NewAccountsHandlers(&fakeAuthService{}), "user-1", http.MethodPut, path, tt.body)
			wantFieldError(t, rec, http.StatusBadRequest, "invalid_request", tt.field)
		})
	}

	t.Run("another user's account is 404", func(t *testing.T) {
		svc := &fakeAuthService{SetSignatureDefaultsFunc: func(_, _ string, _, _ *string) (auth.AccountSummary, error) {
			return auth.AccountSummary{}, fmt.Errorf("wrapped: %w", auth.ErrMailAccountNotFound)
		}}
		rec := doSignatures(t, NewAccountsHandlers(svc), "user-1", http.MethodPut, path, `{"newSignatureId":null,"replySignatureId":null}`)
		if got := decodeBody(t, rec); rec.Code != http.StatusNotFound || got["error"] != "not_found" {
			t.Fatalf("status %d body %v, want 404 not_found", rec.Code, got)
		}
	})

	t.Run("malformed body is 400", func(t *testing.T) {
		rec := doSignatures(t, NewAccountsHandlers(&fakeAuthService{}), "user-1", http.MethodPut, path, `{`)
		wantStatus(t, rec, http.StatusBadRequest)
	})
}
