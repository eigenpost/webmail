package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
)

// fakeTokenEndpoint is Google's token endpoint in the test process. It
// answers any code with an ID token for email, carrying the nonce the test
// read from the sign-in address.
type fakeTokenEndpoint struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	email   string
	nonce   string
	scope   string
	refresh string
	status  int
}

func newFakeTokenEndpoint(t *testing.T) *fakeTokenEndpoint {
	f := &fakeTokenEndpoint{t: t, email: "alice@gmail.com", scope: "openid email https://mail.google.com/", refresh: "refresh-1"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if f.status != 0 {
			w.WriteHeader(f.status)
			if err := json.NewEncoder(w).Encode(map[string]string{"error": "temporarily_unavailable"}); err != nil {
				t.Error(err)
			}
			return
		}
		claims, err := json.Marshal(map[string]any{"email": f.email, "email_verified": true, "nonce": f.nonce, "aud": "client-id"})
		if err != nil {
			t.Error(err)
		}
		answer := map[string]any{
			"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600, "scope": f.scope,
			"id_token": "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".c2ln",
		}
		if f.refresh != "" {
			answer["refresh_token"] = f.refresh
		}
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type providerTest struct {
	t        *testing.T
	h        *ProviderHandlers
	handler  http.Handler
	endpoint *fakeTokenEndpoint
	svc      *fakeAuthService
	now      time.Time
}

func newProviderTest(t *testing.T) *providerTest {
	t.Helper()
	endpoint := newFakeTokenEndpoint(t)
	p, err := provider.New(config.Provider{Name: provider.Google, ClientID: "client-id", ClientSecret: "client-secret"},
		provider.WithEndpoint(endpoint.srv.URL+"/authorize", endpoint.srv.URL+"/token"), provider.WithHTTPClient(endpoint.srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte("providers:\n  google: {clientId: client-id, clientSecretFile: s}\n"))
	if err != nil {
		t.Fatal(err)
	}
	pt := &providerTest{t: t, endpoint: endpoint, now: time.Now()}
	pt.svc = &fakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			if token == "session-alice" {
				return auth.User{ID: "user-alice"}, nil
			}
			return auth.User{}, auth.ErrUnauthenticated
		},
		ListAccountsFunc: func(userID string) ([]auth.AccountSummary, error) {
			return []auth.AccountSummary{{ID: "acct-1", IMAPUsername: "alice@gmail.com", SignIn: auth.SignInGoogle}}, nil
		},
	}
	pt.h = &ProviderHandlers{
		Service:   pt.svc,
		Providers: provider.NewSet(map[string]*provider.Provider{provider.Google: p}),
		Matcher:   provider.Matcher{Config: cfg, Resolver: apiFakeMX{}},
		Sealer:    secretstest.Keyring(t),
		Webmail: func(host string) (string, bool) {
			if host == "mail.example.com" {
				return "https://mail.example.com", true
			}
			return "", false
		},
		MatchLimit: auth.NewLimiter(config.Limit{Attempts: 2, Window: time.Minute}),
		Now:        func() time.Time { return pt.now },
	}
	pt.handler = pt.h.Handler()
	return pt
}

// start runs GET .../start and returns the answer, the flow cookie and the
// sign-in address's query.
func (pt *providerTest) start(query string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, *http.Cookie, url.Values) {
	pt.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://mail.example.com/api/v1/auth/providers/google/start?"+query, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	pt.handler.ServeHTTP(rec, req)
	var flow *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == ProviderFlowCookie {
			flow = c
		}
	}
	var q url.Values
	if loc, err := url.Parse(rec.Header().Get("Location")); err == nil {
		q = loc.Query()
	}
	return rec, flow, q
}

// callback runs GET .../callback with query and the flow cookie, and returns
// the redirect and the cookies set.
func (pt *providerTest) callback(query string, flow *http.Cookie) (string, []*http.Cookie) {
	pt.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://mail.example.com/api/v1/auth/providers/google/callback?"+query, nil)
	if flow != nil {
		req.AddCookie(flow)
	}
	rec := httptest.NewRecorder()
	pt.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		pt.t.Fatalf("callback answered %d, want 302: %s", rec.Code, rec.Body)
	}
	cookies := rec.Result().Cookies()
	cleared := false
	for _, c := range cookies {
		if c.Name == ProviderFlowCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		pt.t.Error("the callback did not clear the flow cookie")
	}
	return rec.Header().Get("Location"), cookies
}

