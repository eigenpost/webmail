package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/secrets/secretstest"
)

// memorySettings is Settings in memory.
type memorySettings struct {
	mu   sync.Mutex
	rows map[string]Setting
}

func (m *memorySettings) ListSettings(context.Context) ([]Setting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Setting{}
	for _, s := range m.rows {
		out = append(out, s)
	}
	return out, nil
}

func (m *memorySettings) PutSetting(_ context.Context, s Setting) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.UpdatedAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	m.rows[s.Provider] = s
	return nil
}

func (m *memorySettings) DeleteSetting(_ context.Context, provider string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[provider]
	delete(m.rows, provider)
	return ok, nil
}

// testRegistrations is a token endpoint that knows one right registration
// per provider and answers the rest as Microsoft and Google do (as far as
// the store's mapping assumes).
type testRegistrations struct {
	mu       sync.Mutex
	requests int
	down     bool
}

const (
	rightID     = "right-id"
	rightSecret = "Right-secret-value"
)

func (r *testRegistrations) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.requests++
	down := r.down
	r.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if err := req.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, secret := req.PostForm.Get("client_id"), req.PostForm.Get("client_secret")
	microsoft := req.URL.Path == "/microsoft/token"
	answer := func(status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
	switch {
	case microsoft && id == rightID && secret == rightSecret:
		answer(http.StatusOK, `{"access_token":"t","token_type":"Bearer","expires_in":3599}`)
	case microsoft && id != rightID:
		answer(http.StatusBadRequest, `{"error":"unauthorized_client","error_description":"AADSTS700016: Application with identifier 'x' was not found in the directory.","error_codes":[700016]}`)
	case microsoft:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.","error_codes":[7000215]}`)
	case id == rightID && secret == rightSecret:
		answer(http.StatusBadRequest, `{"error":"unauthorized_client","error_description":"Unauthorized"}`)
	case id != rightID:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"The OAuth client was not found."}`)
	default:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"Unauthorized"}`)
	}
}

type storeFixture struct {
	store    *Store
	set      *Set
	settings *memorySettings
	regs     *testRegistrations
	file     *config.Config
}

