package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// GrantStore keeps each provider account's grant. The refresh token passes
// through it in the clear; the store seals it.
type GrantStore interface {
	// LoadGrant returns accountID's (owned by userID) current refresh token.
	LoadGrant(ctx context.Context, userID, accountID string) (string, error)
	// SaveGrant records a renewal at renewedAt and, when refresh isn't
	// empty, the new refresh token the provider rotated to.
	SaveGrant(ctx context.Context, userID, accountID, refresh string, renewedAt time.Time) error
}

const (
	// renewEarly is how long before its expiry an access token is renewed,
	// so one handed out doesn't lapse during the sign-in it's for.
	renewEarly = time.Minute
	// defaultLifetime is assumed for an access token whose answer gave no
	// expiry.
	defaultLifetime = 30 * time.Minute
	// renewTimeout bounds one renewal: the grant read, the provider (tried
	// twice) and the store.
	renewTimeout = 2*requestTimeout + 10*time.Second
)

// Tokens hands out access tokens for provider accounts. Each account's
// token lives in memory only and is renewed from the stored grant a minute
// before it lapses, one renewal per account at a time: the pool, the live
// watch, the sender and the assistants all share it, and Microsoft rotates
// the grant on every renewal, so two at once would race to store theirs.
type Tokens struct {
	providers *Set
	grants    GrantStore
	logger    *slog.Logger
	now       func() time.Time

	mu       sync.Mutex
	accounts map[string]*accountTokens
}

// accountTokens is one account's token and the renewal under way, if any.
type accountTokens struct {
	mu     sync.Mutex
	token  string
	expiry time.Time
	flight *renewal
	// refused is the refresh token the provider last refused: it isn't sent
	// again until another is stored, by signing in again.
	refused string
}

// renewal is one renewal in flight; done closes once token or err is set.
type renewal struct {
	done  chan struct{}
	token string
	err   error
}

// NewTokens returns an empty token cache over the configured providers. A
// renewal uses the registration current when it starts.
func NewTokens(providers *Set, grants GrantStore, logger *slog.Logger) *Tokens {
	if logger == nil {
		logger = slog.Default()
	}
	return &Tokens{providers: providers, grants: grants, logger: logger, now: time.Now, accounts: map[string]*accountTokens{}}
}

// Source is Token for one account, in the shape the IMAP and SMTP
// configurations take.
func (t *Tokens) Source(provider, userID, accountID string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		return t.Token(ctx, provider, userID, accountID)
	}
}

// Token returns a valid access token for accountID at provider, renewing it
// when it's within a minute of lapsing. Callers that arrive during a renewal
// wait for that one; a caller whose ctx ends stops waiting, and the renewal
// still finishes for the others, so a rotated grant is never lost halfway.
// A grant the provider refused is ErrInvalidGrant; a provider that couldn't
// be reached, ErrUnavailable.
func (t *Tokens) Token(ctx context.Context, provider, userID, accountID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p := t.providers.Get(provider)
	if p == nil {
		return "", fmt.Errorf("provider: %s is not configured: %w", provider, ErrUnavailable)
	}
	a := t.account(accountID)
	a.mu.Lock()
	if a.token != "" && t.now().Add(renewEarly).Before(a.expiry) {
		token := a.token
		a.mu.Unlock()
		return token, nil
	}
	f := a.flight
	if f == nil {
		f = &renewal{done: make(chan struct{})}
		a.flight = f
		// The renewal runs apart from this caller's cancellation, bounded
		// by its own timeout, and ends by clearing a.flight.
		go t.renew(context.WithoutCancel(ctx), p, userID, accountID, a, f)
	}
	a.mu.Unlock()

	select {
	case <-f.done:
		return f.token, f.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (t *Tokens) account(accountID string) *accountTokens {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.accounts[accountID]
	if a == nil {
		a = &accountTokens{}
		t.accounts[accountID] = a
	}
	return a
}

// Forget drops what is held for accountID, after its grant was replaced or
// the account removed.
func (t *Tokens) Forget(accountID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.accounts, accountID)
}

// Put caches an access token the caller already has, such as the one a
// sign-in just exchanged its code for.
func (t *Tokens) Put(accountID, token string, expiry time.Time) {
	if token == "" {
		return
	}
	if expiry.IsZero() {
		expiry = t.now().Add(defaultLifetime)
	}
	a := t.account(accountID)
	a.mu.Lock()
	a.token, a.expiry = token, expiry
	a.mu.Unlock()
}

func (t *Tokens) renew(ctx context.Context, p *Provider, userID, accountID string, a *accountTokens, f *renewal) {
	ctx, cancel := context.WithTimeout(ctx, renewTimeout)
	defer cancel()
	token, expiry, err := t.fetch(ctx, p, userID, accountID, a)

	a.mu.Lock()
	if err == nil {
		a.token, a.expiry = token, expiry
	}
	a.flight = nil
	a.mu.Unlock()
	f.token, f.err = token, err
	close(f.done)
}

// fetch renews from the stored grant and stores the outcome. Logs name the
// account and what happened, never a token.
func (t *Tokens) fetch(ctx context.Context, p *Provider, userID, accountID string, a *accountTokens) (string, time.Time, error) {
	refresh, err := t.grants.LoadGrant(ctx, userID, accountID)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("provider: reading the grant: %w: %w", ErrUnavailable, err)
	}
	if refresh == "" {
		return "", time.Time{}, fmt.Errorf("provider: the account has no grant: %w", ErrInvalidGrant)
	}
	a.mu.Lock()
	refused := a.refused != "" && a.refused == refresh
	a.mu.Unlock()
	if refused {
		return "", time.Time{}, fmt.Errorf("provider: %s refused this grant before: %w", p.name, ErrInvalidGrant)
	}

	tok, err := p.Renew(ctx, refresh)
	if errors.Is(err, ErrUnavailable) && ctx.Err() == nil {
		t.logger.Info("provider: renewing an access token failed; trying once more", "provider", p.name, "accountId", accountID, "error", err)
		tok, err = p.Renew(ctx, refresh)
	}
	if err != nil {
		if errors.Is(err, ErrInvalidGrant) {
			a.mu.Lock()
			a.refused = refresh
			a.mu.Unlock()
			t.logger.Info("provider: the grant was refused; the account must sign in again", "provider", p.name, "accountId", accountID)
		} else {
			t.logger.Warn("provider: renewing an access token failed", "provider", p.name, "accountId", accountID, "error", err)
		}
		return "", time.Time{}, err
	}

	now := t.now()
	if err := t.grants.SaveGrant(ctx, userID, accountID, tok.RefreshToken, now); err != nil {
		// The access token still works. A rotated grant that wasn't stored
		// leaves the old one, which the provider keeps honouring for a
		// while, so the next renewal can still succeed.
		t.logger.Warn("provider: storing the renewed grant failed", "provider", p.name, "accountId", accountID, "rotated", tok.RefreshToken != "", "error", err)
	}
	expiry := tok.Expiry
	if expiry.IsZero() {
		expiry = now.Add(defaultLifetime)
	}
	t.logger.Debug("provider: access token renewed", "provider", p.name, "accountId", accountID, "rotated", tok.RefreshToken != "", "expiresIn", expiry.Sub(now).Round(time.Second).String())
	return tok.AccessToken, expiry, nil
}
