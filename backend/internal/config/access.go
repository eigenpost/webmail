package config

import (
	"fmt"
	"slices"
	"strings"
)

// KeyAccess is the setting holding one set of rules for who may sign in and
// which addresses may be added as another account.
const KeyAccess = "access"

// The built-in rules' names, as the API writes them in match.
const (
	// AccessOwn covers the domains the bundled mail server serves.
	AccessOwn = "own"
	// AccessAll covers every address no other rule covers.
	AccessAll = "*"
	// accessServicePrefix starts a rule naming one outside service.
	accessServicePrefix = "service:"
)

type accessKind int

const (
	accessPattern accessKind = iota
	accessOwn
	accessService
	accessAll
)

// AccessRule is one rule: what it covers, and whether the addresses it
// covers may sign in and may be added.
type AccessRule struct {
	// Match is the rule as the API writes it: "own", "service:<name>", a
	// pattern (lower-cased) or "*".
	Match      string
	SignIn     bool
	AddAccount bool

	kind    accessKind
	service string
	pattern Pattern
	// sent is where the rule stood in the rules as sent, -1 for a built-in
	// rule left out or one read from older values.
	sent int
}

// AccessRuleInput is a rule as sent, before it is checked.
type AccessRuleInput struct {
	Match      string
	SignIn     bool
	AddAccount bool
}

// AccessRules are the rules in the order the API shows them: own (with a
// bundled server), every outside service, the patterns, then "*".
type AccessRules []AccessRule

// Level is how specific the rule is, 1 the most: an address without "*",
// an address with "*", a domain without "*" or own, a domain with "*", a
// service, then "*". "*@example.net" is the domain example.net.
func (r AccessRule) Level() int {
	switch r.kind {
	case accessOwn:
		return 3
	case accessService:
		return 5
	case accessAll:
		return 6
	}
	p := r.pattern
	if strings.Trim(p.local, "*") != "" {
		if strings.Contains(p.local, "*") || strings.Contains(p.domain, "*") {
			return 2
		}
		return 1
	}
	if strings.Contains(p.domain, "*") {
		return 4
	}
	return 3
}

// IsOwn reports whether the rule covers the bundled server's domains.
func (r AccessRule) IsOwn() bool { return r.kind == accessOwn }

// IsAll reports whether the rule is "*", for every address no other rule
// covers.
func (r AccessRule) IsAll() bool { return r.kind == accessAll }

// Service is the outside service the rule names, "" when it names none.
func (r AccessRule) Service() string { return r.service }

// IsPattern reports whether the rule is an address or domain pattern.
func (r AccessRule) IsPattern() bool { return r.kind == accessPattern }

// MatchesAddress reports whether a pattern rule matches the address; the
// built-in rules match none here.
func (r AccessRule) MatchesAddress(address string) bool {
	return r.kind == accessPattern && r.pattern.Match(address)
}

// Domain is a pattern rule's domain part ("*.example.org" for
// "alice@*.example.org"), "" for a built-in rule.
func (r AccessRule) Domain() string {
	if r.kind != accessPattern {
		return ""
	}
	return r.pattern.domain
}

// MatchesDomain reports whether a pattern rule's domain part matches domain
// (lower case).
func (r AccessRule) MatchesDomain(domain string) bool {
	return r.kind == accessPattern && r.pattern.matchDomain(domain)
}

// Sent is where the rule stood in the rules as sent, false for a built-in
// rule that wasn't sent or one read from older values.
func (r AccessRule) Sent() (int, bool) { return r.sent, r.sent >= 0 }

// Allows reports whether the rule lets its addresses sign in (signIn true)
// or be added (signIn false).
func (r AccessRule) Allows(signIn bool) bool {
	if signIn {
		return r.SignIn
	}
	return r.AddAccount
}

// All is the "*" rule's position.
func (rs AccessRules) All() int {
	for i, r := range rs {
		if r.kind == accessAll {
			return i
		}
	}
	return -1
}

// ServiceRule is the position of the rule naming service, -1 for none.
func (rs AccessRules) ServiceRule(service string) int {
	for i, r := range rs {
		if r.kind == accessService && r.service == service {
			return i
		}
	}
	return -1
}

func builtIn(kind accessKind, service string) AccessRule {
	r := AccessRule{SignIn: true, AddAccount: true, kind: kind, service: service, sent: -1}
	switch kind {
	case accessOwn:
		r.Match = AccessOwn
	case accessService:
		r.Match = accessServicePrefix + service
	default:
		r.Match = AccessAll
	}
	return r
}

