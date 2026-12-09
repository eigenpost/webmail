package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

const appPasswordValue = "epap_dGhpcyBpcyBub3QgYSByZWFsIGFwcCBwYXNzd29yZA"

// fakeAppPasswordService is the identity service as the routes see it.
type fakeAppPasswordService struct {
	mu    sync.Mutex
	items []identity.AppPassword
	// err answers every call instead when set.
	err   error
	calls []string
}

func (f *fakeAppPasswordService) ListAppPasswords(_ context.Context, userID, accountID string) ([]identity.AppPassword, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "list "+userID+" "+accountID)
	if f.err != nil {
		return nil, f.err
	}
	return append([]identity.AppPassword(nil), f.items...), nil
}

func (f *fakeAppPasswordService) CreateAppPassword(_ context.Context, userID, accountID, name, scope string) (identity.AppPassword, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "create "+userID+" "+accountID+" "+name+" "+scope)
	if f.err != nil {
		return identity.AppPassword{}, "", f.err
	}
	p := identity.AppPassword{ID: int64(len(f.items) + 1), Name: name, Scope: scope, Created: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	f.items = append(f.items, p)
	return p, appPasswordValue, nil
}

func (f *fakeAppPasswordService) RemoveAppPassword(_ context.Context, userID, accountID string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("remove %s %s %d", userID, accountID, id))
	if f.err != nil {
		return f.err
	}
	for i, p := range f.items {
		if p.ID == id {
			f.items = append(f.items[:i:i], f.items[i+1:]...)
			return nil
		}
	}
	return identity.ErrNotFound
}

// fakeGrants takes the one grant "good-grant" of user-1 for app_password,
// used up when the action works, as the auth service does.
type fakeGrants struct {
	mu   sync.Mutex
	used bool
}

func (g *fakeGrants) WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error {
	g.mu.Lock()
	ok := !g.used && token == "good-grant" && userID == "user-1" && action == auth.ActionAppPassword
	g.mu.Unlock()
	if !ok {
		return auth.ErrVerificationRequired
	}
	if err := do(ctx); err != nil {
		return err
	}
	g.mu.Lock()
	g.used = true
	g.mu.Unlock()
	return nil
}

func eigenpostAccount() auth.MailAccount {
	smtpHost, smtpPort, smtpTLS, smtpUser := "mail.example.org", 465, imap.TLSModeTLS, "alice@example.org"
	return auth.MailAccount{
		ID: "acct-1", OwnerUserID: "user-1", SignInKind: auth.SignInEigenpost,
		IMAPHost: "mail.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: "alice@example.org",
		SMTPHost: &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &smtpUser,
	}
}

type appPasswordRig struct {
	t       *testing.T
	handler http.Handler
	account auth.MailAccount
}

func newAppPasswordRig(t *testing.T, d AppPasswords, account auth.MailAccount) *appPasswordRig {
	return &appPasswordRig{t: t, handler: NewAppPasswordHandlers(d), account: account}
}

func (rig *appPasswordRig) do(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	rig.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			rig.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "/api/v1/accounts/"+rig.account.ID+path, reader)
	req = req.WithContext(withAccountContext(withUserContext(req.Context(), auth.User{ID: rig.account.OwnerUserID}), rig.account))
	rec := httptest.NewRecorder()
	rig.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			rig.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body.String())
		}
	}
	return rec, out
}

func (rig *appPasswordRig) expect(method, path string, body any, status int, code string) map[string]any {
	rig.t.Helper()
	rec, out := rig.do(method, path, body)
	if rec.Code != status || (code != "" && out["error"] != code) {
		rig.t.Fatalf("%s %s = %d %v, want %d %s", method, path, rec.Code, out, status, code)
	}
	return out
}

