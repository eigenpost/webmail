package external

import (
	"context"
	"net"
	"slices"
	"sync"
	"testing"

	"github.com/imapio/webmail/backend/internal/config"
)

// countingMX answers MX from a table and counts the questions.
type countingMX struct {
	mu      sync.Mutex
	records map[string][]*net.MX
	asked   []string
}

func (f *countingMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, name)
	if r, ok := f.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *countingMX) questions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func parse(t *testing.T, yaml string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Every service is one config knows by name, and the other way round.
func TestServicesMatchConfig(t *testing.T) {
	names := []string{Google, Microsoft}
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	want := slices.Sorted(slices.Values(config.ExternalServices))
	if !slices.Equal(names, want) {
		t.Errorf("services %v, config lists %v", names, want)
	}
}

// The contract's vectors: which service an address belongs to.
func TestServiceVectors(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{}}
	// A rule refusing Google and Microsoft everywhere, so MX is asked for
	// the addresses no domain names.
	p := Policy{Config: parse(t, ""), Resolver: mx}
	refuseAll := func(string) bool { return true }
	for _, tc := range []struct {
		addresses []string
		want      string
	}{
		{[]string{"alice@gmail.com", "alice@Gmail.COM"}, Google},
		{[]string{"alice@hotmail.co.uk", "alice@live.nl"}, Microsoft},
		{[]string{"alice@yahoo.com", "alice@yahoo.fr", "alice@yahoo.co.jp", "alice@yahoo.com.br", "alice@ymail.com"}, Yahoo},
		{[]string{"alice@icloud.com", "alice@me.com", "alice@mac.com"}, ICloud},
		{[]string{"alice@fastmail.fm"}, Fastmail},
		{[]string{"alice@zohomail.eu"}, Zoho},
		{[]string{"alice@aim.com"}, AOL},
		{[]string{"alice@gmx.de"}, GMX},
		{[]string{"alice@yahoo.example.com", "alice@notgmail.com", "alice@example.com", "not-an-address"}, ""},
	} {
		for _, a := range tc.addresses {
			if got := p.Service(context.Background(), a, refuseAll); got != tc.want {
				t.Errorf("%s: %q, want %q", a, got, tc.want)
			}
		}
	}
}

// Google and Microsoft are recognised by MX too; the others never are. A
// domain the operator routes, or the bundled server serves, is no service.
func TestServiceByMX(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{
		"example.com": {{Host: "aspmx.l.google.com.", Pref: 1}},
		"example.org": {{Host: "example-org.mail.protection.outlook.com.", Pref: 0}},
		"example.net": {{Host: "mx.example.net.", Pref: 0}},
	}}
	cfg := parse(t, `
servers:
  - domains: ["routed.example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
default:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
`)
	mx.records["routed.example.com"] = mx.records["example.com"]
	mx.records["bundled.example.com"] = mx.records["example.com"]
	p := Policy{Config: cfg, Resolver: mx, Bundled: func(d string) bool { return d == "bundled.example.com" }}
	refuseAll := func(string) bool { return true }
	for address, want := range map[string]string{
		"alice@example.com":         Google,
		"alice@example.org":         Microsoft,
		"alice@example.net":         "",
		"alice@routed.example.com":  "",
		"alice@bundled.example.com": "",
	} {
		if got := p.Service(context.Background(), address, refuseAll); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}

