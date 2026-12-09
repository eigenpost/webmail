package discovery

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// SourceBundled is the mail server installed beside Eigenpost, for a domain it
// serves.
const SourceBundled Source = "bundled"

// BundledRefresh is how often the bundled server's domains are read again,
// for domains added or removed outside Eigenpost.
const BundledRefresh = 5 * time.Minute

// bundledRetry is how soon a reading is tried again while none has
// succeeded yet: until then the bundled server's domains aren't known, so
// their people can't sign in and nobody can tell whether they may stay.
const bundledRetry = 10 * time.Second

// bundledTimeout bounds one reading of the bundled server's domains.
const bundledTimeout = 15 * time.Second

// BundledDomains lists the domains the bundled mail server serves.
type BundledDomains func(ctx context.Context) ([]string, error)

// WithBundledDomains routes every domain list names to the configuration's
// bundled server, after any `servers` entry for it. The list is read by
// Refresh and KeepBundledFresh, never while resolving an address.
func WithBundledDomains(list BundledDomains) Option {
	return func(r *Resolver) { r.bundledList = list }
}

// bundledServer returns the bundled server when it serves domain, from the
// last list read.
func (r *Resolver) bundledServer(domain string) (found, bool) {
	if r.cfg == nil || r.bundledList == nil {
		return found{}, false
	}
	b, ok := r.cfg.Bundled()
	if !ok {
		return found{}, false
	}
	r.mu.Lock()
	serves := r.bundled[domain]
	r.mu.Unlock()
	if !serves {
		return found{}, false
	}
	return found{imap: b.IMAP, smtp: b.SMTP, username: config.UsernameEmail, source: SourceBundled}, true
}

// ServesBundled reports whether the bundled server serves domain, from the
// last list read. The domain is compared without case.
func (r *Resolver) ServesBundled(domain string) bool {
	_, ok := r.bundledServer(strings.ToLower(strings.TrimSpace(domain)))
	return ok
}

// BundledKnown reports whether the bundled server's domains have been read
// at least once; true without a bundled server, there being nothing to know.
func (r *Resolver) BundledKnown() bool {
	if r.cfg == nil || r.bundledList == nil {
		return true
	}
	if _, ok := r.cfg.Bundled(); !ok {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bundledRead
}

// BundledDomainList returns, sorted, the domains the bundled server serves,
// from the last list read.
func (r *Resolver) BundledDomainList() []string {
	if r.cfg == nil || r.bundledList == nil {
		return []string{}
	}
	if _, ok := r.cfg.Bundled(); !ok {
		return []string{}
	}
	r.mu.Lock()
	out := make([]string, 0, len(r.bundled))
	for d := range r.bundled {
		out = append(out, d)
	}
	r.mu.Unlock()
	slices.Sort(out)
	return out
}

// Refresh reads the bundled server's domains now, as after a change made
// through Eigenpost. On failure the last list stays in use.
func (r *Resolver) Refresh(ctx context.Context) error {
	if r.bundledList == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, bundledTimeout)
	defer cancel()
	domains, err := r.bundledList(ctx)
	if err != nil {
		return fmt.Errorf("discovery: bundled domains: %w", err)
	}
	set := make(map[string]bool, len(domains))
	for _, d := range domains {
		if d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), "."); d != "" {
			set[d] = true
		}
	}
	r.mu.Lock()
	r.bundled = set
	r.bundledRead = true
	r.mu.Unlock()
	return nil
}

// KeepBundledFresh reads the bundled server's domains every BundledRefresh
// until ctx ends, and every bundledRetry while no reading has succeeded yet.
// A failed reading is logged and the last list stays in use.
func (r *Resolver) KeepBundledFresh(ctx context.Context) {
	if r.bundledList == nil {
		return
	}
	r.keepBundledFresh(ctx, bundledRetry, BundledRefresh)
}

// keepBundledFresh is KeepBundledFresh with its two intervals.
func (r *Resolver) keepBundledFresh(ctx context.Context, retry, refresh time.Duration) {
	timer := time.NewTimer(r.nextBundledReading(retry, refresh))
	defer timer.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := r.Refresh(ctx); err != nil && ctx.Err() == nil {
				failures++
				// The first failure in a row is worth a warning; the retries
				// after it would only repeat it.
				if failures == 1 {
					r.log.Warn("discovery: reading the bundled server's domains failed; the last list stays in use", "error", err)
				} else {
					r.log.Debug("discovery: reading the bundled server's domains failed again", "failures", failures, "error", err)
				}
			} else if err == nil {
				if failures > 0 {
					r.log.Info("discovery: the bundled server's domains are read again", "domains", len(r.BundledDomainList()))
				}
				failures = 0
			}
			timer.Reset(r.nextBundledReading(retry, refresh))
		}
	}
}

// nextBundledReading is how long until the next reading: soon while the
// domains have never been read, else the regular interval.
func (r *Resolver) nextBundledReading(retry, refresh time.Duration) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bundledRead {
		return refresh
	}
	return retry
}
