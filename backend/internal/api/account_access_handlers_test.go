package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

func TestChangePasswordAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{name: "changed", wantStatus: http.StatusNoContent},
		{name: "not verified", err: auth.ErrVerificationRequired, wantStatus: 403, wantCode: "verification_required"},
		{name: "stored password stale", err: auth.ErrPasswordNeeded, wantStatus: 422, wantCode: "password_needed"},
		{name: "rejected keeps the reason", err: &mailadmin.ErrRejected{Reason: "Too short."}, wantStatus: 422, wantCode: "password_rejected", wantMsg: "Too short."},
		{name: "unsupported", err: auth.ErrPasswordChangeUnsupported, wantStatus: 404, wantCode: "unsupported"},
		{name: "account server down", err: &mailadmin.ErrUnavailable{Err: errors.New("secret detail")}, wantStatus: 502, wantCode: "imap_unavailable", wantMsg: mailServerUnavailableMessage},
		{name: "mail server down", err: &imap.ErrUnavailable{}, wantStatus: 502, wantCode: "imap_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotKeep string
			var gotChange auth.PasswordChange
			handler := withTestUser(NewAccountAccessHandlers(&fakeAuthService{
				ChangePasswordFunc: func(_, keep string, change auth.PasswordChange) error {
					gotKeep, gotChange = keep, change
					return tc.err
				},
			}), auth.User{ID: "u1"})

			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", strings.NewReader(`{"grant":"g","newPassword":"new"}`))
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "this-session"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if gotKeep != "this-session" || gotChange.Grant != "g" || gotChange.New != "new" {
				t.Fatalf("called with %q, %+v", gotKeep, gotChange)
			}
			if tc.wantCode == "" {
				return
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body["error"] != tc.wantCode {
				t.Fatalf("code %q", body["error"])
			}
			if tc.wantMsg != "" && body["message"] != tc.wantMsg {
				t.Fatalf("message %q", body["message"])
			}
		})
	}
}

func TestPasswordSupported(t *testing.T) {
	t.Parallel()
	handler := withTestUser(NewAccountAccessHandlers(&fakeAuthService{
		PasswordChangeSupportedFunc: func(string) (bool, error) { return true, nil },
	}), auth.User{ID: "u1"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/password", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"supported":true`) || !strings.Contains(rec.Body.String(), `"changedAt":null`) {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestAcceptInvitationAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "signed in", wantStatus: http.StatusOK},
		{name: "link", err: auth.ErrLinkInvalid, wantStatus: http.StatusGone, wantCode: "link_invalid"},
		{name: "taken", err: auth.ErrAddressTaken, wantStatus: http.StatusConflict, wantCode: "address_taken"},
		{name: "weak password", err: &mailadmin.ErrRejected{Reason: "Too weak."}, wantStatus: 422, wantCode: "password_rejected"},
		{name: "key too powerful", err: auth.ErrMailAdminKeyTooPowerful, wantStatus: 500, wantCode: "internal_error"},
		{name: "mail server down", err: &imap.ErrUnavailable{}, wantStatus: 502, wantCode: "imap_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewAccountRecoveryHandlers(&fakeAuthService{
				AcceptInvitationFunc: func(token, password string) (auth.LoginResult, error) {
					if token != "t" || password != "p" {
						t.Errorf("called with %q %q", token, password)
					}
					return auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u"}, AccessToken: "a"}, tc.err
				},
			}, false, nil, nil, nil, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/invitations/accept", strings.NewReader(`{"token":"t","password":"p"}`)))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if tc.wantCode != "" && !strings.Contains(rec.Body.String(), `"error":"`+tc.wantCode+`"`) {
				t.Fatalf("body %s", rec.Body)
			}
			if tc.err == nil && (rec.Result().Cookies() == nil || !strings.Contains(rec.Body.String(), `"accessToken":"a"`)) {
				t.Fatalf("no session: %s", rec.Body)
			}
		})
	}
}

func TestLoginAtTheWrongAddress(t *testing.T) {
	t.Parallel()
	var gotHost string
	handler := NewAuthHandlers(&fakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			gotHost = req.Host
			return auth.LoginResult{}, &auth.ErrWrongAddress{SignInAt: "https://mail.example.org"}
		},
	}, false)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"a@example.org","password":"p"}`))
	req.Host = "mail.example.net"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"signInAt":"https://mail.example.org"`) {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if gotHost != "mail.example.net" {
		t.Fatalf("host %q", gotHost)
	}
}
