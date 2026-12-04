package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/mailadmin"
)

// BundledMailboxServer is what a person's own settings on the bundled mail
// server need from it; *mailadmin.Mox is one.
type BundledMailboxServer interface {
	DomainLocalparts(ctx context.Context, domain string) (map[string]string, map[string]mailadmin.MoxAlias, error)
	Account(ctx context.Context, name string) (mailadmin.MoxAccount, error)
	SetJunkThreshold(ctx context.Context, name string, threshold float64) error
	SetKeepRejects(ctx context.Context, name string, keep bool) error
}

// BundledMailboxes finds a signed-in person's own mailbox on the bundled
// mail server, and remembers the folder it sets refused mail aside in, so a
// folder list or a notifier asks the server only now and then. A nil
// *BundledMailboxes serves no account.
type BundledMailboxes struct {
	server   BundledMailboxServer
	imapHost string
	now      func() time.Time

	mu    sync.Mutex
	known map[string]bundledMailbox // by address, lower case
}

// bundledMailbox is what was last read of one address's mailbox.
type bundledMailbox struct {
	name    string // the server's account name
	rejects string // "" when it has no Rejects mailbox
	err     error  // the reading failed; kept briefly so a down server isn't asked on every list
	at      time.Time
}

const (
	// mailboxKept is how long a mailbox's Rejects folder is remembered. It
	// changes only when the server's administrator renames it, outside Imapio.
	mailboxKept = time.Hour
	// mailboxFailureKept is how long a failed reading stands before the
	// server is asked again.
	mailboxFailureKept = time.Minute
	// rejectsLookupTimeout bounds the server call a folder list may make, so
	// a slow administration interface delays the list by at most this.
	rejectsLookupTimeout = 5 * time.Second
)

// NewBundledMailboxes serves the accounts whose IMAP host is imapHost, the
// bundled server's. Nil server serves none.
func NewBundledMailboxes(server BundledMailboxServer, imapHost string) *BundledMailboxes {
	if server == nil || strings.TrimSpace(imapHost) == "" {
		return nil
	}
	return &BundledMailboxes{server: server, imapHost: normalDomain(imapHost), now: time.Now, known: map[string]bundledMailbox{}}
}

// Serves reports whether the account's mail is on the bundled server: a
// password account reading mail from its IMAP host, as the auth service
// decides it.
func (b *BundledMailboxes) Serves(a auth.MailAccount) bool {
	// normalDomain normalizes host names the same way: case, space, trailing dot.
	return b != nil && !a.IsProvider() && normalDomain(a.IMAPHost) == b.imapHost
}

// Rejects is the folder the bundled server sets the account's refused mail
// aside in; "" when the account isn't on it or has none.
func (b *BundledMailboxes) Rejects(ctx context.Context, a auth.MailAccount) (string, error) {
	if !b.Serves(a) {
		return "", nil
	}
	m, err := b.lookup(ctx, a)
	if errors.Is(err, mailadmin.ErrNotFound) {
		return "", nil
	}
	return m.rejects, err
}

// account reads the account's mailbox afresh, for its settings; it returns
// mailadmin.ErrNotFound when the server has no mailbox for the account.
func (b *BundledMailboxes) account(ctx context.Context, a auth.MailAccount) (mailadmin.MoxAccount, error) {
	if !b.Serves(a) {
		return mailadmin.MoxAccount{}, mailadmin.ErrNotFound
	}
	m, err := b.lookup(ctx, a)
	if err != nil {
		return mailadmin.MoxAccount{}, err
	}
	account, err := b.server.Account(ctx, m.name)
	key := addressKey(a)
	if errors.Is(err, mailadmin.ErrNotFound) {
		b.forget(key)
	}
	if err != nil {
		return mailadmin.MoxAccount{}, err
	}
	b.remember(key, bundledMailbox{name: m.name, rejects: account.RejectsMailbox, at: b.now()})
	return account, nil
}

// lookup is the account's mailbox as last read, reading it when that is
// too old.
func (b *BundledMailboxes) lookup(ctx context.Context, a auth.MailAccount) (bundledMailbox, error) {
	key := addressKey(a)
	b.mu.Lock()
	m, ok := b.known[key]
	b.mu.Unlock()
	if ok {
		kept := mailboxKept
		if m.err != nil {
			kept = mailboxFailureKept
		}
		if b.now().Sub(m.at) < kept {
			return m, m.err
		}
	}
	m, err := b.read(ctx, key)
	if err != nil && ctx.Err() != nil {
		// The caller gave up; that says nothing about the server.
		return bundledMailbox{}, err
	}
	m.err, m.at = err, b.now()
	b.remember(key, m)
	return m, err
}

// read asks the server which of its accounts address delivers to, and
// that account's Rejects mailbox. An account's name need not be its
// address: mailboxes made outside Imapio are often named otherwise.
func (b *BundledMailboxes) read(ctx context.Context, address string) (bundledMailbox, error) {
	localPart, domain, ok := strings.Cut(address, "@")
	if !ok {
		return bundledMailbox{}, mailadmin.ErrNotFound
	}
	localparts, _, err := b.server.DomainLocalparts(ctx, domain)
	if err != nil {
		return bundledMailbox{}, err
	}
	name := ""
	for lp, account := range localparts {
		if strings.EqualFold(lp, localPart) {
			name = account
			break
		}
	}
	if name == "" {
		return bundledMailbox{}, mailadmin.ErrNotFound
	}
	account, err := b.server.Account(ctx, name)
	if err != nil {
		return bundledMailbox{}, err
	}
	return bundledMailbox{name: name, rejects: account.RejectsMailbox}, nil
}

func (b *BundledMailboxes) remember(key string, m bundledMailbox) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.known[key] = m
}

func (b *BundledMailboxes) forget(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.known, key)
}

// addressKey is the account's address as the bundled server knows it: it
// signs in with the address itself.
func addressKey(a auth.MailAccount) string {
	return strings.ToLower(strings.TrimSpace(a.IMAPUsername))
}
