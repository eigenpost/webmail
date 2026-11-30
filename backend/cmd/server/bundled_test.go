package main

import (
	"context"
	"testing"

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/discovery"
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
