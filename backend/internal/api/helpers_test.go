package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// oversizedJSON returns a syntactically open JSON object whose one string
// value is limit bytes long, so the decoder keeps reading past limit.
func oversizedJSON(limit int) string {
	return `{"pad":"` + strings.Repeat("a", limit) + `"}`
}

const testAccountJSON = `{"imap":{"host":"imap.example.com","port":993,"tlsMode":"tls","username":"alice@example.com","secret":"secret"}}`

// bodyLimitRoutes builds one handler per route group, each backed by fakes
// that succeed, so a normal-size body reaches the success status.
func bodyLimitRoutes() map[string]http.Handler {
	engine := &fakeEngine{
		SetFlagsFunc: func(folder string, uid uint32, add, remove []string) error { return nil },
		FetchPreviewsFunc: func(folder string, uids []uint32) (map[uint32]string, error) {
			return map[uint32]string{1: "hello"}, nil
		},
		SaveDraftFunc: func(raw []byte, messageID string) (string, uint32, error) { return "Drafts", 812, nil },
	}
	svc := &fakeAuthService{
		AddAccountFunc: func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
			return auth.AccountSummary{ID: "acct2", IMAPUsername: "alice@example.com", CredentialStatus: "ok"}, nil
		},
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, auth.ErrInvalidCredentials
		},
		VerifyTwoFactorFunc: func(userID, code string) ([]string, error) {
			return []string{"recovery-1"}, nil
		},
		CompleteTwoFactorLoginFunc: func(pendingLoginToken, code string, _ netip.Addr) (auth.LoginResult, error) {
			return auth.LoginResult{
				Session:              auth.Session{Token: "token", UserID: "user-1", ExpiresAt: time.Now().Add(time.Hour)},
				AccessToken:          "access",
				AccessTokenExpiresAt: time.Now().Add(time.Minute),
			}, nil
		},
	}
	manager := &fakeManager{
		ListScriptsFunc: noActiveScript,
		PutScriptFunc:   func(cfg sieve.SieveConfig, name, content string) error { return nil },
	}
	return map[string]http.Handler{
		"imap":     NewImapHandlers(fixedImapResolver(engine)),
		"accounts": withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc)),
		"auth":     NewAuthHandlers(svc, false),
		"2fa":      withUser(auth.User{ID: "user-1"}, NewTwoFactorHandlers(svc)),
		"drafts":   NewDraftHandlers(fixedImapResolver(engine), NewAccountLocks()),
		"sieve":    NewSieveHandlers(manager, fixedSieveConfigResolver(testAccountSieveConfig)),
	}
}

func TestRequestBodyLimits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		group      string
		method     string
		path       string
		body       string
		wantStatus int
		wantError  string
	}{
		{name: "imap flags oversized", group: "imap", method: http.MethodPatch, path: "/api/v1/accounts/acct1/folders/INBOX/messages/42/flags", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "imap flags normal", group: "imap", method: http.MethodPatch, path: "/api/v1/accounts/acct1/folders/INBOX/messages/42/flags", body: `{"add":["\\Seen"]}`, wantStatus: http.StatusNoContent},
		{name: "imap bulk oversized", group: "imap", method: http.MethodPost, path: "/api/v1/accounts/acct1/messages/bulk", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "previews oversized", group: "imap", method: http.MethodPost, path: "/api/v1/accounts/acct1/folders/INBOX/previews", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "previews normal", group: "imap", method: http.MethodPost, path: "/api/v1/accounts/acct1/folders/INBOX/previews", body: `{"uids":[1]}`, wantStatus: http.StatusOK},
		{name: "accounts add oversized", group: "accounts", method: http.MethodPost, path: "/api/v1/accounts", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "accounts add normal", group: "accounts", method: http.MethodPost, path: "/api/v1/accounts", body: testAccountJSON, wantStatus: http.StatusCreated},
		{name: "auth login oversized", group: "auth", method: http.MethodPost, path: "/api/v1/auth/login", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "auth login normal", group: "auth", method: http.MethodPost, path: "/api/v1/auth/login", body: `{"email":"alice@example.com","password":"wrong"}`, wantStatus: http.StatusUnauthorized, wantError: "invalid_credentials"},
		{name: "auth 2fa oversized", group: "auth", method: http.MethodPost, path: "/api/v1/auth/login/2fa", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "auth 2fa normal", group: "auth", method: http.MethodPost, path: "/api/v1/auth/login/2fa", body: `{"pendingLoginToken":"pending","code":"123456"}`, wantStatus: http.StatusOK},
		{name: "2fa verify oversized", group: "2fa", method: http.MethodPost, path: "/api/v1/auth/2fa/verify", body: oversizedJSON(maxJSONBodyBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "2fa verify normal", group: "2fa", method: http.MethodPost, path: "/api/v1/auth/2fa/verify", body: `{"code":"123456"}`, wantStatus: http.StatusOK},
		{name: "drafts save oversized", group: "drafts", method: http.MethodPost, path: "/api/v1/accounts/acct1/drafts", body: oversizedJSON(maxComposeRequestBytes), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "drafts save over the JSON limit is still accepted", group: "drafts", method: http.MethodPost, path: "/api/v1/accounts/acct1/drafts", body: `{"from":"alice@example.com","subject":"Plan","textBody":"` + strings.Repeat("a", maxJSONBodyBytes) + `"}`, wantStatus: http.StatusCreated},
		{name: "sieve put oversized", group: "sieve", method: http.MethodPut, path: "/api/v1/accounts/acct1/sieve/scripts/main", body: strings.Repeat("#", maxSieveScriptBytes+1), wantStatus: http.StatusRequestEntityTooLarge, wantError: "payload_too_large"},
		{name: "sieve put at the limit", group: "sieve", method: http.MethodPut, path: "/api/v1/accounts/acct1/sieve/scripts/main", body: strings.Repeat("#", maxSieveScriptBytes), wantStatus: http.StatusNoContent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := bodyLimitRoutes()[tt.group]
			rec := doDraftRequest(t, h, tt.method, tt.path, tt.body)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %.200q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantError != "" {
				if got := decodeBody(t, rec)["error"]; got != tt.wantError {
					t.Fatalf("error = %v, want %q", got, tt.wantError)
				}
			}
		})
	}
}

