package api

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// saveTimeout bounds writing one result to the store, even while the server
// stops.
const saveTimeout = 5 * time.Second

// refresher keeps the last result of a slow lookup per key, such as a
// domain's DNS check, so a page can show it without waiting. A lookup runs
// in the background, at most one per key at a time and at most slots at
// once; callers asking for the same key meanwhile share it. With a store,
// results also outlive the process: seed loads them, each new one is saved
// and a forgotten one removed.
type refresher[T any] struct {
	fetch func(ctx context.Context, key string) (T, error)
	// background is what lookups run under: they outlive the request that
	// asked, so another can use the result, and stop with the server.
	background context.Context
	fresh      time.Duration
	now        func() time.Time
	slots      chan struct{}
	// store keeps results past a restart; nil keeps them in memory only.
	store refresherStore[T]

	// persist orders saves and removals, so a key forgotten while its
	// lookup runs is never saved again after its removal.
	persist sync.Mutex
	mu      sync.Mutex
	results map[string]fetched[T]
	running map[string]*lookup[T]
}

// refresherStore keeps a refresher's results past a restart.
type refresherStore[T any] interface {
	save(ctx context.Context, key string, f fetched[T]) error
	remove(ctx context.Context, key string) error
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
	// dropped is set, under the refresher's lock, when the key is forgotten
	// while the lookup runs: its result is then neither kept nor saved.
	dropped bool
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

// seed gives key a result read back from the store, unless a newer one is
// already there.
func (r *refresher[T]) seed(key string, f fetched[T]) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if have, ok := r.results[key]; !ok || have.at.Before(f.at) {
		r.results[key] = f
	}
}

// last returns key's last result, or false when it was never looked up.
func (r *refresher[T]) last(key string) (fetched[T], bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.results[key]
	return f, ok
}

// checking reports whether a lookup for key is running now.
func (r *refresher[T]) checking(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running[key] != nil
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

// forget drops key's result, such as a removed domain's, from memory and the
// store. A lookup for it still running is left to end on its own, unsaved.
func (r *refresher[T]) forget(ctx context.Context, key string) error {
	r.persist.Lock()
	defer r.persist.Unlock()
	r.mu.Lock()
	delete(r.results, key)
	if l := r.running[key]; l != nil {
		l.dropped = true
		delete(r.running, key)
	}
	r.mu.Unlock()
	if r.store == nil {
		return nil
	}
	return r.store.remove(ctx, key)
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
	r.persist.Lock()
	defer r.persist.Unlock()
	r.mu.Lock()
	if r.running[key] == l {
		delete(r.running, key)
	}
	keep := l.err == nil && !l.dropped
	if keep {
		r.results[key] = l.result
	}
	r.mu.Unlock()
	if !keep || r.store == nil {
		return
	}
	// Saved even as the server stops: the result is already in hand.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.background), saveTimeout)
	defer cancel()
	if err := r.store.save(ctx, key, l.result); err != nil {
		// Kept in memory all the same; only a restart loses it.
		slog.Default().WarnContext(ctx, "admin: saving a result for after a restart failed", "key", key, "error", err)
	}
}