// signIn starts intent and comes back with a code, returning the redirect.
func (pt *providerTest) round(startQuery string, cookies ...*http.Cookie) (string, []*http.Cookie) {
	pt.t.Helper()
	rec, flow, q := pt.start(startQuery, cookies...)
	if rec.Code != http.StatusFound || flow == nil {
		pt.t.Fatalf("start answered %d: %s", rec.Code, rec.Body)
	}
	pt.endpoint.mu.Lock()
	pt.endpoint.nonce = q.Get("nonce")
	pt.endpoint.mu.Unlock()
	return pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
}

type apiFakeMX struct{}

func (apiFakeMX) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if name == "example.com" {
		return []*net.MX{{Host: "aspmx.l.google.com.", Pref: 1}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestProviderStart(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	rec, flow, q := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound {
		t.Fatalf("status %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != strings.TrimPrefix(pt.endpoint.srv.URL, "http://") || loc.Path != "/authorize" {
		t.Fatalf("redirect to %s", rec.Header().Get("Location"))
	}
	for key, want := range map[string]string{
		"login_hint": "alice@gmail.com", "redirect_uri": "https://mail.example.com/api/v1/auth/providers/google/callback",
		"code_challenge_method": "S256", "access_type": "offline",
	} {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge") == "" {
		t.Errorf("missing state, nonce or challenge: %v", q)
	}
	if flow == nil || !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/api/v1/auth/providers/" || flow.MaxAge != 600 {
		t.Fatalf("flow cookie = %+v", flow)
	}
	if strings.Contains(flow.Value, q.Get("state")) {
		t.Error("the flow cookie isn't sealed")
	}

	// A sign-in never forces consent, whatever Eigenpost knows of the address:
	// the store isn't asked.
	if q.Has("prompt") {
		t.Error("a sign-in forced consent")
	}
	if _, _, q := pt.start("intent=signin"); q.Has("prompt") {
		t.Error("a sign-in without an address forced consent")
	}
	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}
	if _, _, q := pt.start("intent=add", session); q.Get("prompt") != "consent" {
		t.Error("an add did not ask for consent")
	}

	for name, tc := range map[string]struct {
		path, query string
		cookie      *http.Cookie
		status      int
		location    string
	}{
		"unknown provider":        {path: "yahoo", query: "intent=signin", status: http.StatusNotFound},
		"bad intent":              {path: "google", query: "intent=steal", status: http.StatusBadRequest},
		"add without a session":   {path: "google", query: "intent=add", status: http.StatusFound, location: "/login?error=expired"},
		"reauth of another's":     {path: "google", query: "intent=reauth&account=acct-9", cookie: &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}, status: http.StatusBadRequest},
		"reauth without account":  {path: "google", query: "intent=reauth", cookie: &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}, status: http.StatusBadRequest},
		"switch with bad session": {path: "google", query: "intent=switch&account=acct-1", cookie: &http.Cookie{Name: auth.SessionCookieName, Value: "nope"}, status: http.StatusFound, location: "/login?error=expired"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://mail.example.com/api/v1/auth/providers/"+tc.path+"/start?"+tc.query, nil)
			if tc.cookie != nil {
				req.AddCookie(tc.cookie)
			}
			rec := httptest.NewRecorder()
			pt.handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || (tc.location != "" && rec.Header().Get("Location") != tc.location) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Header().Get("Location"), tc.status, tc.location)
			}
		})
	}
}

