package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

func TestListSignIns(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.FixedZone("x", 3600))
	var gotUser, gotSession string
	service := &fakeAuthService{ListSignInsFunc: func(userID, currentSession string) ([]auth.SignIn, error) {
		gotUser, gotSession = userID, currentSession
		return []auth.SignIn{
			{At: at, Result: auth.SignInOK, ClientAddress: "192.0.2.7", UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", Current: true},
			{At: at.Add(-time.Hour), Result: auth.SignInWrongPassword, ClientAddress: "2001:db8::1", UserAgent: "curl/8.0"},
		}, nil
	}}
	h := withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/sign-ins", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if gotUser != "u1" || gotSession != "tok" {
		t.Errorf("asked for %q with session %q", gotUser, gotSession)
	}
	var body []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"at": "2026-12-03T08:30:00Z", "result": "ok", "clientAddress": "192.0.2.7", "device": "Firefox on Linux", "current": true},
		{"at": "2026-12-03T07:30:00Z", "result": "wrong_password", "clientAddress": "2001:db8::1", "device": "", "current": false},
	}
	if len(body) != len(want) {
		t.Fatalf("body = %v", body)
	}
	for i := range want {
		if len(body[i]) != len(want[i]) {
			t.Errorf("entry %d fields = %v", i, body[i])
		}
		for k, v := range want[i] {
			if body[i][k] != v {
				t.Errorf("entry %d %s = %v, want %v", i, k, body[i][k], v)
			}
		}
	}
}

// No sign-ins is an empty list, not null.
func TestListSignIns_Empty(t *testing.T) {
	t.Parallel()
	service := &fakeAuthService{ListSignInsFunc: func(string, string) ([]auth.SignIn, error) { return nil, nil }}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/sign-ins", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "[]\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
}

func TestListSignIns_Failure(t *testing.T) {
	t.Parallel()
	service := &fakeAuthService{ListSignInsFunc: func(string, string) ([]auth.SignIn, error) { return nil, errors.New("database away") }}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/sign-ins", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestEndOtherSessions(t *testing.T) {
	t.Parallel()
	var gotUser, gotKeep string
	service := &fakeAuthService{EndOtherSessionsFunc: func(userID, keepSession string) (int, error) {
		gotUser, gotKeep = userID, keepSession
		return 2, nil
	}}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions/end-others", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"ended\":2}\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if gotUser != "u1" || gotKeep != "tok" {
		t.Errorf("ended for %q keeping %q", gotUser, gotKeep)
	}
}

func TestSignInsHandlers_NeedUser(t *testing.T) {
	t.Parallel()
	h := NewSignInsHandlers(&fakeAuthService{})
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/sign-ins"},
		{http.MethodPost, "/api/v1/auth/sessions/end-others"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(route.method, route.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", route.method, route.path, rec.Code)
		}
	}
}

// Every request carries its client and user agent to the sign-in history.
func TestWithClientAddress_CarriesSignInClient(t *testing.T) {
	t.Parallel()
	var got auth.SignInClient
	probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = auth.SignInClientFrom(r.Context())
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "192.0.2.7:4321"
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	WithClientAddress(nil, probe).ServeHTTP(httptest.NewRecorder(), req)
	if got.Address != netip.MustParseAddr("192.0.2.7") || got.UserAgent != "Mozilla/5.0 (Windows NT 10.0; Win64; x64)" {
		t.Errorf("client = %+v", got)
	}
}

func TestDeviceOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ua, want string }{
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox on Linux"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome on Windows"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge on Windows"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari on macOS"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 OPR/115.0.0.0", "Opera on macOS"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari on iOS"},
		{"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 Mobile/15E148 Safari/604.1", "Chrome on iOS"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/133.0 Mobile/15E148 Safari/605.1.15", "Firefox on iOS"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome on Android"},
		{"Mozilla/5.0 (Android 14; Mobile; rv:133.0) Gecko/133.0 Firefox/133.0", "Firefox on Android"},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome on ChromeOS"},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome on Linux"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64)", "Windows"},
		{"Firefox/133.0", "Firefox"},
		{"curl/8.0", ""},
		{"", ""},
	} {
		if got := deviceOf(tc.ua); got != tc.want {
			t.Errorf("deviceOf(%q) = %q, want %q", tc.ua, got, tc.want)
		}
	}
}
