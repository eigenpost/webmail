// Package external decides what accounts at mail services outside this
// install may do here: which service an address belongs to, whether each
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

// mxTimeout bounds the one MX lookup a check may make.
const mxTimeout = 3 * time.Second

// Policy applies the rules in force to addresses.
type Policy struct {
	// Config holds the rules, the servers entries and the access lists.
	Config *config.Config
	// Resolver looks up MX hosts, to recognise Google's and Microsoft's
	// accounts on domains of their own; nil decides by domains alone.
	Resolver provider.MXResolver
	// Bundled reports whether the bundled server serves a domain; nil when
	// there is none.
	Bundled func(domain string) bool
}

// MaySignIn reports whether service's accounts may sign in.
func (p Policy) MaySignIn(service string) bool { return p.Config.ExternalService(service).SignIn }

// MayAdd reports whether service's accounts may be added.
func (p Policy) MayAdd(service string) bool { return p.Config.ExternalService(service).AddAccount }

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

// SignInAllowed reports whether address may sign in with a password as far
// as the outside services go: true for an address of none.
func (p Policy) SignInAllowed(ctx context.Context, address string) bool {
	refuses := func(service string) bool { return !p.MaySignIn(service) }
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
