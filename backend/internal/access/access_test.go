package access

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// tableMX answers MX from a table, fails for the names in fail, and counts
// the questions.
type tableMX struct {
	mu      sync.Mutex
	records map[string][]*net.MX
	fail    map[string]bool
	asked   []string
}

func (f *tableMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, name)
	if f.fail[name] {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if r, ok := f.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *tableMX) questions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func googleMX(domains ...string) *tableMX {
	mx := &tableMX{records: map[string][]*net.MX{}, fail: map[string]bool{}}
	for _, d := range domains {
		mx.records[d] = []*net.MX{{Host: "aspmx.l.google.com.", Pref: 1}}
	}
	mx.records["example.edu"] = []*net.MX{{Host: "mx.example.edu.", Pref: 1}}
	return mx
}

func parse(t *testing.T, yaml string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func rules(t *testing.T, bundled bool, in ...config.AccessRuleInput) config.AccessRules {
	t.Helper()
	out, err := config.NewAccessRules(in, bundled)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func rule(match string, signIn, add bool) config.AccessRuleInput {
	return config.AccessRuleInput{Match: match, SignIn: signIn, AddAccount: add}
}

func servesExampleOrg(domain string) bool { return domain == "example.org" }

// vectorRules are the contract's: own (serves example.org) both,
// service:google add only, example.net both, bob@example.org off, * off.
func vectorRules(t *testing.T, extra ...config.AccessRuleInput) config.AccessRules {
	return rules(t, true, append([]config.AccessRuleInput{
		rule("own", true, true),
		rule("service:google", false, true),
		rule("example.net", true, true),
		rule("bob@example.org", false, false),
		rule("*", false, false),
	}, extra...)...)
}

// The contract's vectors: who signs in and adds, and which rule decides.
// The decider is checked for adding, where Google's rule differs from "*" so
// MX is asked; signing in, the two agree and no lookup is needed.
func TestVectors(t *testing.T) {
	e := Evaluator{Resolver: googleMX("example.com"), Bundled: servesExampleOrg}.WithRules(vectorRules(t))
	for _, tc := range []struct {
		address     string
		signIn, add bool
		decidedBy   string
	}{
		{"alice@example.org", true, true, "own"},
		{"Alice@Example.ORG", true, true, "own"},
		{"bob@example.org", false, false, "bob@example.org"},
		{"alice@sub.example.org", false, false, "*"},
		{"alice@example.net", true, true, "example.net"},
		{"alice@gmail.com", false, true, "service:google"},
		{"alice@example.com", false, true, "service:google"},
		{"alice@example.edu", false, false, "*"},
		{"alice", false, false, "*"},
	} {
		ctx := context.Background()
		signIn := e.Decide(ctx, tc.address, SignIn, "")
		add := e.Decide(ctx, tc.address, Add, "")
		if signIn.Allowed != tc.signIn || add.Allowed != tc.add || add.Rule.Match != tc.decidedBy {
			t.Errorf("%s: sign in %v, add %v by %q; want %v, %v by %q",
				tc.address, signIn.Allowed, add.Allowed, add.Rule.Match, tc.signIn, tc.add, tc.decidedBy)
		}
		if add.Index < 0 || e.rules[add.Index].Match != add.Rule.Match {
			t.Errorf("%s: index %d doesn't point at %q", tc.address, add.Index, add.Rule.Match)
		}
	}
}

// The two cases under the vectors: a domain rule beats the service, and a
// domain rule refusing beside own wins the tie.
func TestVectorsAddedRules(t *testing.T) {
	ctx := context.Background()
	e := Evaluator{Resolver: googleMX("example.com"), Bundled: servesExampleOrg}.WithRules(vectorRules(t, rule("example.com", true, true)))
	for _, use := range []Use{SignIn, Add} {
		if d := e.Decide(ctx, "alice@example.com", use, ""); !d.Allowed || d.Rule.Match != "example.com" {
			t.Errorf("example.com rule, %s: %v by %q", use, d.Allowed, d.Rule.Match)
		}
	}
	e = e.WithRules(vectorRules(t, rule("example.org", false, false)))
	for _, use := range []Use{SignIn, Add} {
		if d := e.Decide(ctx, "alice@example.org", use, ""); d.Allowed || d.Rule.Match != "example.org" {
			t.Errorf("example.org off beside own, %s: %v by %q", use, d.Allowed, d.Rule.Match)
		}
	}
}

// The levels in order: an address beats an address with "*", which beats a
// domain, which beats a domain with "*".
func TestSpecificity(t *testing.T) {
	ctx := context.Background()
	e := Evaluator{}.WithRules(rules(t, false,
		rule("*.example.org", true, true),
		rule("sub.example.org", false, false),
		rule("a*@sub.example.org", true, true),
		rule("alice@sub.example.org", false, false),
		rule("*", false, false),
	))
	for address, want := range map[string]string{
		"carol@mail.example.org": "*.example.org",
		"carol@sub.example.org":  "sub.example.org",
		"anna@sub.example.org":   "a*@sub.example.org",
		"alice@sub.example.org":  "alice@sub.example.org",
		"carol@example.net":      "*",
	} {
		if d := e.Decide(ctx, address, SignIn, ""); d.Rule.Match != want {
			t.Errorf("%s: decided by %q, want %q", address, d.Rule.Match, want)
		}
	}
	// "*@example.net" is the domain example.net: equally specific, the
	// refusal wins.
	e = e.WithRules(rules(t, false, rule("*@example.net", true, true), rule("example.net", false, true)))
	if d := e.Decide(ctx, "alice@example.net", SignIn, ""); d.Allowed || d.Rule.Match != "example.net" {
		t.Errorf("*@example.net beside example.net: %v by %q", d.Allowed, d.Rule.Match)
	}
	if d := e.Decide(ctx, "alice@example.net", Add, ""); !d.Allowed {
		t.Errorf("adding: refused by %q", d.Rule.Match)
	}
}

// MX is asked only when no rule more specific covers the address and
// Google's or Microsoft's rule for the use differs from "*"'s.
func TestLookupsOnlyWhenTheyCouldDecide(t *testing.T) {
	ctx := context.Background()
	mx := googleMX("example.com")
	e := Evaluator{Config: parse(t, ""), Resolver: mx}
	for _, a := range []string{"alice@example.com", "alice@gmail.com", "alice@yahoo.com"} {
		if !e.SignIn(ctx, a, "") {
			t.Errorf("%s refused with the defaults", a)
		}
		if ok, _ := e.MayAdd(ctx, "", a, ""); !ok {
			t.Errorf("%s refused adding with the defaults", a)
		}
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("the defaults asked DNS: %v", q)
	}

	// Yahoo off asks nothing either; Google off for adding asks, once, when
	// adding.
	e.Config = parse(t, `
externalAccounts:
  services:
    yahoo: {signIn: false, addAccount: false}
    google: {addAccount: false}
`)
	if e.SignIn(ctx, "alice@yahoo.com", "") {
		t.Error("yahoo signs in while off")
	}
	if !e.SignIn(ctx, "alice@example.com", "") {
		t.Error("a Google domain of its own refused sign-in")
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS for a sign-in Google's rule allows: %v", q)
	}
	if ok, by := e.MayAdd(ctx, "", "alice@example.com", ""); ok || by != "google" {
		t.Errorf("adding a Google domain: %v by %q", ok, by)
	}
	if q := mx.questions(); !slices.Equal(q, []string{"example.com"}) {
		t.Errorf("questions %v", q)
	}

	// A rule covering the address decides before any lookup.
	mx.asked = nil
	e = e.WithRules(rules(t, false, rule("service:google", false, false), rule("example.com", true, true)))
	if !e.SignIn(ctx, "alice@example.com", "") {
		t.Error("the domain rule didn't decide")
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS though a domain rule covers the address: %v", q)
	}
}

// A failed lookup counts as not the service at sign-in and adding, and
// never signs out someone already signed in.
func TestFailedLookup(t *testing.T) {
	ctx := context.Background()
	mx := googleMX()
	mx.fail["example.com"] = true
	e := Evaluator{Resolver: mx}.WithRules(rules(t, false, rule("service:google", true, true), rule("*", false, false)))
	if e.SignIn(ctx, "alice@example.com", "") {
		t.Error("signed in on a failed lookup")
	}
	if ok, by := e.MayAdd(ctx, "", "alice@example.com", ""); ok || by != "" {
		t.Errorf("adding on a failed lookup: %v by %q", ok, by)
	}
	if !e.StillSignedIn(ctx, "alice@example.com") {
		t.Error("a failed lookup signed someone out")
	}
	if e.StillSignedIn(ctx, "alice@example.edu") {
		t.Error("an address the rules refuse stayed signed in")
	}
}

// An address proven at a service's sign-in page is that service's, MX or not.
func TestKnownService(t *testing.T) {
	ctx := context.Background()
	e := Evaluator{}.WithRules(rules(t, false, rule("service:microsoft", true, false), rule("*", false, false)))
	if !e.SignIn(ctx, "alice@example.com", "microsoft") {
		t.Error("a Microsoft address proven by its page was refused")
	}
	if ok, by := e.MayAdd(ctx, "", "alice@example.com", "microsoft"); ok || by != "microsoft" {
		t.Errorf("adding: %v by %q", ok, by)
	}
	if e.SignIn(ctx, "alice@example.com", "") {
		t.Error("without the page, the address isn't Microsoft's")
	}
}

// Older values read into rules: the lists, own and the services, and the
// decisions that come of them match the lists' vectors for the bundled
// server.
func TestOlderValues(t *testing.T) {
	bundled := `
bundled:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  admin: "http://mail.example.com:1080/admin/"
  adminPasswordFile: /dev/null
`
	type r struct {
		match       string
		signIn, add bool
	}
	for _, tc := range []struct {
		name, yaml string
		want       []r
	}{
		{"nothing set", ``, []r{{"*", true, true}}},
		{"sign-in allow and block", `
signin: {allow: ["example.com"], block: ["bob@example.com"]}
`, []r{{"service:google", false, true}, {"example.com", true, true}, {"bob@example.com", false, true}, {"*", false, true}}},
		{"both lists", `
signin: {allow: ["example.com"]}
addAccount: {allow: ["example.net"], block: ["example.com"]}
`, []r{{"example.com", true, false}, {"example.net", false, true}, {"*", false, false}}},
		{"block everyone", `
signin: {block: ["*"]}
`, []r{{"service:yahoo", false, true}, {"*", false, true}}},
		{"allow everyone", `
signin: {allow: ["*"], block: ["bob@example.com"]}
`, []r{{"bob@example.com", false, true}, {"*", true, true}}},
		{"a service", `
externalAccounts:
  services:
    google: {signIn: false}
`, []r{{"service:google", false, true}, {"*", true, true}}},
		{"bundled", bundled + `
signin: {allow: ["example.com"]}
`, []r{{"own", true, true}, {"example.com", true, true}, {"*", false, true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parse(t, tc.yaml).AccessRules()
			for _, w := range tc.want {
				i := slices.IndexFunc(got, func(x config.AccessRule) bool { return x.Match == w.match })
				if i < 0 || got[i].SignIn != w.signIn || got[i].AddAccount != w.add {
					t.Errorf("%s: got %+v, want %+v", w.match, got, w)
				}
			}
			var patterns []string
			for _, x := range got {
				if x.IsPattern() {
					patterns = append(patterns, x.Match)
				}
			}
			var wantPatterns []string
			for _, w := range tc.want {
				if w.match != "*" && w.match != "own" && !strings.HasPrefix(w.match, "service:") {
					wantPatterns = append(wantPatterns, w.match)
				}
			}
			if !slices.Equal(patterns, wantPatterns) {
				t.Errorf("patterns %v, want %v", patterns, wantPatterns)
			}
			if got[len(got)-1].Match != "*" {
				t.Errorf("* is not last: %+v", got)
			}
		})
	}

	// The lists' vectors for the bundled server, through the rules read
	// from them.
	for _, tc := range []struct {
		block   string
		bundled bool
		address string
		allowed bool
	}{
		{"", true, "alice@example.org", true},
		{"", true, "Alice@Example.ORG", true},
		{"", true, "alice@sub.example.org", false},
		{"", true, "alice@example.net", false},
		{"bob@example.org", true, "bob@example.org", false},
		{"bob@example.org", true, "alice@example.org", true},
		{"example.org", true, "alice@example.org", false},
		{"", false, "alice@example.org", false},
	} {
		yaml := "signin: {allow: [\"example.com\"]"
		if tc.block != "" {
			yaml += ", block: [\"" + tc.block + "\"]"
		}
		yaml += "}\n"
		e := Evaluator{Config: parse(t, yaml)}
		if tc.bundled {
			e = Evaluator{Config: parse(t, bundled+yaml), Bundled: servesExampleOrg}
		}
		if got := e.SignIn(context.Background(), tc.address, ""); got != tc.allowed {
			t.Errorf("block %q, bundled %v, %s: %v, want %v", tc.block, tc.bundled, tc.address, got, tc.allowed)
		}
	}
}

// Read from older values, the rules decide as the lists and the services
// did, except where a block always won or both had to allow: now the more
// specific rule decides.
func TestOlderValuesDecide(t *testing.T) {
	ctx := context.Background()
	mx := googleMX("example.com")
	for _, tc := range []struct {
		name, yaml, address string
		use                 Use
		allowed             bool
	}{
		{"an allow list keeps outside services out", `signin: {allow: ["example.org"]}`, "alice@gmail.com", SignIn, false},
		{"and lets its own domain in", `signin: {allow: ["example.org"]}`, "alice@example.org", SignIn, true},
		{"adding everything blocked", `addAccount: {block: ["*"]}`, "alice@gmail.com", Add, false},
		{"a pattern of the other list doesn't open adding", "signin: {allow: [\"example.org\"]}\naddAccount: {block: [\"*\"]}", "alice@example.org", Add, false},
		{"a service turned off", "externalAccounts: {services: {yahoo: {signIn: false}}}", "alice@yahoo.com", SignIn, false},
		{"an allowed address beside a blocked domain now passes", `signin: {allow: ["alice@example.org"], block: ["example.org"]}`, "alice@example.org", SignIn, true},
		{"its neighbour doesn't", `signin: {allow: ["alice@example.org"], block: ["example.org"]}`, "bob@example.org", SignIn, false},
		{"an allowed domain at Google with Google off now passes", "signin: {allow: [\"example.com\"]}\nexternalAccounts: {services: {google: {signIn: false}}}", "alice@example.com", SignIn, true},
	} {
		e := Evaluator{Config: parse(t, tc.yaml), Resolver: mx}
		if got := e.Decide(ctx, tc.address, tc.use, ""); got.Allowed != tc.allowed {
			t.Errorf("%s: %s %s %v by %q, want %v", tc.name, tc.address, tc.use, got.Allowed, got.Rule.Match, tc.allowed)
		}
	}
}

// A stored access alone decides, over the lists.
func TestStoredRulesDecide(t *testing.T) {
	cfg := parse(t, "signin: {allow: [\"example.com\"]}\n")
	stored := rules(t, false, rule("*", true, true))
	if err := cfg.Apply(config.Overrides{Access: &stored}); err != nil {
		t.Fatal(err)
	}
	if !(Evaluator{Config: cfg}).SignIn(context.Background(), "alice@example.org", "") {
		t.Error("the lists still decide beside a stored access")
	}
}

// A provider is offered when its rule allows the use, or a rule more
// specific allowing it covers one of its domains: by name, by a pattern with
// "*", or by MX for a domain rule without "*".
func TestProviderUses(t *testing.T) {
	ctx := context.Background()
	mx := googleMX("example.com")
	off := []config.AccessRuleInput{rule("service:google", false, false), rule("service:microsoft", false, false), rule("*", true, true)}
	for _, tc := range []struct {
		name        string
		extra       []config.AccessRuleInput
		signIn, add bool
	}{
		{"service off", nil, false, false},
		{"an address at gmail.com", []config.AccessRuleInput{rule("alice@gmail.com", true, false)}, true, false},
		{"a wildcard over gmail.com", []config.AccessRuleInput{rule("*.com", false, true)}, false, true},
		{"a domain at Google by MX", []config.AccessRuleInput{rule("example.com", true, true)}, true, true},
		{"a domain elsewhere", []config.AccessRuleInput{rule("example.edu", true, true)}, false, false},
		{"a refusing rule", []config.AccessRuleInput{rule("gmail.com", false, false)}, false, false},
	} {
		e := Evaluator{Resolver: mx}.WithRules(rules(t, false, append(slices.Clone(off), tc.extra...)...))
		if signIn, add := e.ProviderUses(ctx, "", "google"); signIn != tc.signIn || add != tc.add {
			t.Errorf("%s: %v, %v; want %v, %v", tc.name, signIn, add, tc.signIn, tc.add)
		}
	}
	mx.asked = nil
	e := Evaluator{Resolver: mx}.WithRules(rules(t, false, rule("example.com", true, true)))
	if signIn, add := e.ProviderUses(ctx, "", "google"); !signIn || !add {
		t.Errorf("google on: %v, %v", signIn, add)
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS though Google's rule allows both: %v", q)
	}
}

// The contract's blocklist vectors: the blocklist refuses both uses before
// the rules, even where a rule names the address, and a domain's own add
// list doesn't let a blocked address back in.
func TestBlocklistVectors(t *testing.T) {
	ctx := context.Background()
	block, err := config.NewAccessBlocklist([]string{"example.net", "Bob@Example.org", "service:yahoo"})
	if err != nil {
		t.Fatal(err)
	}
	e := Evaluator{Resolver: googleMX("example.com"), Bundled: servesExampleOrg}.
		WithRules(rules(t, true, rule("own", true, true), rule("alice@example.net", true, true), rule("*", true, true))).
		WithBlocklist(block)
	for _, tc := range []struct {
		address   string
		allowed   bool
		blocked   int
		refusedBy string
	}{
		{"alice@example.net", false, 0, ""},
		{"bob@example.org", false, 1, ""},
		{"alice@example.org", true, -1, ""},
		{"alice@yahoo.com", false, 2, "yahoo"},
		{"alice@example.com", true, -1, ""},
	} {
		for _, use := range []Use{SignIn, Add} {
			if d := e.Decide(ctx, tc.address, use, ""); d.Allowed != tc.allowed || d.Blocked != tc.blocked {
				t.Errorf("%s, %s: allowed %v by blocklist[%d]; want %v by [%d]", tc.address, use, d.Allowed, d.Blocked, tc.allowed, tc.blocked)
			}
		}
		ok, by := e.WithDomains([]config.AccessDomain{{Domain: "example.org", Add: rules(t, true, rule("*", false, true))}}).MayAdd(ctx, "carol@example.org", tc.address, "")
		if ok != tc.allowed || by != tc.refusedBy {
			t.Errorf("%s added by a domain with its own list: %v by %q; want %v by %q", tc.address, ok, by, tc.allowed, tc.refusedBy)
		}
		if still := e.StillSignedIn(ctx, tc.address); still != tc.allowed {
			t.Errorf("%s still signed in: %v", tc.address, still)
		}
	}
	if signIn, add := e.ProviderUses(ctx, "", "yahoo"); signIn || add {
		t.Error("a blocked service's sign-in page is still offered")
	}
}

// What the blocklist refuses to hold.
func TestBlocklistRefuses(t *testing.T) {
	for _, entries := range [][]string{{"own"}, {"*"}, {"*@*"}, {"service:nowhere"}, {"example.net", "EXAMPLE.net"}, {"not a pattern"}} {
		if _, err := config.NewAccessBlocklist(entries); err == nil {
			t.Errorf("%q: taken", entries)
		}
	}
}

// The contract's vectors for a domain's own blocklist: its people's own
// addresses can't sign in, and they can't add what it covers, before the
// rules; another domain's people are not touched.
func TestDomainBlocklistVectors(t *testing.T) {
	ctx := context.Background()
	in := []config.AccessDomainInput{{Domain: "example.org", Blocklist: []string{"bob@example.org", "example.edu"}}}
	domains, err := config.NewAccessDomains(in, rules(t, true, rule("*", true, true)), true)
	if err != nil {
		t.Fatal(err)
	}
	e := Evaluator{Bundled: servesExampleOrg}.WithRules(rules(t, true, rule("own", true, true), rule("*", true, true))).WithDomains(domains)
	if d := e.Decide(ctx, "bob@example.org", SignIn, ""); d.Allowed || d.BlockedAt != "example.org" || d.Blocked != 0 {
		t.Errorf("bob@example.org signs in: %+v", d)
	}
	if e.StillSignedIn(ctx, "bob@example.org") {
		t.Error("bob@example.org stays signed in")
	}
	if !e.SignIn(ctx, "alice@example.org", "") {
		t.Error("alice@example.org can't sign in")
	}
	if ok, _ := e.MayAdd(ctx, "alice@example.org", "carol@example.edu", ""); ok {
		t.Error("example.org's people add carol@example.edu")
	}
	if ok, _ := e.MayAdd(ctx, "bob@example.net", "carol@example.edu", ""); !ok {
		t.Error("example.org's blocklist refused example.net's people")
	}
	if _, err := config.NewAccessDomains([]config.AccessDomainInput{{Domain: "example.org", Blocklist: []string{"*"}}}, nil, true); err == nil {
		t.Error("a domain's blocklist took *")
	}
}

// Until the bundled server's domains are read, the own-domains rule may or
// may not cover an address: where that decides, sign-in is refused as
// undecided and nobody signed in is signed out. Where it can't decide, and
// once the domains are read, the rules decide as ever.
func TestBundledUnknown(t *testing.T) {
	ctx := context.Background()
	block, err := config.NewAccessBlocklist([]string{"bob@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	known := false
	read := map[string]bool{}
	e := Evaluator{Bundled: func(d string) bool { return read[d] }, BundledKnown: func() bool { return known }}.
		WithRules(rules(t, true, rule("own", true, true), rule("example.net", true, true), rule("carol@example.org", false, false), rule("*", false, false))).
		WithBlocklist(block)

	d := e.Decide(ctx, "alice@example.org", SignIn, "")
	if d.Allowed || !d.LookupFailed || !d.BundledUnknown {
		t.Errorf("own domain, unread: %+v; want refused as undecided", d)
	}
	if !e.StillSignedIn(ctx, "alice@example.org") || !e.SignInUndecided(ctx, "alice@example.org", "") {
		t.Error("own domain, unread: signed out, or refused as decided")
	}
	// Rules more specific than own, and the blocklist, still decide.
	for _, address := range []string{"bob@example.org", "carol@example.org"} {
		if e.StillSignedIn(ctx, address) || e.SignInUndecided(ctx, address, "") {
			t.Errorf("%s, unread: kept signed in or undecided", address)
		}
	}
	if d := e.Decide(ctx, "dave@example.net", SignIn, ""); !d.Allowed || d.BundledUnknown {
		t.Errorf("a domain rule, unread: %+v", d)
	}

	known, read["example.org"] = true, true
	if d := e.Decide(ctx, "alice@example.org", SignIn, ""); !d.Allowed || d.LookupFailed || d.BundledUnknown {
		t.Errorf("own domain, read: %+v", d)
	}
	if d := e.Decide(ctx, "erin@example.com", SignIn, ""); d.Allowed || d.LookupFailed || e.StillSignedIn(ctx, "erin@example.com") {
		t.Errorf("another domain, read: %+v", d)
	}
}