// With the default rules nothing is refused, so no MX is asked.
func TestDefaultsAskNoDNS(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{"example.com": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	p := Policy{Config: parse(t, ""), Resolver: mx}
	for _, a := range []string{"alice@example.com", "alice@gmail.com", "alice@yahoo.com"} {
		if !p.SignInAllowed(context.Background(), a, "mail.example.org") {
			t.Errorf("%s refused sign-in", a)
		}
		if got := p.AddRefused(context.Background(), a); got != "" {
			t.Errorf("%s refused adding: %s", a, got)
		}
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS: %v", q)
	}
}

// A rule that refuses only Yahoo asks no DNS either; one that refuses
// Google asks, and refuses a Google domain of its own.
func TestRulesAskDNSOnlyForGoogleOrMicrosoft(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{"example.com": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	p := Policy{Config: parse(t, `
externalAccounts:
  services:
    yahoo: {enabled: false}
`), Resolver: mx}
	if p.SignInAllowed(context.Background(), "alice@yahoo.com", "") {
		t.Error("yahoo signs in while off")
	}
	if got := p.AddRefused(context.Background(), "alice@ymail.com"); got != Yahoo {
		t.Errorf("adding yahoo: %q", got)
	}
	if !p.SignInAllowed(context.Background(), "alice@example.com", "") {
		t.Error("a Google domain of its own refused")
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS: %v", q)
	}

	p.Config = parse(t, `
externalAccounts:
  services:
    google: {addAccount: false}
`)
	if !p.SignInAllowed(context.Background(), "alice@example.com", "") {
		t.Error("google may sign in but was refused")
	}
	if q := mx.questions(); len(q) != 0 {
		t.Errorf("asked DNS for a sign-in Google's rule allows: %v", q)
	}
	if got := p.AddRefused(context.Background(), "alice@example.com"); got != Google {
		t.Errorf("adding a Google domain: %q", got)
	}
	if q := mx.questions(); !slices.Equal(q, []string{"example.com"}) {
		t.Errorf("questions = %v", q)
	}
}

// The contract's rule vectors, with example.org and example.net as the
// domains a brand can be given to.
func TestSignInRuleVectors(t *testing.T) {
	for _, tc := range []struct {
		rule string
		host string
		want bool
	}{
		{`{enabled: true, signIn: {mode: all}}`, "mail.example.org", true},
		{`{enabled: true, signIn: {mode: all}}`, "localhost", true},
		{`{enabled: true, signIn: {mode: none}}`, "mail.example.org", false},
		{`{enabled: true, signIn: {mode: some, domains: [example.net]}}`, "mail.example.org", false},
		{`{enabled: true, signIn: {mode: some, domains: [example.net]}}`, "webmail.example.net", true},
		{`{enabled: true, signIn: {mode: some, domains: [example.net]}}`, "localhost", false},
		{`{enabled: false, signIn: {mode: all}}`, "mail.example.org", false},
	} {
		c := parse(t, "signin:\n  allow: [\"example.org\", \"example.net\"]\nexternalAccounts:\n  services:\n    google: "+tc.rule+"\n")
		p := Policy{Config: c}
		if got := p.MaySignIn(Google, tc.host); got != tc.want {
			t.Errorf("%s at %s: %v, want %v", tc.rule, tc.host, got, tc.want)
		}
		// The pure rule says the same for the host's domains.
		if got := SignInAllowed(c.ExternalService(Google), c.MailDomainsForHost(tc.host, nil)); got != tc.want {
			t.Errorf("SignInAllowed %s at %s: %v, want %v", tc.rule, tc.host, got, tc.want)
		}
	}
}

// A host belongs to the domains of the servers entry whose webmail is at it,
// before any domain it sits under; a port is ignored; the bundled server's
// domains count.
func TestHostDomains(t *testing.T) {
	cfg := parse(t, `
signin:
  allow: ["example.org", "*.example.com", "bob@example.net"]
servers:
  - domains: ["example.com", "*.example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    webmail: "https://webmail.example.org"
`)
	p := Policy{Config: cfg, BundledDomains: func() []string { return []string{"example.net", "deep.example.org"} }}
	for host, want := range map[string][]string{
		"webmail.example.org":      {"example.com"},
		"webmail.example.org:8443": {"example.com"},
		"mail.example.org":         {"example.org"},
		"a.deep.example.org":       {"deep.example.org"},
		"mail.example.net":         {"example.net"},
		"mail.example.com":         {"example.com"},
		"localhost":                nil,
		"":                         nil,
	} {
		if got := p.HostDomains(host); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", host, got, want)
		}
	}
}
