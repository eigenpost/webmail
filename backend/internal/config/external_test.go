package config

import (
	"reflect"
	"strings"
	"testing"
)

// The file sets externalAccounts as the admin app does: each service named,
// fields left out at their defaults, the rest at the defaults.
func TestExternalAccountsFromFile(t *testing.T) {
	c, err := Parse([]byte(`
externalAccounts:
  services:
    yahoo: {enabled: false}
    google:
      signIn: {mode: some, domains: [Example.org., example.org, example.net]}
      addAccount: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.FileSets(KeyExternalAccounts) {
		t.Error("the file's key isn't counted")
	}
	want := ExternalService{Enabled: true, SignInMode: ExternalSignInSome, SignInDomains: []string{"example.org", "example.net"}, AddAccount: false}
	if got := c.ExternalService("google"); !reflect.DeepEqual(got, want) {
		t.Errorf("google = %+v, want %+v", got, want)
	}
	if got := c.ExternalService("yahoo"); got.Enabled || got.SignInMode != ExternalSignInAll || !got.AddAccount {
		t.Errorf("yahoo = %+v", got)
	}
	if got := c.ExternalService("gmx"); !reflect.DeepEqual(got, DefaultExternalService()) {
		t.Errorf("gmx = %+v", got)
	}

	// The admin app's rule for a service wins; the file's serve the others.
	if err := c.Apply(Overrides{ExternalAccounts: ExternalAccounts{"google": DefaultExternalService()}}); err != nil {
		t.Fatal(err)
	}
	if !c.ExternalService("google").AddAccount || c.ExternalService("yahoo").Enabled {
		t.Error("the admin app's rule doesn't layer over the file's")
	}

	if c, err := Parse(nil); err != nil || c.FileSets(KeyExternalAccounts) {
		t.Errorf("an empty file sets externalAccounts: %v", err)
	}
}

// A rule the file can't take names the key path and the line.
func TestExternalAccountsFileRefused(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"externalAccounts:\n  services:\n    hotmail: {enabled: false}\n", "externalAccounts.services.hotmail"},
		{"externalAccounts:\n  services:\n    google:\n      signIn: {mode: often}\n", "externalAccounts.services.google.signIn.mode (line 4)"},
		{"externalAccounts:\n  services:\n    google:\n      signIn:\n        mode: some\n        domains:\n          - example.org\n          - \"*.example.net\"\n", "externalAccounts.services.google.signIn.domains[1] (line 8)"},
		{"externalAccounts:\n  services:\n    google: {enable: false}\n", "field enable not found"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.yaml, err, tc.want)
		}
	}
}

// The web address's domains: the servers entry whose webmail is at the
// host, else the longest domain it sits under among those a brand can be
// given to.
func TestMailDomainsForHost(t *testing.T) {
	c, err := Parse([]byte(`
signin:
  allow: ["example.org", "sub.example.org", "*.example.net", "alice@example.com"]
`))
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string][]string{
		"mail.sub.example.org": {"sub.example.org"},
		"MAIL.example.org.":    {"example.org"},
		"example.org":          {"example.org"},
		"mail.example.net":     nil,
		"mail.example.com":     nil,
		"localhost:8080":       nil,
	} {
		if got := c.MailDomainsForHost(host, nil); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", host, got, want)
		}
	}
	if got := c.MailDomainsForHost("mail.example.net", []string{"Example.NET"}); !reflect.DeepEqual(got, []string{"example.net"}) {
		t.Errorf("with a bundled domain: %v", got)
	}
}
