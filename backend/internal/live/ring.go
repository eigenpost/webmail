package live

import "time"

// ring keeps one watch's events from the last window, for Last-Event-ID
// replay (specs/010 research.md §11, FR-017). It is not safe for concurrent
// use; the watch guards it.
type ring struct {
	window time.Duration
	// startID is the last event id before this watch's first event: a
	// client that has seen startID has missed nothing of this watch.
	startID uint64
	// evictedUpTo is the id of the newest event dropped for age.
	evictedUpTo uint64
	events      []ringEntry
}

type ringEntry struct {
	at    time.Time
	event Event
}

func newRing(window time.Duration, startID uint64) *ring {
	return &ring{window: window, startID: startID, evictedUpTo: startID}
}

// add stores e and drops the events older than the window.
func (r *ring) add(e Event, now time.Time) {
	r.prune(now)
	r.events = append(r.events, ringEntry{at: now, event: e})
}

func (r *ring) prune(now time.Time) {
	cut := 0
	for cut < len(r.events) && now.Sub(r.events[cut].at) > r.window {
		r.evictedUpTo = r.events[cut].event.ID
		cut++
	}
	if cut > 0 {
		r.events = append(r.events[:0:0], r.events[cut:]...)
	}
}

// lastID is the id of the newest event, or startID when there is none.
func (r *ring) lastID() uint64 {
	if n := len(r.events); n > 0 {
		return r.events[n-1].event.ID
	}
	return r.startID
}

// since returns the events after id. ok is false when that can't be
// answered exactly: id is older than what the ring still holds (evicted,
// or from before this watch started) or newer than anything it sent.
func (r *ring) since(id uint64, now time.Time) (events []Event, ok bool) {
	r.prune(now)
	if id < r.evictedUpTo || id > r.lastID() {
		return nil, false
	}
	for _, e := range r.events {
		if e.event.ID > id {
			events = append(events, e.event)
		}
	}
	return events, true
}
