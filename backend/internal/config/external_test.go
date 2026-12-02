package config

import (
	"strings"
	"testing"
)

// The file sets externalAccounts as the admin app does: each service named,
// fields left out true, the rest at the defaults.
func TestExternalAccountsFromFile(t *testing.T) {
	c, err := Parse([]byte(`
externalAccounts:
  services:
    yahoo: {signIn: false}
    google:
      addAccount: false
    icloud: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.FileSets(KeyExternalAccounts) {
		t.Error("the file's key isn't counted")
	}
	for name, want := range map[string]ExternalService{
		"google": {SignIn: true, AddAccount: false},
		"yahoo":  {SignIn: false, AddAccount: true},
		"icloud": DefaultExternalService(),
		"gmx":    DefaultExternalService(),
	} {
		if got := c.ExternalService(name); got != want {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}

	// The admin app's rule for a service wins; the file's serve the others.
	if err := c.Apply(Overrides{ExternalAccounts: ExternalAccounts{"google": DefaultExternalService()}}); err != nil {
		t.Fatal(err)
	}
	if !c.ExternalService("google").AddAccount || c.ExternalService("yahoo").SignIn {
		t.Error("the admin app's rule doesn't layer over the file's")
	}

	if c, err := Parse(nil); err != nil || c.FileSets(KeyExternalAccounts) {
		t.Errorf("an empty file sets externalAccounts: %v", err)
	}
}

// A file written in the earlier shape, {enabled, signIn: {mode, domains},
// addAccount}, is read as signIn: enabled && mode != none, addAccount:
// enabled && addAccount.
func TestExternalAccountsOldShapeFromFile(t *testing.T) {
	c, err := Parse([]byte(`
externalAccounts:
  services:
    google: {enabled: true, signIn: {mode: some, domains: [example.org]}, addAccount: false}
    microsoft: {enabled: true, signIn: {mode: none, domains: []}}
    yahoo: {enabled: false, signIn: {mode: all}, addAccount: true}
    icloud: {enabled: true}
    fastmail:
      signIn: {mode: all}
`))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]ExternalService{
		"google":    {SignIn: true, AddAccount: false},
		"microsoft": {SignIn: false, AddAccount: true},
		"yahoo":     {SignIn: false, AddAccount: false},
		"icloud":    {SignIn: true, AddAccount: true},
		"fastmail":  {SignIn: true, AddAccount: true},
	} {
		if got := c.ExternalService(name); got != want {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
}

// A rule the file can't take names the key path and the line.
func TestExternalAccountsFileRefused(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"externalAccounts:\n  services:\n    hotmail: {signIn: false}\n", "externalAccounts.services.hotmail"},
		{"externalAccounts:\n  services:\n    google:\n      signIn: often\n", "externalAccounts.services.google.signIn (line 4)"},
		{"externalAccounts:\n  services:\n    google:\n      addAccount: [true]\n", "externalAccounts.services.google.addAccount (line 4)"},
		{"externalAccounts:\n  services:\n    google:\n      enabled: yes please\n", "externalAccounts.services.google.enabled (line 4)"},
		{"externalAccounts:\n  services:\n    google:\n      signIn: {mode: often}\n", "externalAccounts.services.google.signIn.mode (line 4)"},
		{"externalAccounts:\n  services:\n    google:\n      enabled: true\n      signIn: true\n", "externalAccounts.services.google.signIn (line 5)"},
		{"externalAccounts:\n  services:\n    google:\n      signIn: {mode: all, where: here}\n", "externalAccounts.services.google.signIn (line 4)"},
		{"externalAccounts:\n  services:\n    google: {enable: false}\n", "field enable not found"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.yaml, err, tc.want)
		}
	}
}
