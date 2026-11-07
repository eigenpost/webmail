package api

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
)

// middlewareTestKey returns a fresh, random 32-byte AES-256 master key --
// only used here to construct a real *auth.Encryptor for RequireAccessToken
// (mirroring crypto_test.go's testKey, which lives in package auth and so
// isn't reachable from this package's tests).
func middlewareTestKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	return key
}

func TestRequireSession_MissingCookie(t *testing.T) {
	svc := &fakeAuthService{}
	handler := RequireSession(svc, false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called without a valid session")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireSession_InvalidCookie(t *testing.T) {
	svc := &fakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			return auth.User{}, auth.ErrUnauthenticated
		},
	}
	handler := RequireSession(svc, false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called with an invalid session")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "bogus"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireSession_ValidCookieAttachesUser(t *testing.T) {
	svc := &fakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			return auth.User{ID: "user-1"}, nil
		},
	}

	var gotUser auth.User
	var gotOK bool
	handler := RequireSession(svc, false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotOK = UserFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "good-token"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !gotOK || gotUser.ID != "user-1" {
		t.Fatalf("expected the authenticated User to be attached to context, got %+v ok=%v", gotUser, gotOK)
	}
}

func TestRequireAccountOwnership_NotOwned_404(t *testing.T) {
	checkOwnership := func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		return auth.MailAccount{}, errNotOwned
	}

	handler := withUser(auth.User{ID: "user-1"}, RequireAccountOwnership(checkOwnership)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called when ownership check fails")
	})))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/not-mine/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestRequireAccountOwnership_Owned_PassesThrough(t *testing.T) {
	var gotOwner, gotAccount string
	checkOwnership := func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		gotOwner, gotAccount = ownerUserID, accountID
		return auth.MailAccount{ID: accountID, OwnerUserID: ownerUserID, IMAPUsername: "alice@example.com"}, nil
	}

	called := false
	var ctxAccount auth.MailAccount
	var ctxAccountOK bool
	handler := withUser(auth.User{ID: "user-1"}, RequireAccountOwnership(checkOwnership)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		ctxAccount, ctxAccountOK = AccountFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !called {
		t.Fatalf("status = %d called=%v, want 200 and inner handler called", rec.Code, called)
	}
	if gotOwner != "user-1" || gotAccount != "acct1" {
		t.Fatalf("checkOwnership got (%q, %q), want (%q, %q)", gotOwner, gotAccount, "user-1", "acct1")
	}
	if !ctxAccountOK || ctxAccount.ID != "acct1" || ctxAccount.IMAPUsername != "alice@example.com" {
		t.Fatalf("AccountFromContext = %+v ok=%v, want the account the lookup resolved", ctxAccount, ctxAccountOK)
	}
}

func TestRequireAccountOwnership_NoUserInContext_Unauthenticated(t *testing.T) {
	handler := RequireAccountOwnership(func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		t.Fatalf("checkOwnership must not be called without an authenticated User in context")
		return auth.MailAccount{}, nil
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireAccessToken_MissingHeader(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called without a valid access token")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireAccessToken_MalformedHeader(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called with a malformed Authorization header")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz") // wrong scheme
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireAccessToken_ExpiredToken(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{
		UserID:    "user-1",
		ExpiresAt: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called with an expired access token")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestRequireAccessToken_ValidTokenAttachesUser(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{
		UserID:          "user-1",
		IsAdministrator: true,
		ExpiresAt:       time.Now().Add(auth.AccessTokenTTL),
	})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	var gotUser auth.User
	var gotOK bool
	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotOK = UserFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !gotOK || gotUser.ID != "user-1" || !gotUser.IsAdministrator {
		t.Fatalf("expected the authenticated User to be attached to context, got %+v ok=%v", gotUser, gotOK)
	}
}

// TestRequireAccessToken_SessionCookieAloneIsNotEnough is this feature's key
// security regression test: a request carrying a perfectly valid session
// cookie but no Authorization header must be rejected (401) by a
// RequireAccessToken-wrapped route -- proving the session cookie alone no
// longer authorizes resource endpoints under the new two-tier auth design.
func TestRequireAccessToken_SessionCookieAloneIsNotEnough(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}

	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("inner handler must not be called for a cookie-only request -- the session cookie no longer authorizes resource endpoints")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	// A "perfectly valid" session cookie in the sense that it's well-formed
	// and present -- RequireAccessToken never even looks at cookies, so its
	// value is irrelevant; what matters is that no Authorization header is
	// set.
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "some-perfectly-valid-session-token"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d (cookie alone must not authorize a resource endpoint)", rec.Code, http.StatusUnauthorized)
	}
}

// TestRequireAccessToken_BearerTokenAloneIsSufficient is the inverse of the
// regression test above: a request with a valid Authorization: Bearer
// header but no cookie at all must succeed.
func TestRequireAccessToken_BearerTokenAloneIsSufficient(t *testing.T) {
	enc, err := auth.NewEncryptor(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{
		UserID:    "user-1",
		ExpiresAt: time.Now().Add(auth.AccessTokenTTL),
	})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}

	called := false
	handler := RequireAccessToken(enc, AccessCheck{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	// Deliberately no cookie at all.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !called {
		t.Fatalf("status = %d called=%v, want 200 and inner handler called (bearer token alone must be sufficient)", rec.Code, called)
	}
}

// errNotOwned is a stand-in ownership-check failure (this middleware
// doesn't care about a specific error type, only that one occurred).
var errNotOwned = &notOwnedError{}

type notOwnedError struct{}

func (e *notOwnedError) Error() string { return "not owned" }

// withUser wraps h in a middleware that injects user into the request
// context exactly as RequireSession would, so RequireAccountOwnership's
// unit tests can exercise it standalone without going through a real
// RequireSession(svc) call.
func withUser(user auth.User, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}
