package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// fakeHumanCheck is a siteverify that passes a token "pass|action|host" for
// that action and host and refuses every other one. It counts its calls.
func fakeHumanCheck(t *testing.T) (*turnstile.Verifier, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Response string `json:"response"`
			RemoteIP string `json:"remoteip"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("siteverify body: %v", err)
		}
		if req.RemoteIP != "192.0.2.1" {
			t.Errorf("remoteip %q, want the client's", req.RemoteIP)
		}
		answer := map[string]any{"success": false, "error-codes": []string{"invalid-input-response"}}
		if parts := strings.Split(req.Response, "|"); len(parts) == 3 && parts[0] == "pass" {
			answer = map[string]any{"success": true, "action": parts[1], "hostname": parts[2]}
		}
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Errorf("siteverify answer: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return turnstile.New("1x00000000000000000000AA", "0x4AAAAAAAexample", turnstile.WithURL(srv.URL)), &calls
}

func TestLoginHumanCheck(t *testing.T) {
	for _, tc := range []struct {
		name       string
		off        bool
		body       string
		wantStatus int
		wantLogin  bool
		wantCalls  int32
	}{
		{name: "off ignores the token", off: true, body: `{"email":"alice@example.com","password":"p","turnstileToken":"anything"}`, wantStatus: 200, wantLogin: true},
		{name: "off without a token", off: true, body: `{"email":"alice@example.com","password":"p"}`, wantStatus: 200, wantLogin: true},
		{name: "passed", body: `{"email":"alice@example.com","password":"p","turnstileToken":"pass|sign-in|mail.example.com"}`, wantStatus: 200, wantLogin: true, wantCalls: 1},
		{name: "missing token", body: `{"email":"alice@example.com","password":"p"}`, wantStatus: 403},
		{name: "refused", body: `{"email":"alice@example.com","password":"p","turnstileToken":"bot"}`, wantStatus: 403, wantCalls: 1},
		{name: "another route's token", body: `{"email":"alice@example.com","password":"p","turnstileToken":"pass|forgot-password|mail.example.com"}`, wantStatus: 403, wantCalls: 1},
		{name: "another host's token", body: `{"email":"alice@example.com","password":"p","turnstileToken":"pass|sign-in|mail.example.org"}`, wantStatus: 403, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logins := 0
			svc := &fakeAuthService{LoginFunc: func(auth.LoginRequest) (auth.LoginResult, error) {
				logins++
				return auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u"}, AccessToken: "a"}, nil
			}}
			v, calls := fakeHumanCheck(t)
			var opts []AuthHandlerOption
			if !tc.off {
				opts = append(opts, WithHumanCheck(v))
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tc.body))
			req.Host = "mail.example.com:8080"
			rec := httptest.NewRecorder()
			NewAuthHandlers(svc, true, opts...).ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if tc.wantStatus == 403 && !strings.Contains(rec.Body.String(), `"error":"human_check_failed"`) {
				t.Errorf("body %s", rec.Body)
			}
			if (logins == 1) != tc.wantLogin {
				t.Errorf("signed in %d times; a failed check must not reach the limits", logins)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Errorf("Cloudflare asked %d times, want %d", got, tc.wantCalls)
			}
		})
	}
}

func TestForgotPasswordHumanCheck(t *testing.T) {
	for _, tc := range []struct {
		name       string
		off        bool
		body       string
		wantStatus int
		wantAsked  bool
		wantCalls  int32
	}{
		{name: "off ignores the token", off: true, body: `{"email":"alice@example.com","turnstileToken":"anything"}`, wantStatus: 202, wantAsked: true},
		{name: "passed", body: `{"email":"alice@example.com","turnstileToken":"pass|forgot-password|mail.example.com"}`, wantStatus: 202, wantAsked: true, wantCalls: 1},
		{name: "missing token", body: `{"email":"alice@example.com"}`, wantStatus: 403},
		{name: "refused", body: `{"email":"alice@example.com","turnstileToken":"bot"}`, wantStatus: 403, wantCalls: 1},
		{name: "sign-in token", body: `{"email":"alice@example.com","turnstileToken":"pass|sign-in|mail.example.com"}`, wantStatus: 403, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			svc := &fakeAuthService{RequestPasswordResetFunc: func(string) error { asked++; return nil }}
			v, calls := fakeHumanCheck(t)
			if tc.off {
				v = nil
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password/forgot", strings.NewReader(tc.body))
			req.Host = "mail.example.com"
			rec := httptest.NewRecorder()
			NewAccountRecoveryHandlers(svc, false, nil, nil, nil, v).ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if tc.wantStatus == 403 && !strings.Contains(rec.Body.String(), `"error":"human_check_failed"`) {
				t.Errorf("body %s", rec.Body)
			}
			if (asked == 1) != tc.wantAsked {
				t.Errorf("reset asked %d times; a failed check must not be counted", asked)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Errorf("Cloudflare asked %d times, want %d", got, tc.wantCalls)
			}
		})
	}
}

func TestOptionsGiveTheSiteKey(t *testing.T) {
	v, _ := fakeHumanCheck(t)
	rec := httptest.NewRecorder()
	NewAccountRecoveryHandlers(&fakeAuthService{}, false, nil, nil, nil, v).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/options", nil))
	want := `{"addAccount":[],"forgotPassword":false,"passkeys":false,"providers":[],"signIn":[],"turnstile":{"siteKey":"1x00000000000000000000AA"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("options %s, want %s", got, want)
	}
}
