// Package access decides, for every address, whether it may sign in to the
// webmail and whether it may be added as another account, by one set of
// rules: the access setting, or the sign-in and add-account lists and the
// outside services' rules read into it. The most specific rule covering an
// address decides each use; between rules equally specific, the one refusing
// it does. The blocklist comes before all of it: what it covers may do
// neither.
package access

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/external"
	"github.com/eigenpost/webmail/backend/internal/provider"
)

// Use is what an address is to be used for.
type Use int

const (
	// SignIn is signing in to the webmail.
	SignIn Use = iota
	// Add is adding the address as another account.
	Add
)

func (u Use) String() string {
	if u == SignIn {
		return "sign-in"
	}
	return "add"
}

// Decision is what the rules say about one use of one address.
type Decision struct {
	Allowed bool
	// Index is the deciding rule's position in the rules, -1 when none
	// decided (only when a failed lookup let someone already signed in
	// stay).
	Index int
	// Rule is the deciding rule.
	Rule config.AccessRule
	// Service is the outside service whose rule decided, "" when another
	// rule did.
	Service string
	// LookupFailed says a lookup that could have decided failed: an MX
	// lookup, the address then counting as no service's, or the reading of
	// the bundled server's domains (BundledUnknown).
	LookupFailed bool
	// BundledUnknown says the decision rests on the bundled server's
	// domains, not read yet: the own-domains rule may or may not cover the
	// address. Such a decision refuses, Allowed false, until they are read.
	BundledUnknown bool
	// Blocked is the blocklist entry that refused the address, -1 when
	// none did.
	Blocked int
	// BlockedAt is the domain whose own blocklist refused the address, ""
	// for the access blocklist.
	BlockedAt string
}

// Evaluator applies the rules in force.
type Evaluator struct {
	// Config holds the rules in force and the servers entries, whose
	// domains are never an outside service's. Nil allows everyone.
	Config *config.Config
	// Resolver looks up MX hosts, to recognise Google's and Microsoft's
	// accounts on domains of their own; nil recognises by domains alone.
	Resolver provider.MXResolver
	// Bundled reports whether the bundled server serves a domain; nil
	// without one.
	Bundled func(domain string) bool
	// BundledKnown reports whether the bundled server's domains have been
	// read; until then Bundled's "no" means "not known". Nil counts as read.
	BundledKnown func() bool

	// rules, when set, replaces the rules in force, to try rules before
	// they are kept; domains, when set, replaces the domains' lists.
	rules        config.AccessRules
	tried        bool
	domains      []config.AccessDomain
	triedDomains bool
	blocklist    config.AccessRules
	triedBlock   bool
}

// WithRules is e deciding by rules instead of the rules in force.
func (e Evaluator) WithRules(rules config.AccessRules) Evaluator {
	e.rules, e.tried = rules, true
	return e
}

// WithBlocklist is e refusing by blocklist instead of the blocklist in
// force.
func (e Evaluator) WithBlocklist(blocklist config.AccessRules) Evaluator {
	e.blocklist, e.triedBlock = blocklist, true
	return e
}

func (e Evaluator) currentBlocklist() config.AccessRules {
	if e.triedBlock {
		return e.blocklist
	}
	return e.Config.AccessBlocklist()
}

// block is the blocklist's say on address: the entry covering it (-1 for
// none) and, for a service entry, the service. service is as for Decide. A
// service is recognised as the rules recognise it, by MX only for Google and
// Microsoft entries and only when no pattern entry covers the address; a
// failed lookup counts as no service.
func (e Evaluator) block(ctx context.Context, address, service string) (index int, by string, failed bool) {
	return e.blockBy(ctx, e.currentBlocklist(), address, service)
}

// domainBlocklist is the own blocklist of person's domain, with the domain;
// none when it has none.
func (e Evaluator) domainBlocklist(person string) (config.AccessRules, string) {
	addr, err := config.NormalizeAddress(person)
	if err != nil {
		return nil, ""
	}
	_, domain, _ := strings.Cut(addr, "@")
	domain = strings.TrimSuffix(domain, ".")
	if !e.triedDomains {
		d, _ := e.Config.AccessDomain(domain)
		return d.Blocklist, domain
	}
	for _, d := range e.domains {
		if d.Domain == domain {
			return d.Blocklist, domain
		}
	}
	return nil, domain
}

