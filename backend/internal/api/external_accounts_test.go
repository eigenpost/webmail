package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/external"
)

// switchRules are outside-service rules a test changes as it goes: the
// providers that may sign in at each host ("*" for every host), and those
// turned off for adding.
type switchRules struct {
	mu     sync.Mutex
	signIn map[string]string // provider -> host it may sign in at, "*" for any
	noAdd  map[string]bool
}

func (s *switchRules) MaySignIn(service, host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.signIn[service]
	return !ok || at == "*" || at == host
}

func (s *switchRules) MayAdd(service string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.noAdd[service]
}

// ListsRuleOut rules nothing out: these tests are about the rules.
func (s *switchRules) ListsRuleOut(context.Context, []string) (signIn, addAccount map[string]bool) {
	return nil, nil
}

func (s *switchRules) set(signIn map[string]string, noAdd map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signIn, s.noAdd = signIn, noAdd
}

// The options narrow the providers set up for the requesting host.
func TestOptionsNarrowedByExternalRules(t *testing.T) {
	rules := &switchRules{}
	rules.set(map[string]string{"google": "mail.example.org"}, map[string]bool{"microsoft": true})
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} }, rules, nil)
	for host, want := range map[string]string{
		"mail.example.org": `{"addAccount":["google"],"forgotPassword":false,"providers":["google","microsoft"],"signIn":["google","microsoft"]}`,
		"mail.example.net": `{"addAccount":["google"],"forgotPassword":false,"providers":["google","microsoft"],"signIn":["microsoft"]}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://"+host+"/api/v1/auth/options", nil))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Errorf("at %s: %d %s\nwant %s", host, rec.Code, got, want)
		}
	}

	// None set up: both lists are empty, never null.
	none := NewAccountRecoveryHandlers(&fakeAuthService{}, false, nil, rules, nil)
	rec := httptest.NewRecorder()
	none.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/options", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `{"addAccount":[],"forgotPassword":false,"providers":[],"signIn":[]}` {
		t.Errorf("none set up: %s", got)
	}
}

// The admin app takes only password sign-in: its hosts list no provider to
// sign in with, whatever the rules say; the webmail's hosts are as before.
func TestOptionsOnTheAdminHost(t *testing.T) {
	rules := &switchRules{}
	rules.set(map[string]string{"google": "*", "microsoft": "*"}, nil)
	isAdmin := func(host string) bool { return host == "admin.example.org" }
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} }, rules, isAdmin)
	for host, want := range map[string]string{
		"admin.example.org": `{"addAccount":["google","microsoft"],"forgotPassword":false,"providers":["google","microsoft"],"signIn":[]}`,
		"mail.example.org":  `{"addAccount":["google","microsoft"],"forgotPassword":false,"providers":["google","microsoft"],"signIn":["google","microsoft"]}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://"+host+"/api/v1/auth/options", nil))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Errorf("at %s: %d %s\nwant %s", host, rec.Code, got, want)
		}
	}
}

// The options against the real rules: the contract's example.
func TestOptionsWithPolicy(t *testing.T) {
	cfg, err := config.Parse([]byte(`
signin:
  allow: ["example.org"]
externalAccounts:
  services:
    microsoft: {signIn: {mode: some, domains: [example.net]}}
`))
	if err != nil {
		t.Fatal(err)
	}
	// example.org's mail is at Google, so the allow list leaves Google to
	// its rule; Microsoft is refused at this host by its rule (and by the
	// lists).
	mx := &tableMX{records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} },
		external.Policy{Config: cfg, Resolver: mx}, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mail.example.org/api/v1/auth/options", nil))
	var body struct {
		SignIn     []string `json:"signIn"`
		AddAccount []string `json:"addAccount"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if strings.Join(body.SignIn, ",") != "google" || strings.Join(body.AddAccount, ",") != "google,microsoft" {
		t.Errorf("options = %s", rec.Body)
	}
}

// The lists already decide: an allow list naming only a company domain
// whose MX is elsewhere rules Google and Microsoft out of signIn, and a
// block of everything rules them out of addAccount, whatever their rules.
func TestOptionsNarrowedByLists(t *testing.T) {
	cfg, err := config.Parse([]byte(`
signin:
  allow: ["example.org", "alice@hotmail.com"]
addAccount:
  block: ["*"]
`))
	if err != nil {
		t.Fatal(err)
	}
	mx := &tableMX{records: map[string][]*net.MX{"example.org": {{Host: "mail.example.org.", Pref: 10}}}}
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} },
		external.Policy{Config: cfg, Resolver: mx}, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mail.example.org/api/v1/auth/options", nil))
	want := `{"addAccount":[],"forgotPassword":false,"providers":["google","microsoft"],"signIn":["microsoft"]}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Errorf("options: %d %s\nwant %s", rec.Code, got, want)
	}
}

