package api

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRefresher(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	var ahead atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	r := newRefresher(t.Context(), 2, time.Minute, now, func(_ context.Context, key string) (string, error) {
		n := calls.Add(1)
		if fail.Load() {
			return "", errors.New("unreachable")
		}
		return key + string(rune('0'+n)), nil
	})
	ctx := context.Background()

	if _, ok := r.last("a"); ok {
		t.Fatal("a result before any lookup")
	}
	got, err := r.get(ctx, "a", false)
	if err != nil || got.value != "a1" {
		t.Fatalf("get = %v, %v", got, err)
	}
	if got, err := r.get(ctx, "a", false); err != nil || got.value != "a1" || calls.Load() != 1 {
		t.Errorf("a fresh result was looked up again: %v, %v, %d calls", got, err, calls.Load())
	}
	if got, _ := r.get(ctx, "a", true); got.value != "a2" {
		t.Errorf("forced = %v", got)
	}

	// A failure keeps the last result.
	fail.Store(true)
	ahead.Store(int64(time.Minute))
	if _, err := r.get(ctx, "a", false); err == nil {
		t.Error("no error from a failed lookup")
	}
	if last, ok := r.last("a"); !ok || last.value != "a2" {
		t.Errorf("last after a failure = %v, %v", last, ok)
	}
	r.forget("a")
	if _, ok := r.last("a"); ok {
		t.Error("forgotten result still there")
	}
}

// Lookups end with the background context, and waiting callers with theirs.
func TestRefresherStops(t *testing.T) {
	background, stop := context.WithCancel(context.Background())
	r := newRefresher(background, 1, time.Minute, time.Now, func(ctx context.Context, _ string) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.get(ctx, "a", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting caller: %v", err)
	}
	r.refreshStale("b")
	stop()
	if _, err := r.get(context.Background(), "a", false); !errors.Is(err, context.Canceled) {
		t.Errorf("after the background ended: %v", err)
	}
}