// NewAccessRules checks rules as sent and puts them in the order the API
// shows; a built-in rule left out takes both uses on. bundled says there is a
// bundled server, without which "own" is refused. The error is a
// *SettingError naming "rules[i]".
func NewAccessRules(rules []AccessRuleInput, bundled bool) (AccessRules, error) {
	return newAccessRules(rules, bundled, func(i int) string { return fmt.Sprintf("rules[%d]", i) }, builtIn)
}

// newAccessRules checks rules as sent and puts them in the order the API
// shows. field names the i-th rule in an error; leftOut is the built-in rule
// that stands for one not sent.
func newAccessRules(rules []AccessRuleInput, bundled bool, fieldOf func(i int) string, leftOut func(kind accessKind, service string) AccessRule) (AccessRules, error) {
	var own *AccessRule
	var patterns AccessRules
	services := map[string]AccessRule{}
	all := leftOut(accessAll, "")
	seen := map[string]bool{}
	for i, in := range rules {
		field := fieldOf(i)
		fail := func(reason string) error {
			return &SettingError{Key: KeyAccess, Field: field, Reason: reason}
		}
		match := strings.ToLower(strings.TrimSpace(in.Match))
		var r AccessRule
		switch {
		case match == AccessOwn:
			if !bundled {
				return nil, fail("own needs a bundled mail server")
			}
			r = builtIn(accessOwn, "")
		case strings.HasPrefix(match, accessServicePrefix):
			name := strings.TrimPrefix(match, accessServicePrefix)
			if !IsExternalService(name) {
				return nil, fail(fmt.Sprintf("%q is not a known service", name))
			}
			r = builtIn(accessService, name)
		case match == AccessAll:
			r = builtIn(accessAll, "")
		default:
			p, err := ParsePattern(match)
			if err != nil {
				return nil, fail(err.Error())
			}
			if p.matchesAll() {
				return nil, fail(fmt.Sprintf("%q covers every address: that is the rule *", in.Match))
			}
			r = AccessRule{Match: p.text, kind: accessPattern, pattern: p}
		}
		if seen[r.Match] {
			return nil, fail(fmt.Sprintf("%q is given twice", r.Match))
		}
		seen[r.Match] = true
		r.SignIn, r.AddAccount, r.sent = in.SignIn, in.AddAccount, i
		switch r.kind {
		case accessOwn:
			own = &r
		case accessService:
			services[r.service] = r
		case accessAll:
			all = r
		default:
			patterns = append(patterns, r)
		}
	}
	var out AccessRules
	if bundled {
		if own == nil {
			o := leftOut(accessOwn, "")
			own = &o
		}
		out = append(out, *own)
	}
	for _, name := range ExternalServices {
		s, ok := services[name]
		if !ok {
			s = leftOut(accessService, name)
		}
		out = append(out, s)
	}
	out = append(out, patterns...)
	return append(out, all), nil
}

// NewAccessBlocklist checks the blocklist as sent: patterns and services,
// each once, in the order sent; "own", "*" and a pattern covering everyone
// are refused. Every entry refuses both uses. The error is a *SettingError
// naming "blocklist[i]".
func NewAccessBlocklist(entries []string) (AccessRules, error) {
	return newAccessBlocklist(entries, func(i int) string { return fmt.Sprintf("blocklist[%d]", i) })
}

// newAccessBlocklist is NewAccessBlocklist naming the i-th entry by fieldOf,
// for a domain's own blocklist too.
func newAccessBlocklist(entries []string, fieldOf func(i int) string) (AccessRules, error) {
	out := make(AccessRules, 0, len(entries))
	seen := map[string]bool{}
	for i, entry := range entries {
		fail := func(reason string) error {
			return &SettingError{Key: KeyAccess, Field: fieldOf(i), Reason: reason}
		}
		match := strings.ToLower(strings.TrimSpace(entry))
		var r AccessRule
		switch {
		case match == AccessOwn || match == AccessAll:
			return nil, fail(fmt.Sprintf("%q can't be blocked", entry))
		case strings.HasPrefix(match, accessServicePrefix):
			name := strings.TrimPrefix(match, accessServicePrefix)
			if !IsExternalService(name) {
				return nil, fail(fmt.Sprintf("%q is not a known service", name))
			}
			r = builtIn(accessService, name)
		default:
			p, err := ParsePattern(match)
			if err != nil {
				return nil, fail(err.Error())
			}
			if p.matchesAll() {
				return nil, fail(fmt.Sprintf("%q covers every address", entry))
			}
			r = AccessRule{Match: p.text, kind: accessPattern, pattern: p}
		}
		if seen[r.Match] {
			return nil, fail(fmt.Sprintf("%q is given twice", r.Match))
		}
		seen[r.Match] = true
		r.SignIn, r.AddAccount, r.sent = false, false, i
		out = append(out, r)
	}
	return out, nil
}

