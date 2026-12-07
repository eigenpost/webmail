package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// hostAwareService answers sign-ins as the auth service does for a
// non-administrator: refused when the request marked them administrators only.
type hostAwareService struct {
	*fakeAuthService
	marked []bool
}

func (s *hostAwareService) result(ctx context.Context) (auth.LoginResult, error) {
	only := auth.IsAdministratorsOnly(ctx)
	s.marked = append(s.marked, only)
	if only {
		return auth.LoginResult{}, auth.ErrNotAdministrator
	}
	return auth.LoginResult{Session: auth.Session{Token: "t", UserID: "u", ExpiresAt: time.Now().Add(time.Hour)}, AccessToken: "a", AccessTokenExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (s *hostAwareService) Login(ctx context.Context, _ auth.LoginRequest) (auth.LoginResult, error) {
	return s.result(ctx)
}

func (s *hostAwareService) CompleteTwoFactorLogin(ctx context.Context, _, _ string, _ netip.Addr) (auth.LoginResult, error) {
	return s.result(ctx)
}

// On an admin host, sign-in admits administrators only: anyone else gets
// 403 administrator_required and no session cookie. Other hosts are as before.
func TestLoginOnTheAdminHost(t *testing.T) {
	t.Parallel()
	svc := &hostAwareService{fakeAuthService: &fakeAuthService{}}
	h := NewAuthHandlers(svc, true, WithAdminHost(func(host string) bool { return host == "admin.example.com" }))
	for _, tc := range []struct {
		path, host, body string
		status           int
		code             string
	}{
		{"/api/v1/auth/login", "admin.example.com", `{"email":"bob@example.com","password":"p"}`, 403, "administrator_required"},
		{"/api/v1/auth/login/2fa", "admin.example.com", `{"pendingLoginToken":"t","code":"123456"}`, 403, "administrator_required"},
		{"/api/v1/auth/login", "mail.example.com", `{"email":"bob@example.com","password":"p"}`, 200, ""},
		{"/api/v1/auth/login/2fa", "mail.example.com", `{"pendingLoginToken":"t","code":"123456"}`, 200, ""},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Host = tc.host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.status || (tc.code != "" && !strings.Contains(rec.Body.String(), `"`+tc.code+`"`)) {
			t.Errorf("%s on %s = %d %s", tc.path, tc.host, rec.Code, rec.Body)
		}
		cookie := rec.Header().Get("Set-Cookie")
		if tc.status == 403 && cookie != "" {
			t.Errorf("%s on %s set a cookie: %s", tc.path, tc.host, cookie)
		}
		if tc.status == 200 && (cookie == "" || strings.Contains(strings.ToLower(cookie), "domain=")) {
			t.Errorf("%s on %s: session cookie %q, want one without a domain", tc.path, tc.host, cookie)
		}
	}
	if want := []bool{true, true, false, false}; !slices.Equal(svc.marked, want) {
		t.Errorf("marked = %v, want %v", svc.marked, want)
	}
}

// The admin app takes only password sign-in: on an admin host a Google or
// Microsoft sign-in is refused at start and at the callback, the provider is
// never asked for a grant, and adding, renewing or switching an account
// isn't offered. The webmail's hosts are as before.
func TestProviderSignInOnTheAdminHost(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	signIns := 0
	pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) {
		signIns++
		return auth.LoginResult{Session: auth.Session{Token: "new-session", UserID: "u", ExpiresAt: time.Now().Add(time.Hour)}}, nil
	}
	// The harness's requests come to mail.example.com.
	admin := false
	pt.h.IsAdminHost = func(host string) bool { return admin && host == "mail.example.com" }

	admin = true
	rec, flow, _ := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?error=invalid_credentials" || flow != nil {
		t.Errorf("start on the admin host = %d %q, flow cookie %v", rec.Code, rec.Header().Get("Location"), flow)
	}

	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}
	for _, intent := range []string{"add", "reauth&account=acct-1", "switch&account=acct-1"} {
		rec, flow, _ := pt.start("intent="+intent, session)
		if rec.Code != http.StatusBadRequest || flow != nil || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
			t.Errorf("intent %s on the admin host = %d %s", intent, rec.Code, rec.Body)
		}
	}

	// A flow started while the host served the webmail, coming back once it
	// serves the admin app, is refused before the code is exchanged.
	admin = false
	rec, flow, q := pt.start("intent=signin&email=alice@gmail.com")
	if rec.Code != http.StatusFound || flow == nil {
		t.Fatalf("start on the webmail = %d %s", rec.Code, rec.Body)
	}
	admin = true
	location, cookies := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
	if location != "/login?error=invalid_credentials" || signIns != 0 {
		t.Errorf("callback on the admin host: redirect %q, sign-ins %d", location, signIns)
	}
	for _, c := range cookies {
		if c.Name == auth.SessionCookieName {
			t.Errorf("a session cookie was set: %v", c)
		}
	}

	// Elsewhere, as before.
	admin = false
	if location, _ := pt.round("intent=signin&email=alice@gmail.com"); location != "/" || signIns != 1 {
		t.Errorf("sign-in on the webmail: redirect %q, sign-ins %d", location, signIns)
	}
}
