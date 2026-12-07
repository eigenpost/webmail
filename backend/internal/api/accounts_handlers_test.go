package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
)

func TestHandleListAccounts_OK(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		ListAccountsFunc: func(userID string) ([]auth.AccountSummary, error) {
			if userID != "user-1" {
				t.Errorf("ListAccounts got userID = %q, want %q", userID, "user-1")
			}
			return []auth.AccountSummary{
				{ID: "acct1", IMAPUsername: "alice@example.com", IsPrimary: true, CredentialStatus: "ok"},
				{ID: "acct2", IMAPUsername: "alice@example.org", IsPrimary: false, CredentialStatus: "needs_update"},
			}, nil
		},
	}
	svc.GetUserFunc = func(userID string) (auth.User, error) { return auth.User{ID: userID}, nil }
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Accounts []accountSummaryResponse `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.Accounts) != 2 {
		t.Fatalf("len(accounts) = %d, want 2", len(body.Accounts))
	}
	if body.Accounts[0].ID != "acct1" || !body.Accounts[0].IsPrimary || body.Accounts[0].CredentialStatus != "ok" {
		t.Errorf("accounts[0] = %+v, unexpected", body.Accounts[0])
	}
	if body.Accounts[1].ID != "acct2" || body.Accounts[1].IsPrimary || body.Accounts[1].CredentialStatus != "needs_update" {
		t.Errorf("accounts[1] = %+v, unexpected", body.Accounts[1])
	}
}

func TestHandleListAccounts_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAccountsHandlers(svc) // no withUser wrapper -- no User in context

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func addAccountRequestJSON() string {
	return `{
		"imap": {"host": "mail.example.org", "port": 993, "tlsMode": "tls", "username": "alice@example.org", "secret": "hunter3"},
		"smtp": {"host": "mail.example.org", "port": 587, "tlsMode": "starttls", "username": "alice@example.org", "secret": "smtp-secret"},
		"sieve": null
	}`
}

func TestHandleAddAccount_Created(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		AddAccountFunc: func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
			if userID != "user-1" {
				t.Errorf("AddAccount got userID = %q, want %q", userID, "user-1")
			}
			if cfg.IMAP.Host != "mail.example.org" || cfg.IMAP.Username != "alice@example.org" || cfg.IMAP.Secret != "hunter3" {
				t.Errorf("AddAccount got IMAP cfg = %+v, unexpected", cfg.IMAP)
			}
			if cfg.SMTP == nil || cfg.SMTP.Host != "mail.example.org" || cfg.SMTP.Secret != "smtp-secret" {
				t.Errorf("AddAccount got SMTP cfg = %+v, unexpected", cfg.SMTP)
			}
			if cfg.Sieve != nil {
				t.Errorf("AddAccount got Sieve cfg = %+v, want nil", cfg.Sieve)
			}
			return auth.AccountSummary{ID: "acct2", IMAPUsername: "alice@example.org", IsPrimary: false, CredentialStatus: "ok"}, nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var body accountSummaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.ID != "acct2" || body.IsPrimary || body.CredentialStatus != "ok" {
		t.Fatalf("body = %+v, unexpected", body)
	}
}

func TestHandleAddAccount_InvalidAccount_422(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		AddAccountFunc: func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
			return auth.AccountSummary{}, &auth.ErrInvalidAccount{Err: errNotOwned}
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_account" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_account")
	}
}

func TestHandleAddAccount_MalformedJSON(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestHandleRemoveAccount_NoContent(t *testing.T) {
	t.Parallel()
	var gotUserID, gotAccountID string
	svc := &fakeAuthService{
		RemoveAccountFunc: func(userID string, accountID string) error {
			gotUserID, gotAccountID = userID, accountID
			return nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct2", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if gotUserID != "user-1" || gotAccountID != "acct2" {
		t.Errorf("RemoveAccount got (%q, %q), want (%q, %q)", gotUserID, gotAccountID, "user-1", "acct2")
	}
}

func TestHandleRemoveAccount_PrimaryImmutable_400(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		RemoveAccountFunc: func(userID string, accountID string) error {
			return auth.ErrPrimaryAccountImmutable
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/primary-acct", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "primary_account_immutable" {
		t.Errorf("error code = %q, want %q", body.Error, "primary_account_immutable")
	}
}

func TestHandleRemoveAccount_NotFound_404(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		RemoveAccountFunc: func(userID string, accountID string) error {
			return errNotOwned
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/not-mine", nil)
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

func TestHandleRemoveAccount_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAccountsHandlers(svc)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct2", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestHandleUpdateCredentials_NoContent(t *testing.T) {
	t.Parallel()
	var gotUserID, gotAccountID string
	var gotCfg auth.AccountConfig
	svc := &fakeAuthService{
		UpdateCredentialsFunc: func(userID string, accountID string, cfg auth.AccountConfig) error {
			gotUserID, gotAccountID, gotCfg = userID, accountID, cfg
			return nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if gotUserID != "user-1" || gotAccountID != "acct2" {
		t.Errorf("UpdateCredentials got (%q, %q), want (%q, %q)", gotUserID, gotAccountID, "user-1", "acct2")
	}
	if gotCfg.IMAP.Host != "mail.example.org" || gotCfg.IMAP.Secret != "hunter3" {
		t.Errorf("UpdateCredentials got IMAP cfg = %+v, unexpected", gotCfg.IMAP)
	}
}

func TestHandleUpdateCredentials_InvalidAccount_422(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		UpdateCredentialsFunc: func(userID string, accountID string, cfg auth.AccountConfig) error {
			return &auth.ErrInvalidAccount{Err: errNotOwned}
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_account" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_account")
	}
}

func TestHandleUpdateCredentials_NotFound_404(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		UpdateCredentialsFunc: func(userID string, accountID string, cfg auth.AccountConfig) error {
			return errNotOwned
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/not-mine/credentials", strings.NewReader(addAccountRequestJSON()))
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

func TestHandleUpdateCredentials_MalformedJSON(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestHandleUpdateCredentials_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAccountsHandlers(svc)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// A null field counts as absent, so a short body with "imap": null is still
// the short shape.
func TestHandleAddAccount_NullFieldsAreAbsent(t *testing.T) {
	t.Parallel()
	called := false
	svc := &fakeAuthService{
		AddAccountByAddressFunc: func(string, string, string) (auth.AccountSummary, error) {
			called = true
			return auth.AccountSummary{ID: "acct2"}, nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(`{"email": "alice@example.com", "password": "hunter3", "imap": null, "sieve": null}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || !called {
		t.Fatalf("status = %d, called = %v; want 201 via AddAccountByAddress", rec.Code, called)
	}
}