// AccessBlocklist is what may neither sign in nor be added, over the rules
// and the domains' lists; none without stored access rules.
func (c *Config) AccessBlocklist() AccessRules {
	if c == nil {
		return AccessRules{}
	}
	if o := c.overrides(); o.Access != nil && o.AccessBlocklist != nil {
		return o.AccessBlocklist
	}
	return AccessRules{}
}

// AccessStored reports whether the admin app stored the access rules, which
// then alone decide.
func (c *Config) AccessStored() bool {
	return c != nil && c.overrides().Access != nil
}

// AccessRules are the rules in force: the admin app's, else those read from
// the sign-in and add-account lists and the outside services' rules in
// force. "own" stands only with a bundled server.
func (c *Config) AccessRules() AccessRules {
	if c == nil {
		var out AccessRules
		for _, name := range ExternalServices {
			out = append(out, builtIn(accessService, name))
		}
		return append(out, builtIn(accessAll, ""))
	}
	_, bundled := c.Bundled()
	if o := c.overrides(); o.Access != nil {
		if bundled {
			return *o.Access
		}
		return slices.DeleteFunc(slices.Clone(*o.Access), AccessRule.IsOwn)
	}
	return c.olderAccessRules(bundled)
}

// olderAccessRules reads the lists and the services' rules in force into
// rules that decide as they did: "*" on for a use when its allow list admits
// everyone and no block entry covers everyone; own as if named in both allow
// lists; each pattern of either list once, on for a use when its allow list
// admits everyone or names the pattern and its block list neither names it
// nor covers everyone; each service its own rule, on only where "*" is too,
// as an address had to pass both the lists and its service's rule.
func (c *Config) olderAccessRules(bundled bool) AccessRules {
	signIn, add := c.signInList(), c.addAccountList()
	all := builtIn(accessAll, "")
	all.SignIn, all.AddAccount = signIn.admitsAll() && !signIn.blocksAll(), add.admitsAll() && !add.blocksAll()
	var out AccessRules
	if bundled {
		own := builtIn(accessOwn, "")
		own.SignIn, own.AddAccount = !signIn.blocksAll(), !add.blocksAll()
		out = append(out, own)
	}
	for _, name := range ExternalServices {
		r := builtIn(accessService, name)
		s := c.ExternalService(name)
		r.SignIn, r.AddAccount = s.SignIn && all.SignIn, s.AddAccount && all.AddAccount
		out = append(out, r)
	}
	seen := map[string]bool{}
	for _, list := range [][]Pattern{signIn.allow, signIn.block, add.allow, add.block} {
		for _, p := range list {
			// An entry covering everyone is what "*" says.
			if p.matchesAll() || seen[p.text] {
				continue
			}
			seen[p.text] = true
			out = append(out, AccessRule{
				Match: p.text, kind: accessPattern, pattern: p, sent: -1,
				SignIn: signIn.listsOn(p), AddAccount: add.listsOn(p),
			})
		}
	}
	return append(out, all)
}

// admitsAll reports whether the allow list lets anyone in: it is empty, or
// an entry covers everyone.
func (l AccessList) admitsAll() bool {
	return len(l.allow) == 0 || slices.ContainsFunc(l.allow, Pattern.matchesAll)
}

// blocksAll reports whether a block entry covers everyone.
func (l AccessList) blocksAll() bool { return slices.ContainsFunc(l.block, Pattern.matchesAll) }

// listsOn reports whether the lists let in what p names: the allow list
// admits everyone or names p, and the block list neither names it nor covers
// everyone.
func (l AccessList) listsOn(p Pattern) bool {
	named := func(q Pattern) bool { return q.text == p.text }
	return (l.admitsAll() || slices.ContainsFunc(l.allow, named)) && !slices.ContainsFunc(l.block, named) && !l.blocksAll()
}

// AccessDomain is one domain's own lists, for the people who sign in with
// an address at it.
type AccessDomain struct {
	// Domain is a plain domain, lower-cased.
	Domain string
	// SignInAt are webmail addresses where the domain's people may sign in
	// besides the domain's own, as https://host.
	SignInAt []string
	// Add, when not nil, alone decides what the domain's people may add, in
	// the order the API shows, every built-in rule filled in. Only
	// AddAccount is read from its rules. Nil leaves adding to the rules.
	Add AccessRules
	// Blocklist is what the domain's people may not add, and which of its
	// addresses may not sign in, before Add and the rules.
	Blocklist AccessRules
}

// AccessDomainInput is a domain's lists as sent, before they are checked.
type AccessDomainInput struct {
	Domain   string
	SignInAt []string
	// Add is nil for "the rules decide"; SignIn is not read from its rules.
	Add *[]AccessRuleInput
	// Blocklist entries as sent, as for NewAccessBlocklist.
	Blocklist []string
}

