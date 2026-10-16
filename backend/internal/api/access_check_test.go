package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/imap"
)

func parseLists(t *testing.T, yaml string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	return cfg
}

// endedSessions records EndSessions calls on a fakeAuthService.
type endedSessions struct {
	mu    sync.Mutex
	users []string
}

func (e *endedSessions) service() *fakeAuthService {
	return &fakeAuthService{EndSessionsFunc: func(userID string) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.users = append(e.users, userID)
		return nil
	}}
}

func (e *endedSessions) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.users...)
}

// expiresSessionCookie reports whether rec's response clears the session
// cookie, as logout does.
func expiresSessionCookie(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 && c.Value == "" {
			return true
		}
	}
	return false
}

func accessTokenFor(t *testing.T, enc *auth.Encryptor, userID, signIn string) string {
	t.Helper()
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: userID, ExpiresAt: time.Now().Add(auth.AccessTokenTTL), SignIn: signIn})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	return token
}

// TestRequireAccessToken_SignInLists checks each request's User against the
// lists loaded at start, without the database: a refused User gets 401
// unauthenticated, every session ended and the cookie expired (specs/016 R5).
func TestRequireAccessToken_SignInLists(t *testing.T) {
	tests := []struct {
		name    string
		lists   string
		signIn  string
		allowed bool
	}{
		{"open lists", ``, "alice@example.com", true},
		{"allowed", `signin: {allow: ["example.com"]}`, "alice@example.com", true},
		{"blocked address", `signin: {block: ["alice@example.com"]}`, "alice@example.com", false},
		{"not on the allow list", `signin: {allow: ["example.org"]}`, "alice@example.com", false},
		{"wildcard allow", `signin: {allow: ["*.example.net"]}`, "alice@mail.example.net", true},
		{"wildcard allow, bare domain", `signin: {allow: ["*.example.net"]}`, "alice@example.net", false},
		{"block wins over allow", `signin: {allow: ["example.com"], block: ["bob@example.com"]}`, "bob@example.com", false},
		{"legacy user without address, allow list", `signin: {allow: ["example.com"]}`, "test", false},
		{"legacy user without address, open lists", ``, "test", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc, err := auth.NewEncryptor(middlewareTestKey(t))
			if err != nil {
				t.Fatalf("NewEncryptor: %v", err)
			}
			ended := &endedSessions{}
			check := AccessCheck{Lists: parseLists(t, tt.lists), Service: ended.service()}
			reached := false
			h := RequireAccessToken(enc, check)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
			req.Header.Set("Authorization", "Bearer "+accessTokenFor(t, enc, "user-1", tt.signIn))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if tt.allowed {
				if rec.Code != http.StatusOK || !reached {
					t.Fatalf("status = %d (handler reached %v), want 200", rec.Code, reached)
				}
				if got := ended.got(); len(got) != 0 {
					t.Errorf("sessions ended for %v, want none", got)
				}
				return
			}
			assertRefused(t, rec, reached)
			if got := ended.got(); len(got) != 1 || got[0] != "user-1" {
				t.Errorf("sessions ended for %v, want [user-1]", got)
			}
		})
	}
}

func assertRefused(t *testing.T, rec *httptest.ResponseRecorder, reached bool) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized || reached {
		t.Fatalf("status = %d (handler reached %v), want 401", rec.Code, reached)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "unauthenticated" {
		t.Errorf("error = %v, want unauthenticated", body["error"])
	}
	if !expiresSessionCookie(rec) {
		t.Error("session cookie not expired")
	}
}

// TestRequireAccessToken_RemovedAfterRestart: a token minted before a
// restart stays valid for its 10 minutes, but the new start's lists refuse
// its User at once.
func TestRequireAccessToken_RemovedAfterRestart(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")
	serve := func(lists string, ended *endedSessions) (*httptest.ResponseRecorder, bool) {
		reached := false
		h := RequireAccessToken(enc, AccessCheck{Lists: parseLists(t, lists), Service: ended.service()})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec, reached
	}

	if rec, reached := serve(`signin: {allow: ["example.com"]}`, &endedSessions{}); rec.Code != http.StatusOK || !reached {
		t.Fatalf("before the restart: status = %d, want 200", rec.Code)
	}
	ended := &endedSessions{}
	rec, reached := serve(`signin: {allow: ["example.com"], block: ["alice@example.com"]}`, ended)
	assertRefused(t, rec, reached)
	if got := ended.got(); len(got) != 1 || got[0] != "user-1" {
		t.Errorf("sessions ended for %v, want [user-1]", got)
	}
}

