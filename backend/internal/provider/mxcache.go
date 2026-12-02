package provider

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

// MX answers are kept as discovery keeps its results: an answer (or "no such
// domain") for an hour, any other failure for a minute, so a burst of
// sign-in pages for the same lists costs one round of lookups.
const (
	mxCacheTTL        = time.Hour
	mxCacheFailureTTL = time.Minute
	mxCacheMaxEntries = 4096
)

// MXCache is an MXResolver that remembers the answers of another. A lookup
// cut short by its caller's context is never kept. It is safe for
// concurrent use.
type MXCache struct {
	resolver MXResolver
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]mxEntry
}

type mxEntry struct {
	records []*net.MX
	err     error
	expires time.Time
}

// NewMXCache caches resolver's answers.
func NewMXCache(resolver MXResolver) *MXCache {
	return &MXCache{resolver: resolver, now: time.Now, entries: map[string]mxEntry{}}
}

// LookupMX answers from the cache, else asks the resolver and keeps its
// answer.
func (c *MXCache) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	c.mu.Lock()
	e, ok := c.entries[name]
	if ok && c.now().After(e.expires) {
		delete(c.entries, name)
		ok = false
	}
	c.mu.Unlock()
	if ok {
		return e.records, e.err
	}

	records, err := c.resolver.LookupMX(ctx, name)
	if err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return records, err
	}
	ttl := mxCacheTTL
	var dnsErr *net.DNSError
	if err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
		ttl = mxCacheFailureTTL
	}
	c.store(name, mxEntry{records: records, err: err, expires: c.now().Add(ttl)})
	return records, err
}

func (c *MXCache) store(name string, e mxEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[name]; !ok && len(c.entries) >= mxCacheMaxEntries {
		now := c.now()
		for d, old := range c.entries {
			if now.After(old.expires) {
				delete(c.entries, d)
			}
		}
		if len(c.entries) >= mxCacheMaxEntries {
			// Still full of live answers: drop one, any one.
			for d := range c.entries {
				delete(c.entries, d)
				break
			}
		}
	}
	c.entries[name] = e
}
