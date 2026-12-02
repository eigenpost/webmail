// Package external decides what accounts at mail services outside this
// install may do here: which service an address belongs to, where each
// service's accounts may sign in, and whether they may be added as another
// account. The rules themselves are the externalAccounts setting, read from
// the configuration in force.
package external

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/provider"
)

// The services, by the names the API gives them.
const (
	Google    = provider.Google
	Microsoft = provider.Microsoft
	Yahoo     = "yahoo"
	ICloud    = "icloud"
	Fastmail  = "fastmail"
	Zoho      = "zoho"
	AOL       = "aol"
	GMX       = "gmx"
)

// yahooCountry is Yahoo's domains by country: yahoo. then a two-letter
// ending, .co.xx or .com.xx.
var yahooCountry = regexp.MustCompile(`^yahoo\.(?:[a-z]{2}|co\.[a-z]{2}|com\.[a-z]{2})$`)

// byName is each service's own domains, besides the patterns above.
var byName = map[string][]string{
	Yahoo:    {"yahoo.com", "ymail.com", "rocketmail.com"},
	ICloud:   {"icloud.com", "me.com", "mac.com"},
	Fastmail: {"fastmail.com", "fastmail.fm"},
	Zoho:     {"zoho.com", "zohomail.com", "zoho.eu", "zohomail.eu"},
	AOL:      {"aol.com", "aim.com"},
	GMX:      {"gmx.com", "gmx.net", "gmx.de", "gmx.at", "gmx.ch", "gmx.us"},
}

// ByDomain is the service whose well-known domain domain (lower case) is,
// or "": the domains alone, never MX.
func ByDomain(domain string) string {
	if name := provider.KnownDomain(domain); name != "" {
		return name
	}
	if yahooCountry.MatchString(domain) {
		return Yahoo
	}
	for name, domains := range byName {
		if slices.Contains(domains, domain) {
			return name
		}
	}
	return ""
}

// SignInAllowed reports whether rule lets the service's accounts sign in at
// a web address belonging to the mail domains hostDomains (none when it
// belongs to no domain).
func SignInAllowed(rule config.ExternalService, hostDomains []string) bool {
	if !rule.Enabled {
		return false
	}
	switch rule.SignInMode {
	case config.ExternalSignInAll:
		return true
	case config.ExternalSignInSome:
		for _, d := range hostDomains {
			if slices.Contains(rule.SignInDomains, d) {
				return true
			}
		}
	}
	return false
}

// AddAllowed reports whether rule lets the service's accounts be added as
// another account.
func AddAllowed(rule config.ExternalService) bool { return rule.Enabled && rule.AddAccount }

// mxTimeout bounds the one MX lookup a check may make.
const mxTimeout = 3 * time.Second

// Policy applies the rules in force to addresses and web addresses.
type Policy struct {
	// Config holds the rules, the servers entries and the sign-in lists.
	Config *config.Config
	// Resolver looks up MX hosts, to recognise Google's and Microsoft's
	// accounts on domains of their own; nil decides by domains alone.
	Resolver provider.MXResolver
	// Bundled reports whether the bundled server serves a domain; nil when
	// there is none.
	Bundled func(domain string) bool
	// BundledDomains lists the bundled server's domains, which a brand can be
	// given to; nil when there is none.
	BundledDomains func() []string
}

// HostDomains is the mail domains the web address at host belongs to.
func (p Policy) HostDomains(host string) []string {
	var bundled []string
	if p.BundledDomains != nil {
		bundled = p.BundledDomains()
	}
	return p.Config.MailDomainsForHost(host, bundled)
}

// MaySignIn reports whether service's accounts may sign in at host.
func (p Policy) MaySignIn(service, host string) bool {
	rule := p.Config.ExternalService(service)
	if rule.Enabled && rule.SignInMode == config.ExternalSignInAll {
		// Needs no domain: the default install never works one out.
		return true
	}
	return SignInAllowed(rule, p.HostDomains(host))
}

// MayAdd reports whether service's accounts may be added.
func (p Policy) MayAdd(service string) bool { return AddAllowed(p.Config.ExternalService(service)) }

// Service is the service address belongs to, "" for none. A domain with a
// servers entry, or one the bundled server serves, is never one. MX is
// asked only when refuses says Google's or Microsoft's rule would refuse the
// address; a failed lookup counts as no service, so DNS trouble never shuts
// anyone out.
func (p Policy) Service(ctx context.Context, address string, refuses func(service string) bool) string {
	addr, err := config.NormalizeAddress(address)
	if err != nil {
		return ""
	}
	_, domain, _ := strings.Cut(addr, "@")
	return p.domainService(ctx, strings.TrimSuffix(domain, "."), func() bool { return refuses(Google) || refuses(Microsoft) })
}

// domainService is the service domain (lower case) belongs to, "" for none.
// MX is asked only when byMX says so, and then within mxTimeout of ctx.
func (p Policy) domainService(ctx context.Context, domain string, byMX func() bool) string {
	if s, ok := p.Config.ServerFor(domain); ok && !s.IsDefault {
		return ""
	}
	if p.Bundled != nil && p.Bundled(domain) {
		return ""
	}
	if name := ByDomain(domain); name != "" {
		return name
	}
	if p.Resolver == nil || !byMX() {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, mxTimeout)
	defer cancel()
	name, err := provider.Matcher{Config: p.Config, Resolver: p.Resolver}.MatchDomain(ctx, domain)
	if err != nil {
		slog.Default().InfoContext(ctx, "external: MX lookup failed; the domain counts as no outside service", "domain", domain, "error", err)
		return ""
	}
	return name
}

// SignInAllowed reports whether address may sign in with a password at host
// as far as the outside services go: true for an address of none.
func (p Policy) SignInAllowed(ctx context.Context, address, host string) bool {
	refuses := func(service string) bool { return !p.MaySignIn(service, host) }
	name := p.Service(ctx, address, refuses)
	return name == "" || !refuses(name)
}

// AddRefused is the service whose rule refuses adding address, "" when
// none does.
func (p Policy) AddRefused(ctx context.Context, address string) string {
	refuses := func(service string) bool { return !p.MayAdd(service) }
	name := p.Service(ctx, address, refuses)
	if name == "" || !refuses(name) {
		return ""
	}
	return name
}
