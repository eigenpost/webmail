package config

import (
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"unicode"
)

// KeyExternalAccounts is the setting for mail services outside this install
// whose accounts may sign in or be added.
const KeyExternalAccounts = "externalAccounts"

// ExternalServices names the outside mail services, in the order the admin
// app and the API list them.
var ExternalServices = []string{"google", "microsoft", "yahoo", "icloud", "fastmail", "zoho", "aol", "gmx"}

// Where an outside service's accounts may sign in.
const (
	// ExternalSignInAll: at every web address.
	ExternalSignInAll = "all"
	// ExternalSignInSome: only at the web addresses of the rule's domains.
	ExternalSignInSome = "some"
	// ExternalSignInNone: nowhere.
	ExternalSignInNone = "none"
)

// MaxExternalSignInDomains is how many domains one service's sign-in rule
// may name.
const MaxExternalSignInDomains = 100

// ExternalService is what one outside mail service's accounts may do here.
type ExternalService struct {
	// Enabled off means its addresses can neither sign in nor be added.
	Enabled bool
	// SignInMode is ExternalSignInAll, ExternalSignInSome or
	// ExternalSignInNone.
	SignInMode string
	// SignInDomains are the mail domains whose web addresses it signs in
	// at, read only with ExternalSignInSome but kept with the others.
	SignInDomains []string
	// AddAccount says its addresses may be added as another account.
	AddAccount bool
}

// DefaultExternalService is a service no one set: on, everywhere, and
// addable.
func DefaultExternalService() ExternalService {
	return ExternalService{Enabled: true, SignInMode: ExternalSignInAll, SignInDomains: []string{}, AddAccount: true}
}

// ExternalAccounts are the services someone set, by name; the others have
// the defaults.
type ExternalAccounts map[string]ExternalService

func (e ExternalAccounts) clone() ExternalAccounts {
	if e == nil {
		return nil
	}
	out := make(ExternalAccounts, len(e))
	for name, s := range e {
		s.SignInDomains = slices.Clone(s.SignInDomains)
		out[name] = s
	}
	return out
}

// IsExternalService reports whether name is one of ExternalServices.
func IsExternalService(name string) bool { return slices.Contains(ExternalServices, name) }

// NewExternalService checks one service's rule as the file and the admin app
// take it. A field left nil has its default. The error is a *SettingError
// whose field is a path such as "services.google.signIn.domains[0]".
func NewExternalService(name string, enabled *bool, mode *string, domains []string, addAccount *bool) (ExternalService, error) {
	field := "services." + name
	if !IsExternalService(name) {
		return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: field, Reason: fmt.Sprintf("%q is not a known service", name)}
	}
	s := DefaultExternalService()
	if enabled != nil {
		s.Enabled = *enabled
	}
	if addAccount != nil {
		s.AddAccount = *addAccount
	}
	if mode != nil {
		switch m := strings.TrimSpace(*mode); m {
		case ExternalSignInAll, ExternalSignInSome, ExternalSignInNone:
			s.SignInMode = m
		default:
			return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: field + ".signIn.mode", Reason: "must be all, some or none"}
		}
	}
	if len(domains) > MaxExternalSignInDomains {
		return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: field + ".signIn.domains", Reason: fmt.Sprintf("at most %d domains", MaxExternalSignInDomains)}
	}
	for i, raw := range domains {
		d, ok := plainDomain(raw)
		if !ok {
			return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: fmt.Sprintf("%s.signIn.domains[%d]", field, i), Reason: fmt.Sprintf("%q is not a domain such as example.com", raw)}
		}
		if !slices.Contains(s.SignInDomains, d) {
			s.SignInDomains = append(s.SignInDomains, d)
		}
	}
	return s, nil
}

// plainDomain is s as a lower-case domain name without a trailing dot, or
// false when it is a pattern, an address, a URL or empty.
func plainDomain(s string) (string, bool) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if d == "" || strings.HasPrefix(d, ".") || strings.Contains(d, "..") ||
		strings.ContainsAny(d, "*@/:\\?#[]") || strings.IndexFunc(d, unicode.IsSpace) >= 0 {
		return "", false
	}
	return d, true
}

// ExternalService is the rule in force for the outside service name: the
// admin app's, else the file's, else the default.
func (c *Config) ExternalService(name string) ExternalService {
	if c != nil {
		if s, ok := c.overrides().ExternalAccounts[name]; ok {
			return s
		}
		if s, ok := c.externalAccounts[name]; ok {
			return s
		}
	}
	return DefaultExternalService()
}

