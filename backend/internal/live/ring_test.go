package live

import (
	"testing"
	"time"
)

func TestRing(t *testing.T) {
	t.Parallel()
	start := time.Now()
	r := newRing(time.Minute, 100)
	for i, at := range []time.Duration{0, 10 * time.Second, 50 * time.Second} {
		r.add(Event{ID: uint64(101 + i), Type: EventNew}, start.Add(at))
	}

	ids := func(es []Event) []uint64 {
		out := []uint64{}
		for _, e := range es {
			out = append(out, e.ID)
		}
		return out
	}

	now := start.Add(55 * time.Second)
	if got, ok := r.since(100, now); !ok || len(got) != 3 {
		t.Fatalf("since(start) = %v, %v; want all 3", ids(got), ok)
	}
	if got, ok := r.since(101, now); !ok || len(got) != 2 || got[0].ID != 102 {
		t.Fatalf("since(101) = %v, %v; want [102 103]", ids(got), ok)
	}
	if got, ok := r.since(103, now); !ok || len(got) != 0 {
		t.Fatalf("since(newest) = %v, %v; want none, ok", ids(got), ok)
	}
	if _, ok := r.since(99, now); ok {
		t.Fatal("since(an id from before the watch started) = ok, want not ok")
	}
	if _, ok := r.since(104, now); ok {
		t.Fatal("since(an id never sent) = ok, want not ok")
	}

	// 70 s on, event 101 (at 0 s) and 102 (10 s) are past the window.
	later := start.Add(75 * time.Second)
	if _, ok := r.since(100, later); ok {
		t.Fatal("since(an evicted id) = ok, want not ok")
	}
	if got, ok := r.since(102, later); !ok || len(got) != 1 || got[0].ID != 103 {
		t.Fatalf("since(the newest evicted id) = %v, %v; want [103]", ids(got), ok)
	}
}
