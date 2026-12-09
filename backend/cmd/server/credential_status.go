package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// errSetupPending answers a login for a mailbox whose person must set up a
// second factor first: the mail server would refuse its tokens. It is no
// refusal of what is stored, so background work just finds the account not
// ready yet and tries again later.
var errSetupPending = errors.New("the mailbox must set up a second factor before its mail can be reached")

// errStoredPasswordRefused answers a request for an account whose stored
// password the mail server refused: it isn't tried again until a new one is
// stored, since a server that bans an address after repeated failures would
// otherwise ban Eigenpost's own.
var errStoredPasswordRefused = &imap.ErrReauthRequired{Err: errors.New("the mail server refused the stored password; waiting for a new one")}

// credentialStatuses keeps each Mail Account's credential status in step
// with the logins made with its stored password: a login the server refuses
// (imap.ErrReauthRequired, not a network or server failure) marks the
// stored password stale, and a later successful one clears that. While it
// is stale, start refuses further logins without connecting.
//
// It remembers each account's status, so the database is read once per
// account and written only when the status changes. The auth service closes
// an account's connections (connectionCloser) after every password or
// status it writes, which makes forget drop the memory. Failing to write
// the status is logged and never masks the login's own result.
type credentialStatuses struct {
	logger *slog.Logger
	// store and keyring are set before the server starts; nil store
	// means no database, and nothing is recorded or refused.
	store   auth.Store
	keyring *secrets.Keyring
	// push, when set before the server starts, hears of a stored password
	// the server refused and of one that works again, so a person's devices
	// are told to sign in again once.
	push pushNotifier
	// setup, when set before the server starts, reports whether an account
	// signing in with tokens must set up a second factor first: its tokens
	// then work on no mail protocol, which says nothing about what is stored.
	setup func(ctx context.Context, userID, accountID string) (bool, error)

	mu    sync.Mutex
	known map[string]*accountStatus
}

// accountStatus is one account's remembered status. Its lock is held across
// the store calls, so a refused and a successful login racing on one
// account can't leave the memory saying something else than the store.
type accountStatus struct {
	mu     sync.Mutex
	status string // "" until read or written
	// generation counts the password changes seen (forget): a login that
	// started under an earlier one used a password no longer stored.
	generation uint64
	// worked is true once a login with the current password succeeded. The
	// first success after a start or a password change tells push the
	// account works: the auth service writes "ok" itself when a new password
	// is stored, so the status alone never shows the change back.
	worked bool
}

func newCredentialStatuses(logger *slog.Logger) *credentialStatuses {
	return &credentialStatuses{logger: logger, known: make(map[string]*accountStatus)}
}

func (c *credentialStatuses) entry(accountID string) *accountStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.known[accountID]
	if e == nil {
		e = &accountStatus{}
		c.known[accountID] = e
	}
	return e
}

// seed sets accountID's remembered status to one just read from the store.
func (c *credentialStatuses) seed(accountID, status string) {
	e := c.entry(accountID)
	e.mu.Lock()
	e.status = status
	e.mu.Unlock()
}

// start is called before a login with cfg, the account's stored
// credentials. It refuses with errStoredPasswordRefused while the account is
// needs_update; otherwise done records the login's result.
func (c *credentialStatuses) start(userID string, cfg imap.SessionConfig) (done func(error), err error) {
	noop := func(error) {}
	if c.settingUp(userID, cfg) {
		return nil, errSetupPending
	}
	if c.store == nil {
		return noop, nil
	}
	e := c.entry(cfg.AccountID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		account, err := c.store.GetMailAccount(ctx, userID, cfg.AccountID)
		cancel()
		if err != nil {
			// Unknown: the login goes ahead and its result decides.
			c.logger.Warn("failed to read mail account credential status before a login", "accountId", cfg.AccountID, "error", err)
		} else {
			e.status = account.CredentialStatus
		}
	}
	if e.status == auth.CredentialStatusNeedsUpdate {
		return nil, errStoredPasswordRefused
	}
	generation := e.generation
	return func(err error) { c.record(userID, cfg, generation, err) }, nil
}

