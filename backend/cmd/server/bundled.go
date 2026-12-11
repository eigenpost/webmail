package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// bundledServer is the mail server installed beside Eigenpost, when the operator
// file names one.
type bundledServer struct {
	config config.Bundled
	mox    *mailadmin.Mox
}

// newBundled returns the operator file's bundled server, nil when it names none.
func newBundled(cfg *config.Config) (*bundledServer, error) {
	b, ok := cfg.Bundled()
	if !ok {
		return nil, nil
	}
	mox, err := mailadmin.NewMox(b.AdminURL, string(b.AdminPassword))
	if err != nil {
		return nil, fmt.Errorf("bundled server: %w", err)
	}
	return &bundledServer{config: b, mox: mox}, nil
}

// resolverOptions routes the bundled server's domains to it; none without one.
func (b *bundledServer) resolverOptions() []discovery.Option {
	if b == nil {
		return nil
	}
	return []discovery.Option{discovery.WithBundledDomains(func(ctx context.Context) ([]string, error) {
		domains, err := b.mox.Domains(ctx)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(domains))
		for _, d := range domains {
			// A disabled domain neither sends nor receives, so nobody signs in to it.
			if !d.Disabled {
				names = append(names, d.Name)
			}
		}
		return names, nil
	})}
}

// firstRefresh reads the bundled server's domains before anyone signs in, so
// their addresses don't go to discovery in the meantime. A failure is logged:
// the regular readings try again.
func (b *bundledServer) firstRefresh(resolver *discovery.Resolver, logger *slog.Logger) {
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := resolver.Refresh(ctx); err != nil {
		logger.Warn("bundled mail server not answering; its domains are routed once it does", "error", err)
		return
	}
	logger.Info("bundled mail server", "admin", b.config.AdminURL, "domains", len(resolver.BundledDomainList()))
}

// keepHistory has every mailbox on the bundled server keep its delivery
// history, for those that keep none, such as mailboxes made before Eigenpost
// did this or outside it. A failure is only logged: the history is missing
// meanwhile, and the next start tries again.
func (b *bundledServer) keepHistory(ctx context.Context, logger *slog.Logger) {
	if b == nil {
		return
	}
	if err := b.mox.KeepHistoryEverywhere(ctx); err != nil {
		logger.Warn("could not have every mailbox keep its delivery history", "error", err)
	}
}

// authOptions lets invitations and password changes on the bundled server's
// domains go through it; none without one.
func (b *bundledServer) authOptions(resolver *discovery.Resolver) []auth.ServiceOption {
	if b == nil {
		return nil
	}
	return []auth.ServiceOption{auth.WithBundled(b.config.IMAP.Host, b.config.Sieve != nil, func(domain string) auth.BundledServer {
		if !resolver.ServesBundled(domain) {
			return nil
		}
		return b.mox
	})}
}

// domainSender sends mail about the bundled server's mailboxes from each
// domain's own noreply; nil without one.
func (b *bundledServer) domainSender() *domainSender {
	if b == nil {
		return nil
	}
	return newDomainSender(b.mox, b.config.SMTP)
}

// server is the bundled server's administration client, nil without one.
func (b *bundledServer) server() *mailadmin.Mox {
	if b == nil {
		return nil
	}
	return b.mox
}

// secondFactorRequired reports whether an address's domain on the bundled
// server requires a second factor; nil without one. A domain the server
// doesn't serve requires none.
func (b *bundledServer) secondFactorRequired() func(ctx context.Context, address string) (bool, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context, address string) (bool, error) {
		_, domain, ok := strings.Cut(address, "@")
		if !ok {
			return false, nil
		}
		conf, err := b.mox.DomainConfig(ctx, strings.ToLower(domain))
		if errors.Is(err, mailadmin.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return conf.SecondFactorRequired, nil
	}
}

// listening reads where the bundled server takes connections, for its public
// addresses; nil without one.
func (b *bundledServer) listening() func(ctx context.Context) (publicaddr.Listening, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context) (publicaddr.Listening, error) {
		l, err := b.mox.Listening(ctx)
		if err != nil {
			return publicaddr.Listening{}, err
		}
		return publicaddr.Listening{Addresses: l.Addresses, Anywhere: l.Anywhere}, nil
	}
}

// setupServer is the bundled server for setup's administrator step, nil
// without one.
func (b *bundledServer) setupServer() api.SetupBundled {
	if b == nil {
		return nil
	}
	return b.mox
}

// mailServer is where people read and send mail on the bundled server, and
// manage their filters when it offers ManageSieve; nil without one.
func (b *bundledServer) mailServer() *config.Server {
	if b == nil {
		return nil
	}
	return &config.Server{IMAP: b.config.IMAP, SMTP: b.config.SMTP, Sieve: b.config.Sieve, Username: config.UsernameEmail}
}

// sieve is the bundled server's ManageSieve server, nil without one or when it
// offers none.
func (b *bundledServer) sieve() *config.Endpoint {
	if b == nil {
		return nil
	}
	return b.config.Sieve
}

// imapHost is the bundled server's IMAP host, "" without one.
func (b *bundledServer) imapHost() string {
	if b == nil {
		return ""
	}
	return b.config.IMAP.Host
}

// invitationDomains is the domains invitations can create mailboxes in: the
// operator file's, and the bundled server's that the sign-in lists allow.
func invitationDomains(cfg *config.Config, resolver *discovery.Resolver, lists accessLists) func() []string {
	return func() []string {
		out := cfg.InvitationDomains()
		for _, d := range resolver.BundledDomainList() {
			if lists.domainAllowed(d) && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		slices.Sort(out)
		return out
	}
}

// routedElsewhere reports whether a servers entry, the operator file's or the
// admin app's, sends a domain's mail somewhere other than the bundled server:
// such an entry comes before the bundled server's domains.
func routedElsewhere(cfg *config.Config) func(domain string) bool {
	return func(domain string) bool {
		s, ok := cfg.ServerFor(domain)
		if !ok || s.IsDefault {
			return false
		}
		bundled, ok := cfg.Bundled()
		return !ok || !sameMailHost(s.IMAP.Host, bundled.IMAP.Host)
	}
}

// sameMailHost compares host names as the configuration does: without case,
// surrounding space or a trailing dot.
func sameMailHost(a, b string) bool {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }
	return norm(a) == norm(b)
}

// accessLists are the sign-in lists in force, with every domain the bundled
// server serves allowed too, for the domains invitations are offered in. A
// block entry still refuses it. Who may sign in is decided by the access
// rules (accessRules).
type accessLists struct {
	cfg *config.Config
	// bundled reports whether the bundled server serves a domain, from its
	// cached list; nil without one.
	bundled func(domain string) bool
}

func newAccessLists(cfg *config.Config, resolver *discovery.Resolver) accessLists {
	l := accessLists{cfg: cfg}
	if _, ok := cfg.Bundled(); ok {
		l.bundled = resolver.ServesBundled
	}
	return l
}

// domainAllowed reports whether some address in domain may sign in.
func (l accessLists) domainAllowed(domain string) bool {
	return l.cfg.SignInDomainAllowed(domain) || (l.bundled != nil && l.bundled(domain) && !l.cfg.SignInDomainBlocked(domain))
}
