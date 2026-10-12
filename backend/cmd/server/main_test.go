package main

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/api"
	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/sieve"
)

func testEncryptor(t *testing.T) *auth.Encryptor {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	enc, err := auth.NewEncryptor(key)
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

// listOnlyManager answers ListScripts and records the configs it was given.
type listOnlyManager struct {
	sieve.Manager
	mu   sync.Mutex
	cfgs []sieve.SieveConfig
}

func (m *listOnlyManager) ListScripts(ctx context.Context, cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfgs = append(m.cfgs, cfg)
	return nil, nil
}

// TestSieveResolver_ConcurrentRequests is B14 against the production
// resolver: two Sieve requests on one account, both past the ownership
// check before either resolves, both get the account's Sieve settings.
func TestSieveResolver_ConcurrentRequests(t *testing.T) {
	enc := testEncryptor(t)
	secret, err := enc.Encrypt([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	host, user, port := "sieve.example.com", "alice@example.com", 4190
	account := auth.MailAccount{
		ID: "acct1", OwnerUserID: "user-a",
		SieveHost: &host, SievePort: &port, SieveUsername: &user, SieveSecretEncrypted: secret,
	}

	const requests = 2
	var arrived sync.WaitGroup
	arrived.Add(requests)
	release := make(chan struct{})
	go func() {
		arrived.Wait()
		close(release)
	}()
	lookup := func(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
		arrived.Done()
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			t.Error("timed out waiting for the other request")
		}
		return account, nil
	}

	manager := &listOnlyManager{}
	h := api.RequireAccessToken(enc)(api.RequireAccountOwnership(lookup)(api.NewSieveHandlers(manager, sieveConfigResolver(enc))))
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
	for _, cfg := range manager.cfgs {
		if cfg.Host != host || cfg.Username != user || cfg.Port != port || cfg.Secret != "secret" {
			t.Errorf("Sieve config %+v, want the account's settings", cfg)
		}
	}
}

// TestResolvers_WithoutOwnershipCheck: the SMTP and Sieve resolvers never
// fall back to shared state; without the middleware's account (or for a
// different account ID) they fail.
func TestResolvers_WithoutOwnershipCheck(t *testing.T) {
	enc := testEncryptor(t)
	if _, err := sieveConfigResolver(enc)(context.Background(), "acct1"); err == nil {
		t.Error("Sieve resolver without a request account: want an error")
	}
	if _, err := smtpConfigResolver(enc)(context.Background(), "acct1"); err == nil {
		t.Error("SMTP resolver without a request account: want an error")
	}

	host, user := "sieve.example.com", "alice@example.com"
	secret, err := enc.Encrypt([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	other := auth.MailAccount{ID: "acct2", SieveHost: &host, SieveUsername: &user, SieveSecretEncrypted: secret}
	var ctx context.Context
	h := api.RequireAccountOwnership(func(context.Context, string, string) (auth.MailAccount, error) {
		return other, nil
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct2/sieve/scripts", nil)
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-a", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	api.RequireAccessToken(enc)(h).ServeHTTP(httptest.NewRecorder(), req)
	if ctx == nil {
		t.Fatal("handler did not run")
	}
	if _, err := sieveConfigResolver(enc)(ctx, "acct1"); err == nil {
		t.Error("Sieve resolver for an account other than the request's: want an error")
	}
	if _, err := sieveConfigResolver(enc)(ctx, "acct2"); err != nil {
		t.Errorf("Sieve resolver for the request's account: %v", err)
	}
}
