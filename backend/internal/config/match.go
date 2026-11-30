package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ErrInvalidAddress reports an address that is not exactly one "@" between a
// non-empty local part and a non-empty domain.
var ErrInvalidAddress = errors.New("config: not an email address")

// NormalizeAddress trims and lower-cases an address and checks it has exactly
// one "@" with a non-empty local part and domain. It returns ErrInvalidAddress otherwise.
func NormalizeAddress(address string) (string, error) {
	a := strings.ToLower(strings.TrimSpace(address))
	local, domain, ok := strings.Cut(a, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
		return "", ErrInvalidAddress
	}
	return a, nil
}

// Pattern is one access-list entry: a domain or local@domain,
// where "*" matches any run of characters (including none) within the part it
// is in. A bare domain stands for "*@domain", so "*" alone matches every
// address.
type Pattern struct {
	text   string
	local  string
	domain string
}

// ParsePattern validates and lower-cases an access-list entry.
func ParsePattern(s string) (Pattern, error) {
	p := strings.ToLower(strings.TrimSpace(s))
	if p == "" {
		return Pattern{}, errors.New("empty entry")
	}
	if strings.IndexFunc(p, unicode.IsSpace) >= 0 {
		return Pattern{}, fmt.Errorf("%q contains whitespace", s)
	}
	local, domain, hasAt := strings.Cut(p, "@")
	if !hasAt {
		return Pattern{text: p, local: "*", domain: p}, nil
	}
	if local == "" || domain == "" || strings.Contains(domain, "@") {
		return Pattern{}, fmt.Errorf("%q is not a domain or local@domain", s)
	}
	return Pattern{text: p, local: local, domain: domain}, nil
}

// String returns the entry as written, lower-cased.
func (p Pattern) String() string { return p.text }

// Match reports whether the address matches. The address is normalised
// first; anything that is not an address matches only a pattern that matches
// everything ("*", "*@*").
func (p Pattern) Match(address string) bool {
	a, err := NormalizeAddress(address)
	if err != nil {
		return p.matchesAll()
	}
	local, domain, _ := strings.Cut(a, "@")
	return glob(p.local, local) && glob(p.domain, domain)
}

// matchDomain matches the domain part alone (servers entries).
func (p Pattern) matchDomain(domain string) bool {
	return glob(p.domain, domain)
}

func (p Pattern) matchesAll() bool {
	return strings.Trim(p.local, "*") == "" && strings.Trim(p.domain, "*") == ""
}

// glob matches s against pattern, where '*' matches any run of bytes
// (including none) and every other byte matches itself.
func glob(pattern, s string) bool {
	px, sx := 0, 0
	star, mark := -1, 0
	for sx < len(s) {
		switch {
		case px < len(pattern) && pattern[px] == '*':
			star, mark = px, sx
			px++
		case px < len(pattern) && pattern[px] == s[sx]:
			px++
			sx++
		case star >= 0:
			mark++
			px, sx = star+1, mark
		default:
			return false
		}
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}

// AccessList is an allow list and a block list: the block list
// wins, and an empty allow list allows every address not blocked.
type AccessList struct {
	allow []Pattern
	block []Pattern
}

// Allowed reports whether the address may pass. The address is normalised
// first; a value that is not an address (a legacy IMAP username) passes
// only when the allow list is empty or matches everything, and no block entry
// matches everything.
func (l AccessList) Allowed(address string) bool {
	for _, p := range l.block {
		if p.Match(address) {
			return false
		}
	}
	if len(l.allow) == 0 {
		return true
	}
	for _, p := range l.allow {
		if p.Match(address) {
			return true
		}
	}
	return false
}

// Blocked reports whether a block entry refuses the address, whatever the
// allow list says.
func (l AccessList) Blocked(address string) bool {
	for _, p := range l.block {
		if p.Match(address) {
			return true
		}
	}
	return false
}

// domainBlocked reports whether a block entry shuts out the whole domain.
func (l AccessList) domainBlocked(domain string) bool {
	for _, p := range l.block {
		if strings.Trim(p.local, "*") == "" && p.matchDomain(domain) {
			return true
		}
	}
	return false
}

// domainAllowed reports whether some address in the domain may pass: no
// block entry shuts out the whole domain, and the allow list is empty or
// has an entry in it. An entry naming one mailbox shuts out only that one.
func (l AccessList) domainAllowed(domain string) bool {
	for _, p := range l.block {
		if strings.Trim(p.local, "*") == "" && p.matchDomain(domain) {
			return false
		}
	}
	if len(l.allow) == 0 {
		return true
	}
	for _, p := range l.allow {
		if p.matchDomain(domain) {
			return true
		}
	}
	return false
}

// Allow returns the allow entries, lower-cased.
func (l AccessList) Allow() []string { return patternStrings(l.allow) }

// Block returns the block entries, lower-cased.
func (l AccessList) Block() []string { return patternStrings(l.block) }

func patternStrings(ps []Pattern) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.text
	}
	return out
}
