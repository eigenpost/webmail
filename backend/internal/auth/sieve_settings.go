package auth

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// SieveRetryInterval is how often, at most, Sieve discovery runs for one
// account that has no Sieve settings.
const SieveRetryInterval = time.Hour

// SieveLocator finds an account's ManageSieve server: the operator's
// configuration, then discovery, within its own time limit.
// *discovery.Resolver implements it.
type SieveLocator interface {
	Sieve(ctx context.Context, domain, imapHost string) (config.Endpoint, bool)
	// ConfiguredSieve reports, without the network, whether the operator's
	// configuration names a Sieve server for the mail server at imapHost.
	ConfiguredSieve(imapHost string) bool
}

// SieveSettingsStore writes found Sieve settings. *PostgresStore implements
// it.
type SieveSettingsStore interface {
	// SetMailAccountSieve stores account's Sieve host, port and TLS mode on
	// accountID (scoped to ownerUserID), unless the account already has Sieve
	// settings. A nil username and secret mean the IMAP login.
	SetMailAccountSieve(ctx context.Context, ownerUserID, accountID string, account MailAccount) error
}

// SieveFinder fills in the Sieve settings of accounts that have none:
// at sign-in, when an account is added, and on its first
// Sieve request. Each account is tried at most once per SieveRetryInterval.
// Found settings store no username or secret of their own: they log in with
// the account's current IMAP login, so a password update covers both. It is
// safe for concurrent use.
type SieveFinder struct {
	store  SieveSettingsStore
	locate SieveLocator
	now    func() time.Time

	mu    sync.Mutex
	tried map[string]time.Time
}

// NewSieveFinder returns a SieveFinder storing through store and finding
// servers through locate.
func NewSieveFinder(store SieveSettingsStore, locate SieveLocator) *SieveFinder {
	return &SieveFinder{store: store, locate: locate, now: time.Now, tried: map[string]time.Time{}}
}

// HasSieve reports whether account has Sieve settings: a host (a missing port
// means the default, a missing TLS mode the IMAP one). Without a username and
// secret of its own, it logs in with the IMAP login (SieveLogin).
func HasSieve(a MailAccount) bool {
	return a.SieveHost != nil
}

// SieveLogin returns the username and sealed secret account's Sieve server
// takes, with the associated data that opens it: its own when both are
// stored, else the IMAP login.
func SieveLogin(a MailAccount) (username string, sealed, ad []byte) {
	if a.SieveUsername != nil && a.SieveSecretEncrypted != nil {
		return *a.SieveUsername, a.SieveSecretEncrypted, SieveSecretColumn.AD(a.ID)
	}
	return a.IMAPUsername, a.IMAPSecretEncrypted, IMAPSecretColumn.AD(a.ID)
}

// Fill returns account with Sieve settings and true: as stored, or found
// now and stored. address is the account's address; its domain picks the
// operator's server and the SRV record (no '@': only the IMAP host is
// tried). false means none were found, or the account was tried within the
// last SieveRetryInterval. Failures are logged, never returned: a missing
// Sieve server must not fail a sign-in.
func (f *SieveFinder) Fill(ctx context.Context, account MailAccount, address string) (MailAccount, bool) {
	if HasSieve(account) {
		return account, true
	}
	// Google and Microsoft offer no ManageSieve, so it isn't looked for.
	if account.IsProvider() {
		return account, false
	}
	if f == nil || !f.claim(account.ID) {
		return account, false
	}
	domain := ""
	if _, d, ok := strings.Cut(address, "@"); ok {
		domain = strings.ToLower(strings.TrimSpace(d))
	}
	e, ok := f.locate.Sieve(ctx, domain, account.IMAPHost)
	if !ok {
		return account, false
	}
	host, port, mode := e.Host, e.Port, imap.TLSMode(e.TLS)
	found := account
	found.SieveHost, found.SievePort, found.SieveTLSMode = &host, &port, &mode
	found.SieveUsername, found.SieveSecretEncrypted = nil, nil
	if err := f.store.SetMailAccountSieve(ctx, account.OwnerUserID, account.ID, found); err != nil {
		slog.Default().WarnContext(ctx, "auth: storing the account's sieve settings failed", "accountID", account.ID, "error", err)
		return account, false
	}
	slog.Default().InfoContext(ctx, "auth: sieve settings stored", "accountID", account.ID, "sieveHost", host, "sievePort", port)
	return found, true
}

// Offers reports whether account has a Sieve server, from what is already
// known and without the network: its stored settings, which discovery wrote
// when it found one, or a server the operator's configuration names. An
// account whose discovery found nothing has neither.
func (f *SieveFinder) Offers(account MailAccount) bool {
	if HasSieve(account) {
		return true
	}
	return f != nil && f.locate != nil && f.locate.ConfiguredSieve(account.IMAPHost)
}

// claim records an attempt for accountID and reports whether one may run
// now.
func (f *SieveFinder) claim(accountID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if last, ok := f.tried[accountID]; ok && now.Sub(last) < SieveRetryInterval {
		return false
	}
	if len(f.tried) >= 1024 {
		for id, t := range f.tried {
			if now.Sub(t) >= SieveRetryInterval {
				delete(f.tried, id)
			}
		}
	}
	f.tried[accountID] = now
	return true
}
