package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

func TestSetPasswordAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "set", wantStatus: http.StatusNoContent},
		{name: "link", err: auth.ErrLinkInvalid, wantStatus: http.StatusGone, wantCode: "link_invalid"},
		{name: "short", err: &mailadmin.ErrRejected{Reason: "Use at least 8 characters."}, wantStatus: 422, wantCode: "password_rejected"},
		{name: "mail server down", err: &mailadmin.ErrUnavailable{Err: errors.New("dial tcp mail.example.net:443: i/o timeout")}, wantStatus: 502, wantCode: "imap_unavailable"},
		{name: "too many", err: &auth.ErrTooManyAttempts{RetryAfter: time.Minute}, wantStatus: 429, wantCode: "too_many_attempts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewAccountRecoveryHandlers(&fakeAuthService{
				SetPasswordFromLinkFunc: func(req auth.SetPassword) error {
					if req.Token != "t" || req.Password != "Bob-password-2" || req.ClientIP != netip.MustParseAddr("192.0.2.7") {
						t.Errorf("called with %+v", req)
					}
					return tc.err
				},
			}, false, nil, nil, nil, nil)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/set-password", strings.NewReader(`{"token":"t","password":"Bob-password-2"}`))
			req.RemoteAddr = "192.0.2.7:1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if tc.wantCode != "" && !strings.Contains(rec.Body.String(), `"error":"`+tc.wantCode+`"`) {
				t.Fatalf("body %s", rec.Body)
			}
			if tc.wantStatus == 429 && rec.Header().Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
			// It signs nobody in.
			if len(rec.Result().Cookies()) != 0 {
				t.Errorf("cookies set: %v", rec.Result().Cookies())
			}
			if strings.Contains(rec.Body.String(), "example.net") || strings.Contains(rec.Body.String(), "Bob-password-2") {
				t.Errorf("body names the server or the password: %s", rec.Body)
			}
		})
	}
}

func TestSetPasswordCheckAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{name: "known", wantStatus: http.StatusOK, wantBody: `{"address":"bob@example.org"}`},
		{name: "link", err: auth.ErrLinkInvalid, wantStatus: http.StatusGone, wantBody: `"error":"link_invalid"`},
		{name: "too many", err: &auth.ErrTooManyAttempts{RetryAfter: time.Minute}, wantStatus: 429, wantBody: `"error":"too_many_attempts"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewAccountRecoveryHandlers(&fakeAuthService{
				SetPasswordLinkAddressFunc: func(token string, _ netip.Addr) (string, error) {
					if token != "t" {
						t.Errorf("token %q", token)
					}
					if tc.err != nil {
						return "", tc.err
					}
					return "bob@example.org", nil
				},
			}, false, nil, nil, nil, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/set-password/check", strings.NewReader(`{"token":"t"}`)))
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
		})
	}
}
