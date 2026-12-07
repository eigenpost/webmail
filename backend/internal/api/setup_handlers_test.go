package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/setup"
)

// memSetupStore keeps setup's state, and who is an administrator, in memory.
type memSetupStore struct {
	mu     sync.Mutex
	state  *setup.State
	users  bool
	admins []string
}

func (m *memSetupStore) Load(context.Context) (setup.State, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return setup.State{}, false, nil
	}
	return *m.state, true, nil
}

func (m *memSetupStore) Init(_ context.Context, step string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		m.state = &setup.State{Step: step}
	}
	return nil
}

func (m *memSetupStore) People(context.Context) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.users || len(m.admins) > 0, len(m.admins) > 0, nil
}

func (m *memSetupStore) SetCode(_ context.Context, hash []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.CodeHash = hash
	return nil
}

func (m *memSetupStore) Advance(_ context.Context, from []string, to, server string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(from, m.state.Step) {
		return false, nil
	}
	m.state.Step = to
	if server != "" {
		m.state.Server = server
	}
	return true, nil
}

func (m *memSetupStore) Claim(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.admins) > 0 || !slices.Contains([]string{setup.StepCode, setup.StepServer, setup.StepAdministrator}, m.state.Step) {
		return setup.ErrDone
	}
	m.admins = append(m.admins, userID)
	m.state.Step = setup.StepSignIn
	return nil
}

func (m *memSetupStore) Finish(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Step, m.state.CodeHash = setup.StepDone, nil
	return nil
}

// setupAuth signs in anyone with the password "right-password-1" (and any
// mailbox the fake mox has with its own), and counts sign-outs.
type setupAuth struct {
	mu      sync.Mutex
	fake    *moxtest.Server
	logins  []string
	logouts []string
}

func (a *setupAuth) Login(_ context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ok := req.Password == "right-password-1" || (a.fake != nil && a.fake.SignsIn(req.Email, req.Password))
	if !ok {
		return auth.LoginResult{}, auth.ErrInvalidCredentials
	}
	a.logins = append(a.logins, req.Email)
	return auth.LoginResult{
		Session:     auth.Session{Token: "session-" + req.Email, UserID: "user-" + req.Email, ExpiresAt: time.Now().Add(time.Hour)},
		AccessToken: "access-" + req.Email, AccessTokenExpiresAt: time.Now().Add(time.Minute),
	}, nil
}

func (a *setupAuth) Logout(_ context.Context, token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logouts = append(a.logouts, token)
	return nil
}

type setupFixture struct {
	t       *testing.T
	store   *memSetupStore
	state   *setup.Service
	code    string
	auth    *setupAuth
	fake    *moxtest.Server
	cfg     *config.Config
	handler http.Handler
	finish  http.Handler
	cookie  *http.Cookie
	tested  []config.Server
}

var setupCodeLog = regexp.MustCompile(`setupCode=([A-Z0-9-]+)`)

// newSetupFixture starts setup on a fresh install, with the bundled server or
// without, and limits wrong codes to three.
func newSetupFixture(t *testing.T, bundled bool, store *memSetupStore) *setupFixture {
	t.Helper()
	f := &setupFixture{t: t, store: store, auth: &setupAuth{}}
	var logs bytes.Buffer
	var err error
	f.state, err = setup.Start(context.Background(), store, t.TempDir(), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if m := setupCodeLog.FindStringSubmatch(logs.String()); m != nil {
		f.code = m[1]
	}
	cfg, settingsStore, _ := newSettingsStore(t, `{}`)
	f.cfg = cfg
	d := Setup{
		State: f.state, Auth: f.auth, Settings: settingsStore,
		Discover: func(_ context.Context, domain string) (config.Server, error) {
			if domain != "example.org" {
				return config.Server{}, discovery.ErrNotFound
			}
			return config.Server{IMAP: config.Endpoint{Host: "imap.example.org", Port: 993, TLS: config.TLS}, SMTP: config.Endpoint{Host: "smtp.example.org", Port: 465, TLS: config.TLS}}, nil
		},
		Test: func(_ context.Context, s config.Server) string {
			f.tested = append(f.tested, s)
			if s.SMTP.Host == "down.example.org" {
				return "smtp"
			}
			return ""
		},
		Limiter: auth.NewLimiter(config.Limit{Attempts: 3, Window: time.Minute}),
	}
	if bundled {
		f.fake = moxtest.New(t)
		f.auth.fake = f.fake
		mox, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
		if err != nil {
			t.Fatal(err)
		}
		d.Bundled = mox
		d.BundledServer = &config.Server{IMAP: config.Endpoint{Host: "mail.example.com", Port: 993, TLS: config.TLS}, SMTP: config.Endpoint{Host: "mail.example.com", Port: 465, TLS: config.TLS}}
		d.RefreshBundled = func(context.Context) error { return nil }
		d.PublicAddresses = func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10")}
		}
	}
	f.handler = NewSetupHandlers(d)
	f.finish = NewSetupFinishHandler(SetupFinish{Auth: &setupAdminCheck{store: store}, State: f.state, Activity: &memActivity{}})
	return f
}