// blockBy is the say of list, a blocklist, on address, as block.
func (e Evaluator) blockBy(ctx context.Context, list config.AccessRules, address, service string) (index int, by string, failed bool) {
	if len(list) == 0 {
		return -1, "", false
	}
	addr, err := config.NormalizeAddress(address)
	if err != nil {
		// Not an address: only "*" covers it, and "*" is never blocked.
		return -1, "", false
	}
	for i, r := range list {
		if r.MatchesAddress(addr) {
			return i, "", false
		}
	}
	byMX, named := false, false
	for _, r := range list {
		switch r.Service() {
		case "":
		case external.Google, external.Microsoft:
			byMX, named = true, true
		default:
			named = true
		}
	}
	if !named {
		return -1, "", false
	}
	if service == "" {
		_, domain, _ := strings.Cut(addr, "@")
		service, failed = e.policy().Recognise(ctx, strings.TrimSuffix(domain, "."), byMX)
	}
	if i := list.ServiceRule(service); service != "" && i >= 0 {
		return i, service, false
	}
	return -1, "", failed
}

// WithDomains is e reading the domains' own lists from domains instead of
// those in force.
func (e Evaluator) WithDomains(domains []config.AccessDomain) Evaluator {
	e.domains, e.triedDomains = domains, true
	return e
}

// addRules are the rules deciding what someone signed in with adder may
// add: their domain's add list when it has one, else the rules.
func (e Evaluator) addRules(adder string) config.AccessRules {
	if list, ok := e.domainAdd(adder); ok {
		return list
	}
	return e.current()
}

// domainAdd is the add list of person's domain, false when it has none.
func (e Evaluator) domainAdd(person string) (config.AccessRules, bool) {
	if !e.triedDomains {
		list := e.Config.AddRulesFor(person)
		return list, list != nil
	}
	addr, err := config.NormalizeAddress(person)
	if err != nil {
		return nil, false
	}
	_, domain, _ := strings.Cut(addr, "@")
	domain = strings.TrimSuffix(domain, ".")
	for _, d := range e.domains {
		if d.Domain == domain && d.Add != nil {
			return d.Add, true
		}
	}
	return nil, false
}

func (e Evaluator) current() config.AccessRules {
	if e.tried {
		return e.rules
	}
	return e.Config.AccessRules()
}

func (e Evaluator) policy() external.Policy {
	return external.Policy{Config: e.Config, Resolver: e.Resolver, Bundled: e.Bundled}
}

// Decide decides use for address. service, when not "", is the outside
// service the address is known to be at (its sign-in page proved it); else
// the service is recognised by the domain, and for Google and Microsoft by
// MX, looked up only when no rule more specific covers the address and their
// rule for use differs from "*"'s. A failed lookup counts as no service.
func (e Evaluator) Decide(ctx context.Context, address string, use Use, service string) Decision {
	if d, blocked := e.blocked(ctx, address, service); blocked {
		return d
	}
	// Signing in, the address is the person: their domain's own blocklist
	// comes next.
	if use == SignIn {
		if d, blocked := e.blockedAt(ctx, address, address, service); blocked {
			return d
		}
	}
	return e.decideBy(ctx, e.current(), address, use, service)
}

// blockedAt is the refusal when the own blocklist of person's domain covers
// address.
func (e Evaluator) blockedAt(ctx context.Context, person, address, service string) (Decision, bool) {
	list, domain := e.domainBlocklist(person)
	i, by, _ := e.blockBy(ctx, list, address, service)
	if i < 0 {
		return Decision{}, false
	}
	return Decision{Allowed: false, Index: -1, Rule: list[i], Service: by, Blocked: i, BlockedAt: domain}, true
}

// blocked is the refusal when the blocklist covers address; a failed lookup
// is said in the decision the rules then make.
func (e Evaluator) blocked(ctx context.Context, address, service string) (Decision, bool) {
	i, by, _ := e.block(ctx, address, service)
	if i < 0 {
		return Decision{}, false
	}
	return Decision{Allowed: false, Index: -1, Rule: e.currentBlocklist()[i], Service: by, Blocked: i}, true
}

