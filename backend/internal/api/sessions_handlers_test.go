package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

const firefoxOnLinux = "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"

func TestListSessions(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.FixedZone("x", 3600))
	var gotUser, gotSession string
	service := &fakeAuthService{ListSessionsFunc: func(userID, currentSession string) ([]auth.LiveSession, error) {
		gotUser, gotSession = userID, currentSession
		return []auth.LiveSession{
			{ID: "s1", UserAgent: firefoxOnLinux, LastAddress: "192.0.2.7", LastActiveAt: at, CreatedAt: at.Add(-time.Hour), Current: true},
			{ID: "s2", UserAgent: "curl/8.0", LastAddress: "2001:db8::1", LastActiveAt: at.Add(-time.Minute), CreatedAt: at.Add(-2 * time.Hour)},
		}, nil
	}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/sessions", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, req)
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
		{"id": "s1", "device": "Firefox on Linux", "lastAddress": "192.0.2.7", "lastActiveAt": "2026-12-03T08:30:00Z", "createdAt": "2026-12-03T07:30:00Z", "current": true},
		{"id": "s2", "device": "", "lastAddress": "2001:db8::1", "lastActiveAt": "2026-12-03T08:29:00Z", "createdAt": "2026-12-03T06:30:00Z", "current": false},
	}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v", body)
	}
}

func TestListSessions_Empty(t *testing.T) {
	t.Parallel()
	service := &fakeAuthService{ListSessionsFunc: func(string, string) ([]auth.LiveSession, error) { return nil, nil }}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/sessions", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "[]\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
}

func TestEndSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"ended", nil, http.StatusNoContent, ""},
		{"the session in use", auth.ErrCurrentSession, http.StatusBadRequest, "invalid_request"},
		{"unknown, ended or someone else's", auth.ErrSessionNotFound, http.StatusNotFound, "not_found"},
		{"store failure", errors.New("database away"), http.StatusInternalServerError, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotUser, gotID, gotCurrent string
			service := &fakeAuthService{EndSessionFunc: func(userID, sessionID, currentSession string) error {
				gotUser, gotID, gotCurrent = userID, sessionID, currentSession
				return tc.err
			}}
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions/s2", nil)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
			rec := httptest.NewRecorder()
			withUser(auth.User{ID: "u1"}, NewSignInsHandlers(service)).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if tc.code != "" {
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != tc.code {
					t.Errorf("body = %s", rec.Body)
				}
			}
			if gotUser != "u1" || gotID != "s2" || gotCurrent != "tok" {
				t.Errorf("ended %q of %q from %q", gotID, gotUser, gotCurrent)
			}
		})
	}
}

func TestSessionsHandlers_NeedUser(t *testing.T) {
	t.Parallel()
	h := NewSignInsHandlers(&fakeAuthService{})
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/sessions"},
		{http.MethodDelete, "/api/v1/auth/sessions/s1"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(route.method, route.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", route.method, route.path, rec.Code)
		}
	}
}

// Every request with an access token notes the activity of the session its
// cookie names; without a cookie there is nothing to note.
func TestRequireAccessToken_TouchesSession(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-1", ExpiresAt: time.Now().Add(auth.AccessTokenTTL)})
	if err != nil {
		t.Fatal(err)
	}
	var touched []string
	service := &fakeAuthService{TouchSessionFunc: func(userID, token string) { touched = append(touched, userID+" "+token) }}
	h := RequireAccessToken(enc, AccessCheck{Service: service})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if !reflect.DeepEqual(touched, []string{"user-1 tok"}) {
		t.Errorf("touched = %q", touched)
	}
}