// tableMX answers MX from a table; any other domain doesn't exist.
type tableMX struct {
	records map[string][]*net.MX
}

func (f *tableMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if r, ok := f.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// Provider sign-in where the provider may not sign in at the host answers
// as the sign-in lists do, at start and, when the rule changed meanwhile, at
// the callback, which never reaches the service.
func TestProviderSignInRefusedByExternalRules(t *testing.T) {
	pt := newProviderTest(t)
	rules := &switchRules{}
	pt.h.External = rules
	called := false
	pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) {
		called = true
		return auth.LoginResult{Session: auth.Session{Token: "s"}}, nil
	}

	rules.set(map[string]string{"google": "webmail.example.net"}, nil)
	rec, flow, _ := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?error=invalid_credentials" || flow != nil {
		t.Errorf("start: %d %s, flow cookie %v", rec.Code, rec.Header().Get("Location"), flow != nil)
	}

	// Allowed at start, refused by the callback.
	rules.set(nil, nil)
	rec, flow, q := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound || flow == nil {
		t.Fatalf("start when allowed: %d %s", rec.Code, rec.Body)
	}
	rules.set(map[string]string{"google": "webmail.example.net"}, nil)
	loc, _ := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
	if loc != "/login?error=invalid_credentials" || called {
		t.Errorf("callback: %s, service called %v", loc, called)
	}

	// Signing in at the host the rule names works.
	rules.set(map[string]string{"google": "mail.example.com"}, nil)
	if loc, _ := pt.round("intent=signin&email=alice@gmail.com"); loc != "/" || !called {
		t.Errorf("allowed sign-in: %s, service called %v", loc, called)
	}
}

// Adding or switching to a provider turned off for adding is refused at
// start and at the callback; renewing an account already added still works.
func TestProviderAddRefusedByExternalRules(t *testing.T) {
	pt := newProviderTest(t)
	rules := &switchRules{}
	pt.h.External = rules
	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}
	added := false
	pt.svc.AddProviderAccountFunc = func(string, auth.ProviderLogin) (auth.AccountSummary, error) {
		added = true
		return auth.AccountSummary{ID: "acct-2"}, nil
	}
	pt.svc.RenewProviderAccountFunc = func(string, string, auth.ProviderLogin, bool) (auth.AccountSummary, error) {
		return auth.AccountSummary{ID: "acct-1"}, nil
	}

	rules.set(nil, map[string]bool{"google": true})
	for _, query := range []string{"intent=add", "intent=switch&account=acct-1"} {
		rec, flow, _ := pt.start(query, session)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/settings/accounts?error=external_account_off" || flow != nil {
			t.Errorf("%s: %d %s", query, rec.Code, rec.Header().Get("Location"))
		}
	}
	if loc, _ := pt.round("intent=reauth&account=acct-1", session); loc != "/settings/accounts?done=reauth" {
		t.Errorf("reauth while off: %s", loc)
	}
	// Sign-in isn't adding: it still works.
	pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) {
		return auth.LoginResult{Session: auth.Session{Token: "s"}}, nil
	}
	if loc, _ := pt.round("intent=signin"); loc != "/" {
		t.Errorf("sign-in while adding is off: %s", loc)
	}

	// Turned off between start and callback.
	rules.set(nil, nil)
	rec, flow, q := pt.start("intent=add", session)
	if rec.Code != http.StatusFound || flow == nil {
		t.Fatalf("start when allowed: %d %s", rec.Code, rec.Body)
	}
	rules.set(nil, map[string]bool{"google": true})
	if loc, _ := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow); loc != "/settings/accounts?error=external_account_off" || added {
		t.Errorf("callback: %s, added %v", loc, added)
	}
}

