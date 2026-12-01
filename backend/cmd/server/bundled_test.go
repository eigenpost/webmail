package main

import (
	"context"
	"net/netip"
	"testing"

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/discovery"
	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
	"github.com/imapio/webmail/backend/internal/publicaddr"
)

const testBundled = `
bundled:
  imap: {host: mox, port: 1143, tls: none}
  smtp: {host: mox, port: 1587, tls: none}
  admin: "http://mox:1080/admin/"
  adminPasswordFile: mox-admin
`

// listsWith returns the access lists of the operator file yaml, with the
// bundled server serving example.org.
func listsWith(t *testing.T, yaml string) (accessLists, *discovery.Resolver) {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	resolver := discovery.New(cfg, discovery.WithBundledDomains(func(context.Context) ([]string, error) {
		return []string{"example.org"}, nil
	}))
	if err := resolver.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return newAccessLists(cfg, resolver), resolver
}

// A domain the bundled server serves signs in and can be added without
// being in the allow lists; a block entry still refuses it.
func TestAccessListsAllowBundledDomains(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, address string
		signIn, addAccount  bool
	}{
		{"bundled domain", "signin: {allow: [example.com]}\naddAccount: {allow: [example.com]}\n" + testBundled, "alice@example.org", true, true},
		{"case doesn't matter", "signin: {allow: [example.com]}\n" + testBundled, "Alice@Example.ORG", true, true},
		{"allowed domain", "signin: {allow: [example.com]}\naddAccount: {allow: [example.com]}\n" + testBundled, "alice@example.com", true, true},
		{"another domain", "signin: {allow: [example.com]}\naddAccount: {allow: [example.com]}\n" + testBundled, "alice@example.net", false, false},
		{"a subdomain isn't served", "signin: {allow: [example.com]}\naddAccount: {allow: [example.com]}\n" + testBundled, "alice@sub.example.org", false, false},
		{"mailbox blocked", "signin: {allow: [example.com], block: [bob@example.org]}\naddAccount: {allow: [example.com], block: [bob@example.org]}\n" + testBundled, "bob@example.org", false, false},
		{"another mailbox there", "signin: {allow: [example.com], block: [bob@example.org]}\n" + testBundled, "alice@example.org", true, true},
		{"domain blocked", "signin: {allow: [example.com], block: [example.org]}\naddAccount: {block: [example.org]}\n" + testBundled, "alice@example.org", false, false},
		{"no bundled block", "signin: {allow: [example.com]}\naddAccount: {allow: [example.com]}\n", "alice@example.org", false, false},
		{"not an address", "signin: {allow: [example.com]}\n" + testBundled, "alice", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lists, _ := listsWith(t, tc.yaml)
			if got := lists.SignInAllowed(tc.address); got != tc.signIn {
				t.Errorf("SignInAllowed(%q) = %v, want %v", tc.address, got, tc.signIn)
			}
			if got := lists.AddAccountAllowed(tc.address); got != tc.addAccount {
				t.Errorf("AddAccountAllowed(%q) = %v, want %v", tc.address, got, tc.addAccount)
			}
		})
	}
}

func TestInvitationDomainsOfferBundledDomains(t *testing.T) {
	lists, resolver := listsWith(t, "signin: {allow: [example.com]}\n"+testBundled)
	if got := invitationDomains(lists.cfg, resolver, lists)(); len(got) != 1 || got[0] != "example.org" {
		t.Errorf("offered %v, want the bundled example.org", got)
	}
	lists, resolver = listsWith(t, "signin: {allow: [example.com], block: [example.org]}\n"+testBundled)
	if got := invitationDomains(lists.cfg, resolver, lists)(); len(got) != 0 {
		t.Errorf("offered %v for a blocked domain", got)
	}
}

// The bundled server's listeners give the public addresses: the NAT address
// over the private one it listens on, and none for loopback.
func TestBundledPublicAddresses(t *testing.T) {
	fake := moxtest.New(t)
	fake.SetStaticConfig("Listeners:\n\tpublic:\n\t\tIPs:\n\t\t\t- 10.0.0.5\n\t\tNATIPs:\n\t\t\t- 192.0.2.10\n\tinternal:\n\t\tIPs:\n\t\t\t- 127.0.0.1\n")
	mox, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	b := &bundledServer{mox: mox}
	got := publicaddr.New(b.listening(), nil).Get(context.Background())
	if got != (publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10")}) {
		t.Errorf("addresses = %v", got)
	}
	var none *bundledServer
	if none.listening() != nil {
		t.Error("no bundled server reads listeners")
	}
}

// A brand can go to a bundled domain, a `servers` entry's domain, or a plain
// domain the sign-in allow list names; not to a wildcard, an address's domain
// or anything else.
func TestBrandable(t *testing.T) {
	lists, resolver := listsWith(t, `
signin: {allow: [example.com, "*.example.net", bob@example.edu, Example.INFO]}
servers:
  - domains: [mail.example.org]
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
`+testBundled)
	ok := brandable(lists.cfg, resolver)
	for domain, want := range map[string]bool{
		"example.org":      true, // bundled
		"mail.example.org": true, // servers entry
		"example.com":      true, // allow list
		"Example.COM.":     true,
		"example.info":     true,
		"a.example.net":    false, // only a wildcard names it
		"*.example.net":    false,
		"example.edu":      false, // only an address there
		"example.biz":      false,
		"":                 false,
	} {
		if got := ok(domain); got != want {
			t.Errorf("brandable(%q) = %v, want %v", domain, got, want)
		}
	}
}

// A servers entry, in the file or set in the admin app, sends a domain away
// from the bundled server, unless it names the bundled server itself; the
// default server doesn't.
func TestRoutedElsewhere(t *testing.T) {
	cfg, err := config.Parse([]byte(`
servers:
  - domains: [example.com]
    imap: {host: old.example.net, port: 993, tls: tls}
    smtp: {host: old.example.net, port: 465, tls: tls}
  - domains: [example.org]
    imap: {host: MOX., port: 1143, tls: none}
    smtp: {host: mox, port: 1587, tls: none}
default:
  imap: {host: any.example.net, port: 993, tls: tls}
  smtp: {host: any.example.net, port: 465, tls: tls}
` + testBundled))
	if err != nil {
		t.Fatal(err)
	}
	moved := config.Server{
		IMAP: config.Endpoint{Host: "partner.example.net", Port: 993, TLS: "tls"},
		SMTP: config.Endpoint{Host: "partner.example.net", Port: 465, TLS: "tls"},
	}
	if err := cfg.Apply(config.Overrides{MailServers: &config.MailServers{Domains: []config.DomainServer{{Domain: "example.info", Server: moved}}}}); err != nil {
		t.Fatal(err)
	}
	elsewhere := routedElsewhere(cfg)
	for domain, want := range map[string]bool{
		"example.com":  true,  // the file's entry
		"EXAMPLE.com":  true,  // without case
		"example.info": true,  // the admin app's entry
		"example.org":  false, // an entry naming the bundled server
		"example.edu":  false, // only the default
	} {
		if got := elsewhere(domain); got != want {
			t.Errorf("routedElsewhere(%q) = %v, want %v", domain, got, want)
		}
	}
}