func TestAppPasswordsOnlyForTheBundledServer(t *testing.T) {
	t.Parallel()
	service := &fakeAppPasswordService{}
	for _, kind := range []string{auth.SignInPassword, auth.SignInGoogle, auth.SignInMicrosoft} {
		account := eigenpostAccount()
		account.SignInKind = kind
		rig := newAppPasswordRig(t, AppPasswords{Service: service, Grants: &fakeGrants{}}, account)
		got := rig.expect("GET", "/app-passwords", nil, 200, "")
		if got["appPasswords"] != false || len(got["items"].([]any)) != 0 {
			t.Errorf("%s: list = %v", kind, got)
		}
		rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": "Phone", "scope": "mail"}, 409, "not_supported")
		rig.expect("DELETE", "/app-passwords/1", nil, 409, "not_supported")
	}
	if len(service.calls) != 0 {
		t.Errorf("the identity service was asked: %v", service.calls)
	}
}

func TestAppPasswordsListCreateRemove(t *testing.T) {
	// Not parallel: it reads the default logger to show the value never reaches it.
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	service := &fakeAppPasswordService{items: []identity.AppPassword{{
		ID: 4, Name: "Laptop", Scope: identity.ScopeBoth, Created: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		LastUsed: time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC), LastAddress: "192.0.2.7",
	}}}
	grants := &fakeGrants{}
	rig := newAppPasswordRig(t, AppPasswords{
		Service: service, Grants: grants,
		CalDAV: func(a auth.MailAccount) string { return "https://" + a.IMAPHost + "/dav/cal/" },
	}, eigenpostAccount())

	listed := rig.expect("GET", "/app-passwords", nil, 200, "")
	items := listed["items"].([]any)
	if listed["appPasswords"] != true || len(items) != 1 {
		t.Fatalf("list = %v", listed)
	}
	want := map[string]any{"id": "4", "name": "Laptop", "scope": "both", "createdAt": "2026-12-01T09:00:00Z", "lastUsedAt": "2026-12-08T09:30:00Z", "lastAddress": "192.0.2.7"}
	if fmt.Sprint(items[0]) != fmt.Sprint(want) {
		t.Errorf("item = %v, want %v", items[0], want)
	}

	// Without a grant, or with one for something else: nothing is made.
	rig.expect("POST", "/app-passwords", map[string]string{"name": "Phone", "scope": "calendar"}, 403, "verification_required")
	rig.expect("POST", "/app-passwords", map[string]string{"grant": "other", "name": "Phone", "scope": "calendar"}, 403, "verification_required")
	for _, tc := range []struct{ name, scope, field string }{
		{"", "mail", "name"},
		{"   ", "mail", "name"},
		{strings.Repeat("x", 65), "mail", "name"},
		{"tab\there", "mail", "name"},
		{"Phone", "", "scope"},
		{"Phone", "everything", "scope"},
	} {
		got := rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": tc.name, "scope": tc.scope}, 400, "invalid_request")
		if got["field"] != tc.field {
			t.Errorf("name %q scope %q: field = %v, want %s", tc.name, tc.scope, got["field"], tc.field)
		}
	}
	if len(service.calls) != 1 {
		t.Fatalf("calls = %v, want the list only", service.calls)
	}

	rec, created := rig.do("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": " Phone ", "scope": "calendar"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %v", rec.Code, created)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if created["password"] != appPasswordValue || created["name"] != "Phone" || created["scope"] != "calendar" ||
		created["id"] != "2" || created["lastUsedAt"] != nil || created["lastAddress"] != "" || created["createdAt"] != "2026-12-09T10:00:00Z" {
		t.Errorf("created = %v", created)
	}
	settings, _ := json.Marshal(created["settings"])
	wantSettings := `{"caldav":{"url":"https://mail.example.org/dav/cal/"},"imap":{"host":"mail.example.org","port":993,"tls":true},"smtp":{"host":"mail.example.org","port":465,"tls":true},"username":"alice@example.org"}`
	if string(settings) != wantSettings {
		t.Errorf("settings = %s\nwant       %s", settings, wantSettings)
	}
	if got := service.calls[len(service.calls)-1]; got != "create user-1 acct-1 Phone calendar" {
		t.Errorf("call = %q", got)
	}
	// The grant is used up.
	rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": "Tablet", "scope": "mail"}, 403, "verification_required")

	rig.expect("DELETE", "/app-passwords/2", nil, 204, "")
	rig.expect("DELETE", "/app-passwords/2", nil, 404, "not_found")
	rig.expect("DELETE", "/app-passwords/not-a-number", nil, 404, "not_found")
	if got := rig.expect("GET", "/app-passwords", nil, 200, ""); len(got["items"].([]any)) != 1 {
		t.Errorf("after remove = %v", got)
	}

	if strings.Contains(logged.String(), appPasswordValue) {
		t.Error("the app password reached the log")
	}
}