// Malformed (not oversized) bodies keep each group's existing 400 code.
func TestDecodeJSONMalformedKeepsErrorCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		group     string
		method    string
		path      string
		wantError string
	}{
		{name: "imap flags", group: "imap", method: http.MethodPatch, path: "/api/v1/accounts/acct1/folders/INBOX/messages/42/flags", wantError: "bad_request"},
		{name: "previews", group: "imap", method: http.MethodPost, path: "/api/v1/accounts/acct1/folders/INBOX/previews", wantError: "bad_request"},
		{name: "create folder", group: "imap", method: http.MethodPost, path: "/api/v1/accounts/acct1/folders", wantError: "bad_request"},
		{name: "accounts add", group: "accounts", method: http.MethodPost, path: "/api/v1/accounts", wantError: "invalid_request"},
		{name: "auth login", group: "auth", method: http.MethodPost, path: "/api/v1/auth/login", wantError: "invalid_request"},
		{name: "2fa verify", group: "2fa", method: http.MethodPost, path: "/api/v1/auth/2fa/verify", wantError: "invalid_request"},
		{name: "drafts save", group: "drafts", method: http.MethodPost, path: "/api/v1/accounts/acct1/drafts", wantError: "invalid_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doDraftRequest(t, bodyLimitRoutes()[tt.group], tt.method, tt.path, `{not json`)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %q)", rec.Code, rec.Body.String())
			}
			if got := decodeBody(t, rec)["error"]; got != tt.wantError {
				t.Fatalf("error = %v, want %q", got, tt.wantError)
			}
		})
	}
}

func TestParseUID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		uid        string
		wantStatus int
		wantUID    uint32
	}{
		{name: "valid", uid: "42", wantStatus: http.StatusOK, wantUID: 42},
		{name: "zero passes to the engine", uid: "0", wantStatus: http.StatusOK, wantUID: 0},
		{name: "max uint32", uid: "4294967295", wantStatus: http.StatusOK, wantUID: 4294967295},
		{name: "non-numeric", uid: "abc", wantStatus: http.StatusBadRequest},
		{name: "negative", uid: "-1", wantStatus: http.StatusBadRequest},
		{name: "over uint32", uid: "4294967296", wantStatus: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			var got uint32
			mux.HandleFunc("GET /m/{uid}", func(w http.ResponseWriter, r *http.Request) {
				uid, ok := parseUID(w, r)
				if !ok {
					return
				}
				got = uid
				w.WriteHeader(http.StatusOK)
			})
			rec := doDraftRequest(t, mux, http.MethodGet, "/m/"+tt.uid, "")

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusBadRequest {
				if e := decodeBody(t, rec)["error"]; e != "bad_request" {
					t.Fatalf("error = %v, want bad_request", e)
				}
				return
			}
			if got != tt.wantUID {
				t.Fatalf("parsed uid = %d, want %d", got, tt.wantUID)
			}
		})
	}
}

func TestWithEngine(t *testing.T) {
	t.Parallel()
	errResolve := errors.New("resolve failed")
	errClose := errors.New("close failed")

	tests := []struct {
		name       string
		resolveErr error
		closeErr   error
		wantStatus int
		wantRun    bool
		wantClosed bool
	}{
		{name: "runs then closes", wantStatus: http.StatusNoContent, wantRun: true, wantClosed: true},
		{name: "close error does not change the response", closeErr: errClose, wantStatus: http.StatusNoContent, wantRun: true, wantClosed: true},
		{name: "resolve error is written and fn skipped", resolveErr: errResolve, wantStatus: http.StatusTeapot},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ran, closed, closedBeforeRunEnded bool
			var gotAccount string
			engine := &fakeEngine{CloseFunc: func() error {
				closed = true
				return tt.closeErr
			}}
			resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
				gotAccount = accountID
				if tt.resolveErr != nil {
					return nil, tt.resolveErr
				}
				return engine, nil
			}
			writeErr := func(w http.ResponseWriter, _ *http.Request, err error) {
				if !errors.Is(err, errResolve) {
					t.Errorf("writeErr got %v, want %v", err, errResolve)
				}
				w.WriteHeader(http.StatusTeapot)
			}

			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/accounts/{accountID}/x", func(w http.ResponseWriter, r *http.Request) {
				withEngine(w, r, resolve, writeErr, func(e imap.Engine) {
					ran = true
					defer func() { closedBeforeRunEnded = closed }()
					w.WriteHeader(http.StatusNoContent)
				})
			})
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/x", nil))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if gotAccount != "acct1" {
				t.Fatalf("resolved account = %q, want acct1", gotAccount)
			}
			if ran != tt.wantRun || closed != tt.wantClosed {
				t.Fatalf("ran = %v, closed = %v; want %v, %v", ran, closed, tt.wantRun, tt.wantClosed)
			}
			if closedBeforeRunEnded {
				t.Fatal("engine closed before fn's deferred calls ran")
			}
		})
	}
}