func TestProviderCallback_Intents(t *testing.T) {
	t.Parallel()
	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}

	t.Run("signin", func(t *testing.T) {
		pt := newProviderTest(t)
		var got auth.ProviderLogin
		pt.svc.ProviderSignInFunc = func(p auth.ProviderLogin) (auth.LoginResult, error) {
			got = p
			return auth.LoginResult{Session: auth.Session{Token: "new-session", UserID: "u", ExpiresAt: time.Now().Add(time.Hour)}}, nil
		}
		location, cookies := pt.round("intent=signin&email=alice@gmail.com")
		if location != "/" {
			t.Fatalf("redirect %q", location)
		}
		var sessionSet bool
		for _, c := range cookies {
			sessionSet = sessionSet || (c.Name == auth.SessionCookieName && c.Value == "new-session")
		}
		if !sessionSet {
			t.Fatal("no session cookie")
		}
		if got.Kind != auth.SignInGoogle || got.Address != "alice@gmail.com" || got.RefreshToken != "refresh-1" || got.AccessToken != "access-1" ||
			got.IMAP.Host != "imap.gmail.com" || got.SMTP.Host != "smtp.gmail.com" || got.Host != "mail.example.com" {
			t.Fatalf("service got %+v", got)
		}
	})

	t.Run("two-factor", func(t *testing.T) {
		pt := newProviderTest(t)
		pt.svc.ProviderSignInFunc = func(p auth.ProviderLogin) (auth.LoginResult, error) {
			return auth.LoginResult{}, &auth.ErrTwoFactorRequired{PendingLoginToken: "pending+1"}
		}
		if location, _ := pt.round("intent=signin"); location != "/login?pending=pending%2B1" {
			t.Fatalf("redirect %q", location)
		}
	})

	t.Run("add", func(t *testing.T) {
		pt := newProviderTest(t)
		pt.svc.AddProviderAccountFunc = func(userID string, p auth.ProviderLogin) (auth.AccountSummary, error) {
			if userID != "user-alice" {
				t.Errorf("added for %q", userID)
			}
			return auth.AccountSummary{ID: "acct-2"}, nil
		}
		if location, _ := pt.round("intent=add&email=bob@gmail.com", session); location != "/settings/accounts?done=add" {
			t.Fatalf("redirect %q", location)
		}
	})

	for _, intent := range []string{"reauth", "switch"} {
		t.Run(intent, func(t *testing.T) {
			pt := newProviderTest(t)
			pt.svc.RenewProviderAccountFunc = func(userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error) {
				if userID != "user-alice" || accountID != "acct-1" || switching != (intent == "switch") {
					t.Errorf("renewed %s/%s switching %v", userID, accountID, switching)
				}
				return auth.AccountSummary{ID: accountID}, nil
			}
			rec, _, q := pt.start("intent="+intent+"&account=acct-1", session)
			if rec.Code != http.StatusFound || q.Get("login_hint") != "alice@gmail.com" || q.Get("prompt") != "consent" {
				t.Fatalf("start: %d, hint %q, prompt %q", rec.Code, q.Get("login_hint"), q.Get("prompt"))
			}
			if location, _ := pt.round("intent="+intent+"&account=acct-1", session); location != "/settings/accounts?done="+intent {
				t.Fatalf("redirect %q", location)
			}
		})
	}
}