// decideBy is Decide by rules: the rules in force, or a domain's add list.
// While the bundled server's domains aren't read, rules naming them are
// tried both ways: the bundled server serving the address and not. When the
// two disagree nobody can tell yet, and the decision says so.
func (e Evaluator) decideBy(ctx context.Context, rules config.AccessRules, address string, use Use, service string) Decision {
	d := e.decideKnown(ctx, rules, address, use, service)
	if !e.bundledUnknown() || !slices.ContainsFunc(rules, config.AccessRule.IsOwn) {
		return d
	}
	served := e
	served.Bundled = func(string) bool { return true }
	if served.decideKnown(ctx, rules, address, use, service).Allowed == d.Allowed {
		return d
	}
	// Never let someone in on a guess: refuse, but as a lookup that failed,
	// so nobody signed in is signed out and a sign-in isn't told its
	// password is wrong.
	d.Allowed, d.LookupFailed, d.BundledUnknown = false, true, true
	return d
}

// bundledUnknown reports whether a bundled server serves domains not read
// yet.
func (e Evaluator) bundledUnknown() bool {
	return e.Bundled != nil && e.BundledKnown != nil && !e.BundledKnown()
}

// decideKnown is decideBy taking Bundled's answers as they are.
func (e Evaluator) decideKnown(ctx context.Context, rules config.AccessRules, address string, use Use, service string) Decision {
	all := rules.All()
	if all < 0 {
		// No rules at all: nothing refuses.
		return Decision{Allowed: true, Index: -1, Blocked: -1}
	}
	decided := func(i int) Decision {
		return Decision{Allowed: rules[i].Allows(use == SignIn), Index: i, Rule: rules[i], Blocked: -1}
	}
	addr, err := config.NormalizeAddress(address)
	if err != nil {
		// A value that is not an address is covered by "*" alone.
		return decided(all)
	}
	_, domain, _ := strings.Cut(addr, "@")
	domain = strings.TrimSuffix(domain, ".")
	best, level := -1, 0
	for i, r := range rules {
		l := r.Level()
		if l > 4 || !e.covers(r, addr, domain) {
			continue
		}
		switch {
		case best < 0 || l < level:
			best, level = i, l
		case l == level && rules[best].Allows(use == SignIn) && !r.Allows(use == SignIn):
			// Equally specific: the refusal wins.
			best = i
		}
	}
	if best >= 0 {
		return decided(best)
	}
	failed := false
	if service == "" {
		star := rules[all].Allows(use == SignIn)
		byMX := false
		for _, name := range []string{external.Google, external.Microsoft} {
			if i := rules.ServiceRule(name); i >= 0 && rules[i].Allows(use == SignIn) != star {
				byMX = true
			}
		}
		service, failed = e.policy().Recognise(ctx, domain, byMX)
	}
	if i := rules.ServiceRule(service); service != "" && i >= 0 {
		d := decided(i)
		d.Service = service
		return d
	}
	d := decided(all)
	d.LookupFailed = failed
	return d
}

// covers reports whether a rule of levels 1 to 4 covers addr.
func (e Evaluator) covers(r config.AccessRule, addr, domain string) bool {
	if r.IsOwn() {
		return e.Bundled != nil && e.Bundled(domain)
	}
	return r.MatchesAddress(addr)
}

// SignIn reports whether address may sign in. service is the outside
// service the address was proven at, "" when not known.
func (e Evaluator) SignIn(ctx context.Context, address, service string) bool {
	return e.Decide(ctx, address, SignIn, service).Allowed
}

// SignInUndecided reports whether SignIn refuses address only because the
// bundled server's domains aren't read yet: the answer may change once they
// are.
func (e Evaluator) SignInUndecided(ctx context.Context, address, service string) bool {
	return e.Decide(ctx, address, SignIn, service).BundledUnknown
}

// StillSignedIn reports whether someone already signed in with address may
// stay: as SignIn, but a failed lookup never signs anyone out.
func (e Evaluator) StillSignedIn(ctx context.Context, address string) bool {
	own, _ := e.domainBlocklist(address)
	for _, list := range []config.AccessRules{e.currentBlocklist(), own} {
		if i, _, failed := e.blockBy(ctx, list, address, ""); i >= 0 {
			return false
		} else if failed {
			// The lookup that could have blocked them failed: they stay.
			return true
		}
	}
	d := e.Decide(ctx, address, SignIn, "")
	return d.Allowed || d.LookupFailed
}

