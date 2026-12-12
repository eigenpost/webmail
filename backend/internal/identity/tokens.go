package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"
)

// Held is what an account keeps to sign in with: a session's refresh token,
// or, for an account stored before the identity service was set up, its
// password, traded once for a session.
type Held struct {
	RefreshToken string // never logged
	SessionID    string
	// Username and Password are set when the account still keeps its
	// password; RefreshToken is empty then.
	Username string
	Password string // never logged
}

// ErrStale is a Store refusing to save a grant because the account's stored
// sign-in changed since it was loaded: someone signed in again, or a
// password was stored, meanwhile.
var ErrStale = errors.New("identity: the account's stored sign-in changed meanwhile")

// Store keeps each account's refresh token, sealed. Tokens pass through it in
// the clear.
type Store interface {
	// Load returns what accountID (owned by userID) signs in with now.
	Load(ctx context.Context, userID, accountID string) (Held, error)
	// Save keeps g for accountID in place of from: the session's new
	// refresh token after a refresh, or, after a password was traded, the
	// new session, deleting the password. ErrStale when the account no
	// longer holds from.
	Save(ctx context.Context, userID, accountID string, from Held, g Grant) error
}

const (
	// renewEarly is how long before its expiry an access token is renewed,
	// so one handed out doesn't lapse during the sign-in it's for.
	renewEarly = time.Minute
	// renewTimeout bounds one renewal: the read, the request and the save.
	renewTimeout = requestTimeout + 10*time.Second
)

// Tokens hands out access tokens for accounts on the bundled server. Each
// account's token lives in memory only and is renewed from the stored refresh
// token a minute before it lapses, one renewal per account at a time: the
// pool, the live watch, the sender and the assistants all share it, and each
// refresh replaces the refresh token, so two at once would spend it twice and
// the service would end the session.
type Tokens struct {
	client *Client
	store  Store
	logger *slog.Logger
	now    func() time.Time
	// visitor names who a request comes from, for a password traded during
	// it; nil or a zero answer sends none.
	visitor func(ctx context.Context) (netip.Addr, string)

	mu       sync.Mutex
	accounts map[string]*accountTokens
}

// accountTokens is one account's token and the renewal under way, if any.
type accountTokens struct {
	mu     sync.Mutex
	token  string
	expiry time.Time
	// setup is the token's setup state: it works only to set up a second
	// factor.
	setup  bool
	flight *renewal
	// generation counts Keep and Forget, so a renewal that started before
	// either doesn't put back a token for a sign-in that was replaced.
	generation uint64
	// epoch counts Renew, so a renewal that started before one doesn't put
	// back a token from before the change it was for.
	epoch uint64
	// refused fingerprints the refresh token or password the service last
	// refused: it isn't sent again until another is stored.
	refused string
	// spent and latest are the refresh token a renewal replaced and the one
	// it got, for when saving latest failed: the stored one no longer
	// works, and sending it would end the session.
	spent, latest string
}

// renewal is one renewal in flight; done closes once token or err is set.
type renewal struct {
	done  chan struct{}
	token string
	setup bool
	err   error
	// epoch is the account's when the renewal started.
	epoch uint64
}

// TokensOption changes a Tokens.
type TokensOption func(*Tokens)

// WithVisitor names who a request comes from, sent with a password traded
// during that request.
func WithVisitor(visitor func(ctx context.Context) (netip.Addr, string)) TokensOption {
	return func(t *Tokens) { t.visitor = visitor }
}

// WithLogger logs to logger instead of the default.
func WithLogger(logger *slog.Logger) TokensOption {
	return func(t *Tokens) {
		if logger != nil {
			t.logger = logger
		}
	}
}

// NewTokens returns an empty token cache over client and store.
func NewTokens(client *Client, store Store, opts ...TokensOption) *Tokens {
	t := &Tokens{client: client, store: store, logger: slog.Default(), now: time.Now, accounts: map[string]*accountTokens{}}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

// Source is Token for one account, in the shape the IMAP, SMTP, ManageSieve
// and CalDAV configurations take.
func (t *Tokens) Source(userID, accountID string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		return t.Token(ctx, userID, accountID)
	}
}

