package auth

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// BundledServer is the mail server installed beside Eigenpost, which Eigenpost
// administers with a password of its own rather than a key from the operator.
// internal/mailadmin's *Mox is the one.
type BundledServer interface {
	// ChangePassword changes a mailbox's password as that mailbox, so the
	// server checks current.
	ChangePassword(ctx context.Context, username, current, next string) error
	MailboxExists(ctx context.Context, address string) (bool, error)
	CreateMailbox(ctx context.Context, address, password string) error
	// SetMailboxPassword replaces the password of the mailbox address
	// delivers to, as its administrator: mailadmin.ErrNotFound when there is
	// none.
	SetMailboxPassword(ctx context.Context, address, password string) error
}

// BundledFinder returns the bundled server when it serves domain, nil when
// it doesn't.
type BundledFinder func(domain string) BundledServer

// WithBundled names the bundled server: find decides which domains it serves,
// for invitations and password changes, and imapHost marks the accounts on it.
// Without sieve, the bundled server offers no ManageSieve, so those accounts
// have no filters or auto-reply.
func WithBundled(imapHost string, sieve bool, find BundledFinder) ServiceOption {
	return func(s *service) {
		s.bundledIMAPHost = normalHost(imapHost)
		s.bundledSieve = sieve
		s.findBundled = find
	}
}

// bundledFor returns the bundled server for domain, or nil.
func (s *service) bundledFor(domain string) BundledServer {
	if s.findBundled == nil {
		return nil
	}
	return s.findBundled(domain)
}

// onBundled reports whether the account's mail is on the bundled server.
func (s *service) onBundled(a MailAccount) bool {
	return s.bundledIMAPHost != "" && !a.IsProvider() && normalHost(a.IMAPHost) == s.bundledIMAPHost
}

// bundledWithoutSieve reports whether the account is on a bundled server
// that offers no ManageSieve, so there is nothing to look for.
func (s *service) bundledWithoutSieve(a MailAccount) bool {
	return !s.bundledSieve && s.onBundled(a)
}

// noServerSieve reports whether the account's mail server offers no
// ManageSieve: the bundled server without one, or any other server where
// none is stored or configured, since discovery stores what it finds at
// sign-in and when the account is added. Google and Microsoft accounts say
// so through their sign-in kind instead.
func (s *service) noServerSieve(a MailAccount) bool {
	if a.IsProvider() {
		return false
	}
	if s.onBundled(a) {
		return !s.bundledSieve
	}
	return !s.sieve.Offers(a)
}

func normalHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// checkBundledPassword refuses a password the bundled server would take as
// its administrator but that is too short for a person to choose: setting it
// that way skips the server's own check.
func checkBundledPassword(password string) error {
	if utf8.RuneCountInString(password) < mailadmin.MoxPasswordMinLength {
		return &mailadmin.ErrRejected{Reason: fmt.Sprintf("Use at least %d characters.", mailadmin.MoxPasswordMinLength)}
	}
	return nil
}

// passwordAdmin is what changing and resetting a person's password needs from
// their mail server.
type passwordAdmin interface {
	ChangePassword(ctx context.Context, username, current, next string) error
	HasAccountPower(ctx context.Context, credential mailadmin.Credential) (bool, error)
}

// bundledPasswords changes passwords on the bundled server.
type bundledPasswords struct{ BundledServer }

// HasAccountPower is always false: a mailbox on the bundled server can't
// administer it, which takes a password of its own that only Eigenpost holds.
func (bundledPasswords) HasAccountPower(context.Context, mailadmin.Credential) (bool, error) {
	return false, nil
}