// A device gets mox's public listeners, never the private link Eigenpost itself
// uses (here STARTTLS on unset ports).
func TestAppPasswordsSettingsArePublicListeners(t *testing.T) {
	t.Parallel()
	account := eigenpostAccount()
	account.IMAPPort, account.IMAPTLSMode = 0, imap.TLSModeStartTLS
	starttls := imap.TLSModeStartTLS
	account.SMTPPort, account.SMTPTLSMode = nil, &starttls
	rig := newAppPasswordRig(t, AppPasswords{
		Service: &fakeAppPasswordService{}, Grants: &fakeGrants{},
		CalDAV: func(auth.MailAccount) string { return "" },
	}, account)
	created := rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": "Laptop", "scope": "mail"}, 201, "")
	settings, _ := json.Marshal(created["settings"])
	want := `{"caldav":null,"imap":{"host":"mail.example.org","port":993,"tls":true},"smtp":{"host":"mail.example.org","port":465,"tls":true},"username":"alice@example.org"}`
	if string(settings) != want {
		t.Errorf("settings = %s\nwant       %s", settings, want)
	}
}

func TestAppPasswordsErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"name taken", fmt.Errorf("identity: creating: %w", identity.ErrExists), 409, "exists"},
		{"name refused", fmt.Errorf("identity: creating: %w", identity.ErrInvalidRequest), 400, "invalid_request"},
		{"sign in again", fmt.Errorf("identity: refresh: %w", identity.ErrCredentials), 409, "reauth_required"},
		{"renewed token refused", fmt.Errorf("%w: %w", identity.ErrInvalidGrant, identity.ErrInvalidToken), 409, "reauth_required"},
		{"service down", fmt.Errorf("identity: creating: %w", identity.ErrUnavailable), 502, "imap_unavailable"},
		{"service limit", &identity.TooManyAttemptsError{RetryAfter: time.Minute}, 502, "imap_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			grants := &fakeGrants{}
			rig := newAppPasswordRig(t, AppPasswords{Service: &fakeAppPasswordService{err: tc.err}, Grants: grants}, eigenpostAccount())
			rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": "Phone", "scope": "mail"}, tc.status, tc.code)
			if grants.used {
				t.Error("a refused create used up the grant")
			}
			if tc.code != "exists" && tc.code != "invalid_request" {
				rig.expect("GET", "/app-passwords", nil, tc.status, tc.code)
				rig.expect("DELETE", "/app-passwords/1", nil, tc.status, tc.code)
			}
		})
	}
}

// An eigenpost mailbox while the identity service isn't set up holds nothing
// to sign in with: as its mail does, it asks to sign in again.
func TestAppPasswordsWithoutTheIdentityService(t *testing.T) {
	t.Parallel()
	rig := newAppPasswordRig(t, AppPasswords{Grants: &fakeGrants{}}, eigenpostAccount())
	rig.expect("GET", "/app-passwords", nil, 409, "reauth_required")
	rig.expect("POST", "/app-passwords", map[string]string{"grant": "good-grant", "name": "Phone", "scope": "mail"}, 409, "reauth_required")
	rig.expect("DELETE", "/app-passwords/1", nil, 409, "reauth_required")
}
