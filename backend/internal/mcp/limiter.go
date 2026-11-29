package mcp

import (
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// limiterBurst is how many calls a connection may make at once before
	// the per-minute rate applies.
	limiterBurst = 10
	// limiterIdle is how long a connection's limiter is kept unused. Past
	// it the bucket is full again anyway, so dropping it loses nothing.
	limiterIdle = 10 * time.Minute
	// limiterSweepEvery is how often, at most, idle limiters are dropped.
	limiterSweepEvery = time.Minute
)

// limiter holds one token bucket per connection, in memory: a guard against
// an assistant stuck in a loop, so it is per instance.
type limiter struct {
	perMinute int
	burst     int

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	lim      *rate.Limiter
	lastUsed time.Time
}

func newLimiter(perMinute int) *limiter {
	return &limiter{
		perMinute: perMinute,
		// A lower operator limit than the burst would otherwise let more
		// calls through in one go than the minute allows.
		burst:   min(limiterBurst, perMinute),
		buckets: map[string]*bucket{},
	}
}

// allow takes one call for connectionID at now. When the bucket is empty it
// returns false and how many whole seconds until a call is allowed, at
// least 1.
func (l *limiter) allow(connectionID string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)

	b, ok := l.buckets[connectionID]
	if !ok {
		b = &bucket{lim: rate.NewLimiter(rate.Limit(float64(l.perMinute)/60), l.burst)}
		l.buckets[connectionID] = b
	}
	b.lastUsed = now

	r := b.lim.ReserveN(now, 1)
	if !r.OK() {
		return false, 60
	}
	delay := r.DelayFrom(now)
	if delay <= 0 {
		return true, 0
	}
	// A refused call doesn't spend a token.
	r.CancelAt(now)
	return false, max(1, int(math.Ceil(delay.Seconds())))
}

// sweepLocked drops the buckets unused for limiterIdle.
func (l *limiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < limiterSweepEvery {
		return
	}
	l.lastSweep = now
	for id, b := range l.buckets {
		if now.Sub(b.lastUsed) >= limiterIdle {
			delete(l.buckets, id)
		}
	}
}

// size is how many connections have a bucket, for tests.
func (l *limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