// Every error code of the contract, each from where it arises.
func TestProviderCallback_ErrorCodes(t *testing.T) {
	t.Parallel()
	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}
	signInError := func(err error) func(pt *providerTest) {
		return func(pt *providerTest) {
			pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) { return auth.LoginResult{}, err }
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(pt *providerTest)
		// run overrides the plain start-and-return round.
		run  func(pt *providerTest) string
		want string
	}{
		{name: "cancelled", run: func(pt *providerTest) string {
			_, flow, q := pt.start("intent=signin")
			loc, _ := pt.callback("error=access_denied&state="+q.Get("state"), flow)
			return loc
		}, want: "/login?error=cancelled"},
		{name: "provider error", run: func(pt *providerTest) string {
			_, flow, q := pt.start("intent=signin")
			loc, _ := pt.callback("error=server_error&state="+q.Get("state"), flow)
			return loc
		}, want: "/login?error=provider_unavailable"},
		{name: "expired: no cookie", run: func(pt *providerTest) string {
			loc, _ := pt.callback("code=c&state=s", nil)
			return loc
		}, want: "/login?error=expired"},
		{name: "expired: another state", run: func(pt *providerTest) string {
			_, flow, _ := pt.start("intent=signin")
			loc, _ := pt.callback("code=c&state=forged", flow)
			return loc
		}, want: "/login?error=expired"},
		{name: "expired: over ten minutes", run: func(pt *providerTest) string {
			_, flow, q := pt.start("intent=signin")
			pt.now = pt.now.Add(11 * time.Minute)
			loc, _ := pt.callback("code=c&state="+q.Get("state"), flow)
			return loc
		}, want: "/login?error=expired"},
		{name: "expired: add", run: func(pt *providerTest) string {
			_, flow, q := pt.start("intent=add", session)
			pt.now = pt.now.Add(11 * time.Minute)
			loc, _ := pt.callback("code=c&state="+q.Get("state"), flow)
			return loc
		}, want: "/settings/accounts?error=expired"},
		{name: "scope_missing", setup: func(pt *providerTest) { pt.endpoint.scope = "openid email" }, want: "/login?error=scope_missing"},
		{name: "provider_unavailable: token endpoint", setup: func(pt *providerTest) { pt.endpoint.status = http.StatusServiceUnavailable }, want: "/login?error=provider_unavailable"},
		{name: "invalid_credentials: refused", setup: signInError(auth.ErrInvalidCredentials), want: "/login?error=invalid_credentials"},
		{name: "invalid_credentials: unverified ID token", setup: func(pt *providerTest) { pt.endpoint.email = "not an address" }, want: "/login?error=invalid_credentials"},
		{name: "wrong_address", setup: signInError(&auth.ErrWrongAddress{SignInAt: "https://mail.example.org"}), want: "/login?error=wrong_address&signInAt=https%3A%2F%2Fmail.example.org"},
		{name: "imap_unavailable", setup: signInError(&imap.ErrUnavailable{Err: errors.New("down")}), want: "/login?error=imap_unavailable"},
		{name: "too_many_attempts", setup: signInError(&auth.ErrTooManyAttempts{RetryAfter: time.Minute}), want: "/login?error=too_many_attempts"},
		{name: "provider_unavailable: no grant even with consent", setup: signInError(auth.ErrProviderGrantNeeded), run: func(pt *providerTest) string {
			// The first answer asks again with consent; the second fails.
			retry, _ := pt.round("intent=signin")
			loc, err := url.Parse(retry)
			if err != nil || loc.Query().Get("prompt") != "consent" {
				pt.t.Fatalf("first answer %q, want a retry with consent", retry)
			}
			_, flow, q := pt.start("intent=add", session)
			pt.endpoint.nonce = q.Get("nonce")
			pt.svc.AddProviderAccountFunc = func(string, auth.ProviderLogin) (auth.AccountSummary, error) {
				return auth.AccountSummary{}, auth.ErrProviderGrantNeeded
			}
			got, _ := pt.callback("code=c&state="+url.QueryEscape(q.Get("state")), flow)
			return got
		}, want: "/settings/accounts?error=provider_unavailable"},
		{name: "account_exists", setup: func(pt *providerTest) {
			pt.svc.AddProviderAccountFunc = func(string, auth.ProviderLogin) (auth.AccountSummary, error) {
				return auth.AccountSummary{}, auth.ErrAccountExists
			}
		}, run: func(pt *providerTest) string {
			loc, _ := pt.round("intent=add", session)
			return loc
		}, want: "/settings/accounts?error=account_exists"},
		{name: "invalid_credentials: add-account lists", setup: func(pt *providerTest) {
			pt.svc.AddProviderAccountFunc = func(string, auth.ProviderLogin) (auth.AccountSummary, error) {
				return auth.AccountSummary{}, auth.ErrAccountNotAllowed
			}
		}, run: func(pt *providerTest) string {
			loc, _ := pt.round("intent=add", session)
			return loc
		}, want: "/settings/accounts?error=invalid_credentials"},
		{name: "account_mismatch", setup: func(pt *providerTest) {
			pt.svc.RenewProviderAccountFunc = func(string, string, auth.ProviderLogin, bool) (auth.AccountSummary, error) {
				return auth.AccountSummary{}, auth.ErrAccountMismatch
			}
		}, run: func(pt *providerTest) string {
			loc, _ := pt.round("intent=reauth&account=acct-1", session)
			return loc
		}, want: "/settings/accounts?error=account_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pt := newProviderTest(t)
			if tc.setup != nil {
				tc.setup(pt)
			}
			var got string
			if tc.run != nil {
				got = tc.run(pt)
			} else {
				got, _ = pt.round("intent=signin&email=alice@gmail.com")
			}
			if got != tc.want {
				t.Fatalf("redirect %q, want %q", got, tc.want)
			}
		})
	}
}

