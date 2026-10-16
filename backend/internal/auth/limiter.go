package auth

import (
	"container/list"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/config"
)

// DefaultLimiterMaxKeys bounds how many keys one Limiter tracks. Past it the
// key touched longest ago is dropped, so a flood of new addresses or IPs
// costs a bounded amount of memory.
const DefaultLimiterMaxKeys = 10000

// Limiter counts failures per key in a sliding window (specs/016 R6): a key
// with Attempts failures inside the last Window is refused until the oldest
// of them leaves the window. Keys are opaque strings (an address and a
// client IP are two keys); a request is refused when any of its keys is.
//
// An attempt is counted when it starts (Acquire), not when it fails, so
// concurrent attempts can't all slip past the check before any failure is
// recorded; an attempt that turns out not to be a failure hands its count
// back (Attempt.Release). Safe for concurrent use. A Limiter built from a
// disabled config.Limit (Attempts 0) never refuses and keeps no state.
type Limiter struct {
	limit   config.Limit
	now     func() time.Time
	maxKeys int

	mu   sync.Mutex
	keys map[string]*list.Element // of *limiterKey
	// order holds every key, least recently counted first: expired keys
	// are dropped from the front, and the front is evicted at the cap.
	order *list.List
}

type limiterKey struct {
	key     string
	times   []time.Time // counted failures, oldest first; at most limit.Attempts
	touched time.Time   // when the newest failure was counted
}

// LimiterOption configures NewLimiter.
type LimiterOption func(*Limiter)

// WithLimiterClock sets the clock (tests).
func WithLimiterClock(now func() time.Time) LimiterOption {
	return func(l *Limiter) { l.now = now }
}

// WithLimiterMaxKeys sets how many keys the Limiter tracks before it evicts
// the least recently counted one. Values below 1 keep the default.
func WithLimiterMaxKeys(n int) LimiterOption {
	return func(l *Limiter) {
		if n > 0 {
			l.maxKeys = n
		}
	}
}

// NewLimiter returns a Limiter enforcing limit.
func NewLimiter(limit config.Limit, opts ...LimiterOption) *Limiter {
	l := &Limiter{
		limit:   limit,
		now:     time.Now,
		maxKeys: DefaultLimiterMaxKeys,
		keys:    make(map[string]*list.Element),
		order:   list.New(),
	}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Attempt is one counted attempt returned by Acquire.
type Attempt struct {
	l    *Limiter
	at   time.Time
	keys []string
}

// Acquire counts one attempt against every non-empty key, unless one of
// them already has Attempts failures in the window: then nothing is counted
// and retryAfter is how long until every refusing key accepts an attempt
// again (the time until its oldest counted failure leaves the window).
// The returned Attempt counts as a failure unless Released.
func (l *Limiter) Acquire(keys ...string) (a *Attempt, retryAfter time.Duration, ok bool) {
	if l == nil || !l.limit.Enabled() {
		return &Attempt{}, 0, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.dropExpired(now)
	for _, k := range keys {
		e, found := l.keys[k]
		if k == "" || !found {
			continue
		}
		lk := e.Value.(*limiterKey)
		l.prune(lk, now)
		if len(lk.times) >= l.limit.Attempts {
			if wait := lk.times[0].Add(l.limit.Window).Sub(now); wait > retryAfter {
				retryAfter = wait
			}
		}
	}
	if retryAfter > 0 {
		return nil, retryAfter, false
	}

	a = &Attempt{l: l, at: now}
	for _, k := range keys {
		if k == "" {
			continue
		}
		e, found := l.keys[k]
		if !found {
			e = l.order.PushBack(&limiterKey{key: k})
			l.keys[k] = e
		} else {
			l.order.MoveToBack(e)
		}
		lk := e.Value.(*limiterKey)
		lk.times = append(lk.times, now)
		lk.touched = now
		a.keys = append(a.keys, k)
	}
	for l.order.Len() > l.maxKeys {
		l.remove(l.order.Front())
	}
	return a, 0, true
}

// Release hands back the attempt's count: it wasn't a failure. Calling it
// again, or on a disabled limiter's Attempt, does nothing.
func (a *Attempt) Release() {
	if a == nil || a.l == nil {
		return
	}
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range a.keys {
		e, found := l.keys[k]
		if !found {
			continue
		}
		lk := e.Value.(*limiterKey)
		for i, t := range lk.times {
			if t.Equal(a.at) {
				lk.times = append(lk.times[:i], lk.times[i+1:]...)
				break
			}
		}
		if len(lk.times) == 0 {
			l.remove(e)
		}
	}
	a.keys = nil
}

// Reset forgets every failure counted for key (a successful sign-in resets
// its address).
func (l *Limiter) Reset(key string) {
	if l == nil || !l.limit.Enabled() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, found := l.keys[key]; found {
		l.remove(e)
	}
}

// Len returns how many keys are tracked (tests).
func (l *Limiter) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.order.Len()
}

// prune drops lk's failures that have left the window.
func (l *Limiter) prune(lk *limiterKey, now time.Time) {
	cutoff := now.Add(-l.limit.Window)
	i := 0
	for i < len(lk.times) && !lk.times[i].After(cutoff) {
		i++
	}
	if i > 0 {
		lk.times = append(lk.times[:0], lk.times[i:]...)
	}
}

// dropExpired removes the keys, least recently counted first, whose newest
// failure has left the window.
func (l *Limiter) dropExpired(now time.Time) {
	cutoff := now.Add(-l.limit.Window)
	for e := l.order.Front(); e != nil; e = l.order.Front() {
		if e.Value.(*limiterKey).touched.After(cutoff) {
			return
		}
		l.remove(e)
	}
}

func (l *Limiter) remove(e *list.Element) {
	delete(l.keys, e.Value.(*limiterKey).key)
	l.order.Remove(e)
}
