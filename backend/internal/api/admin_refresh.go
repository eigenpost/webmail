package api

import (
	"context"
	"sync"
	"time"
)

// refresher keeps the last result of a slow lookup per key, such as a
// domain's DNS check, so a page can show it without waiting. A lookup runs
// in the background, at most one per key at a time and at most slots at
// once; callers asking for the same key meanwhile share it.
type refresher[T any] struct {
	fetch func(ctx context.Context, key string) (T, error)
	// background is what lookups run under: they outlive the request that
	// asked, so another can use the result, and stop with the server.
	background context.Context
	fresh      time.Duration
	now        func() time.Time
	slots      chan struct{}

	mu      sync.Mutex
	results map[string]fetched[T]
	running map[string]*lookup[T]
}

// fetched is a result and when it was looked up.
type fetched[T any] struct {
	value T
	at    time.Time
}

// lookup is one running lookup; done closes when result and err are set.
type lookup[T any] struct {
	done   chan struct{}
	result fetched[T]
	err    error
}

func newRefresher[T any](background context.Context, slots int, fresh time.Duration, now func() time.Time, fetch func(context.Context, string) (T, error)) *refresher[T] {
	if background == nil {
		background = context.Background()
	}
	return &refresher[T]{
		fetch: fetch, background: background, fresh: fresh, now: now, slots: make(chan struct{}, slots),
		results: map[string]fetched[T]{}, running: map[string]*lookup[T]{},
	}
}

// last returns key's last result, or false when it was never looked up.
func (r *refresher[T]) last(key string) (fetched[T], bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.results[key]
	return f, ok
}

// stale reports whether key has no result or one older than fresh.
func (r *refresher[T]) stale(key string) bool {
	f, ok := r.last(key)
	return !ok || r.now().Sub(f.at) >= r.fresh
}

// refreshStale starts a background lookup for each key that is stale and
// isn't being looked up already, and returns at once.
func (r *refresher[T]) refreshStale(keys ...string) {
	for _, key := range keys {
		if r.stale(key) {
			r.start(key)
		}
	}
}

// get returns key's result: the last one while it is fresh, else a new one,
// waited for. force always waits for a new one, sharing a lookup already
// running. A failed lookup keeps the last result and returns the error.
func (r *refresher[T]) get(ctx context.Context, key string, force bool) (fetched[T], error) {
	if !force && !r.stale(key) {
		f, _ := r.last(key)
		return f, nil
	}
	l := r.start(key)
	select {
	case <-l.done:
		return l.result, l.err
	case <-ctx.Done():
		return fetched[T]{}, ctx.Err()
	}
}

// forget drops key's result, such as a removed domain's.
func (r *refresher[T]) forget(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.results, key)
}

// start returns key's running lookup, starting one if there is none.
func (r *refresher[T]) start(key string) *lookup[T] {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.running[key]; l != nil {
		return l
	}
	l := &lookup[T]{done: make(chan struct{})}
	r.running[key] = l
	go r.run(key, l)
	return l
}

func (r *refresher[T]) run(key string, l *lookup[T]) {
	defer close(l.done)
	select {
	case r.slots <- struct{}{}:
		var value T
		value, l.err = r.fetch(r.background, key)
		<-r.slots
		if l.err == nil {
			l.result = fetched[T]{value: value, at: r.now()}
		}
	case <-r.background.Done():
		l.err = r.background.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.running, key)
	if l.err == nil {
		r.results[key] = l.result
	}
}
