// Package external recognises accounts at mail services outside this
// install: which service an address belongs to, by its domain and, for
// Google and Microsoft, by its MX. What each service's accounts may do is
// decided with every other rule in internal/access.
package external

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/provider"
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

// MXTimeout bounds the one MX lookup a check may make.
const MXTimeout = 3 * time.Second

// Policy recognises the outside service an address belongs to.
type Policy struct {
	// Config holds the servers entries, whose domains are never an outside
	// service's.
	Config *config.Config
	// Resolver looks up MX hosts, to recognise Google's and Microsoft's
	// accounts on domains of their own; nil decides by domains alone.
	Resolver provider.MXResolver
	// Bundled reports whether the bundled server serves a domain; nil when
	// there is none.
	Bundled func(domain string) bool
}

// Recognise is the service domain (lower case) belongs to, "" for none. A
// domain with a servers entry, or one the bundled server serves, is never
// one. MX is asked only when byMX says so, within MXTimeout of ctx; failed
// reports a lookup that failed, the domain then counting as no service.
func (p Policy) Recognise(ctx context.Context, domain string, byMX bool) (service string, failed bool) {
	domain = strings.TrimSuffix(domain, ".")
	if p.Config != nil {
		if s, ok := p.Config.ServerFor(domain); ok && !s.IsDefault {
			return "", false
		}
	}
	if p.Bundled != nil && p.Bundled(domain) {
		return "", false
	}
	if name := ByDomain(domain); name != "" {
		return name, false
	}
	if p.Resolver == nil || !byMX {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, MXTimeout)
	defer cancel()
	name, err := provider.Matcher{Config: p.Config, Resolver: p.Resolver}.MatchDomain(ctx, domain)
	if err != nil {
		slog.Default().InfoContext(ctx, "external: MX lookup failed; the domain counts as no outside service", "domain", domain, "error", err)
		return "", true
	}
	return name, false
}
