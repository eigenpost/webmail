package external

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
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
	p := Policy{Config: parse(t, ""), Resolver: mx}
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
		{[]string{"alice@yahoo.example.com", "alice@notgmail.com", "alice@example.com"}, ""},
	} {
		for _, a := range tc.addresses {
			addr, err := config.NormalizeAddress(a)
			if err != nil {
				t.Fatal(err)
			}
			_, domain, _ := strings.Cut(addr, "@")
			if got, failed := p.Recognise(context.Background(), domain, true); got != tc.want || failed {
				t.Errorf("%s: %q (failed %v), want %q", a, got, failed, tc.want)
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
	for domain, want := range map[string]string{
		"example.com":         Google,
		"example.org":         Microsoft,
		"example.net":         "",
		"routed.example.com":  "",
		"bundled.example.com": "",
	} {
		if got, failed := p.Recognise(context.Background(), domain, true); got != want || failed {
			t.Errorf("%s: %q (failed %v), want %q", domain, got, failed, want)
		}
	}
	// Without byMX, no lookup is made: a Google domain of its own is none.
	before := len(mx.questions())
	if got, _ := p.Recognise(context.Background(), "example.com", false); got != "" || len(mx.questions()) != before {
		t.Errorf("without byMX: %q, questions %v", got, mx.questions())
	}
}

// failingMX fails every lookup, as DNS trouble does.
type failingMX struct{}

func (failingMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
}

// A failed lookup counts as no service, and says so; "no such domain" is no
// failure.
func TestRecogniseFailedLookup(t *testing.T) {
	p := Policy{Config: parse(t, ""), Resolver: failingMX{}}
	if got, failed := p.Recognise(context.Background(), "example.com", true); got != "" || !failed {
		t.Errorf("failing DNS: %q, failed %v", got, failed)
	}
	if got, failed := p.Recognise(context.Background(), "gmail.com", true); got != Google || failed {
		t.Errorf("gmail.com needs no lookup: %q, failed %v", got, failed)
	}
}
