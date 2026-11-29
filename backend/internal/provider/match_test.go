package provider

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/imapio/webmail/backend/internal/config"
)

type fakeMX map[string][]*net.MX

func (f fakeMX) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if name == "broken.example.com" {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name}
	}
	records, ok := f[name]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return records, nil
}

func bothProviders(t *testing.T, extra string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(`
providers:
  google: {clientId: g, clientSecretFile: g}
  microsoft: {clientId: m, clientSecretFile: m}
` + extra))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var testMX = fakeMX{
	"example.com": {{Host: "alt1.aspmx.l.google.com.", Pref: 5}, {Host: "aspmx.l.google.com.", Pref: 1}},
	"example.org": {{Host: "example-org.mail.protection.outlook.com.", Pref: 0}},
	"example.net": {{Host: "mail.example.net.", Pref: 10}},
}

// The contract's vectors: known domains alone, then with MX.
func TestMatchVectors(t *testing.T) {
	cfg := bothProviders(t, "")
	for _, tc := range []struct {
		email, known, withMX string
	}{
		{"alice@gmail.com", Google, Google},
		{"alice@googlemail.com", Google, Google},
		{"alice@outlook.com", Microsoft, Microsoft},
		{"alice@hotmail.com", Microsoft, Microsoft},
		{"alice@hotmail.co.uk", Microsoft, Microsoft},
		{"alice@live.com", Microsoft, Microsoft},
		{"alice@live.nl", Microsoft, Microsoft},
		{"alice@msn.com", Microsoft, Microsoft},
		{"alice@example.com", "", Google},
		{"alice@example.org", "", Microsoft},
		{"alice@example.net", "", ""},
		{"alice@Gmail.COM", Google, Google},
		{"not-an-address", "", ""},
	} {
		known, err := Matcher{Config: cfg}.Match(context.Background(), tc.email)
		if err != nil || known != tc.known {
			t.Errorf("known domains: Match(%q) = %q, %v; want %q", tc.email, known, err, tc.known)
		}
		withMX, err := Matcher{Config: cfg, Resolver: testMX}.Match(context.Background(), tc.email)
		if err != nil || withMX != tc.withMX {
			t.Errorf("with MX: Match(%q) = %q, %v; want %q", tc.email, withMX, err, tc.withMX)
		}
	}
}

func TestKnownDomain(t *testing.T) {
	for domain, want := range map[string]string{
		"outlook.de": Microsoft, "hotmail.fr": Microsoft, "live.com.au": Microsoft, "outlook.co.jp": Microsoft,
		"live.example.com": "", "hotmail.company": "", "outlook.co": Microsoft, "mail.outlook.com": "",
		"gmail.co.uk": "", "msn.co.uk": "", "example.com": "",
	} {
		if got := KnownDomain(domain); got != want {
			t.Errorf("KnownDomain(%q) = %q, want %q", domain, got, want)
		}
	}
}

func TestMatchRules(t *testing.T) {
	ctx := context.Background()
	// A servers entry wins over a known domain and over MX; a default doesn't.
	withEntry := bothProviders(t, `
servers:
  - domains: [gmail.com, example.org]
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
default:
  imap: {host: mail.example.net, port: 993, tls: tls}
  smtp: {host: mail.example.net, port: 465, tls: tls}
`)
	for email, want := range map[string]string{"alice@gmail.com": "", "alice@example.org": "", "alice@example.com": Google, "alice@outlook.com": Microsoft} {
		if got, err := (Matcher{Config: withEntry, Resolver: testMX}).Match(ctx, email); err != nil || got != want {
			t.Errorf("with a servers entry: Match(%q) = %q, %v; want %q", email, got, err, want)
		}
	}

	// Only configured providers are offered.
	googleOnly, err := config.Parse([]byte("providers:\n  google: {clientId: g, clientSecretFile: g}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for email, want := range map[string]string{"alice@gmail.com": Google, "alice@outlook.com": "", "alice@example.org": ""} {
		if got, err := (Matcher{Config: googleOnly, Resolver: testMX}).Match(ctx, email); err != nil || got != want {
			t.Errorf("google only: Match(%q) = %q, %v; want %q", email, got, err, want)
		}
	}
	none, err := config.Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := (Matcher{Config: none, Resolver: testMX}).Match(ctx, "alice@gmail.com"); err != nil || got != "" {
		t.Errorf("no providers: Match = %q, %v", got, err)
	}

	// A domain without records is no match; a failed lookup is an error.
	m := Matcher{Config: bothProviders(t, ""), Resolver: testMX}
	if got, err := m.Match(ctx, "alice@nowhere.example.com"); err != nil || got != "" {
		t.Errorf("no MX: Match = %q, %v", got, err)
	}
	var dnsErr *net.DNSError
	if got, err := m.Match(ctx, "alice@broken.example.com"); got != "" || !errors.As(err, &dnsErr) {
		t.Errorf("failed lookup: Match = %q, %v; want an error", got, err)
	}
}
