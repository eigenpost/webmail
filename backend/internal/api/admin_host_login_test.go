package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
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

// providerAdminService refuses a provider sign-in marked administrators only,
// as the auth service does for someone who isn't one.
type providerAdminService struct {
	*fakeAuthService
	marked bool
}

func (s *providerAdminService) ProviderSignIn(ctx context.Context, p auth.ProviderLogin) (auth.LoginResult, error) {
	s.marked = auth.IsAdministratorsOnly(ctx)
	if s.marked {
		return auth.LoginResult{}, auth.ErrNotAdministrator
	}
	return s.fakeAuthService.ProviderSignIn(ctx, p)
}

// On an admin host a Google or Microsoft sign-in admits administrators only,
// and adding, renewing or switching an account isn't offered.
func TestProviderSignInOnTheAdminHost(t *testing.T) {
	pt := newProviderTest(t)
	svc := &providerAdminService{fakeAuthService: pt.svc}
	pt.svc.ProviderSignInFunc = func(auth.ProviderLogin) (auth.LoginResult, error) {
		return auth.LoginResult{Session: auth.Session{Token: "new-session", UserID: "u", ExpiresAt: time.Now().Add(time.Hour)}}, nil
	}
	pt.h.Service = svc
	// The harness's requests come to mail.example.com; here that is an admin host.
	pt.h.IsAdminHost = func(host string) bool { return host == "mail.example.com" }

	location, cookies := pt.round("intent=signin&email=alice@gmail.com")
	if location != "/login?error=administrator_required" || !svc.marked {
		t.Errorf("sign-in: redirect %q, marked %v", location, svc.marked)
	}
	for _, c := range cookies {
		if c.Name == auth.SessionCookieName {
			t.Errorf("a session cookie was set: %v", c)
		}
	}

	session := &http.Cookie{Name: auth.SessionCookieName, Value: "session-alice"}
	for _, intent := range []string{"add", "reauth&account=acct-1", "switch&account=acct-1"} {
		rec, flow, _ := pt.start("intent="+intent, session)
		if rec.Code != http.StatusBadRequest || flow != nil || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
			t.Errorf("intent %s on the admin host = %d %s", intent, rec.Code, rec.Body)
		}
	}

	// Elsewhere, as before.
	pt.h.IsAdminHost = func(string) bool { return false }
	if location, _ := pt.round("intent=signin&email=alice@gmail.com"); location != "/" || svc.marked {
		t.Errorf("sign-in on the webmail: redirect %q, marked %v", location, svc.marked)
	}
}
