package access

import (
	"context"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// domainVectors are the contract's for a domain's lists: own (serves
// example.org and example.net) both, Google and Yahoo off, "*" off;
// example.net adds by its own list, Yahoo on and "*" off.
func domainVectors(t *testing.T) Evaluator {
	t.Helper()
	rs := rules(t, true,
		rule("own", true, true),
		rule("service:google", false, false),
		rule("service:yahoo", false, false),
		rule("*", false, false),
	)
	add := []config.AccessRuleInput{
		{Match: "service:yahoo", AddAccount: true},
		{Match: "*", AddAccount: false},
	}
	domains, err := config.NewAccessDomains([]config.AccessDomainInput{
		{Domain: "example.org", SignInAt: []string{"https://mail.example.com"}},
		{Domain: "example.net", Add: &add},
	}, rs, true)
	if err != nil {
		t.Fatal(err)
	}
	serves := func(d string) bool { return d == "example.org" || d == "example.net" }
	return Evaluator{Resolver: googleMX(), Bundled: serves}.WithRules(rs).WithDomains(domains)
}

func TestDomainAddVectors(t *testing.T) {
	e := domainVectors(t)
	ctx := context.Background()
	for _, tc := range []struct {
		adder, mailbox string
		ok             bool
		refusedBy      string
	}{
		{"bob@example.net", "alice@yahoo.com", true, ""},
		{"bob@example.net", "alice@gmail.com", false, "google"},
		{"bob@example.net", "carol@example.edu", false, ""},
		{"bob@example.net", "alice@example.org", true, ""},
		{"Bob@Example.NET", "alice@yahoo.com", true, ""},
		{"alice@example.org", "alice@yahoo.com", false, "yahoo"},
		{"alice@example.org", "carol@example.net", true, ""},
		// Someone not known by address: the rules.
		{"", "alice@yahoo.com", false, "yahoo"},
		{"bob", "alice@yahoo.com", false, "yahoo"},
	} {
		ok, by := e.MayAdd(ctx, tc.adder, tc.mailbox, "")
		if ok != tc.ok || by != tc.refusedBy {
			t.Errorf("%s adds %s: %v by %q; want %v by %q", tc.adder, tc.mailbox, ok, by, tc.ok, tc.refusedBy)
		}
	}
	// Signing in reads the rules alone, whatever a domain's add list says.
	if e.SignIn(ctx, "alice@yahoo.com", "") {
		t.Error("alice@yahoo.com signs in, though the rules say off")
	}
}

// The options follow the person's list for adding; signing in, and someone
// signed out, follow the rules.
func TestDomainProviderUses(t *testing.T) {
	rs := rules(t, false, rule("service:google", false, false), rule("*", false, false))
	add := []config.AccessRuleInput{{Match: "service:google", AddAccount: true}}
	domains, err := config.NewAccessDomains([]config.AccessDomainInput{{Domain: "example.net", Add: &add}}, rs, false)
	if err != nil {
		t.Fatal(err)
	}
	e := Evaluator{}.WithRules(rs).WithDomains(domains)
	ctx := context.Background()
	for _, tc := range []struct {
		person      string
		signIn, add bool
	}{
		{"", false, false},
		{"bob@example.net", false, true},
		{"alice@example.org", false, false},
	} {
		if signIn, add := e.ProviderUses(ctx, tc.person, "google"); signIn != tc.signIn || add != tc.add {
			t.Errorf("%q: google sign in %v, add %v; want %v, %v", tc.person, signIn, add, tc.signIn, tc.add)
		}
	}
}
