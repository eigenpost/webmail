package external

import (
	"context"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"testing"
)

// yamlList is entries as a YAML flow list.
func yamlList(entries []string) string {
	quoted := make([]string, len(entries))
	for i, e := range entries {
		quoted[i] = fmt.Sprintf("%q", e)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// The contract's vectors: when the sign-in lists already rule Google out.
func TestListsRuleOutVectors(t *testing.T) {
	ownMX := []*net.MX{{Host: "mail.example.org.", Pref: 10}}
	googleMX := []*net.MX{{Host: "aspmx.l.google.com.", Pref: 1}}
	for _, tc := range []struct {
		allow, block []string
		mx           []*net.MX // example.org's; nil for none
		maySignIn    bool
	}{
		{maySignIn: true},
		{allow: []string{"example.org"}, mx: ownMX, maySignIn: false},
		{allow: []string{"example.org"}, mx: googleMX, maySignIn: true},
		{allow: []string{"example.org", "gmail.com"}, mx: ownMX, maySignIn: true},
		{allow: []string{"alice@gmail.com"}, maySignIn: true},
		{allow: []string{"*.example.org"}, maySignIn: true},
		{block: []string{"gmail.com"}, maySignIn: true},
		{block: []string{"*"}, maySignIn: false},
	} {
		name := fmt.Sprintf("allow %v block %v", tc.allow, tc.block)
		t.Run(name, func(t *testing.T) {
			mx := &countingMX{records: map[string][]*net.MX{}}
			if tc.mx != nil {
				mx.records["example.org"] = tc.mx
			}
			cfg := parse(t, fmt.Sprintf("signin:\n  allow: %s\n  block: %s\n", yamlList(tc.allow), yamlList(tc.block)))
			signIn, addAccount := Policy{Config: cfg, Resolver: mx}.ListsRuleOut(context.Background(), []string{Google, Microsoft})
			if got := !signIn[Google]; got != tc.maySignIn {
				t.Errorf("Google may sign in = %v, want %v", got, tc.maySignIn)
			}
			if addAccount[Google] || addAccount[Microsoft] {
				t.Errorf("add-account lists are empty, yet rule out %v", addAccount)
			}
			// Lookups are for the allow list's own domains only, once each.
			for _, q := range mx.questions() {
				if q != "example.org" {
					t.Errorf("asked MX for %s", q)
				}
			}
			if n := len(mx.questions()); n > 1 {
				t.Errorf("asked MX %d times", n)
			}
		})
	}
}

// The add-account lists decide addAccount alone; services other than Google
// and Microsoft go by their domains, without MX.
func TestListsRuleOutAddAccountAndOthers(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	cfg := parse(t, `
addAccount:
  allow: ["example.org", "bob@yahoo.co.jp"]
`)
	p := Policy{Config: cfg, Resolver: mx}
	signIn, addAccount := p.ListsRuleOut(context.Background(), []string{Yahoo, ICloud})
	if len(mx.questions()) != 0 {
		t.Errorf("asked MX %v without Google or Microsoft", mx.questions())
	}
	if signIn[Yahoo] || signIn[ICloud] {
		t.Errorf("signIn ruled out %v", signIn)
	}
	if addAccount[Yahoo] || !addAccount[ICloud] {
		t.Errorf("addAccount ruled out %v", addAccount)
	}

	_, addAccount = p.ListsRuleOut(context.Background(), []string{Google, Microsoft})
	if addAccount[Google] || !addAccount[Microsoft] {
		t.Errorf("addAccount ruled out %v", addAccount)
	}
}

// A domain with a servers entry is never an outside service's, whatever its
// MX says, and is not looked up.
func TestListsRuleOutServersEntry(t *testing.T) {
	mx := &countingMX{records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}}}
	cfg := parse(t, `
servers:
  - domains: ["example.org"]
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
signin:
  allow: ["example.org"]
`)
	signIn, _ := Policy{Config: cfg, Resolver: mx}.ListsRuleOut(context.Background(), []string{Google})
	if !signIn[Google] || len(mx.questions()) != 0 {
		t.Errorf("Google ruled out %v, MX asked %v", signIn[Google], mx.questions())
	}
}

// failingMX fails every lookup as a broken resolver does.
type failingMX struct{}

func (failingMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
}

// A failed lookup counts as not the service.
func TestListsRuleOutFailedLookup(t *testing.T) {
	cfg := parse(t, "signin:\n  allow: [\"example.org\", \"example.net\"]\n")
	signIn, _ := Policy{Config: cfg, Resolver: failingMX{}}.ListsRuleOut(context.Background(), []string{Google, Microsoft})
	if !signIn[Google] || !signIn[Microsoft] {
		t.Errorf("ruled out %v", signIn)
	}
	if keys := slices.Sorted(maps.Keys(signIn)); !slices.Equal(keys, []string{Google, Microsoft}) {
		t.Errorf("answered for %v", keys)
	}
}
