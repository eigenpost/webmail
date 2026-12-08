package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// providerAccountService refuses passwords as the auth service does for a
// provider account.
type providerAccountService struct {
	*fakeAuthService
}

func (providerAccountService) ChangeMailPassword(ctx context.Context, userID, accountID, password string) error {
	return auth.ErrProviderAccount
}

func TestAccountsList_SignInAndFeatures(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		ListAccountsFunc: func(string) ([]auth.AccountSummary, error) {
			return []auth.AccountSummary{
				{ID: "acct1", IMAPUsername: "alice@example.com", IsPrimary: true, CredentialStatus: "ok", SignIn: auth.SignInPassword},
				{ID: "acct2", IMAPUsername: "alice@gmail.com", CredentialStatus: "needs_update", SignIn: auth.SignInGoogle},
				{ID: "acct3", IMAPUsername: "alice@outlook.com", CredentialStatus: "ok", SignIn: auth.SignInMicrosoft},
			}, nil
		},
		GetUserFunc: func(userID string) (auth.User, error) { return auth.User{ID: userID}, nil },
	}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil))
	var body struct {
		Accounts []struct {
			SignIn   string `json:"signIn"`
			Features struct {
				Filters   *bool `json:"filters"`
				AutoReply *bool `json:"autoReply"`
			} `json:"features"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Accounts) != 3 {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	for i, want := range []struct {
		signIn string
		sieve  bool
	}{{"password", true}, {"google", false}, {"microsoft", false}} {
		a := body.Accounts[i]
		if a.SignIn != want.signIn || a.Features.Filters == nil || *a.Features.Filters != want.sieve || a.Features.AutoReply == nil || *a.Features.AutoReply != want.sieve {
			t.Errorf("account %d = %+v, want signIn %s and features %v", i, a, want.signIn, want.sieve)
		}
	}
}

func TestProviderAccount_PasswordRoutes400(t *testing.T) {
	t.Parallel()
	svc := providerAccountService{&fakeAuthService{
		UpdateCredentialsFunc: func(string, string, auth.AccountConfig) error { return auth.ErrProviderAccount },
	}}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
	for path, body := range map[string]string{
		"/api/v1/accounts/acct2/password":    `{"password":"hunter2"}`,
		"/api/v1/accounts/acct2/credentials": `{"imap":{"host":"imap.gmail.com","port":993,"tlsMode":"tls","username":"alice@gmail.com","secret":"hunter2"}}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, path, strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"error":"provider_account"`) {
			t.Errorf("PUT %s = %d %s, want 400 provider_account", path, rec.Code, rec.Body)
		}
	}
}

func TestNoPassword(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		NoPassword:         true,
		ChangePasswordFunc: func(string, string, auth.PasswordChange) error { return auth.ErrNoPassword },
		RecoveryAddressFunc: func(string) (auth.RecoveryAddressState, error) {
			return auth.RecoveryAddressState{}, auth.ErrNoPassword
		},
		ChangeRecoveryAddressFunc:   func(string, auth.TwoFactorProof, string) error { return auth.ErrNoPassword },
		PasswordChangeSupportedFunc: func(string) (bool, error) { t.Error("asked whether a missing password can change"); return false, nil },
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountAccessHandlers(svc))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/password", nil))
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || rec.Code != http.StatusOK || status["hasPassword"] != false {
		t.Fatalf("password status = %d %s", rec.Code, rec.Body)
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/auth/password", `{"grant":"g","newPassword":"x"}`},
		{http.MethodGet, "/api/v1/auth/recovery-address", ""},
		{http.MethodPut, "/api/v1/auth/recovery-address", `{"grant":"g","address":"bob@example.org"}`},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"error":"no_password"`) {
			t.Errorf("%s %s = %d %s, want 400 no_password", tc.method, tc.path, rec.Code, rec.Body)
		}
	}

	// Signed out: a reset link and a recovery confirmation for such a user.
	recovery := NewAccountRecoveryHandlers(&fakeAuthService{
		ResetAvailable:             true,
		ResetPasswordFunc:          func(auth.PasswordReset) error { return auth.ErrNoPassword },
		ConfirmRecoveryAddressFunc: func(string) error { return auth.ErrNoPassword },
	}, false, nil, nil, nil, nil)
	for path, body := range map[string]string{
		"/api/v1/auth/password/reset":           `{"token":"t","newPassword":"x"}`,
		"/api/v1/auth/recovery-address/confirm": `{"token":"t"}`,
	} {
		rec := httptest.NewRecorder()
		recovery.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"error":"no_password"`) {
			t.Errorf("POST %s = %d %s, want 400 no_password", path, rec.Code, rec.Body)
		}
	}
}

// The password status keeps its shape for a person with a password.
func TestPasswordStatus_HasPassword(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{PasswordChangeSupportedFunc: func(string) (bool, error) { return true, nil }}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "user-1"}, NewAccountAccessHandlers(svc)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/password", nil))
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status["hasPassword"] != true || status["supported"] != true {
		t.Fatalf("password status = %d %s", rec.Code, rec.Body)
	}
}