// MayAdd reports whether mailbox may be added as another account by
// someone signed in with adder: their domain's add list decides when it has
// one, else the rules. When it may not and an outside service's entry
// decided, refusedBy names it. service is as for SignIn.
func (e Evaluator) MayAdd(ctx context.Context, adder, mailbox, service string) (ok bool, refusedBy string) {
	// The blocklist comes before a domain's own list too.
	if d, blocked := e.blocked(ctx, mailbox, service); blocked {
		return false, d.Service
	}
	if d, blocked := e.blockedAt(ctx, adder, mailbox, service); blocked {
		return false, d.Service
	}
	d := e.decideBy(ctx, e.addRules(adder), mailbox, Add, service)
	if d.Allowed {
		return true, ""
	}
	return false, d.Service
}

// providerLookups is how many MX lookups ProviderUses runs at once.
const providerLookups = 8

// sampleDomains are well-known domains of each service with a sign-in
// page, to tell whether a domain pattern with "*" covers some of them.
var sampleDomains = map[string][]string{
	external.Google:    {"gmail.com", "googlemail.com"},
	external.Microsoft: {"outlook.com", "hotmail.com", "live.com", "msn.com"},
}

// ProviderUses reports whether anyone at service could sign in, and be
// added by person, through its sign-in page. person is the address of who
// is signed in, "" for nobody: their domain's add list, when it has one,
// decides adding; the rules decide the rest.
func (e Evaluator) ProviderUses(ctx context.Context, person, service string) (signIn, add bool) {
	if e.currentBlocklist().ServiceRule(service) >= 0 {
		return false, false
	}
	signIn, add = e.providerUses(ctx, e.current(), service)
	if list, ok := e.domainAdd(person); person != "" && ok {
		_, add = e.providerUses(ctx, list, service)
	}
	if own, _ := e.domainBlocklist(person); person != "" && own.ServiceRule(service) >= 0 {
		add = false
	}
	return signIn, add
}

// providerUses is ProviderUses by rules: a use is on when the service's
// rule allows it, or a rule of levels 1 to 4 allowing it covers one of the
// service's domains, by their names or, for a domain rule without "*", by
// MX. Lookups are made only for a use the service's rule refuses; all of
// them together take at most external.MXTimeout, and a failed one counts as
// not the service.
func (e Evaluator) providerUses(ctx context.Context, rules config.AccessRules, service string) (signIn, add bool) {
	if i := rules.ServiceRule(service); i >= 0 {
		signIn, add = rules[i].SignIn, rules[i].AddAccount
	} else {
		signIn, add = true, true
	}
	var lookup []config.AccessRule
	for _, r := range rules {
		if signIn && add {
			return signIn, add
		}
		if !r.IsPattern() || r.Level() > 4 || !(r.SignIn && !signIn || r.AddAccount && !add) {
			continue
		}
		domain := r.Domain()
		switch {
		case !strings.Contains(domain, "*"):
			if external.ByDomain(domain) == service {
				signIn, add = signIn || r.SignIn, add || r.AddAccount
			} else if r.Level() == 3 {
				lookup = append(lookup, r)
			}
		default:
			for _, d := range sampleDomains[service] {
				if r.MatchesDomain(d) {
					signIn, add = signIn || r.SignIn, add || r.AddAccount
					break
				}
			}
		}
	}
	// Only the rules that could still turn a use on are asked about.
	var ask []config.AccessRule
	for _, r := range lookup {
		if r.SignIn && !signIn || r.AddAccount && !add {
			ask = append(ask, r)
		}
	}
	if len(ask) == 0 || e.Resolver == nil {
		return signIn, add
	}
	ctx, cancel := context.WithTimeout(ctx, external.MXTimeout)
	defer cancel()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, providerLookups)
	)
	p := e.policy()
	for _, r := range ask {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			// A failed lookup counts as not the service.
			name, failed := p.Recognise(ctx, r.Domain(), true)
			if failed || name != service {
				return
			}
			mu.Lock()
			signIn, add = signIn || r.SignIn, add || r.AddAccount
			mu.Unlock()
		})
	}
	wg.Wait()
	return signIn, add
}