// setupAdminCheck counts setup's administrators as administrators.
type setupAdminCheck struct{ store *memSetupStore }

func (c *setupAdminCheck) RequireAdministrator(_ context.Context, userID string) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if !slices.Contains(c.store.admins, userID) {
		return auth.ErrNotAdministrator
	}
	return nil
}

// do sends a request from ip with the fixture's setup cookie, if any.
func (f *setupFixture) do(method, path, body, ip string) (*httptest.ResponseRecorder, map[string]any) {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = ip + ":40000"
	if f.cookie != nil {
		req.AddCookie(f.cookie)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec, out
}

func (f *setupFixture) expect(method, path, body string, status int, code string) map[string]any {
	f.t.Helper()
	rec, out := f.do(method, path, body, "192.0.2.1")
	if rec.Code != status || (code != "" && out["error"] != code) {
		f.t.Fatalf("%s %s = %d %v, want %d %s", method, path, rec.Code, out, status, code)
	}
	return out
}

// giveCode sends the right code and keeps the cookie.
func (f *setupFixture) giveCode() {
	f.t.Helper()
	rec, out := f.do("POST", "/api/v1/setup/code", `{"code":"`+strings.ToLower(f.code)+`"}`, "192.0.2.9")
	if rec.Code != http.StatusNoContent {
		f.t.Fatalf("code = %d %v", rec.Code, out)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == setup.CookieName {
			f.cookie = c
		}
	}
	if f.cookie == nil || !f.cookie.HttpOnly || f.cookie.SameSite != http.SameSiteStrictMode || f.cookie.Domain != "" || f.cookie.MaxAge != 3600 {
		f.t.Fatalf("cookie = %+v", f.cookie)
	}
}

// Only the code opens setup; wrong codes count as failed sign-ins do.
func TestSetupCodeGate(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, true, &memSetupStore{})
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["needed"] != true || out["step"] != "code" || out["bundled"] != true ||
		!reflect.DeepEqual(out["publicAddresses"], map[string]any{"ipv4": "192.0.2.10", "ipv6": nil}) || out["passwordMinLength"] != float64(8) {
		t.Fatalf("GET = %v", out)
	}
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 403, "setup_code_invalid")
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.com","password":"right-password-1"}`, 403, "setup_code_invalid")
	f.cookie = &http.Cookie{Name: setup.CookieName, Value: "4102444800.forged"}
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 403, "setup_code_invalid")
	f.cookie = nil

	for range 3 {
		f.expect("POST", "/api/v1/setup/code", `{"code":"AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"}`, 403, "setup_code_invalid")
	}
	rec, out := f.do("POST", "/api/v1/setup/code", `{"code":"`+f.code+`"}`, "192.0.2.1")
	if rec.Code != http.StatusTooManyRequests || out["error"] != "too_many_attempts" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("over the limit = %d %v", rec.Code, out)
	}
	// Another client isn't held up, and the right code passes.
	rec, _ = f.do("POST", "/api/v1/setup/code", `{"code":"`+f.code+`"}`, "192.0.2.2")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("the right code from elsewhere = %d", rec.Code)
	}
	f.giveCode()
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "server" {
		t.Errorf("GET with the cookie = %v", out)
	}
	// Another browser, without the code, starts at the code.
	cookie := f.cookie
	f.cookie = nil
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "code" {
		t.Errorf("GET without the cookie = %v", out)
	}
	f.cookie = cookie
}

