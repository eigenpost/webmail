package auth

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// fakeClock is a settable clock, safe for concurrent reads.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

var fiveIn15m = config.Limit{Attempts: 5, Window: 15 * time.Minute}

// TestLimiter walks one key through a timeline: each step advances the
// clock, then fails (or only checks) once.
func TestLimiter(t *testing.T) {
	type step struct {
		advance   time.Duration
		release   bool // the attempt wasn't a failure
		wantOK    bool
		wantRetry time.Duration
	}
	fail := func(advance time.Duration) step { return step{advance: advance, wantOK: true} }
	tests := []struct {
		name  string
		limit config.Limit
		steps []step
	}{
		{
			name:  "under the limit",
			limit: fiveIn15m,
			steps: []step{fail(0), fail(time.Minute), fail(time.Minute), fail(time.Minute)},
		},
		{
			name:  "at the limit, the next is refused until the oldest failure leaves",
			limit: fiveIn15m,
			steps: []step{
				fail(0), fail(time.Minute), fail(time.Minute), fail(time.Minute), fail(time.Minute),
				// 4 min after the first failure: 11 min left on it.
				{advance: 0, wantOK: false, wantRetry: 11 * time.Minute},
				{advance: 10 * time.Minute, wantOK: false, wantRetry: time.Minute},
				{advance: 59 * time.Second, wantOK: false, wantRetry: time.Second},
			},
		},
		{
			name:  "window expiry frees one slot at a time",
			limit: fiveIn15m,
			steps: []step{
				fail(0), fail(time.Minute), fail(time.Minute), fail(time.Minute), fail(time.Minute),
				// The first failure (t=0) leaves at t=15m; now t=15m.
				fail(11 * time.Minute),
				// The second (t=1m) is now oldest: 1 min left.
				{advance: 0, wantOK: false, wantRetry: time.Minute},
				fail(time.Minute),
			},
		},
		{
			name:  "refused attempts are not counted",
			limit: config.Limit{Attempts: 2, Window: time.Minute},
			steps: []step{
				fail(0), fail(0),
				{advance: 30 * time.Second, wantOK: false, wantRetry: 30 * time.Second},
				{advance: 29 * time.Second, wantOK: false, wantRetry: time.Second},
				fail(time.Second), fail(0),
				{advance: 0, wantOK: false, wantRetry: time.Minute},
			},
		},
		{
			name:  "released attempts don't count",
			limit: config.Limit{Attempts: 2, Window: time.Minute},
			steps: []step{
				{release: true, wantOK: true}, {release: true, wantOK: true}, {release: true, wantOK: true},
				fail(0), fail(0),
				{wantOK: false, wantRetry: time.Minute},
			},
		},
		{
			name:  "disabled limit never refuses",
			limit: config.Limit{Attempts: 0, Window: 15 * time.Minute},
			steps: []step{fail(0), fail(0), fail(0), fail(0), fail(0), fail(0), fail(0), fail(0)},
		},
		{
			name:  "one attempt",
			limit: config.Limit{Attempts: 1, Window: time.Hour},
			steps: []step{fail(0), {advance: time.Minute, wantOK: false, wantRetry: 59 * time.Minute}, fail(59 * time.Minute)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock()
			l := NewLimiter(tt.limit, WithLimiterClock(clock.now))
			for i, s := range tt.steps {
				clock.advance(s.advance)
				a, retry, ok := l.Acquire("address:alice@example.com")
				if ok != s.wantOK || retry != s.wantRetry {
					t.Fatalf("step %d: Acquire = (retry %v, ok %v), want (retry %v, ok %v)", i, retry, ok, s.wantRetry, s.wantOK)
				}
				if ok && s.release {
					a.Release()
				}
			}
		})
	}
}

// TestLimiterKeysSeparate: a request is refused when any of its keys is
// over the limit, and each key counts on its own.
func TestLimiterKeysSeparate(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(config.Limit{Attempts: 2, Window: time.Minute}, WithLimiterClock(clock.now))
	const ip = "ip:192.0.2.1"
	alice, bob, carol := "address:alice@example.com", "address:bob@example.com", "address:carol@example.com"

	mustAcquire(t, l, alice, ip)
	mustAcquire(t, l, bob, ip)
	// The IP has 2: refused for a third address too.
	if _, _, ok := l.Acquire(carol, ip); ok {
		t.Fatal("Acquire(carol, ip) ok, want refused by the IP")
	}
	// The address alone, from another IP, still has room.
	mustAcquire(t, l, carol, "ip:198.51.100.1")
	mustAcquire(t, l, alice, "ip:198.51.100.2")
	if _, _, ok := l.Acquire(alice, "ip:198.51.100.3"); ok {
		t.Fatal("Acquire(alice, new ip) ok, want refused by the address")
	}

	// Reset clears the address only.
	l.Reset(alice)
	mustAcquire(t, l, alice, "ip:198.51.100.4")
	if _, _, ok := l.Acquire(ip); ok {
		t.Fatal("Acquire(ip) ok after the address reset, want the IP still refused")
	}

	// An empty key counts nothing.
	for range 5 {
		mustAcquire(t, l, "")
	}
}