// record notes the result of a login with cfg that started at generation.
func (c *credentialStatuses) record(userID string, cfg imap.SessionConfig, generation uint64, loginErr error) {
	var want string
	var reauth *imap.ErrReauthRequired
	switch {
	case errors.As(loginErr, &reauth) && c.settingUp(userID, cfg):
		// The factor became required while the login ran.
		return
	case errors.As(loginErr, &reauth):
		want = auth.CredentialStatusNeedsUpdate
	case loginErr == nil:
		want = auth.CredentialStatusOK
	default:
		// The server couldn't be reached or failed: nothing is known
		// about the password.
		return
	}

	accountID := cfg.AccountID
	e := c.entry(accountID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.generation != generation {
		// The password changed while this login ran: its result is about
		// the old one.
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e.status == "" || want == auth.CredentialStatusNeedsUpdate {
		account, err := c.store.GetMailAccount(ctx, userID, accountID)
		if err != nil {
			c.logger.Warn("failed to read mail account credential status after a login", "accountId", accountID, "error", err)
			return
		}
		e.status = account.CredentialStatus
		// A login can start from settings read before a new password was
		// stored (another instance, or a request already under way): only
		// a refusal of the password stored now marks the account.
		if want == auth.CredentialStatusNeedsUpdate && !c.isStored(account, cfg) {
			return
		}
	}
	if e.status != want {
		if err := c.store.SetMailAccountCredentialStatus(ctx, userID, accountID, want); err != nil {
			c.logger.Warn("failed to update mail account credential status after a login", "accountId", accountID, "status", want, "error", err)
			return
		}
		c.logger.Info("mail account credential status changed", "accountId", accountID, "status", want)
		if want == auth.CredentialStatusNeedsUpdate && c.push != nil {
			c.push.Reauth(userID, accountID, c.address(ctx, userID, cfg))
		}
	}
	e.status = want
	switch {
	case want == auth.CredentialStatusNeedsUpdate:
		e.worked = false
	case !e.worked:
		e.worked = true
		if c.push != nil {
			c.push.Restored(accountID)
		}
	}
}

// settingUp reports whether cfg, a login with tokens, is for a mailbox whose
// person must set up a second factor first. A failure to find out is no:
// the login goes ahead and its result decides, as before.
func (c *credentialStatuses) settingUp(userID string, cfg imap.SessionConfig) bool {
	if c.setup == nil || cfg.Token == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	setup, err := c.setup(ctx, userID, cfg.AccountID)
	if err != nil {
		c.logger.Debug("could not tell whether a mailbox must set up a second factor", "accountId", cfg.AccountID, "error", err)
		return false
	}
	if setup {
		c.logger.Debug("mailbox not ready: a second factor must be set up first", "accountId", cfg.AccountID)
	}
	return setup
}

// address is the account's address for the sign-in-again push: the User's
// sign-in address for the primary account, else the IMAP username. A failed
// read is logged and falls back to the username.
func (c *credentialStatuses) address(ctx context.Context, userID string, cfg imap.SessionConfig) string {
	account, err := c.store.GetMailAccount(ctx, userID, cfg.AccountID)
	if err != nil {
		c.logger.Warn("failed to read a mail account for the sign-in-again push", "accountId", cfg.AccountID, "error", err)
		return cfg.Username
	}
	if account.IsPrimary {
		user, err := c.store.GetUserByID(ctx, userID)
		if err != nil {
			c.logger.Warn("failed to read a user for the sign-in-again push", "accountId", cfg.AccountID, "error", err)
		} else if user.SignInAddress != nil {
			return *user.SignInAddress
		}
	}
	return account.IMAPUsername
}

// isStored reports whether the login with cfg used account's stored
// credentials. A login with a token always did: the token is renewed from the
// grant, session or password stored at that moment, so a refusal is always
// about what is stored, and anything stored meanwhile by signing in again
// goes through forget.
func (c *credentialStatuses) isStored(account auth.MailAccount, cfg imap.SessionConfig) bool {
	if c.keyring == nil || account.IsProvider() || cfg.Token != nil {
		return true
	}
	stored, err := c.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil {
		c.logger.Warn("failed to read the stored IMAP password after a refused login", "accountId", account.ID, "error", err)
		return false
	}
	return subtle.ConstantTimeCompare(stored, []byte(cfg.Secret)) == 1
}

// forget drops what is remembered for accountID after its stored password
// or status changed elsewhere, and makes logins already under way with the
// old password record nothing.
func (c *credentialStatuses) forget(accountID string) {
	e := c.entry(accountID)
	e.mu.Lock()
	e.status = ""
	e.generation++
	e.worked = false
	e.mu.Unlock()
}
