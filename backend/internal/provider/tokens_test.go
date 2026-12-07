package provider

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// memGrants is a GrantStore in memory.
type memGrants struct {
	mu      sync.Mutex
	refresh map[string]string
	renewed map[string]time.Time
	saves   int
}

func newMemGrants(accountID, refresh string) *memGrants {
	return &memGrants{refresh: map[string]string{accountID: refresh}, renewed: map[string]time.Time{}}
}

func (m *memGrants) LoadGrant(ctx context.Context, userID, accountID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.refresh[accountID]
	if !ok {
		return "", errors.New("no such account")
	}
	return r, nil
}

func (m *memGrants) SaveGrant(ctx context.Context, userID, accountID, refresh string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if refresh != "" {
		m.refresh[accountID] = refresh
	}
	m.renewed[accountID] = at
	m.saves++
	return nil
}

func (m *memGrants) set(accountID, refresh string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refresh[accountID] = refresh
}

func (m *memGrants) get(accountID string) (string, time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refresh[accountID], m.renewed[accountID]
}

// newTestTokens returns a token cache over one fake Microsoft provider,
// logging everything into logs.
func newTestTokens(t *testing.T, grants GrantStore) (*Tokens, *fakeProvider, *bytes.Buffer) {
	t.Helper()
	f := newFakeProvider(t)
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(&syncWriter{w: logs}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return NewTokens(NewSet(map[string]*Provider{Microsoft: f.provider(t, Microsoft)}), grants, logger), f, logs
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func noTokensIn(t *testing.T, logs *bytes.Buffer, secrets ...string) {
	t.Helper()
	for _, s := range append(secrets, "refresh-", "access-", testClientSecret) {
		if strings.Contains(logs.String(), s) {
			t.Errorf("a log line carries %q:\n%s", s, logs.String())
		}
	}
}

func TestTokensRenewOnceForConcurrentCallers(t *testing.T) {
	grants := newMemGrants("acct-1", "refresh-1")
	tokens, f, logs := newTestTokens(t, grants)
	f.mu.Lock()
	f.rotate = true
	f.mu.Unlock()

	var wg sync.WaitGroup
	got := make([]string, 20)
	errs := make([]error, 20)
	for i := range got {
		wg.Go(func() {
			got[i], errs[i] = tokens.Token(context.Background(), Microsoft, "user-1", "acct-1")
		})
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i] != "access-1" {
			t.Fatalf("caller %d: %q, %v; want access-1", i, got[i], errs[i])
		}
	}
	f.mu.Lock()
	renewals := f.renewals
	f.mu.Unlock()
	if renewals != 1 {
		t.Fatalf("%d renewals for concurrent callers, want 1", renewals)
	}
	// The rotated grant is stored, with the time.
	refresh, renewed := grants.get("acct-1")
	if refresh != "refresh-2" || renewed.IsZero() {
		t.Fatalf("stored grant %q renewed %v, want the rotated refresh-2", refresh, renewed)
	}
	// A cached token is handed out without asking the provider.
	if tok, err := tokens.Token(context.Background(), Microsoft, "user-1", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("cached: %q, %v", tok, err)
	}
	noTokensIn(t, logs)
}

func TestTokensRenewBeforeExpiry(t *testing.T) {
	grants := newMemGrants("acct-1", "refresh-1")
	tokens, f, _ := newTestTokens(t, grants)
	now := time.Now()
	tokens.now = func() time.Time { return now }

	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("first: %q, %v", tok, err)
	}
	// The fake's tokens last an hour: 58 minutes on, it's still handed out;
	// past 59, renewed.
	now = now.Add(58 * time.Minute)
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("at 58 minutes: %q, %v", tok, err)
	}
	now = now.Add(90 * time.Second)
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-2" {
		t.Fatalf("a minute before expiry: %q, %v; want a renewal", tok, err)
	}
	// Without rotation the grant stays; only the time is recorded.
	if refresh, renewed := grants.get("acct-1"); refresh != "refresh-1" || !renewed.Equal(now) {
		t.Fatalf("stored %q at %v", refresh, renewed)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.renewals != 2 {
		t.Fatalf("%d renewals, want 2", f.renewals)
	}
}

func TestTokensInvalidGrant(t *testing.T) {
	grants := newMemGrants("acct-1", "refresh-withdrawn")
	tokens, f, logs := newTestTokens(t, grants)

	_, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1")
	if !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("withdrawn grant: %v, want ErrInvalidGrant", err)
	}
	// The refused grant isn't sent again.
	if _, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("again: %v, want ErrInvalidGrant", err)
	}
	f.mu.Lock()
	issued := f.issued
	f.mu.Unlock()
	if issued != 1 {
		t.Fatalf("the provider was asked %d times, want once", issued)
	}
	// Signing in again stores a new grant, which works at once.
	grants.set("acct-1", "refresh-1")
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("after a new grant: %q, %v", tok, err)
	}
	noTokensIn(t, logs, "refresh-withdrawn")
}

func TestTokensUnavailableRetriesOnce(t *testing.T) {
	grants := newMemGrants("acct-1", "refresh-1")
	tokens, f, logs := newTestTokens(t, grants)
	f.mu.Lock()
	f.status, f.errorCode = 503, "temporarily_unavailable"
	f.mu.Unlock()

	_, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1")
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("failing provider: %v, want ErrUnavailable", err)
	}
	f.mu.Lock()
	f.status = 0
	f.mu.Unlock()
	if n := strings.Count(logs.String(), "trying once more"); n != 1 {
		t.Fatalf("%d retries logged, want 1:\n%s", n, logs.String())
	}
	// Nothing was marked refused: the next call renews.
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("after the provider is back: %q, %v", tok, err)
	}
	if _, err := tokens.Token(context.Background(), "google", "u", "acct-1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("an unconfigured provider: %v", err)
	}
	noTokensIn(t, logs)
}

// blockingGrants holds LoadGrant until release closes.
type blockingGrants struct {
	*memGrants
	release chan struct{}
}

func (b blockingGrants) LoadGrant(ctx context.Context, userID, accountID string) (string, error) {
	<-b.release
	return b.memGrants.LoadGrant(ctx, userID, accountID)
}

// A caller that gives up stops waiting; the renewal finishes for the rest.
func TestTokensCallerCancels(t *testing.T) {
	grants := blockingGrants{memGrants: newMemGrants("acct-1", "refresh-1"), release: make(chan struct{})}
	tokens, f, _ := newTestTokens(t, grants)
	f.mu.Lock()
	f.rotate = true
	f.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := tokens.Token(ctx, Microsoft, "u", "acct-1")
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled caller: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled caller kept waiting")
	}
	close(grants.release)
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("next caller: %q, %v", tok, err)
	}
	if refresh, _ := grants.get("acct-1"); refresh != "refresh-2" {
		t.Fatalf("stored %q, want the rotated grant despite the cancellation", refresh)
	}
}

func TestTokensPutAndForget(t *testing.T) {
	grants := newMemGrants("acct-1", "refresh-1")
	tokens, f, _ := newTestTokens(t, grants)
	tokens.Put("acct-1", "access-from-code", time.Now().Add(time.Hour))
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-from-code" {
		t.Fatalf("after Put: %q, %v", tok, err)
	}
	tokens.Forget("acct-1")
	if tok, err := tokens.Token(context.Background(), Microsoft, "u", "acct-1"); err != nil || tok != "access-1" {
		t.Fatalf("after Forget: %q, %v", tok, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.renewals != 1 {
		t.Fatalf("%d renewals, want 1", f.renewals)
	}
}
