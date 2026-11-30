package provider

import (
	"slices"
	"sync/atomic"
)

// Set is the configured providers by name, swapped whole when an
// administrator changes them, so sign-ins and token renewals pick up the new
// registration without a restart. Safe for concurrent use.
type Set struct {
	current atomic.Pointer[map[string]*Provider]
}

// NewSet holds providers, keyed by name.
func NewSet(providers map[string]*Provider) *Set {
	s := &Set{}
	s.Swap(providers)
	return s
}

// Get returns the named provider, nil when it isn't configured.
func (s *Set) Get(name string) *Provider {
	if s == nil {
		return nil
	}
	return (*s.current.Load())[name]
}

// Names returns the configured providers' names, Google first.
func (s *Set) Names() []string {
	out := []string{}
	if s == nil {
		return out
	}
	for _, name := range []string{Google, Microsoft} {
		if (*s.current.Load())[name] != nil {
			out = append(out, name)
		}
	}
	return out
}

// Empty reports whether no provider is configured.
func (s *Set) Empty() bool { return len(s.Names()) == 0 }

// Swap replaces the providers at once.
func (s *Set) Swap(providers map[string]*Provider) {
	copied := make(map[string]*Provider, len(providers))
	for name, p := range providers {
		if p != nil && slices.Contains([]string{Google, Microsoft}, name) {
			copied[name] = p
		}
	}
	s.current.Store(&copied)
}
