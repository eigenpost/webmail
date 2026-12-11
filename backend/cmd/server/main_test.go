package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// testTokens is an access-token signer with a fresh test-only key.
func testTokens(t *testing.T) *auth.TokenSigner {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	tokens, err := auth.NewTokenSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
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

// TestSieveResolver_ConcurrentRequests is the concurrency check against the production
// resolver: two Sieve requests on one account, both past the ownership
// check before either resolves, both get the account's Sieve settings.
func TestSieveResolver_ConcurrentRequests(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	secret, err := keyring.Seal([]byte("secret"), auth.SieveSecretColumn.AD("acct1"))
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
	h := api.RequireAccessToken(enc, api.AccessCheck{})(api.RequireAccountOwnership(lookup)(api.NewSieveHandlers(manager, sieveConfigResolver(mailCredentials{keyring: keyring}, directDial, sieveSources{}))))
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
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	if _, err := sieveConfigResolver(mailCredentials{keyring: keyring}, directDial, sieveSources{})(context.Background(), "acct1"); err == nil {
		t.Error("Sieve resolver without a request account: want an error")
	}
	if _, err := smtpConfigResolver(mailCredentials{keyring: keyring}, directDial)(context.Background(), "acct1"); err == nil {
		t.Error("SMTP resolver without a request account: want an error")
	}

	host, user := "sieve.example.com", "alice@example.com"
	secret, err := keyring.Seal([]byte("secret"), auth.SieveSecretColumn.AD("acct2"))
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
	api.RequireAccessToken(enc, api.AccessCheck{})(h).ServeHTTP(httptest.NewRecorder(), req)
	if ctx == nil {
		t.Fatal("handler did not run")
	}
	if _, err := sieveConfigResolver(mailCredentials{keyring: keyring}, directDial, sieveSources{})(ctx, "acct1"); err == nil {
		t.Error("Sieve resolver for an account other than the request's: want an error")
	}
	if _, err := sieveConfigResolver(mailCredentials{keyring: keyring}, directDial, sieveSources{})(ctx, "acct2"); err != nil {
		t.Errorf("Sieve resolver for the request's account: %v", err)
	}
}

// recordingCloser records the closes it is asked for.
type recordingCloser struct {
	name string
	log  *[]string
	err  error
}

func (r *recordingCloser) CloseAccount(ctx context.Context, accountID string) error {
	*r.log = append(*r.log, r.name+" account "+accountID)
	return r.err
}

func (r *recordingCloser) CloseUser(ctx context.Context, userID string) error {
	*r.log = append(*r.log, r.name+" user "+userID)
	return r.err
}

// TestConnectionCloser_EndsWatchesBeforeSessions: logout, removal and a
// credential update end the live watches before the pool closes the
// sessions, and a hub failure still closes the pool.
func TestConnectionCloser_EndsWatchesBeforeSessions(t *testing.T) {
	var log []string
	hubErr := errors.New("hub: timed out")
	c := &connectionCloser{
		hub:  &recordingCloser{name: "hub", log: &log, err: hubErr},
		pool: &recordingCloser{name: "pool", log: &log},
	}
	if err := c.CloseUser(context.Background(), "user-a"); !errors.Is(err, hubErr) {
		t.Fatalf("CloseUser() = %v, want the hub's error", err)
	}
	if err := c.CloseAccount(context.Background(), "acct1"); !errors.Is(err, hubErr) {
		t.Fatalf("CloseAccount() = %v, want the hub's error", err)
	}
	want := []string{"hub user user-a", "pool user user-a", "hub account acct1", "pool account acct1"}
	if len(log) != len(want) {
		t.Fatalf("closes = %v, want %v", log, want)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("closes = %v, want %v", log, want)
		}
	}

	// Without live updates only the pool is closed.
	log = nil
	c = &connectionCloser{pool: &recordingCloser{name: "pool", log: &log}}
	if err := c.CloseAccount(context.Background(), "acct1"); err != nil {
		t.Fatalf("CloseAccount() without a hub = %v", err)
	}
	if len(log) != 1 || log[0] != "pool account acct1" {
		t.Fatalf("closes = %v, want only the pool", log)
	}
}

// TestLiveWatchResolver_ReadsCurrentCredentials: a restarting watch gets
// the stored account's current secret, and an error when it is gone.
func TestLiveWatchResolver_ReadsCurrentCredentials(t *testing.T) {
	keyring := secretstest.Keyring(t)
	stored, err := keyring.Seal([]byte("new-secret"), auth.IMAPSecretColumn.AD("acct1"))
	if err != nil {
		t.Fatal(err)
	}
	gone := errors.New("account not found")
	lookup := func(ctx context.Context, userID, accountID string) (auth.MailAccount, error) {
		if userID != "user-a" || accountID != "acct1" {
			return auth.MailAccount{}, gone
		}
		return auth.MailAccount{
			ID: "acct1", OwnerUserID: "user-a",
			IMAPHost: "imap.example.com", IMAPPort: 993, IMAPUsername: "alice@example.com",
			IMAPSecretEncrypted: stored,
		}, nil
	}
	resolve := liveWatchResolver(lookup, mailCredentials{keyring: keyring}, directDial)

	cfg, err := resolve(context.Background(), "user-a", "acct1")
	if err != nil {
		t.Fatalf("resolve() = %v", err)
	}
	if cfg.AccountID != "acct1" || cfg.Host != "imap.example.com" || cfg.Port != 993 || cfg.Username != "alice@example.com" || cfg.Secret != "new-secret" {
		t.Fatalf("resolve() = %+v, want the stored account with its current secret", cfg)
	}
	if _, err := resolve(context.Background(), "user-a", "acct2"); !errors.Is(err, gone) {
		t.Fatalf("resolve(removed account) = %v, want the lookup error", err)
	}
}
