package config

import (
	"errors"
	"testing"
)

// Contract vectors: specs/016-client-sign-in/contracts/client-sign-in.md,
// "Matching test vectors", first table, verbatim.
func TestPatternMatchContractVectors(t *testing.T) {
	tests := []struct {
		pattern string
		address string
		match   bool
	}{
		{"example.com", "alice@example.com", true},
		{"example.com", "Alice@Example.COM ", true},
		{"example.com", "alice@mail.example.com", false},
		{"*.example.com", "alice@mail.example.com", true},
		{"*.example.com", "alice@example.com", false},
		{"*@example.com", "bob@example.com", true},
		{"sales-*@example.com", "sales-eu@example.com", true},
		{"sales-*@example.com", "sales@example.com", false},
		{"sales*@example.com", "sales@example.com", true},
		{"alice@example.org", "alice@example.org", true},
		{"alice@example.org", "alice2@example.org", false},
		{"*", "anyone@example.net", true},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+"|"+tt.address, func(t *testing.T) {
			p, err := ParsePattern(tt.pattern)
			if err != nil {
				t.Fatalf("ParsePattern(%q): %v", tt.pattern, err)
			}
			if got := p.Match(tt.address); got != tt.match {
				t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.address, got, tt.match)
			}
		})
	}
}

// Contract vectors: second table (allow/block), verbatim.
func TestAccessListContractVectors(t *testing.T) {
	tests := []struct {
		allow   []string
		block   []string
		address string
		allowed bool
	}{
		{nil, nil, "alice@example.com", true},
		{[]string{"example.com"}, []string{"bob@example.com"}, "bob@example.com", false},
		{[]string{"example.com"}, nil, "carol@example.org", false},
		{[]string{"*"}, []string{"*"}, "alice@example.com", false},
		{nil, []string{"biz.example"}, "dave@biz.example", false},
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			l := mustList(t, tt.allow, tt.block)
			if got := l.Allowed(tt.address); got != tt.allowed {
				t.Errorf("allow=%v block=%v Allowed(%q) = %v, want %v", tt.allow, tt.block, tt.address, got, tt.allowed)
			}
		})
	}
}

// The spec's US2 independent test, and the other R2 rules.
func TestAccessListRules(t *testing.T) {
	us2 := mustList(t, []string{"example.com", "*.example.net"}, []string{"bob@example.com"})
	sales := mustList(t, []string{"SALES-*@Example.com"}, nil)
	tests := []struct {
		name    string
		list    AccessList
		address string
		allowed bool
	}{
		{"allowed domain", us2, "alice@example.com", true},
		{"allowed subdomain wildcard", us2, "erin@sales.example.net", true},
		{"wildcard subdomain excludes the apex", us2, "erin@example.net", false},
		{"blocked address in allowed domain", us2, "bob@example.com", false},
		{"blocked address, case and spaces", us2, "  BOB@example.COM\t", false},
		{"outside the allow list", us2, "carol@example.org", false},
		{"pattern lower-cased at parse", sales, "sales-eu@example.com", true},
		{"star matches nothing in a middle position", mustList(t, []string{"a*b@example.com"}, nil), "ab@example.com", true},
		{"multiple stars backtrack", mustList(t, []string{"*a*b*@ex*.com"}, nil), "xaybzab@example.com", true},
		{"multiple stars no match", mustList(t, []string{"*a*b@example.com"}, nil), "ba@example.com", false},
		{"star stays within the local part", mustList(t, []string{"alice*"}, nil), "alice@example.com", false},
		{"not an address, open lists", AccessList{}, "test", true},
		{"not an address, allow list", us2, "test", false},
		{"not an address, allow star", mustList(t, []string{"*"}, nil), "test", true},
		{"not an address, block star", mustList(t, nil, []string{"*"}), "test", false},
		{"not an address, block domain", mustList(t, nil, []string{"biz.example"}), "test", true},
		{"two at signs", AccessList{}, "a@b@example.com", true},
		{"two at signs, allow list", mustList(t, []string{"*@example.com"}, nil), "a@b@example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.list.Allowed(tt.address); got != tt.allowed {
				t.Errorf("Allowed(%q) = %v, want %v", tt.address, got, tt.allowed)
			}
		})
	}
}

func TestParsePatternErrors(t *testing.T) {
	for _, p := range []string{"", "   ", "@example.com", "alice@", "a@b@example.com", "alice @example.com"} {
		if _, err := ParsePattern(p); err == nil {
			t.Errorf("ParsePattern(%q): want an error", p)
		}
	}
}

func TestNormalizeAddress(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"alice@example.com", "alice@example.com", true},
		{"  Alice@Example.COM \n", "alice@example.com", true},
		{"", "", false},
		{"   ", "", false},
		{"alice", "", false},
		{"@example.com", "", false},
		{"alice@", "", false},
		{"a@b@example.com", "", false},
		{"@", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := NormalizeAddress(tt.in)
			if tt.ok {
				if err != nil || got != tt.want {
					t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
				}
				return
			}
			if !errors.Is(err, ErrInvalidAddress) {
				t.Errorf("NormalizeAddress(%q) error = %v, want ErrInvalidAddress", tt.in, err)
			}
		})
	}
}

func mustList(t *testing.T, allow, block []string) AccessList {
	t.Helper()
	var l AccessList
	for _, s := range allow {
		p, err := ParsePattern(s)
		if err != nil {
			t.Fatalf("ParsePattern(%q): %v", s, err)
		}
		l.allow = append(l.allow, p)
	}
	for _, s := range block {
		p, err := ParsePattern(s)
		if err != nil {
			t.Fatalf("ParsePattern(%q): %v", s, err)
		}
		l.block = append(l.block, p)
	}
	return l
}