// On the bundled server: the mailbox (and its domain) are made on mox, the
// person signs in and becomes the first administrator; then the code stops
// working, and setup ends with finish.
func TestSetupBundled(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, true, &memSetupStore{})
	f.giveCode()
	out := f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 200, "")
	if out["imap"].(map[string]any)["host"] != "mail.example.com" || out["sieve"] != nil {
		t.Errorf("server = %v", out)
	}
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "administrator" {
		t.Errorf("step = %v", out)
	}
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.com","password":"Sh0rt!x"}`, 422, "password_rejected")
	const password = "Alice-strong-password-1"
	rec, out := f.do("POST", "/api/v1/setup/administrator", `{"address":"Alice@Example.com","password":"`+password+`"}`, "192.0.2.1")
	if rec.Code != 200 || out["accessToken"] != "access-alice@example.com" || out["status"] != "ok" {
		t.Fatalf("administrator = %d %v", rec.Code, out)
	}
	if !slices.ContainsFunc(rec.Result().Cookies(), func(c *http.Cookie) bool {
		return c.Name == auth.SessionCookieName && c.Value == "session-alice@example.com"
	}) {
		t.Error("no session cookie")
	}
	if !f.fake.SignsIn("alice@example.com", password) {
		t.Error("the mailbox isn't on mox")
	}
	if !slices.Equal(f.store.admins, []string{"user-alice@example.com"}) {
		t.Errorf("administrators = %v", f.store.admins)
	}
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "signin" || out["needed"] != true {
		t.Errorf("after the administrator = %v", out)
	}
	// Another try finds setup past this step.
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"bob@example.com","password":"Bob-strong-password-1"}`, 409, "setup_done")
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 409, "setup_done")
	if f.fake.SignsIn("bob@example.com", "Bob-strong-password-1") {
		t.Error("a second mailbox was made")
	}

	// Finish, as the administrator.
	req := httptest.NewRequest("POST", "/api/v1/admin/setup/finish", nil)
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: "user-bob@example.com"}))
	rec = httptest.NewRecorder()
	f.finish.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("finish by someone else = %d", rec.Code)
	}
	req = req.WithContext(withUserContext(context.Background(), auth.User{ID: "user-alice@example.com"}))
	rec = httptest.NewRecorder()
	f.finish.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["needed"] != false || out["step"] != "done" {
		t.Errorf("after finish = %v", out)
	}
	f.expect("POST", "/api/v1/setup/code", `{"code":"`+f.code+`"}`, 404, "not_found")
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 404, "not_found")
	rec = httptest.NewRecorder()
	f.finish.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("finish again = %d", rec.Code)
	}
}

// A server Eigenpost didn't install: found from its domain or given outright,
// tested, and made the default; the administrator signs in there.
func TestSetupExisting(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, false, &memSetupStore{})
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["bundled"] != false || !reflect.DeepEqual(out["publicAddresses"], map[string]any{"ipv4": nil, "ipv6": nil}) ||
		out["passwordMinLength"] != nil {
		t.Errorf("GET = %v", out)
	}
	f.giveCode()
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 400, "invalid_request")
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.org","password":"right-password-1"}`, 400, "invalid_request")
	// Nothing found isn't a server that doesn't answer.
	f.expect("POST", "/api/v1/setup/server", `{"kind":"existing","domain":"example.net"}`, 404, "not_found")
	out := f.expect("POST", "/api/v1/setup/server", `{"kind":"existing","imap":{"host":"imap.example.net","port":993,"tls":"tls"},"smtp":{"host":"down.example.org","port":465,"tls":"tls"}}`, 422, "mail_server_unreachable")
	if out["which"] != "smtp" {
		t.Errorf("SMTP down = %v", out)
	}
	if _, ok := f.cfg.ServerFor("example.net"); ok {
		t.Error("a server that failed its test was kept")
	}
	out = f.expect("POST", "/api/v1/setup/server", `{"kind":"existing","domain":"Example.ORG"}`, 200, "")
	if out["smtp"].(map[string]any)["host"] != "smtp.example.org" {
		t.Errorf("found = %v", out)
	}
	if s, ok := f.cfg.ServerFor("anything.example"); !ok || s.IMAP.Host != "imap.example.org" || !s.IsDefault {
		t.Errorf("the default = %+v, %v", s, ok)
	}
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.org","password":"wrong"}`, 401, "invalid_credentials")
	rec, out := f.do("POST", "/api/v1/setup/administrator", `{"address":"alice@example.org","password":"right-password-1"}`, "192.0.2.1")
	if rec.Code != 200 || out["accessToken"] != "access-alice@example.org" {
		t.Fatalf("administrator = %d %v", rec.Code, out)
	}
	if !slices.Equal(f.store.admins, []string{"user-alice@example.org"}) {
		t.Errorf("administrators = %v", f.store.admins)
	}
}

