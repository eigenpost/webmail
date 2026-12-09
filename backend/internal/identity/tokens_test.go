package identity

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// memoryStore keeps one account's sign-in as the server's sealed store would.
type memoryStore struct {
	mu    sync.Mutex
	held  Held
	saves int
	// failSave makes Save fail with this error.
	failSave error
}

func (m *memoryStore) Load(ctx context.Context, userID, accountID string) (Held, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.held, nil
}

func (m *memoryStore) Save(ctx context.Context, userID, accountID string, from Held, g Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSave != nil {
		return m.failSave
	}
	// As the server's store: a refresh is kept for the session it renewed,
	// a trade only while the password it traded is still the one held.
	if from.SessionID != m.held.SessionID || from.Password != m.held.Password {
		return ErrStale
	}
	m.saves++
	m.held = Held{RefreshToken: g.RefreshToken, SessionID: g.SessionID}
	return nil
}

func (m *memoryStore) get() Held {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.held
}

func signedIn(t *testing.T, f *fakeService, c *Client) Held {
	t.Helper()
	g, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	return Held{RefreshToken: g.RefreshToken, SessionID: g.SessionID}
}

func TestOneRefreshAtATimeUnderLoad(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	f.delay = 50 * time.Millisecond
	tokens := NewTokens(c, store)

	var wg sync.WaitGroup
	got := make([]string, 50)
	errs := make([]error, 50)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = tokens.Token(context.Background(), "u1", "a1")
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i] != got[0] {
			t.Fatalf("caller %d: token %q, err %v; want the one token", i, got[i], errs[i])
		}
	}
	if n := f.refreshCount(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	if store.get().SessionID == "" || store.saves != 1 {
		t.Fatalf("store = %+v after %d saves", store.get(), store.saves)
	}
	// Cached: no second refresh while it's valid.
	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil || f.refreshCount() != 1 {
		t.Fatalf("second call: err %v, %d refreshes", err, f.refreshCount())
	}
}

func TestRenewsAMinuteBeforeExpiry(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	tokens := NewTokens(c, store)
	now := time.Now()
	tokens.now = func() time.Time { return now }
	tokens.Keep("a1", Grant{AccessToken: "cached", Expiry: now.Add(90 * time.Second)})

	if tok, err := tokens.Token(context.Background(), "u1", "a1"); err != nil || tok != "cached" {
		t.Fatalf("90s left: %q, %v; want the cached token", tok, err)
	}
	now = now.Add(31 * time.Second)
	tok, err := tokens.Token(context.Background(), "u1", "a1")
	if err != nil || tok == "cached" {
		t.Fatalf("59s left: %q, %v; want a renewed token", tok, err)
	}
	if f.refreshCount() != 1 {
		t.Fatalf("%d refreshes, want 1", f.refreshCount())
	}
}

func TestStoredPasswordIsTradedOnceWithTheVisitor(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: Held{Username: "alice@example.org", Password: "correct horse"}}
	visitor := netip.MustParseAddr("198.51.100.4")
	tokens := NewTokens(c, store, WithVisitor(func(ctx context.Context) (netip.Addr, string) { return visitor, "TestBrowser" }))

	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil {
		t.Fatalf("Token: %v", err)
	}
	held := store.get()
	if held.Password != "" || held.RefreshToken == "" || held.SessionID == "" {
		t.Fatalf("after the trade the store holds %+v; want a session and no password", held)
	}
	if form := f.lastForm(); form["grant_type"] != "password" || form["client_ip"] != "198.51.100.4" || form["user_agent"] != "TestBrowser" {
		t.Errorf("trade form = %v", form)
	}
}

func TestARefusedPasswordIsNotSentAgain(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: Held{Username: "alice@example.org", Password: "an old one"}}
	tokens := NewTokens(c, store)

	for range 3 {
		if _, err := tokens.Token(context.Background(), "u1", "a1"); !errors.Is(err, ErrInvalidGrant) {
			t.Fatalf("err = %v, want an invalid grant", err)
		}
	}
	f.mu.Lock()
	tries := len(f.seen)
	f.mu.Unlock()
	if tries != 1 {
		t.Fatalf("the refused password was sent %d times, want once", tries)
	}
	if store.get().Password == "" {
		t.Fatal("the refused password was deleted")
	}
	// Signing in again stores something new, and the account works again.
	tokens.Forget("a1")
	store.mu.Lock()
	store.held = Held{Username: "alice@example.org", Password: "correct horse"}
	store.mu.Unlock()
	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil {
		t.Fatalf("after a new password: %v", err)
	}
}

func TestAnEndedSessionIsAnInvalidGrant(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	held := signedIn(t, f, c)
	if err := c.Revoke(context.Background(), held.SessionID); err != nil {
		t.Fatal(err)
	}
	tokens := NewTokens(c, &memoryStore{held: held})
	if _, err := tokens.Token(context.Background(), "u1", "a1"); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("err = %v, want an invalid grant", err)
	}
}

func TestAnUnsavedRotationIsKeptSoTheSessionSurvives(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c), failSave: errors.New("database down")}
	tokens := NewTokens(c, store)
	now := time.Now()
	tokens.now = func() time.Time { return now }

	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil {
		t.Fatalf("first: %v", err)
	}
	// The store still holds the replaced token; sending it would end the session.
	now = now.Add(time.Hour)
	store.mu.Lock()
	store.failSave = nil
	store.mu.Unlock()
	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil {
		t.Fatalf("second: %v", err)
	}
	if f.ended(store.get().SessionID) {
		t.Fatal("the session ended: the replaced refresh token was sent again")
	}
}

func TestARenewalRacingASignInEndsItsOwnSession(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: Held{Username: "alice@example.org", Password: "correct horse"}, failSave: ErrStale}
	tokens := NewTokens(c, store)

	_, err := tokens.Token(context.Background(), "u1", "a1")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	f.mu.Lock()
	revoked := append([]string(nil), f.revoked...)
	f.mu.Unlock()
	if len(revoked) != 1 || !f.ended(revoked[0]) {
		t.Fatalf("revoked %v, want the renewal's own session", revoked)
	}
}

func TestACallerThatGivesUpDoesNotStopTheRenewal(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	f.delay = 100 * time.Millisecond
	tokens := NewTokens(c, store)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := tokens.Token(ctx, "u1", "a1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
	if _, err := tokens.Token(context.Background(), "u1", "a1"); err != nil {
		t.Fatalf("next caller: %v", err)
	}
	if n := f.refreshCount(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
}
