package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// MXResolver looks up a domain's mail exchangers. *net.Resolver implements
// it.
type MXResolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// Matcher tells from an address which provider its mail is at, whether or
// not the operator set that provider up.
type Matcher struct {
	// Config is the operator's: a `servers` entry for a domain means its
	// mail is where the operator said.
	Config *config.Config
	// Resolver looks up MX hosts for domains that aren't known ones; nil
	// decides by known domains alone.
	Resolver MXResolver
}

// microsoftConsumer is the consumer Microsoft domains the frontend also
// knows: outlook, hotmail or live, then .com, a two-letter country ending,
// .co.xx or .com.xx.
var microsoftConsumer = regexp.MustCompile(`^(?:outlook|hotmail|live)\.(?:com|[a-z]{2}|co\.[a-z]{2}|com\.[a-z]{2})$`)

// KnownDomain is the provider of a well-known consumer mail domain (the
// domain lower-cased), or "".
func KnownDomain(domain string) string {
	switch {
	case domain == "gmail.com" || domain == "googlemail.com":
		return Google
	case domain == "msn.com" || microsoftConsumer.MatchString(domain):
		return Microsoft
	}
	return ""
}

// mxProvider is the provider whose mail exchanger host is, or "".
func mxProvider(host string) string {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	switch {
	case strings.HasSuffix(h, ".google.com") || strings.HasSuffix(h, ".googlemail.com"):
		return Google
	case strings.HasSuffix(h, ".mail.protection.outlook.com"):
		return Microsoft
	}
	return ""
}

// Match returns the provider email's mail is at, or "" when the address
// isn't one, isn't recognised, or a `servers` entry names the domain's
// servers. Whether the operator configured that provider is the caller's
// to check. In that order after the
// entry: known consumer domains, then the domain's most preferred MX host.
// A domain without MX records is no match; any other lookup failure is
// returned with "".
func (m Matcher) Match(ctx context.Context, email string) (string, error) {
	addr, err := config.NormalizeAddress(email)
	if err != nil {
		return "", nil
	}
	_, domain, _ := strings.Cut(addr, "@")
	return m.MatchDomain(ctx, domain)
}

// MatchDomain is Match for a whole domain (lower case): the provider its
// mail is at, "" when unrecognised or named by a `servers` entry.
func (m Matcher) MatchDomain(ctx context.Context, domain string) (string, error) {
	if m.Config != nil {
		if s, ok := m.Config.ServerFor(domain); ok && !s.IsDefault {
			return "", nil
		}
	}
	name := KnownDomain(domain)
	if name == "" && m.Resolver != nil {
		var err error
		name, err = m.byMX(ctx, domain)
		if err != nil {
			return "", err
		}
	}
	return name, nil
}

func (m Matcher) byMX(ctx context.Context, domain string) (string, error) {
	records, err := m.Resolver.LookupMX(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return "", nil
		}
		return "", fmt.Errorf("provider: match: MX lookup for %s: %w", domain, err)
	}
	if len(records) == 0 {
		return "", nil
	}
	sorted := slices.Clone(records)
	slices.SortStableFunc(sorted, func(a, b *net.MX) int { return int(a.Pref) - int(b.Pref) })
	return mxProvider(sorted[0].Host), nil
}
