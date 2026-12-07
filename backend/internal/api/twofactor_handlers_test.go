package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// withTestUser wraps h with a static context.WithValue matching
// RequireAccessToken's userContextKey wiring, so these handler tests can
// exercise the 2fa handlers directly (as cmd/server/main.go mounts them,
// behind RequireAccessToken) without needing a real auth.Service-backed
// session lookup.
func withTestUser(h http.Handler, user auth.User) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

func TestHandleEnrollTwoFactor_OK(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		EnrollTwoFactorFunc: func(userID string) (auth.TwoFactorEnrollment, error) {
			if userID != "user-1" {
				t.Errorf("EnrollTwoFactor got userID = %q, want %q", userID, "user-1")
			}
			return auth.TwoFactorEnrollment{ProvisioningURI: "otpauth://totp/Eigenpost:alice@example.com?secret=ABC&issuer=Eigenpost"}, nil
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/enroll", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		ProvisioningURI string `json:"provisioningUri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.ProvisioningURI == "" {
		t.Fatalf("expected a non-empty provisioningUri")
	}
}

func TestHandleEnrollTwoFactor_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewTwoFactorHandlers(svc) // no user in context

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/enroll", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}

func TestHandleVerifyTwoFactor_OK(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		VerifyTwoFactorFunc: func(userID, code string) ([]string, error) {
			if userID != "user-1" || code != "123456" {
				t.Errorf("VerifyTwoFactor got (userID, code) = (%q, %q)", userID, code)
			}
			return []string{"ABCD-1234", "EFGH-5678"}, nil
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/verify", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.RecoveryCodes) != 2 {
		t.Fatalf("recoveryCodes = %v, want 2 entries", body.RecoveryCodes)
	}
}

func TestHandleVerifyTwoFactor_InvalidCode_422(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		VerifyTwoFactorFunc: func(userID, code string) ([]string, error) {
			return nil, auth.ErrInvalidCode
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/verify", strings.NewReader(`{"code":"000000"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_code" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_code")
	}
}

func TestHandleVerifyTwoFactor_MalformedJSON(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/verify", strings.NewReader(`{not-json`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestHandleVerifyTwoFactor_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewTwoFactorHandlers(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/verify", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}

func TestHandleDisableTwoFactor_NoContent(t *testing.T) {
	t.Parallel()
	var gotUserID string
	svc := &fakeAuthService{
		DisableTwoFactorFunc: func(userID string) error {
			gotUserID = userID
			return nil
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/disable", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if gotUserID != "user-1" {
		t.Errorf("DisableTwoFactor got userID = %q, want %q", gotUserID, "user-1")
	}
}

func TestHandleDisableTwoFactor_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewTwoFactorHandlers(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/disable", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}

func TestHandleRegenerateRecoveryCodes_OK(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		RegenerateRecoveryCodesFunc: func(userID string) ([]string, error) {
			if userID != "user-1" {
				t.Errorf("RegenerateRecoveryCodes got userID = %q, want %q", userID, "user-1")
			}
			return []string{"WXYZ-9999"}, nil
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/recovery-codes/regenerate", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.RecoveryCodes) != 1 || body.RecoveryCodes[0] != "WXYZ-9999" {
		t.Fatalf("recoveryCodes = %v, want [WXYZ-9999]", body.RecoveryCodes)
	}
}

func TestHandleRegenerateRecoveryCodes_NotFound_404(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		RegenerateRecoveryCodesFunc: func(userID string) ([]string, error) {
			return nil, auth.ErrTwoFactorNotEnabled
		},
	}
	handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/recovery-codes/regenerate", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestHandleRegenerateRecoveryCodes_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewTwoFactorHandlers(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/recovery-codes/regenerate", strings.NewReader(`{"code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}

// --- POST /api/v1/auth/login/2fa (registered in auth_handlers.go, tested
// here alongside the rest of the 2FA surface) ---

func TestHandleCompleteTwoFactorLogin_OK_SetsSessionCookie(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		CompleteTwoFactorLoginFunc: func(pendingLoginToken, code string, _ netip.Addr) (auth.LoginResult, error) {
			if pendingLoginToken != "pending-token-123" || code != "123456" {
				t.Errorf("CompleteTwoFactorLogin got (token, code) = (%q, %q)", pendingLoginToken, code)
			}
			return auth.LoginResult{
				Session:              auth.Session{Token: "sesstoken", UserID: "user-1"},
				AccessToken:          "access-token-abc",
				AccessTokenExpiresAt: time.Now().Add(auth.AccessTokenTTL),
			}, nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/2fa", strings.NewReader(`{"pendingLoginToken":"pending-token-123","code":"123456"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Status string `json:"status"`
		UserID string `json:"userId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Status != "ok" || body.UserID != "user-1" {
		t.Fatalf("body = %+v, want status=ok userId=user-1", body)
	}

	var found *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "imapio_session" {
			found = c
		}
	}
	if found == nil || found.Value != "sesstoken" {
		t.Fatalf("expected a session cookie with value sesstoken, got %+v", found)
	}
}

func TestHandleCompleteTwoFactorLogin_InvalidCredentials_401(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		CompleteTwoFactorLoginFunc: func(pendingLoginToken, code string, _ netip.Addr) (auth.LoginResult, error) {
			return auth.LoginResult{}, errors.New("boom") // handler must not distinguish the reason
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/2fa", strings.NewReader(`{"pendingLoginToken":"bad","code":"000000"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_credentials" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_credentials")
	}

	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("expected no cookie to be set on failure")
	}
}

func TestHandleCompleteTwoFactorLogin_MalformedJSON(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/2fa", strings.NewReader(`{not-json`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// A wrong proof is 422, never 401: a 401 would make the client refresh or sign out.
func TestHandleTwoFactorChange_WrongProof(t *testing.T) {
	t.Parallel()
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{auth.ErrInvalidCode, http.StatusUnprocessableEntity, "invalid_code"},
		{auth.ErrInvalidCredentials, http.StatusUnprocessableEntity, "invalid_password"},
		{&auth.ErrTooManyAttempts{RetryAfter: time.Minute}, http.StatusTooManyRequests, "too_many_attempts"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			svc := &fakeAuthService{DisableTwoFactorFunc: func(string) error { return tt.err }}
			handler := withTestUser(NewTwoFactorHandlers(svc), auth.User{ID: "user-1"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/2fa/disable", strings.NewReader(`{"code":"000000"}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.code) {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body.String(), tt.status, tt.code)
			}
		})
	}
}