func newStoreFixture(t *testing.T, yaml string) *storeFixture {
	t.Helper()
	regs := &testRegistrations{}
	srv := httptest.NewServer(http.HandlerFunc(regs.serve))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("file-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "imapio.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := config.Load(filepath.Join(dir, "imapio.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f := &storeFixture{set: NewSet(nil), settings: &memorySettings{rows: map[string]Setting{}}, regs: regs, file: file}
	f.store = NewStore(file, secretstest.Keyring(t), f.set,
		WithTestEndpoint(func(name, _ string) string { return srv.URL + "/" + name + "/token" }))
	f.store.client = srv.Client()
	if err := f.store.Open(context.Background(), f.settings); err != nil {
		t.Fatal(err)
	}
	return f
}

// The mapping from each provider's refusal to the part that's wrong.
func TestRegistrationTest(t *testing.T) {
	f := newStoreFixture(t, "")
	ctx := context.Background()
	for _, tc := range []struct {
		provider, id, secret, want string
	}{
		{Microsoft, rightID, rightSecret, ""},
		{Microsoft, "wrong-id", rightSecret, ProblemClientID},
		{Microsoft, rightID, "wrong-secret", ProblemSecret},
		{Google, rightID, rightSecret, ""},
		{Google, "wrong-id", rightSecret, ProblemClientID},
		{Google, rightID, "wrong-secret", ProblemSecret},
		{Google, " ", rightSecret, ProblemClientID},
	} {
		got, err := f.store.Test(ctx, tc.provider, tc.id, tc.secret, "common")
		if err != nil || got != tc.want {
			t.Errorf("%s %s/%s: %q, %v; want %q", tc.provider, tc.id, tc.secret, got, err, tc.want)
		}
	}
	f.regs.down = true
	if got, err := f.store.Test(ctx, Microsoft, rightID, rightSecret, "common"); err != nil || got != ProblemUnreachable {
		t.Errorf("provider down: %q, %v", got, err)
	}
	if _, err := f.store.Test(ctx, "yahoo", rightID, rightSecret, ""); !errors.Is(err, ErrUnknownProvider) {
		t.Errorf("unknown provider: %v", err)
	}
}

// Microsoft's codes in the description are read when the list is missing.
func TestReadProblemFromDescription(t *testing.T) {
	for desc, want := range map[string]string{
		"AADSTS90002: Tenant 'x' not found.":                   ProblemClientID,
		"AADSTS7000222: The provided secret keys are expired.": ProblemSecret,
		"something else entirely":                              ProblemUnreachable,
	} {
		if got := readProblem(Microsoft, tokenError{Error: "invalid_request", Description: desc}); got != want {
			t.Errorf("%q: %q, want %q", desc, got, want)
		}
	}
	if got := readProblem(Google, tokenError{Error: "unsupported_grant_type"}); got != ProblemUnreachable {
		t.Errorf("an answer the mapping doesn't know: %q", got)
	}
}

func TestPutSwapsLiveAndSeals(t *testing.T) {
	f := newStoreFixture(t, "")
	ctx := context.Background()
	if f.set.Get(Microsoft) != nil {
		t.Fatal("a provider before any was set")
	}
	var failed *ErrTestFailed
	if err := f.store.Put(ctx, Microsoft, rightID, "wrong-secret", "organizations", "admin-1"); !errors.As(err, &failed) || failed.Problem != ProblemSecret {
		t.Fatalf("wrong secret: %v", err)
	}
	if len(f.settings.rows) != 0 || f.set.Get(Microsoft) != nil {
		t.Fatal("a refused registration was saved")
	}
	if err := f.store.Put(ctx, Microsoft, rightID, rightSecret, "organizations", "admin-1"); err != nil {
		t.Fatal(err)
	}
	if p := f.set.Get(Microsoft); p == nil || p.oauth.ClientID != rightID || p.oauth.ClientSecret != rightSecret {
		t.Fatalf("live provider = %+v", p)
	}
	row := f.settings.rows[Microsoft]
	if bytes.Contains(row.SecretSealed, []byte(rightSecret)) || row.Tenant != "organizations" || row.UpdatedBy != "admin-1" {
		t.Errorf("stored row = %+v", row)
	}
	v := f.store.View(Microsoft)
	if v.Origin != OriginDashboard || v.ClientID != rightID || v.SecretSetAt.IsZero() {
		t.Errorf("view = %+v", v)
	}
	if fmt.Sprintf("%+v", f.store.List()) == "" || bytes.Contains([]byte(fmt.Sprintf("%+v", f.store.List())), []byte(rightSecret)) {
		t.Error("the list shows the secret")
	}

	// Without a secret, the stored one is tested and kept.
	if problem, err := f.store.Test(ctx, Microsoft, rightID, "", "organizations"); err != nil || problem != "" {
		t.Errorf("test with the stored secret: %q, %v", problem, err)
	}
	if err := f.store.Put(ctx, Microsoft, rightID, "", "common", "admin-1"); err != nil {
		t.Fatalf("keep the secret: %v", err)
	}
	if p := f.set.Get(Microsoft); p == nil || p.oauth.ClientSecret != rightSecret {
		t.Error("the kept secret isn't in service")
	}
	// Without one stored, an empty secret is the problem.
	if problem, err := f.store.Test(ctx, Google, rightID, "", ""); err != nil || problem != ProblemSecret {
		t.Errorf("test without any secret: %q, %v", problem, err)
	}
	if err := f.store.Put(ctx, Google, rightID, "", "", "admin-1"); !errors.As(err, &failed) || failed.Problem != ProblemSecret {
		t.Errorf("save without any secret: %v", err)
	}

	if err := f.store.Delete(ctx, Microsoft); err != nil {
		t.Fatal(err)
	}
	if f.set.Get(Microsoft) != nil || f.store.View(Microsoft).Origin != OriginNone {
		t.Error("the removed registration is still in service")
	}
	if err := f.store.Delete(ctx, Microsoft); !errors.Is(err, ErrNotSet) {
		t.Errorf("delete twice: %v", err)
	}
}

// The dashboard's registration is served over the file's, and removing it
// brings the file's back.
func TestDashboardOverFile(t *testing.T) {
	f := newStoreFixture(t, "providers:\n  google: {clientId: file-id, clientSecretFile: secret}\n")
	ctx := context.Background()
	if v := f.store.View(Google); v.Origin != OriginFile || v.ClientID != "file-id" || !v.SecretSetAt.IsZero() {
		t.Fatalf("file view = %+v", v)
	}
	if p := f.set.Get(Google); p == nil || p.oauth.ClientID != "file-id" {
		t.Fatalf("file provider not in service: %+v", p)
	}
	if err := f.store.Put(ctx, Google, rightID, rightSecret, "ignored", "admin-1"); err != nil {
		t.Fatal(err)
	}
	if p := f.set.Get(Google); p.oauth.ClientID != rightID || f.settings.rows[Google].Tenant != "" {
		t.Errorf("dashboard provider: %s, tenant %q", p.oauth.ClientID, f.settings.rows[Google].Tenant)
	}
	if err := f.store.Delete(ctx, Google); err != nil {
		t.Fatal(err)
	}
	if p := f.set.Get(Google); p == nil || p.oauth.ClientID != "file-id" || f.store.View(Google).Origin != OriginFile {
		t.Error("the file's registration didn't come back")
	}
}