// Token returns a valid access token for accountID, renewing it when it's
// within a minute of lapsing. Callers that arrive during a renewal wait for
// that one; a caller whose ctx ends stops waiting, and the renewal still
// finishes for the others, so a replaced refresh token is never lost halfway.
// A refused refresh token or password is ErrInvalidGrant; a service that
// couldn't be reached, ErrUnavailable.
func (t *Tokens) Token(ctx context.Context, userID, accountID string) (string, error) {
	token, _, err := t.current(ctx, userID, accountID)
	return token, err
}

// SetupRequired reports whether accountID's tokens work only to set up a
// second factor: its domain requires one and it has none. It renews the token
// as Token does, with the same errors.
func (t *Tokens) SetupRequired(ctx context.Context, userID, accountID string) (bool, error) {
	_, setup, err := t.current(ctx, userID, accountID)
	return setup, err
}

// Renew drops accountID's access token, so the next use gets a new one: after
// a change the token carries, such as the account's first second factor. The
// refresh token and the session stay.
func (t *Tokens) Renew(accountID string) {
	a := t.account(accountID)
	a.mu.Lock()
	a.token, a.expiry, a.setup = "", time.Time{}, false
	a.epoch++
	a.mu.Unlock()
}

// current is Token with the token's setup state.
func (t *Tokens) current(ctx context.Context, userID, accountID string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	a := t.account(accountID)
	for {
		a.mu.Lock()
		if a.token != "" && t.now().Add(renewEarly).Before(a.expiry) {
			token, setup := a.token, a.setup
			a.mu.Unlock()
			return token, setup, nil
		}
		f := a.flight
		// A renewal from before Renew is waited out, never run beside:
		// two at once would spend the refresh token twice, and the
		// service would end the session.
		stale := f != nil && f.epoch != a.epoch
		if f == nil {
			f = &renewal{done: make(chan struct{}), epoch: a.epoch}
			a.flight = f
			// The renewal runs apart from this caller's cancellation, bounded by
			// its own timeout, and ends by clearing a.flight.
			go t.renew(context.WithoutCancel(ctx), userID, accountID, a, f, a.generation)
		}
		a.mu.Unlock()

		select {
		case <-f.done:
			if !stale {
				return f.token, f.setup, f.err
			}
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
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

// Forget drops what is held for accountID, after its sign-in was replaced or
// the account removed.
func (t *Tokens) Forget(accountID string) {
	a := t.account(accountID)
	a.mu.Lock()
	a.token, a.expiry, a.setup = "", time.Time{}, false
	a.refused, a.spent, a.latest = "", "", ""
	a.generation++
	a.mu.Unlock()
}

// Keep caches the access token of a grant just stored for accountID, such as
// the one a sign-in traded the password for.
func (t *Tokens) Keep(accountID string, g Grant) {
	a := t.account(accountID)
	a.mu.Lock()
	a.token, a.expiry, a.setup = g.AccessToken, g.Expiry, g.Setup
	a.refused, a.spent, a.latest = "", "", ""
	a.generation++
	a.mu.Unlock()
}

// PasswordGrant trades a password, sending the visitor WithVisitor names
// when the request names none.
func (t *Tokens) PasswordGrant(ctx context.Context, req PasswordRequest) (Grant, error) {
	if !req.ClientIP.IsValid() && req.UserAgent == "" && t.visitor != nil {
		req.ClientIP, req.UserAgent = t.visitor(ctx)
	}
	return t.client.PasswordGrant(ctx, req)
}

// Revoke ends a session.
func (t *Tokens) Revoke(ctx context.Context, sessionID string) error {
	return t.client.Revoke(ctx, sessionID)
}

func (t *Tokens) renew(ctx context.Context, userID, accountID string, a *accountTokens, f *renewal, generation uint64) {
	ctx, cancel := context.WithTimeout(ctx, renewTimeout)
	defer cancel()
	token, expiry, setup, err := t.fetch(ctx, userID, accountID, a, generation)

	a.mu.Lock()
	if err == nil && a.generation == generation && a.epoch == f.epoch {
		a.token, a.expiry, a.setup = token, expiry, setup
	}
	a.flight = nil
	a.mu.Unlock()
	f.token, f.setup, f.err = token, setup, err
	close(f.done)
}

// fetch renews from what the account holds and saves the outcome. Logs name
// the account and what happened, never a token or password.
func (t *Tokens) fetch(ctx context.Context, userID, accountID string, a *accountTokens, generation uint64) (string, time.Time, bool, error) {
	held, err := t.store.Load(ctx, userID, accountID)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("identity: reading the account's sign-in: %w: %w", ErrUnavailable, err)
	}

	a.mu.Lock()
	if held.RefreshToken != "" && held.RefreshToken == a.spent && a.latest != "" && a.generation == generation {
		held.RefreshToken = a.latest
	}
	key := fingerprint(held)
	refused := key != "" && a.refused == key
	a.mu.Unlock()
	if refused {
		return "", time.Time{}, false, fmt.Errorf("identity: this sign-in was refused before: %w", ErrInvalidGrant)
	}

	var g Grant
	trade := held.RefreshToken == ""
	switch {
	case !trade:
		// Never tried twice: a refresh whose answer was lost already
		// replaced the token, and sending it again would end the session.
		g, err = t.client.Refresh(ctx, held.RefreshToken)
	case held.Password != "":
		g, err = t.PasswordGrant(ctx, PasswordRequest{Username: held.Username, Password: held.Password})
	default:
		return "", time.Time{}, false, fmt.Errorf("identity: the account has nothing to sign in with: %w", ErrInvalidGrant)
	}
	if err != nil {
		if errors.Is(err, ErrInvalidGrant) {
			a.mu.Lock()
			if a.generation == generation {
				a.refused = key
			}
			a.mu.Unlock()
			t.logger.Info("identity: the sign-in was refused; the account must sign in again", "accountId", accountID, "trade", trade, "error", err)
		} else {
			t.logger.Warn("identity: renewing an access token failed", "accountId", accountID, "trade", trade, "error", err)
		}
		return "", time.Time{}, false, err
	}

	if err := t.store.Save(ctx, userID, accountID, held, g); err != nil {
		if errors.Is(err, ErrStale) {
			// Someone signed in again meanwhile, and that sign-in's session
			// is the account's now: this one is ended rather than left open.
			t.logger.Info("identity: the account signed in again during a renewal; ending the renewal's session", "accountId", accountID, "trade", trade)
			if rerr := t.client.Revoke(ctx, g.SessionID); rerr != nil {
				t.logger.Warn("identity: ending a session nobody holds failed", "accountId", accountID, "error", rerr)
			}
			return "", time.Time{}, false, fmt.Errorf("identity: %w: %w", ErrUnavailable, err)
		}
		// The access token still works. A replaced refresh token that wasn't
		// stored is kept here, so the next renewal sends it rather than the
		// stored one, which would end the session.
		t.logger.Warn("identity: storing the renewed sign-in failed", "accountId", accountID, "trade", trade, "error", err)
		if !trade {
			a.mu.Lock()
			if a.generation == generation {
				a.spent, a.latest = held.RefreshToken, g.RefreshToken
			}
			a.mu.Unlock()
		}
	} else {
		a.mu.Lock()
		if a.generation == generation {
			a.spent, a.latest = "", ""
		}
		a.mu.Unlock()
		if trade {
			t.logger.Info("identity: the account's stored password was traded for a session and deleted", "accountId", accountID)
		}
	}
	t.logger.Debug("identity: access token renewed", "accountId", accountID, "trade", trade, "expiresIn", g.Expiry.Sub(t.now()).Round(time.Second).String())
	return g.AccessToken, g.Expiry, g.Setup, nil
}

// fingerprintKey keys fingerprint, fresh at every start: the fingerprints only need to match
// within one process, and without the key a fingerprint can't be checked against guesses.
var fingerprintKey = func() []byte {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // crypto/rand.Read never fails; it crashes the program instead.
	return key
}()

// fingerprint names what held signs in with, without keeping it: a keyed hash of
// the refresh token or the password.
func fingerprint(held Held) string {
	var kind, value string
	switch {
	case held.RefreshToken != "":
		kind, value = "refresh", held.RefreshToken
	case held.Password != "":
		kind, value = "password", held.Username+"\x00"+held.Password
	default:
		return ""
	}
	mac := hmac.New(sha256.New, fingerprintKey)
	mac.Write([]byte(value))
	return kind + ":" + hex.EncodeToString(mac.Sum(nil))
}
