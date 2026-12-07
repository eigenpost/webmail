package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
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
// per provider and answers the rest in the order and words Microsoft and
// Google were seen to: Google refuses an unsupported grant before it looks
// at the client, then checks the client, the secret and last the grant.
type testRegistrations struct {
	mu       sync.Mutex
	requests int
	down     bool
	// tenants are the directories Microsoft was asked in, in order.
	tenants []string
}

const (
	rightID     = "right-id"
	rightSecret = "Right-secret-value"
	// appDirectory is the directory the right Microsoft app lives in.
	appDirectory = "11111111-2222-3333-4444-555555555555"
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
	id, secret, grant := req.PostForm.Get("client_id"), req.PostForm.Get("client_secret"), req.PostForm.Get("grant_type")
	microsoft := req.URL.Path == "/microsoft/token"
	tenant := req.URL.Query().Get("tenant")
	if microsoft {
		r.mu.Lock()
		r.tenants = append(r.tenants, tenant)
		r.mu.Unlock()
	}
	answer := func(status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
	switch {
	case microsoft && NeedsDirectory(tenant):
		// Seen at common and organizations for any client, made-up or not.
		answer(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"AADSTS53003: Access has been blocked by Conditional Access policies.","error_codes":[53003]}`)
	case microsoft && tenant != appDirectory:
		answer(http.StatusBadRequest, `{"error":"unauthorized_client","error_description":"AADSTS700016: Application with identifier 'x' was not found in the directory.","error_codes":[700016]}`)
	case microsoft && id == rightID && secret == rightSecret:
		answer(http.StatusOK, `{"access_token":"t","token_type":"Bearer","expires_in":3599}`)
	case microsoft && id != rightID:
		answer(http.StatusBadRequest, `{"error":"unauthorized_client","error_description":"AADSTS700016: Application with identifier 'x' was not found in the directory.","error_codes":[700016]}`)
	case microsoft:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.","error_codes":[7000215]}`)
	case grant != "refresh_token" && grant != "authorization_code":
		answer(http.StatusBadRequest, `{"error":"unsupported_grant_type","error_description":"Invalid grant_type: `+grant+`"}`)
	case id != rightID:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"The OAuth client was not found."}`)
	case secret != rightSecret:
		answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"The provided client secret is invalid."}`)
	default:
		answer(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Bad Request"}`)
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
	if err := os.WriteFile(filepath.Join(dir, "eigenpost.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := config.Load(filepath.Join(dir, "eigenpost.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f := &storeFixture{set: NewSet(nil), settings: &memorySettings{rows: map[string]Setting{}}, regs: regs, file: file}
	f.store = NewStore(file, secretstest.Keyring(t), f.set,
		WithTestEndpoint(func(name, tenant string) string {
			return srv.URL + "/" + name + "/token?tenant=" + url.QueryEscape(tenant)
		}))
	f.store.client = srv.Client()
	if err := f.store.Open(context.Background(), f.settings); err != nil {
		t.Fatal(err)
	}
	return f
}

// The mapping from each provider's refusal to the part that's wrong, through
// a token endpoint that checks as the real ones do.
func TestRegistrationTest(t *testing.T) {
	f := newStoreFixture(t, "")
	ctx := context.Background()
	for _, tc := range []struct {
		name, provider, id, secret, want string
	}{
		{"microsoft right", Microsoft, rightID, rightSecret, ""},
		{"microsoft unknown client", Microsoft, "wrong-id", rightSecret, ProblemClientID},
		{"microsoft wrong secret", Microsoft, rightID, "wrong-secret", ProblemSecret},
		{"google right", Google, rightID, rightSecret, ""},
		{"google unknown client", Google, "wrong-id", rightSecret, ProblemClientID},
		{"google unknown client and secret", Google, "wrong-id", "wrong-secret", ProblemClientID},
		{"google wrong secret", Google, rightID, "wrong-secret", ProblemSecret},
		{"blank client", Google, " ", rightSecret, ProblemClientID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := f.store.Test(ctx, tc.provider, tc.id, tc.secret, "common", appDirectory)
			if err != nil || got != tc.want {
				t.Errorf("%q, %v; want %q", got, err, tc.want)
			}
		})
	}
	if _, err := f.store.Test(ctx, "yahoo", rightID, rightSecret, "", ""); !errors.Is(err, ErrUnknownProvider) {
		t.Errorf("unknown provider: %v", err)
	}
}

// Only a missing answer, a server error, a rate limit or an answer that
// isn't an OAuth error is unreachable; any OAuth refusal names a part.
func TestRegistrationTestAnswers(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	for _, tc := range []struct {
		name     string
		provider string
		handler  http.HandlerFunc
		want     string
	}{
		{"server error", Google, answer(http.StatusInternalServerError, `{"error":"internal_failure"}`), ProblemUnreachable},
		{"bad gateway", Microsoft, answer(http.StatusBadGateway, ``), ProblemUnreachable},
		{"rate limited", Google, answer(http.StatusTooManyRequests, `{"error":"rate_limit_exceeded"}`), ProblemUnreachable},
		{"not OAuth", Google, answer(http.StatusForbidden, `<html>blocked</html>`), ProblemUnreachable},
		{"google unsupported grant", Google, answer(http.StatusBadRequest, `{"error":"unsupported_grant_type"}`), ProblemClientID},
		{"google deleted client", Google, answer(http.StatusUnauthorized, `{"error":"deleted_client","error_description":"The OAuth client was deleted."}`), ProblemClientID},
		{"google missing secret", Google, answer(http.StatusBadRequest, `{"error":"invalid_request","error_description":"client_secret is missing."}`), ProblemSecret},
		{"google client accepted", Google, answer(http.StatusBadRequest, `{"error":"unauthorized_client","error_description":"Unauthorized"}`), ""},
		{"microsoft no directory", Microsoft, answer(http.StatusBadRequest, `{"error":"invalid_request","error_description":"AADSTS90002: Tenant 'x' not found.","error_codes":[90002]}`), ProblemClientID},
		{"microsoft expired secret", Microsoft, answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"AADSTS7000222: The provided client secret keys are expired."}`), ProblemSecret},
		{"microsoft other refusal", Microsoft, answer(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"AADSTS53003: Access has been blocked by Conditional Access policies.","error_codes":[53003]}`), ProblemClientID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			t.Cleanup(srv.Close)
			s := NewStore(&config.Config{}, secretstest.Keyring(t), NewSet(nil), WithTestEndpoint(func(string, string) string { return srv.URL }))
			s.client = srv.Client()
			if got, err := s.Test(context.Background(), tc.provider, rightID, rightSecret, "", appDirectory); err != nil || got != tc.want {
				t.Errorf("%q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A token endpoint that can't be reached, or that doesn't answer in time,
// is unreachable.
func TestRegistrationTestNoAnswer(t *testing.T) {
	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(stop) })
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)

	for _, tc := range []struct {
		name   string
		url    string
		client *http.Client
	}{
		{"refused", closed.URL, closed.Client()},
		{"timeout", slow.URL, &http.Client{Timeout: 50 * time.Millisecond}},
		{"bad certificate", untrusted.URL, &http.Client{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore(&config.Config{}, secretstest.Keyring(t), NewSet(nil), WithTestEndpoint(func(string, string) string { return tc.url }))
			s.client = tc.client
			if got, err := s.Test(context.Background(), Google, rightID, rightSecret, "", ""); err != nil || got != ProblemUnreachable {
				t.Errorf("%q, %v; want unreachable", got, err)
			}
		})
	}
}

// A Microsoft tenant naming many directories is tested in the app's own
// directory, which is required and never saved; one directory is tested
// in itself and any directory given is ignored.
func TestRegistrationTestDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, tenant, directory string
		wantErr                 error
		wantProblem, wantAsked  string
	}{
		{"common in the app's directory", "common", appDirectory, nil, "", appDirectory},
		{"organizations in the app's directory", "organizations", appDirectory, nil, "", appDirectory},
		{"consumers in the app's directory", "consumers", appDirectory, nil, "", appDirectory},
		{"no tenant is common", "", appDirectory, nil, "", appDirectory},
		{"common in another directory", "common", "contoso.example.com", nil, ProblemClientID, "contoso.example.com"},
		{"common without a directory", "common", "", ErrDirectoryNeeded, "", ""},
		{"organizations without a directory", "organizations", "", ErrDirectoryNeeded, "", ""},
		{"consumers without a directory", "consumers", "", ErrDirectoryNeeded, "", ""},
		{"a directory that is many", "common", "organizations", ErrDirectoryNeeded, "", ""},
		{"a directory that can't be one", "common", "a b", ErrDirectoryNeeded, "", ""},
		{"one directory", appDirectory, "", nil, "", appDirectory},
		{"one directory ignores another", appDirectory, "contoso.example.com", nil, "", appDirectory},
		{"one other directory", "contoso.example.com", appDirectory, nil, ProblemClientID, "contoso.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreFixture(t, "")
			ctx := context.Background()
			problem, err := f.store.Test(ctx, Microsoft, rightID, rightSecret, tc.tenant, tc.directory)
			if !errors.Is(err, tc.wantErr) || problem != tc.wantProblem {
				t.Errorf("test = %q, %v; want %q, %v", problem, err, tc.wantProblem, tc.wantErr)
			}
			err = f.store.Put(ctx, Microsoft, rightID, rightSecret, tc.tenant, tc.directory, "admin-1")
			var failed *ErrTestFailed
			switch {
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Errorf("put = %v; want %v", err, tc.wantErr)
			case tc.wantErr == nil && tc.wantProblem != "" && (!errors.As(err, &failed) || failed.Problem != tc.wantProblem):
				t.Errorf("put = %v; want problem %q", err, tc.wantProblem)
			case tc.wantErr == nil && tc.wantProblem == "" && err != nil:
				t.Errorf("put = %v", err)
			}
			f.regs.mu.Lock()
			asked := append([]string(nil), f.regs.tenants...)
			f.regs.mu.Unlock()
			for _, at := range asked {
				if at != tc.wantAsked {
					t.Errorf("asked in %q; want %q", at, tc.wantAsked)
				}
			}
			if tc.wantAsked != "" && len(asked) != 2 {
				t.Errorf("asked %d times; want 2", len(asked))
			}
			if tc.wantAsked == "" && len(asked) != 0 {
				t.Errorf("asked in %v; want no request", asked)
			}
			row, saved := f.settings.rows[Microsoft]
			if saved != (tc.wantErr == nil && tc.wantProblem == "") {
				t.Fatalf("saved = %v", saved)
			}
			if saved && row.Tenant != tc.tenant {
				t.Errorf("saved tenant = %q; want %q, never the directory", row.Tenant, tc.tenant)
			}
		})
	}
}

