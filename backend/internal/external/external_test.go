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
		if !p.SignInAllowed(context.Background(), a) {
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
    yahoo: {signIn: false, addAccount: false}
`), Resolver: mx}
	if p.SignInAllowed(context.Background(), "alice@yahoo.com") {
		t.Error("yahoo signs in while off")
	}
	if got := p.AddRefused(context.Background(), "alice@ymail.com"); got != Yahoo {
		t.Errorf("adding yahoo: %q", got)
	}
	if !p.SignInAllowed(context.Background(), "alice@example.com") {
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
	if !p.SignInAllowed(context.Background(), "alice@example.com") {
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

// Each service's two switches decide on their own, and the default is both
// on.
func TestSwitches(t *testing.T) {
	p := Policy{Config: parse(t, `
externalAccounts:
  services:
    google: {signIn: false}
    microsoft: {addAccount: false}
    yahoo: {signIn: false, addAccount: false}
`)}
	for service, want := range map[string][2]bool{
		Google:    {false, true},
		Microsoft: {true, false},
		Yahoo:     {false, false},
		GMX:       {true, true},
	} {
		if got := [2]bool{p.MaySignIn(service), p.MayAdd(service)}; got != want {
			t.Errorf("%s: sign in, add = %v, want %v", service, got, want)
		}
	}
	if p.SignInAllowed(context.Background(), "alice@gmail.com") {
		t.Error("google signs in while off")
	}
	if got := p.AddRefused(context.Background(), "alice@gmail.com"); got != "" {
		t.Errorf("adding google: %q", got)
	}
	if !p.SignInAllowed(context.Background(), "alice@hotmail.co.uk") {
		t.Error("microsoft refused sign-in")
	}
	if got := p.AddRefused(context.Background(), "alice@live.nl"); got != Microsoft {
		t.Errorf("adding microsoft: %q", got)
	}
}