// TestRequireSession_SignInRefused: CurrentUser has already deleted the
// refused User's sessions (ErrSignInRefused); the middleware answers 401
// and expires the cookie. Any other failure leaves the cookie alone.
func TestRequireSession_SignInRefused(t *testing.T) {
	for _, tc := range []struct {
		err     error
		expires bool
	}{
		{auth.ErrSignInRefused, true},
		{fmt.Errorf("lookup: %w", auth.ErrSignInRefused), true},
		{auth.ErrUnauthenticated, false},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			svc := &fakeAuthService{CurrentUserFunc: func(token string) (auth.User, error) { return auth.User{}, tc.err }}
			reached := false
			h := RequireSession(svc, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "old-session"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized || reached {
				t.Fatalf("status = %d (handler reached %v), want 401", rec.Code, reached)
			}
			if got := expiresSessionCookie(rec); got != tc.expires {
				t.Errorf("cookie expired = %v, want %v", got, tc.expires)
			}
		})
	}
}

// TestGetSession_SignInRefusedExpiresCookie: the refresh endpoint checks the
// session the same way and clears the cookie of a refused User.
func TestGetSession_SignInRefusedExpiresCookie(t *testing.T) {
	svc := &fakeAuthService{CurrentUserFunc: func(token string) (auth.User, error) { return auth.User{}, auth.ErrSignInRefused }}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "old-session"})
	rec := httptest.NewRecorder()
	NewAuthHandlers(svc, false).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if !expiresSessionCookie(rec) {
		t.Error("session cookie not expired")
	}
}

// TestServerErrorBodiesNameNoServer: no 5xx body carries a mail host, a DNS
// server or a dial error; the detail stays in the log (specs/016 US1.4).
func TestServerErrorBodiesNameNoServer(t *testing.T) {
	dialErr := &imap.ErrUnavailable{Err: fmt.Errorf("dial tcp: lookup mail.example.com on 192.0.2.53:53: no such host")}

	t.Run("login", func(t *testing.T) {
		svc := &fakeAuthService{LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, fmt.Errorf("imap: connect: %w", dialErr)
		}}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
		rec := httptest.NewRecorder()
		NewAuthHandlers(svc, false).ServeHTTP(rec, req)
		assertGenericServerError(t, rec, http.StatusBadGateway, "imap_unavailable", mailServerUnavailableMessage)
	})

	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{
		{http.StatusBadGateway, "imap_unavailable", mailServerUnavailableMessage},
		{http.StatusServiceUnavailable, "imap_unavailable", mailServerUnavailableMessage},
		{http.StatusInternalServerError, "internal_error", internalErrorMessage},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeJSON(rec, tc.status, map[string]any{"error": tc.code, "message": dialErr.Error()})
			assertGenericServerError(t, rec, tc.status, tc.code, tc.want)
		})
	}

	t.Run("4xx untouched", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeJSON(rec, http.StatusNotFound, map[string]any{"error": "not_found", "message": "folder not found"})
		if !strings.Contains(rec.Body.String(), "folder not found") {
			t.Errorf("4xx body = %s, want its message kept", rec.Body.String())
		}
	})
}

func assertGenericServerError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d", rec.Code, status)
	}
	raw := rec.Body.String()
	for _, leak := range []string{"example.com", "192.0.2.53", "dial", "lookup"} {
		if strings.Contains(raw, leak) {
			t.Errorf("body %s contains %q", raw, leak)
		}
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != code || body["message"] != message {
		t.Errorf("body = %v, want error %q and message %q", body, code, message)
	}
}