func TestPutSwapsLiveAndSeals(t *testing.T) {
	f := newStoreFixture(t, "")
	ctx := context.Background()
	if f.set.Get(Microsoft) != nil {
		t.Fatal("a provider before any was set")
	}
	var failed *ErrTestFailed
	if err := f.store.Put(ctx, Microsoft, rightID, "wrong-secret", "organizations", appDirectory, "admin-1"); !errors.As(err, &failed) || failed.Problem != ProblemSecret {
		t.Fatalf("wrong secret: %v", err)
	}
	if len(f.settings.rows) != 0 || f.set.Get(Microsoft) != nil {
		t.Fatal("a refused registration was saved")
	}
	if err := f.store.Put(ctx, Microsoft, rightID, rightSecret, "organizations", appDirectory, "admin-1"); err != nil {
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
	if problem, err := f.store.Test(ctx, Microsoft, rightID, "", "organizations", appDirectory); err != nil || problem != "" {
		t.Errorf("test with the stored secret: %q, %v", problem, err)
	}
	if err := f.store.Put(ctx, Microsoft, rightID, "", "common", appDirectory, "admin-1"); err != nil {
		t.Fatalf("keep the secret: %v", err)
	}
	if p := f.set.Get(Microsoft); p == nil || p.oauth.ClientSecret != rightSecret {
		t.Error("the kept secret isn't in service")
	}
	// Without one stored, an empty secret is the problem.
	if problem, err := f.store.Test(ctx, Google, rightID, "", "", ""); err != nil || problem != ProblemSecret {
		t.Errorf("test without any secret: %q, %v", problem, err)
	}
	if err := f.store.Put(ctx, Google, rightID, "", "", "", "admin-1"); !errors.As(err, &failed) || failed.Problem != ProblemSecret {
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
	if err := f.store.Put(ctx, Google, rightID, rightSecret, "ignored", "", "admin-1"); err != nil {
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
