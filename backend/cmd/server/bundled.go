package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/discovery"
	"github.com/imapio/webmail/backend/internal/mailadmin"
)

// bundledServer is the mail server installed beside Imapio, when the operator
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

// authOptions lets invitations and password changes on the bundled server's
// domains go through it; none without one.
func (b *bundledServer) authOptions(resolver *discovery.Resolver) []auth.ServiceOption {
	if b == nil {
		return nil
	}
	return []auth.ServiceOption{auth.WithBundled(b.config.IMAP.Host, func(domain string) auth.BundledServer {
		if !resolver.ServesBundled(domain) {
			return nil
		}
		return b.mox
	})}
}

// server is the bundled server's administration client, nil without one.
func (b *bundledServer) server() *mailadmin.Mox {
	if b == nil {
		return nil
	}
	return b.mox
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
func invitationDomains(cfg *config.Config, resolver *discovery.Resolver) func() []string {
	return func() []string {
		out := cfg.InvitationDomains()
		for _, d := range resolver.BundledDomainList() {
			if cfg.SignInDomainAllowed(d) && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		slices.Sort(out)
		return out
	}
}

// sameMailHost compares host names as the configuration does: without case,
// surrounding space or a trailing dot.
func sameMailHost(a, b string) bool {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }
	return norm(a) == norm(b)
}

// brandable is which domains may get a brand in the dashboard: those the
// bundled server serves, and those a `servers` entry names.
func brandable(cfg *config.Config, resolver *discovery.Resolver) func(domain string) bool {
	return func(domain string) bool {
		if resolver.ServesBundled(domain) {
			return true
		}
		s, ok := cfg.ServerFor(domain)
		return ok && !s.IsDefault
	}
}