func mustAcquire(t *testing.T, l *Limiter, keys ...string) *Attempt {
	t.Helper()
	a, retry, ok := l.Acquire(keys...)
	if !ok {
		t.Fatalf("Acquire(%v) refused (retry %v), want ok", keys, retry)
	}
	return a
}

// TestLimiterRetryAfterLongestKey: with two keys refusing, the wait is the
// longer one.
func TestLimiterRetryAfterLongestKey(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(config.Limit{Attempts: 1, Window: 10 * time.Minute}, WithLimiterClock(clock.now))
	mustAcquire(t, l, "a")
	clock.advance(4 * time.Minute)
	mustAcquire(t, l, "b")
	_, retry, ok := l.Acquire("a", "b")
	if ok || retry != 10*time.Minute {
		t.Fatalf("Acquire(a, b) = (retry %v, ok %v), want (10m, false)", retry, ok)
	}
}

// TestLimiterDropsExpiredKeys: a key whose failures have all left the window
// is forgotten.
func TestLimiterDropsExpiredKeys(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(fiveIn15m, WithLimiterClock(clock.now))
	for i := range 100 {
		mustAcquire(t, l, fmt.Sprintf("ip:192.0.2.%d", i))
	}
	if n := l.Len(); n != 100 {
		t.Fatalf("Len = %d, want 100", n)
	}
	clock.advance(15 * time.Minute)
	mustAcquire(t, l, "ip:203.0.113.1")
	if n := l.Len(); n != 1 {
		t.Fatalf("Len after the window = %d, want 1", n)
	}
}

// TestLimiterCapEvictsOldest: past the cap the least recently counted key
// goes; a key counted again moves to the back.
func TestLimiterCapEvictsOldest(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(config.Limit{Attempts: 1, Window: time.Hour}, WithLimiterClock(clock.now), WithLimiterMaxKeys(3))
	a1 := mustAcquire(t, l, "a")
	a1.Release() // a is gone: it had no failure left
	mustAcquire(t, l, "a")
	clock.advance(time.Second)
	mustAcquire(t, l, "b")
	clock.advance(time.Second)
	mustAcquire(t, l, "c")
	clock.advance(time.Second)
	mustAcquire(t, l, "d") // evicts a
	if n := l.Len(); n != 3 {
		t.Fatalf("Len = %d, want 3", n)
	}
	// a was evicted: it may try again. b, c, d are still refused.
	mustAcquire(t, l, "a") // evicts b
	for _, k := range []string{"c", "d", "a"} {
		if _, _, ok := l.Acquire(k); ok {
			t.Errorf("Acquire(%s) ok, want refused", k)
		}
	}
	mustAcquire(t, l, "b")
}

// TestLimiterConcurrent: many concurrent failing attempts on one key let
// exactly Attempts through, while other goroutines count, release and reset
// other keys. Run with -race.
func TestLimiterConcurrent(t *testing.T) {
	clock := newFakeClock()
	l := NewLimiter(fiveIn15m, WithLimiterClock(clock.now))
	var passed atomic.Int64
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, ok := l.Acquire("address:alice@example.com"); ok {
				passed.Add(1)
			}
			ip := fmt.Sprintf("ip:192.0.2.%d", i%60)
			b, _, ok := l.Acquire(fmt.Sprintf("address:bob%d@example.com", i), ip)
			if ok && i%2 == 0 {
				b.Release()
			}
			if i%7 == 0 {
				l.Reset(ip)
				clock.advance(time.Millisecond)
			}
		}()
	}
	wg.Wait()
	if n := passed.Load(); n != 5 {
		t.Fatalf("attempts through for one address = %d, want 5", n)
	}
}

// TestLimiterConcurrentCap: the cap holds under concurrent new keys.
func TestLimiterConcurrentCap(t *testing.T) {
	l := NewLimiter(fiveIn15m, WithLimiterMaxKeys(50))
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, ok := l.Acquire(fmt.Sprintf("ip:198.51.100.%d", i)); !ok {
				t.Errorf("Acquire(new key %d) refused", i)
			}
		}()
	}
	wg.Wait()
	if n := l.Len(); n != 50 {
		t.Fatalf("Len = %d, want the cap 50", n)
	}
}