func TestHandleAddAccount_ShortShapeRoutedToAddAccountByAddress(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		AddAccountByAddressFunc: func(userID, email, password string) (auth.AccountSummary, error) {
			if userID != "user-1" || email != "alice@example.com" || password != "hunter3" {
				t.Errorf("AddAccountByAddress(%q, %q, %q), unexpected", userID, email, password)
			}
			return auth.AccountSummary{ID: "acct2", IMAPUsername: "alice@example.com", CredentialStatus: "ok"}, nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(`{"email": "alice@example.com", "password": "hunter3"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
}

func TestHandleAddAccount_ErrorMapping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not allowed", auth.ErrAccountNotAllowed, http.StatusForbidden, "account_not_allowed"},
		{"discovery failed", fmt.Errorf("%w: %w", auth.ErrDiscoveryFailed, errors.New("nothing")), http.StatusUnprocessableEntity, "discovery_failed"},
		{"invalid account", &auth.ErrInvalidAccount{Err: errors.New("rejected")}, http.StatusUnprocessableEntity, "invalid_account"},
		{"not an address", fmt.Errorf("auth: add account: %w", config.ErrInvalidAddress), http.StatusBadRequest, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeAuthService{
				AddAccountByAddressFunc: func(string, string, string) (auth.AccountSummary, error) { return auth.AccountSummary{}, tc.err },
				AddAccountFunc:          func(string, auth.AccountConfig) (auth.AccountSummary, error) { return auth.AccountSummary{}, tc.err },
			}
			handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
			for _, body := range []string{`{"email": "alice@example.com", "password": "hunter3"}`, addAccountRequestJSON()} {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(body))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.status, rec.Body.String())
				}
				var got apiErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("json.Unmarshal: %v", err)
				}
				if got.Error != tc.code {
					t.Errorf("error = %q, want %q", got.Error, tc.code)
				}
			}
		})
	}
}

// The body is the short shape when email is present and the full shape when
// imap is; both, neither, or a field of the other shape is a 400 without
// calling the service.
func TestHandleAddAccount_AmbiguousBodies_400(t *testing.T) {
	t.Parallel()
	imapPart := `"imap": {"host": "mail.example.com", "port": 993, "tlsMode": "tls", "username": "alice@example.com", "secret": "hunter3"}`
	bodies := map[string]string{
		"both":                `{"email": "alice@example.com", "password": "hunter3", ` + imapPart + `}`,
		"neither":             `{}`,
		"password only":       `{"password": "hunter3"}`,
		"smtp only":           `{"smtp": {"host": "mail.example.com", "port": 465, "tlsMode": "tls", "username": "alice@example.com", "secret": "hunter3"}}`,
		"email with smtp":     `{"email": "alice@example.com", "password": "hunter3", "smtp": {"host": "mail.example.com", "port": 465, "tlsMode": "tls", "username": "alice@example.com", "secret": "x"}}`,
		"imap with password":  `{"password": "hunter3", ` + imapPart + `}`,
		"email, no password":  `{"email": "alice@example.com"}`,
		"imap, bad tls mode":  `{"imap": {"host": "mail.example.com", "port": 993, "tlsMode": "ssl", "username": "alice@example.com", "secret": "hunter3"}}`,
		"null email, no imap": `{"email": null, "password": "hunter3"}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			svc := &fakeAuthService{} // any call panics
			handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts", strings.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			var got apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if got.Error != "invalid_request" {
				t.Errorf("error = %q, want invalid_request", got.Error)
			}
		})
	}
}

