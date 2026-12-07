package api

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// fakeHandoffAuth hands out one token per call and redeems each once.
type fakeHandoffAuth struct {
	admins   map[string]bool
	tokens   map[string]string // token to user id
	begun    int
	adminCtx []bool // whether each redemption was asked for administrators only
}

func (f *fakeHandoffAuth) RequireAdministrator(_ context.Context, userID string) error {
	if !f.admins[userID] {
		return auth.ErrNotAdministrator
	}
	return nil
}

func (f *fakeHandoffAuth) BeginHandoff(_ context.Context, userID string) (string, error) {
	f.begun++
	token := "tok-" + userID
	f.tokens[token] = userID
	return token, nil
}

func (f *fakeHandoffAuth) RedeemHandoff(ctx context.Context, token string, _ netip.Addr) (auth.LoginResult, error) {
	f.adminCtx = append(f.adminCtx, auth.IsAdministratorsOnly(ctx))
	userID, ok := f.tokens[token]
	if !ok {
		return auth.LoginResult{}, auth.ErrLinkInvalid
	}
	delete(f.tokens, token)
	return auth.LoginResult{Session: auth.Session{Token: "session-" + userID, UserID: userID, ExpiresAt: time.Now().Add(time.Hour)}}, nil
}

func newHandoffFixture() (Handoff, *fakeHandoffAuth, *memActivity) {
	fake := &fakeHandoffAuth{admins: map[string]bool{"u-alice": true}, tokens: map[string]string{}}
	activity := &memActivity{}
	return Handoff{
		Auth:        fake,
		AdminHosts:  func() []string { return []string{"admin.example.com", "2001:db8::5"} },
		IsAdminHost: func(host string) bool { return hostOnly(host) == "admin.example.com" },
		TrustProxy:  []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		Activity:    activity,
	}, fake, activity
}

func beginHandoff(t *testing.T, d Handoff, userID, requestHost, body string, edit func(*http.Request)) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/admin/handoff", strings.NewReader(body))
	req.Host = requestHost
	if edit != nil {
		edit(req)
	}
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	rec := httptest.NewRecorder()
	NewHandoffBeginHandler(d).ServeHTTP(rec, req)
	return rec, decodeBody(t, rec)
}

func TestHandoffBegin(t *testing.T) {
	t.Parallel()
	d, fake, _ := newHandoffFixture()

	// The scheme and port are the request's own.
	rec, out := beginHandoff(t, d, "u-alice", "localhost:8081", `{"host":"Admin.example.com."}`, nil)
	if rec.Code != 200 || out["url"] != "http://admin.example.com:8081/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("dev = %d %v", rec.Code, out)
	}
	d.SecureCookies = true
	if _, out := beginHandoff(t, d, "u-alice", "mail.example.org", `{"host":"admin.example.com"}`, nil); out["url"] != "https://admin.example.com/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("secure = %v", out)
	}
	if _, out := beginHandoff(t, d, "u-alice", "mail.example.org:8443", `{"host":"[2001:DB8::5]"}`, nil); out["url"] != "https://[2001:db8::5]:8443/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("an address = %v", out)
	}
	d.SecureCookies = false
	fromProxy := func(r *http.Request) {
		r.RemoteAddr = "10.0.0.2:4000"
		r.Header.Set("X-Forwarded-Proto", "https")
	}
	if _, out := beginHandoff(t, d, "u-alice", "mail.example.org", `{"host":"admin.example.com"}`, fromProxy); out["url"] != "https://admin.example.com/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("behind a proxy = %v", out)
	}
	// Anyone else's X-Forwarded-Proto is not believed.
	spoofed := func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }
	if _, out := beginHandoff(t, d, "u-alice", "mail.example.org", `{"host":"admin.example.com"}`, spoofed); out["url"] != "http://admin.example.com/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("not from a proxy = %v", out)
	}
	overTLS := func(r *http.Request) { r.TLS = &tls.ConnectionState{} }
	if _, out := beginHandoff(t, d, "u-alice", "mail.example.org", `{"host":"admin.example.com"}`, overTLS); out["url"] != "https://admin.example.com/api/v1/auth/handoff?token=tok-u-alice" {
		t.Errorf("over TLS = %v", out)
	}

	begun := fake.begun
	for _, body := range []string{`{"host":"mail.example.org"}`, `{"host":"admin.example.com:8081"}`, `{"host":""}`, `{}`} {
		rec, out := beginHandoff(t, d, "u-alice", "localhost:8081", body, nil)
		if rec.Code != 400 || out["error"] != "invalid_request" || out["field"] != "host" {
			t.Errorf("%s = %d %v", body, rec.Code, out)
		}
	}
	if rec, _ := beginHandoff(t, d, "u-alice", "localhost:8081", `{"host":"admin.example.com","to":"x"}`, nil); rec.Code != 400 {
		t.Errorf("an unknown field = %d", rec.Code)
	}
	if rec, out := beginHandoff(t, d, "u-bob", "localhost:8081", `{"host":"admin.example.com"}`, nil); rec.Code != 403 || out["error"] != "administrator_required" {
		t.Errorf("not an administrator = %d %v", rec.Code, out)
	}
	if fake.begun != begun {
		t.Errorf("a refused request made a token")
	}
}

func TestHandoffRedeem(t *testing.T) {
	t.Parallel()
	d, fake, activity := newHandoffFixture()
	fake.tokens["tok-u-alice"] = "u-alice"
	redeem := func(host, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/auth/handoff?token="+token, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		NewHandoffRedeemHandler(d).ServeHTTP(rec, req)
		return rec
	}

	rec := redeem("admin.example.com:8081", "tok-u-alice")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("redeem = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookieName || cookies[0].Value != "session-u-alice" || !cookies[0].HttpOnly {
		t.Errorf("cookies = %+v", cookies)
	}
	activity.expect(t, "u-alice auth.handoff admin.example.com")

	// Used, unknown or missing: off to sign in, no cookie.
	for _, token := range []string{"tok-u-alice", "nope", ""} {
		rec := redeem("admin.example.com", token)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%q = %d %q %v", token, rec.Code, rec.Header().Get("Location"), rec.Result().Cookies())
		}
	}
	// Only the admin host admits administrators only.
	redeem("mail.example.org", "nope")
	if want := []bool{true, true, true, true, false}; !slices.Equal(fake.adminCtx, want) {
		t.Errorf("administrators only = %v, want %v", fake.adminCtx, want)
	}
	if len(activity.lines()) != 1 {
		t.Errorf("activity = %v", activity.lines())
	}
}
