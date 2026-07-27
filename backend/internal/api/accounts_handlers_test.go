package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jimmy-yazji/imapio/backend/internal/auth"
)

func TestHandleListAccounts_OK(t *testing.T) {
	svc := &fakeAuthService{
		ListAccountsFunc: func(userID string) ([]auth.AccountSummary, error) {
			if userID != "user-1" {
				t.Errorf("ListAccounts got userID = %q, want %q", userID, "user-1")
			}
			return []auth.AccountSummary{
				{ID: "acct1", IMAPUsername: "alice@example.com", IsPrimary: true, CredentialStatus: "ok"},
				{ID: "acct2", IMAPUsername: "alice@hobby.example", IsPrimary: false, CredentialStatus: "needs_update"},
			}, nil
		},
	}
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
		"imap": {"host": "mail.hobby.example", "port": 993, "tlsMode": "tls", "username": "alice@hobby.example", "secret": "hunter3"},
		"smtp": {"host": "mail.hobby.example", "port": 587, "tlsMode": "starttls", "username": "alice@hobby.example", "secret": "smtp-secret"},
		"sieve": null
	}`
}

func TestHandleAddAccount_Created(t *testing.T) {
	svc := &fakeAuthService{
		AddAccountFunc: func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
			if userID != "user-1" {
				t.Errorf("AddAccount got userID = %q, want %q", userID, "user-1")
			}
			if cfg.IMAP.Host != "mail.hobby.example" || cfg.IMAP.Username != "alice@hobby.example" || cfg.IMAP.Secret != "hunter3" {
				t.Errorf("AddAccount got IMAP cfg = %+v, unexpected", cfg.IMAP)
			}
			if cfg.SMTP == nil || cfg.SMTP.Host != "mail.hobby.example" || cfg.SMTP.Secret != "smtp-secret" {
				t.Errorf("AddAccount got SMTP cfg = %+v, unexpected", cfg.SMTP)
			}
			if cfg.Sieve != nil {
				t.Errorf("AddAccount got Sieve cfg = %+v, want nil", cfg.Sieve)
			}
			return auth.AccountSummary{ID: "acct2", IMAPUsername: "alice@hobby.example", IsPrimary: false, CredentialStatus: "ok"}, nil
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
	if gotCfg.IMAP.Host != "mail.hobby.example" || gotCfg.IMAP.Secret != "hunter3" {
		t.Errorf("UpdateCredentials got IMAP cfg = %+v, unexpected", gotCfg.IMAP)
	}
}

func TestHandleUpdateCredentials_InvalidAccount_422(t *testing.T) {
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
	svc := &fakeAuthService{}
	handler := NewAccountsHandlers(svc)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader(addAccountRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}