// POST /api/v1/accounts refuses an address of a service turned off for
// adding with 403 external_account_off and the service, before any lookup
// or connection, in both shapes.
func TestAddAccountRefusedByExternalRules(t *testing.T) {
	cfg, err := config.Parse([]byte(`
externalAccounts:
  services:
    yahoo: {addAccount: false}
`))
	if err != nil {
		t.Fatal(err)
	}
	rig := newAddAccountRig(t, auth.WithExternalAccounts(external.Policy{Config: cfg}))
	for name, body := range map[string]string{
		"short shape": `{"email": "Alice@Yahoo.co.uk", "password": "hunter3"}`,
		"full shape":  rig.fullShape("imap.example.com", 993, "alice@ymail.com"),
	} {
		rec := rig.do(t, http.MethodPost, "/api/v1/accounts", body)
		wantError(t, rec, http.StatusForbidden, "external_account_off")
		var got struct {
			Service string `json:"service"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Service != "yahoo" {
			t.Errorf("%s: service %q (%v)", name, got.Service, err)
		}
	}
	if n := rig.resolver.calls.Load(); n != 0 {
		t.Errorf("resolver asked %d times", n)
	}
	if n := rig.dial.asked.Load(); n != 0 {
		t.Errorf("dialer asked %d times", n)
	}
	if n := len(rig.store.all()); n != 0 {
		t.Errorf("%d accounts stored", n)
	}

	// Another service still adds.
	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": "alice@gmx.de", "password": "hunter3"}`)
	if rec.Code != http.StatusCreated {
		t.Errorf("gmx: %d %s", rec.Code, rec.Body)
	}
}

// The rules are interfaces the policy fills.
var (
	_ ExternalAccountRules  = external.Policy{}
	_ ExternalOptionRules   = external.Policy{}
	_ auth.ExternalAccounts = external.Policy{}
)

// The effect route answers every service in table order: false where the
// lists rule it out, whatever its rule says; administrators only.
func TestExternalAccountsEffect(t *testing.T) {
	cfg, err := config.Parse([]byte(`
signin:
  allow: ["example.org", "bob@yahoo.fr"]
addAccount:
  block: ["*"]
externalAccounts:
  services:
    google: {enabled: false}
`))
	if err != nil {
		t.Fatal(err)
	}
	mx := &tableMX{records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	policy := external.Policy{Config: cfg, Resolver: mx}
	effect := func(d SettingsAdmin, userID string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings/externalAccounts/effect", nil)
		if userID != "" {
			req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
		}
		rec := httptest.NewRecorder()
		NewSettingsAdminHandlers(d).ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}

	code, body := effect(SettingsAdmin{Auth: &mailAdminAuth{}, ExternalLists: policy.ListsRuleOut}, adminID)
	want := `{"services":{` +
		`"google":{"signIn":true,"addAccount":false},` +
		`"microsoft":{"signIn":false,"addAccount":false},` +
		`"yahoo":{"signIn":true,"addAccount":false},` +
		`"icloud":{"signIn":false,"addAccount":false},` +
		`"fastmail":{"signIn":false,"addAccount":false},` +
		`"zoho":{"signIn":false,"addAccount":false},` +
		`"aol":{"signIn":false,"addAccount":false},` +
		`"gmx":{"signIn":false,"addAccount":false}}}`
	if code != http.StatusOK || body != want {
		t.Errorf("effect: %d %s\nwant %s", code, body, want)
	}

	// Without lists to read, nothing is ruled out.
	code, body = effect(SettingsAdmin{Auth: &mailAdminAuth{}}, adminID)
	if code != http.StatusOK || strings.Contains(body, "false") || !strings.HasPrefix(body, `{"services":{"google":`) {
		t.Errorf("without lists: %d %s", code, body)
	}

	if code, _ := effect(SettingsAdmin{Auth: &mailAdminAuth{}, ExternalLists: policy.ListsRuleOut}, "someone-else"); code != http.StatusForbidden {
		t.Errorf("non-administrator: %d", code)
	}
	if code, _ := effect(SettingsAdmin{Auth: &mailAdminAuth{}, ExternalLists: policy.ListsRuleOut}, ""); code != http.StatusUnauthorized {
		t.Errorf("no session: %d", code)
	}
}