func TestHandleListAccounts_Address(t *testing.T) {
	t.Parallel()
	signIn := "Alice@Example.com"
	tests := []struct {
		name    string
		user    auth.User
		account auth.AccountSummary
		want    string
	}{
		{
			name:    "primary with sign-in address and local-part username",
			user:    auth.User{ID: "user-1", SignInAddress: &signIn},
			account: auth.AccountSummary{ID: "acct1", IMAPUsername: "test", IsPrimary: true, CredentialStatus: "ok"},
			want:    "alice@example.com",
		},
		{
			name:    "primary without sign-in address and email username",
			user:    auth.User{ID: "user-1"},
			account: auth.AccountSummary{ID: "acct1", IMAPUsername: "Bob@Example.org", IsPrimary: true, CredentialStatus: "ok"},
			want:    "bob@example.org",
		},
		{
			name:    "primary without sign-in address and local-part username",
			user:    auth.User{ID: "user-1"},
			account: auth.AccountSummary{ID: "acct1", IMAPUsername: "test", IsPrimary: true, CredentialStatus: "ok"},
			want:    "",
		},
		{
			name:    "non-primary with email username ignores sign-in address",
			user:    auth.User{ID: "user-1", SignInAddress: &signIn},
			account: auth.AccountSummary{ID: "acct2", IMAPUsername: "ALICE@example.net", IsPrimary: false, CredentialStatus: "ok"},
			want:    "alice@example.net",
		},
		{
			name:    "non-primary with local-part username",
			user:    auth.User{ID: "user-1", SignInAddress: &signIn},
			account: auth.AccountSummary{ID: "acct2", IMAPUsername: "bob", IsPrimary: false, CredentialStatus: "ok"},
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeAuthService{
				ListAccountsFunc: func(string) ([]auth.AccountSummary, error) {
					return []auth.AccountSummary{tt.account}, nil
				},
				GetUserFunc: func(string) (auth.User, error) { return tt.user, nil },
			}
			handler := withUser(tt.user, NewAccountsHandlers(svc))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			var body struct {
				Accounts []map[string]any `json:"accounts"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if len(body.Accounts) != 1 {
				t.Fatalf("len(accounts) = %d, want 1", len(body.Accounts))
			}
			item := body.Accounts[0]
			got, present := item["address"]
			if tt.want == "" {
				if present {
					t.Errorf("address = %v, want omitted", got)
				}
			} else if got != tt.want {
				t.Errorf("address = %v, want %q", got, tt.want)
			}
			if item["imapUsername"] != tt.account.IMAPUsername || item["id"] != tt.account.ID ||
				item["isPrimary"] != tt.account.IsPrimary || item["credentialStatus"] != tt.account.CredentialStatus {
				t.Errorf("existing fields changed: %v", item)
			}
		})
	}
}

// TestHandleListAccounts_AddressThroughAccessToken goes through the real
// RequireAccessToken, whose context User carries only the token's claims, so
// the primary account's address must come from the stored User.
func TestHandleListAccounts_AddressThroughAccessToken(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	signIn := "test@example.com"
	svc := &fakeAuthService{
		GetUserFunc: func(userID string) (auth.User, error) {
			if userID != "user-1" {
				t.Errorf("GetUser got userID = %q, want %q", userID, "user-1")
			}
			return auth.User{ID: "user-1", SignInAddress: &signIn, PrimaryIMAPUsername: "test"}, nil
		},
		ListAccountsFunc: func(string) ([]auth.AccountSummary, error) {
			return []auth.AccountSummary{
				{ID: "acct1", IMAPUsername: "test", IsPrimary: true, CredentialStatus: "ok"},
			}, nil
		},
	}
	h := RequireAccessToken(enc, AccessCheck{})(NewAccountsHandlers(svc))

	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-1", ExpiresAt: time.Now().Add(time.Hour), SignIn: signIn})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var body struct {
		Accounts []accountSummaryResponse `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.Accounts) != 1 || body.Accounts[0].Address != "test@example.com" {
		t.Fatalf("accounts = %+v, want one with address %q", body.Accounts, "test@example.com")
	}
}

func TestHandleListAccounts_GetUserFails500(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		GetUserFunc: func(string) (auth.User, error) { return auth.User{}, errors.New("database down") },
		ListAccountsFunc: func(string) ([]auth.AccountSummary, error) {
			return []auth.AccountSummary{{ID: "acct1", IMAPUsername: "test", IsPrimary: true, CredentialStatus: "ok"}}, nil
		},
	}
	handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "database down") {
		t.Errorf("500 body leaks the error: %s", rec.Body.String())
	}
}