// NewAccessDomains checks the domains' lists as sent, beside the rules they
// are sent with: a built-in entry left out of a domain's add list takes the
// rules' addAccount for it, so turning a list on starts from the rules.
// bundled is as for NewAccessRules. The error is a *SettingError naming
// "domains[i].domain", "domains[i].signInAt[j]" or "domains[i].add[j]".
func NewAccessDomains(domains []AccessDomainInput, rules AccessRules, bundled bool) ([]AccessDomain, error) {
	out := make([]AccessDomain, 0, len(domains))
	seen := map[string]bool{}
	for i, in := range domains {
		field := fmt.Sprintf("domains[%d]", i)
		fail := func(sub, reason string) error {
			return &SettingError{Key: KeyAccess, Field: field + "." + sub, Reason: reason}
		}
		domain, err := plainDomain(in.Domain)
		if err != nil {
			return nil, fail("domain", err.Error())
		}
		if seen[domain] {
			return nil, fail("domain", fmt.Sprintf("%q is given twice", domain))
		}
		seen[domain] = true
		d := AccessDomain{Domain: domain, SignInAt: []string{}}
		d.Blocklist, err = newAccessBlocklist(in.Blocklist, func(j int) string { return fmt.Sprintf("%s.blocklist[%d]", field, j) })
		if err != nil {
			return nil, err
		}
		for j, a := range in.SignInAt {
			at, err := NewWebmailAddress(a)
			if err != nil || !strings.HasPrefix(at, "https://") {
				return nil, fail(fmt.Sprintf("signInAt[%d]", j), "must be an address like https://mail.example.com")
			}
			if !slices.Contains(d.SignInAt, at) {
				d.SignInAt = append(d.SignInAt, at)
			}
		}
		if in.Add != nil {
			fromRules := func(kind accessKind, service string) AccessRule {
				r := builtIn(kind, service)
				if i := rules.builtInRule(kind, service); i >= 0 {
					r.AddAccount = rules[i].AddAccount
				}
				r.SignIn = false
				return r
			}
			add, err := newAccessRules(*in.Add, bundled, func(j int) string { return fmt.Sprintf("%s.add[%d]", field, j) }, fromRules)
			if err != nil {
				return nil, err
			}
			for k := range add {
				add[k].SignIn = false
			}
			d.Add = add
		}
		out = append(out, d)
	}
	return out, nil
}

// plainDomain checks a domain named on its own: no "*", not an address.
func plainDomain(domain string) (string, error) {
	p, err := ParsePattern(domain)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(p.text, "@*") {
		return "", fmt.Errorf("%q is not a plain domain such as example.com", domain)
	}
	return strings.TrimSuffix(p.text, "."), nil
}

// builtInRule is the position of the built-in rule of kind (for a service,
// the one naming service), -1 for none.
func (rs AccessRules) builtInRule(kind accessKind, service string) int {
	for i, r := range rs {
		if r.kind == kind && r.service == service {
			return i
		}
	}
	return -1
}

// AccessDomains are the domains with lists of their own, in the order they
// were stored; none without stored access rules. "own" stands in their add
// lists only with a bundled server.
func (c *Config) AccessDomains() []AccessDomain {
	if c == nil {
		return []AccessDomain{}
	}
	o := c.overrides()
	if o.Access == nil {
		return []AccessDomain{}
	}
	_, bundled := c.Bundled()
	out := make([]AccessDomain, 0, len(o.AccessDomains))
	for _, d := range o.AccessDomains {
		if d.Add != nil && !bundled {
			d.Add = slices.DeleteFunc(slices.Clone(d.Add), AccessRule.IsOwn)
		}
		out = append(out, d)
	}
	return out
}

// AccessDomain is domain's own lists, false when it has none.
func (c *Config) AccessDomain(domain string) (AccessDomain, bool) {
	domain = strings.TrimSuffix(strings.ToLower(domain), ".")
	for _, d := range c.AccessDomains() {
		if d.Domain == domain {
			return d, true
		}
	}
	return AccessDomain{}, false
}

// SignInAlsoAt are the webmail addresses a domain's people may sign in at
// besides the one SignInAt names; none when the domain has no lists.
func (c *Config) SignInAlsoAt(domain string) []string {
	d, _ := c.AccessDomain(domain)
	return d.SignInAt
}

// AddRulesFor are the rules that decide what someone signed in with address
// may add: their domain's add list when it has one, else nil for the rules.
func (c *Config) AddRulesFor(address string) AccessRules {
	addr, err := NormalizeAddress(address)
	if err != nil {
		// Not an address (an older IMAP username): no domain to have lists.
		return nil
	}
	_, domain, _ := strings.Cut(addr, "@")
	d, _ := c.AccessDomain(domain)
	return d.Add
}
