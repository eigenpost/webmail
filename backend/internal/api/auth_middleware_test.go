package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jimmy-yazji/imapio/backend/internal/auth"
)

func TestRequireSession_MissingCookie(t *testing.T) {
	svc := &fakeAuthService{}
	handler := RequireSession(svc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	handler := RequireSession(svc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	handler := RequireSession(svc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	checkOwnership := func(ctx context.Context, ownerUserID, accountID string) error {
		return errNotOwned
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
	checkOwnership := func(ctx context.Context, ownerUserID, accountID string) error {
		gotOwner, gotAccount = ownerUserID, accountID
		return nil
	}

	called := false
	handler := withUser(auth.User{ID: "user-1"}, RequireAccountOwnership(checkOwnership)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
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
}

func TestRequireAccountOwnership_NoUserInContext_Unauthenticated(t *testing.T) {
	handler := RequireAccountOwnership(func(ctx context.Context, ownerUserID, accountID string) error {
		t.Fatalf("checkOwnership must not be called without an authenticated User in context")
		return nil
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