// FileExternalAccounts is the services the operator file sets.
func (c *Config) FileExternalAccounts() ExternalAccounts { return c.externalAccounts.clone() }

// MailDomainsForHost is the mail domains the web address at host belongs to,
// as brands decide it: the domains of the `servers` entries whose webmail
// address is at host, else the longest of brandable (and of the domains this
// configuration names, BrandableDomains) that host is or ends with. None
// when it belongs to no domain. A port in host is ignored.
func (c *Config) MailDomainsForHost(host string, brandable []string) []string {
	h := hostName(host)
	if h == "" {
		return nil
	}
	var assigned []string
	if c != nil {
		for _, e := range c.servers {
			_, at, ok := strings.Cut(e.server.Webmail, "://")
			if !ok || hostName(at) != h {
				continue
			}
			for _, p := range e.domains {
				if !strings.Contains(p.domain, "*") && !slices.Contains(assigned, p.domain) {
					assigned = append(assigned, p.domain)
				}
			}
		}
	}
	if len(assigned) > 0 {
		return assigned
	}
	known := map[string]bool{}
	for _, d := range brandable {
		if d, ok := plainDomain(d); ok {
			known[d] = true
		}
	}
	for _, d := range c.BrandableDomains() {
		known[d] = true
	}
	for d := h; d != ""; {
		if known[d] {
			return []string{d}
		}
		_, rest, ok := strings.Cut(d, ".")
		if !ok {
			break
		}
		d = rest
	}
	return nil
}

// BrandableDomains is, sorted, the domains this configuration lets a brand be
// given to: the plain domains of the `servers` entries, the file's and the
// admin app's, and the plain domains in the sign-in allow list. The bundled
// server's domains are the caller's to add.
func (c *Config) BrandableDomains() []string {
	if c == nil {
		return nil
	}
	set := map[string]bool{}
	for _, e := range c.servers {
		for _, p := range e.domains {
			if !strings.Contains(p.domain, "*") {
				set[p.domain] = true
			}
		}
	}
	if ms := c.overrides().MailServers; ms != nil {
		for _, d := range ms.Domains {
			if !strings.Contains(d.Domain, "*") {
				set[d.Domain] = true
			}
		}
	}
	for _, p := range c.signInList().allow {
		if p.local == "*" && !strings.Contains(p.domain, "*") {
			set[p.domain] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// hostName is a request's or an address's host without its port, lower
// case and without a trailing dot.
func hostName(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if name, _, err := net.SplitHostPort(h); err == nil {
		h = name
	}
	return strings.TrimSuffix(h, ".")
}

type rawExternalAccounts struct {
	Services map[string]*rawExternalService `yaml:"services"`
}

type rawExternalService struct {
	Enabled    *yBool             `yaml:"enabled"`
	SignIn     *rawExternalSignIn `yaml:"signIn"`
	AddAccount *yBool             `yaml:"addAccount"`
}

type rawExternalSignIn struct {
	Mode    yString   `yaml:"mode"`
	Domains []yString `yaml:"domains"`
}

// buildExternalAccounts reads the file's externalAccounts, checked as the
// admin app's are.
func buildExternalAccounts(r *rawExternalAccounts) (ExternalAccounts, error) {
	if r == nil {
		return nil, nil
	}
	out := ExternalAccounts{}
	for _, name := range slices.Sorted(maps.Keys(r.Services)) {
		rs := r.Services[name]
		if rs == nil {
			rs = &rawExternalService{}
		}
		var enabled, addAccount *bool
		if rs.Enabled != nil {
			enabled = &rs.Enabled.val
		}
		if rs.AddAccount != nil {
			addAccount = &rs.AddAccount.val
		}
		var mode *string
		var domains []string
		lines := map[string]int{}
		if rs.SignIn != nil {
			if rs.SignIn.Mode.set {
				mode = &rs.SignIn.Mode.val
				lines["services."+name+".signIn.mode"] = rs.SignIn.Mode.line
			}
			for i, d := range rs.SignIn.Domains {
				domains = append(domains, d.val)
				lines[fmt.Sprintf("services.%s.signIn.domains[%d]", name, i)] = d.line
			}
		}
		s, err := NewExternalService(name, enabled, mode, domains, addAccount)
		if err != nil {
			se, ok := err.(*SettingError)
			if !ok {
				return nil, err
			}
			return nil, fieldErr("externalAccounts."+se.Field, lines[se.Field], "%s", se.Reason)
		}
		out[name] = s
	}
	return out, nil
}