// Google gives no refresh token to someone who consented before: a sign-in
// that needs one is sent back once, asking for consent.
func TestProviderCallback_AsksForConsentOnce(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	pt.endpoint.refresh = ""
	pt.svc.ProviderSignInFunc = func(p auth.ProviderLogin) (auth.LoginResult, error) {
		if p.RefreshToken == "" {
			return auth.LoginResult{}, auth.ErrProviderGrantNeeded
		}
		return auth.LoginResult{Session: auth.Session{Token: "s", ExpiresAt: time.Now().Add(time.Hour)}}, nil
	}
	rec, flow, q := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound || q.Has("prompt") {
		t.Fatalf("start asked for consent: %v", q)
	}
	pt.endpoint.nonce = q.Get("nonce")
	req := httptest.NewRequest(http.MethodGet, "https://mail.example.com/api/v1/auth/providers/google/callback?code=c&state="+q.Get("state"), nil)
	req.AddCookie(flow)
	again := httptest.NewRecorder()
	pt.handler.ServeHTTP(again, req)
	loc, err := url.Parse(again.Header().Get("Location"))
	if err != nil || again.Code != http.StatusFound || loc.Path != "/authorize" || loc.Query().Get("prompt") != "consent" {
		t.Fatalf("second round: %d %s", again.Code, again.Header().Get("Location"))
	}
	var next *http.Cookie
	for _, c := range again.Result().Cookies() {
		if c.Name == ProviderFlowCookie && c.MaxAge > 0 {
			next = c
		}
	}
	if next == nil {
		t.Fatal("no new flow cookie")
	}
	pt.endpoint.nonce = loc.Query().Get("nonce")
	pt.endpoint.refresh = "refresh-2"
	if location, _ := pt.callback("code=c&state="+url.QueryEscape(loc.Query().Get("state")), next); location != "/" {
		t.Fatalf("after consent: %q", location)
	}
}

func TestProviderMatch(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	ask := func(email string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers/match?email="+url.QueryEscape(email), nil)
		req.RemoteAddr = "192.0.2.1:1234"
		rec := httptest.NewRecorder()
		pt.handler.ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	for email, want := range map[string]string{
		"alice@gmail.com":   `{"configured":true,"provider":"google"}`,
		"alice@Gmail.COM":   `{"configured":true,"provider":"google"}`,
		"alice@outlook.com": `{"configured":false,"provider":"microsoft"}`, // recognised, not set up here
		"not-an-address":    `{"configured":false,"provider":null}`,
	} {
		if code, body := ask(email); code != http.StatusOK || body != want {
			t.Errorf("match %q = %d %s, want %s", email, code, body, want)
		}
	}
	// Lookups that ask DNS are limited per client; known domains aren't.
	if code, body := ask("alice@example.com"); code != http.StatusOK || body != `{"configured":true,"provider":"google"}` {
		t.Errorf("by MX: %d %s", code, body)
	}
	if code, _ := ask("alice@example.net"); code != http.StatusOK {
		t.Errorf("second lookup: %d", code)
	}
	if code, _ := ask("alice@example.org"); code != http.StatusTooManyRequests {
		t.Errorf("third lookup: %d, want 429", code)
	}
	if code, _ := ask("alice@gmail.com"); code != http.StatusOK {
		t.Errorf("known domain after the limit: %d", code)
	}
}

func TestOptionsListProviders(t *testing.T) {
	t.Parallel()
	for _, providers := range [][]string{nil, {"google", "microsoft"}} {
		handler := NewAccountRecoveryHandlers(&fakeAuthService{}, false, func() []string { return providers }, nil, nil, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/options", nil))
		var body struct {
			Providers []string `json:"providers"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Providers == nil || len(body.Providers) != len(providers) {
			t.Errorf("options with %v: %s", providers, rec.Body)
		}
	}
}

// With no provider set up, match still recognises known domains, but asks
// no DNS: every button is disabled anyway.
func TestProviderMatch_NoneConfigured(t *testing.T) {
	t.Parallel()
	h := &ProviderHandlers{Matcher: provider.Matcher{Resolver: dnsMustNotBeAsked{t}}}
	handler := h.Handler()
	for email, want := range map[string]string{
		"alice@outlook.com": `{"configured":false,"provider":"microsoft"}`,
		"alice@example.com": `{"configured":false,"provider":null}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers/match?email="+url.QueryEscape(email), nil))
		if body := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || body != want {
			t.Errorf("match %q = %d %s, want %s", email, rec.Code, body, want)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers/google/start?intent=signin", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("start for an unconfigured provider = %d, want 404", rec.Code)
	}
}

type dnsMustNotBeAsked struct{ t *testing.T }

func (d dnsMustNotBeAsked) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	d.t.Errorf("DNS asked for %s with no provider set up", name)
	return nil, errors.New("not asked")
}