// Two people at the administrator step at once: one becomes the first
// administrator, the other is told setup is done and signed in nowhere.
func TestSetupRace(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, false, &memSetupStore{})
	f.giveCode()
	f.expect("POST", "/api/v1/setup/server", `{"kind":"existing","domain":"example.org"}`, 200, "")
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, _ := f.do("POST", "/api/v1/setup/administrator", `{"address":"user`+string(rune('a'+i))+`@example.org","password":"right-password-1"}`, "192.0.2.1")
			codes[i] = rec.Code
		}()
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409, 409, 409, 409, 409}) {
		t.Errorf("answers = %v", codes)
	}
	if len(f.store.admins) != 1 || len(f.auth.logins) != 1 {
		t.Errorf("administrators %v, sign-ins %v", f.store.admins, f.auth.logins)
	}
}

// An install that had people before this version reports no setup, and its
// routes answer as if there were none.
func TestSetupExistingInstall(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, true, &memSetupStore{users: true, admins: []string{"user-1"}})
	if f.code != "" {
		t.Error("a code was made")
	}
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["needed"] != false || out["step"] != "done" {
		t.Errorf("GET = %v", out)
	}
	f.expect("POST", "/api/v1/setup/code", `{"code":"AAAA"}`, 404, "not_found")
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 404, "not_found")
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.com","password":"x"}`, 404, "not_found")
}

// Setup interrupted after the mailbox was made resumes: the mailbox is
// signed in to as it is.
func TestSetupResume(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, true, &memSetupStore{})
	f.giveCode()
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 200, "")
	mox, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := mox.DomainAdd(ctx, "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	const password = "Alice-strong-password-2"
	if err := mox.CreateMailbox(ctx, "alice@example.com", password); err != nil {
		t.Fatal(err)
	}
	// A fresh browser with the code resumes at the administrator.
	f.cookie = nil
	f.giveCode()
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "administrator" {
		t.Errorf("resumed at %v", out)
	}
	f.expect("POST", "/api/v1/setup/administrator", `{"address":"alice@example.com","password":"`+password+`"}`, 200, "")
}

// The shortest password is the bundled server's while it's the one chosen;
// another server's rule isn't known.
func TestSetupPasswordMinLength(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t, true, &memSetupStore{})
	f.giveCode()
	f.expect("POST", "/api/v1/setup/server", `{"kind":"bundled"}`, 200, "")
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["passwordMinLength"] != float64(8) {
		t.Errorf("bundled chosen = %v", out)
	}
	f = newSetupFixture(t, true, &memSetupStore{})
	f.giveCode()
	f.expect("POST", "/api/v1/setup/server", `{"kind":"existing","domain":"example.org"}`, 200, "")
	if out := f.expect("GET", "/api/v1/setup", "", 200, ""); out["step"] != "administrator" || out["passwordMinLength"] != nil {
		t.Errorf("another server chosen = %v", out)
	}
}
