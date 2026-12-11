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

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
)

// switchRules are outside-service rules a test changes as it goes: the
// providers turned off for signing in, and those turned off for adding.
type switchRules struct {
	mu       sync.Mutex
	noSignIn map[string]bool
	noAdd    map[string]bool
}

func (s *switchRules) ProviderUses(_ context.Context, _, service string) (signIn, add bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.noSignIn[service], !s.noAdd[service]
}

func (s *switchRules) set(noSignIn, noAdd map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noSignIn, s.noAdd = noSignIn, noAdd
}

// The options narrow the providers set up by the rules, the same on every
// webmail host.
func TestOptionsNarrowedByExternalRules(t *testing.T) {
	t.Parallel()
	rules := &switchRules{}
	rules.set(map[string]bool{"google": true}, map[string]bool{"microsoft": true})
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} }, rules, nil, nil)
	for host, want := range map[string]string{
		"mail.example.org": `{"addAccount":["google"],"forgotPassword":false,"passkeys":false,"providers":["google","microsoft"],"signIn":["microsoft"],"turnstile":null}`,
		"mail.example.net": `{"addAccount":["google"],"forgotPassword":false,"passkeys":false,"providers":["google","microsoft"],"signIn":["microsoft"],"turnstile":null}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://"+host+"/api/v1/auth/options", nil))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Errorf("at %s: %d %s\nwant %s", host, rec.Code, got, want)
		}
	}

	// None set up: both lists are empty, never null.
	none := NewAccountRecoveryHandlers(&fakeAuthService{}, false, nil, rules, nil, nil)
	rec := httptest.NewRecorder()
	none.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/options", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":[],"signIn":[],"turnstile":null}` {
		t.Errorf("none set up: %s", got)
	}
}

// The admin app takes only password sign-in: its hosts list no provider to
// sign in with, whatever the rules say; the webmail's hosts are as before.
func TestOptionsOnTheAdminHost(t *testing.T) {
	t.Parallel()
	rules := &switchRules{}
	rules.set(nil, nil)
	isAdmin := func(host string) bool { return host == "admin.example.org" }
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} }, rules, isAdmin, nil)
	for host, want := range map[string]string{
		"admin.example.org": `{"addAccount":["google","microsoft"],"forgotPassword":false,"passkeys":false,"providers":["google","microsoft"],"signIn":[],"turnstile":null}`,
		"mail.example.org":  `{"addAccount":["google","microsoft"],"forgotPassword":false,"passkeys":false,"providers":["google","microsoft"],"signIn":["google","microsoft"],"turnstile":null}`,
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
	t.Parallel()
	cfg, err := config.Parse([]byte(`
signin:
  allow: ["example.org"]
externalAccounts:
  services:
    microsoft: {signIn: false}
`))
	if err != nil {
		t.Fatal(err)
	}
	// example.org's mail is at Google, so its rule lets Google sign in;
	// Microsoft is refused by its rule (and by the lists).
	mx := &tableMX{records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return []string{"google", "microsoft"} },
		access.Evaluator{Config: cfg, Resolver: mx}, nil, nil)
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

// Lists read into rules: an allow list naming only a company domain whose MX
// is elsewhere leaves Google out of signIn, an address at hotmail.com lets
// Microsoft in, and a block of everything leaves both out of addAccount.
func TestOptionsNarrowedByLists(t *testing.T) {
	t.Parallel()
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
		access.Evaluator{Config: cfg, Resolver: mx}, nil, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mail.example.org/api/v1/auth/options", nil))
	want := `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":["google","microsoft"],"signIn":["microsoft"],"turnstile":null}`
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

// Provider sign-in where the provider may not sign in answers as the
// sign-in lists do, at start and, when the rule changed meanwhile, at
// the callback, which never reaches the service.
func TestProviderSignInRefusedByExternalRules(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	rules := &switchRules{}
	pt.h.External = rules
	called := false
	pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) {
		called = true
		return auth.LoginResult{Session: auth.Session{Token: "s"}}, nil
	}

	rules.set(map[string]bool{"google": true}, nil)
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
	rules.set(map[string]bool{"google": true}, nil)
	loc, _ := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
	if loc != "/login?error=invalid_credentials" || called {
		t.Errorf("callback: %s, service called %v", loc, called)
	}

	// Turned on again, signing in works; another provider's rule is
	// another's.
	rules.set(map[string]bool{"microsoft": true}, nil)
	if loc, _ := pt.round("intent=signin&email=alice@gmail.com"); loc != "/" || !called {
		t.Errorf("allowed sign-in: %s, service called %v", loc, called)
	}
}

// Adding or switching to a provider turned off for adding is refused at
// start and at the callback; renewing an account already added still works.
func TestProviderAddRefusedByExternalRules(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	cfg, err := config.Parse([]byte(`
externalAccounts:
  services:
    yahoo: {addAccount: false}
`))
	if err != nil {
		t.Fatal(err)
	}
	rig := newAddAccountRig(t, auth.WithAccess(access.Evaluator{Config: cfg}))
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

// The rules are interfaces the evaluator fills.
var (
	_ ProviderRules = access.Evaluator{}
	_ StillSignedIn = access.Evaluator{}
	_ auth.Access   = access.Evaluator{}
)

// Signed in, addAccount follows the person's domain list when it has one;
// signIn, and someone signed out, follow the rules.
func TestOptionsFollowThePersonsList(t *testing.T) {
	t.Parallel()
	rules, err := config.NewAccessRules([]config.AccessRuleInput{
		{Match: "service:google", SignIn: false, AddAccount: false},
		{Match: "*", SignIn: false, AddAccount: false},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	add := []config.AccessRuleInput{{Match: "service:google", AddAccount: true}}
	domains, err := config.NewAccessDomains([]config.AccessDomainInput{{Domain: "example.net", Add: &add}}, rules, false)
	if err != nil {
		t.Fatal(err)
	}
	people := map[string]string{"token-bob": "bob@example.net", "token-alice": "alice@example.org"}
	svc := &fakeAuthService{CurrentUserFunc: func(token string) (auth.User, error) {
		address, ok := people[token]
		if !ok {
			return auth.User{}, auth.ErrUnauthenticated
		}
		return auth.User{ID: token, SignInAddress: &address}, nil
	}}
	handler := NewAccountRecoveryHandlers(svc, false, func() []string { return []string{"google"} },
		access.Evaluator{}.WithRules(rules).WithDomains(domains), nil, nil)
	for token, want := range map[string]string{
		"":              `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":["google"],"signIn":[],"turnstile":null}`,
		"token-unknown": `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":["google"],"signIn":[],"turnstile":null}`,
		"token-alice":   `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":["google"],"signIn":[],"turnstile":null}`,
		"token-bob":     `{"addAccount":["google"],"forgotPassword":false,"passkeys":false,"providers":["google"],"signIn":[],"turnstile":null}`,
	} {
		req := httptest.NewRequest(http.MethodGet, "https://mail.example.org/api/v1/auth/options", nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Errorf("session %q: %d %s\nwant %s", token, rec.Code, got, want)
		}
	}
}
