package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// barrier releases its callers once n of them have arrived, or after a
// timeout so a broken interleaving fails the test instead of hanging it.
type barrier struct {
	mu      sync.Mutex
	arrived int
	n       int
	release chan struct{}
}

func newBarrier(n int) *barrier {
	return &barrier{n: n, release: make(chan struct{})}
}

func (b *barrier) wait(t *testing.T) {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.n {
		close(b.release)
	}
	b.mu.Unlock()
	select {
	case <-b.release:
	case <-time.After(5 * time.Second):
		t.Error("barrier: timed out waiting for the other request")
	}
}

// TestSieve_ConcurrentRequestsOnOneAccount: two Sieve requests on
// the same account, both past the ownership check before either resolves
// its Sieve settings, both succeed. The account travels in each request's
// context; with the old shared put/pop hand-off the second request found
// nothing and got a 502.
func TestSieve_ConcurrentRequestsOnOneAccount(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}

	const requests = 2
	b := newBarrier(requests)
	lookup := func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		if ownerUserID != "user-a" || accountID != "acct1" {
			return auth.MailAccount{}, errNotOwned
		}
		// Both requests are past ownership before either reaches the
		// resolver: the interleaving that broke the shared cache.
		b.wait(t)
		return auth.MailAccount{ID: accountID, OwnerUserID: ownerUserID, IMAPUsername: "alice@example.com"}, nil
	}
	resolve := func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		account, ok := AccountFromContext(ctx)
		if !ok || account.ID != accountID {
			return sieve.SieveConfig{}, fmt.Errorf("account %q was not resolved by the ownership check", accountID)
		}
		return sieve.SieveConfig{AccountID: account.ID, Host: "sieve.example.com", Username: account.IMAPUsername}, nil
	}
	manager := &fakeManager{
		ListScriptsFunc: func(cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
			return []sieve.ScriptSummary{{Name: "main", Active: true}}, nil
		},
	}
	h := RequireAccessToken(enc, AccessCheck{})(RequireAccountOwnership(lookup)(NewSieveHandlers(manager, resolve)))

	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-a", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	codes := make([]int, requests)
	bodies := make([]string, requests)
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			codes[i], bodies[i] = rec.Code, rec.Body.String()
		}()
	}
	wg.Wait()

	for i := range requests {
		if codes[i] != http.StatusOK {
			t.Errorf("request %d: status %d body %s, want 200", i, codes[i], bodies[i])
		}
	}

	// Nothing outlives the request: a request that skips the ownership
	// middleware sees no account.
	if _, ok := AccountFromContext(context.Background()); ok {
		t.Error("AccountFromContext on a fresh context reports an account")
	}
}

// TestSieve_OtherUsersAccount_404 keeps the ownership answer unchanged:
// another user's account is 404 not_found and no resolver runs.
func TestSieve_OtherUsersAccount_404(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		if ownerUserID == "user-a" && accountID == "acct1" {
			return auth.MailAccount{ID: accountID, OwnerUserID: ownerUserID}, nil
		}
		return auth.MailAccount{}, errNotOwned
	}
	resolve := func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		t.Error("resolver must not run for another user's account")
		return sieve.SieveConfig{}, nil
	}
	h := RequireAccessToken(enc, AccessCheck{})(RequireAccountOwnership(lookup)(NewSieveHandlers(&fakeManager{}, resolve)))

	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-b", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
}
