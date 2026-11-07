package live

import (
	"context"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// prober watches one account's mail server health while the account has at
// least one watch (specs/013 research.md R2–R3, data-model.md "Prober"):
//
//   - every ProbeInterval it asks the pool to probe the account (a NOOP);
//     the pool updates the account's health from the result;
//   - it hears the pool's health changes and sends "server" to every
//     stream of the account, without an id and outside the replay ring;
//   - when the server answers again it restarts the account's watches at
//     once, skipping their backoff, so each sends "reload" and the open
//     folders catch up (FR-007).
//
// It starts with the account's first watch and stops with its last.
type prober struct {
	h         *Hub
	accountID string

	cancel      context.CancelFunc
	done        chan struct{} // closed when run returns
	unsubscribe func()

	// Guarded by h.mu.
	watches map[*watch]bool

	mu      sync.Mutex
	stopped bool
	// reachable is the state the streams were last told (or, at start, the
	// pool's state, which a new stream learns from Reachable).
	reachable bool
	// downSince is when the account was last found not answering: a watch
	// connected before then may be on a stale connection.
	downSince time.Time
}

// joinProber adds w to its account's prober, starting it if needed.
func (h *Hub) joinProber(w *watch) *prober {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.probers[w.accountID]
	if !ok {
		ctx, cancel := context.WithCancel(h.ctx)
		p = &prober{h: h, accountID: w.accountID, cancel: cancel, done: make(chan struct{}), watches: make(map[*watch]bool)}
		// Subscribe before reading the state, holding p.mu so a change
		// delivered meanwhile waits and is then compared with it.
		p.mu.Lock()
		p.unsubscribe = h.pool.SubscribeHealth(w.accountID, p.changed)
		p.reachable = h.pool.Reachable(w.accountID)
		if !p.reachable {
			p.downSince = h.now()
		}
		p.mu.Unlock()
		h.probers[w.accountID] = p
		h.wg.Add(1)
		go p.run(ctx)
	}
	p.watches[w] = true
	return p
}

// leaveProber removes w; the last watch stops the prober.
func (h *Hub) leaveProber(w *watch, p *prober) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(p.watches, w)
	if len(p.watches) == 0 && h.probers[w.accountID] == p {
		delete(h.probers, w.accountID)
		p.stopLocked()
	}
}

// stopLocked stops probing and fanning out. The caller holds h.mu.
func (p *prober) stopLocked() {
	p.cancel()
	p.unsubscribe()
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
}

func (p *prober) run(ctx context.Context) {
	defer p.h.wg.Done()
	defer close(p.done)
	ticker := time.NewTicker(p.h.cfg.ProbeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		userID, cfg, ok := p.config()
		if !ok {
			continue
		}
		// The pool records the result in the account's health and tells
		// changed; failures are logged there (T008), not per round here.
		if err := p.h.pool.Probe(ctx, userID, cfg); err != nil && ctx.Err() == nil {
			p.h.logger.Debug("live: probe", "accountID", p.accountID, "error", err)
		}
	}
}

// config returns the current settings of one of the prober's watches: a
// restarted watch has re-read the account's credentials.
func (p *prober) config() (string, imap.SessionConfig, bool) {
	p.h.mu.Lock()
	var source *watch
	for w := range p.watches {
		source = w
		break
	}
	p.h.mu.Unlock()
	if source == nil {
		return "", imap.SessionConfig{}, false
	}
	userID, cfg := source.config()
	return userID, cfg, true
}

// changed is the pool's health callback. The pool calls it once per change,
// in order, on the goroutine whose connect, command or probe changed the
// state, so it only takes short locks and never waits on a stream: a
// stream too slow to take the event is ended, like for any event, and
// learns the state when it reconnects.
func (p *prober) changed(reachable bool) {
	p.mu.Lock()
	if p.stopped || reachable == p.reachable {
		p.mu.Unlock()
		return
	}
	p.reachable = reachable
	if !reachable {
		p.downSince = p.h.now()
	}
	downSince := p.downSince
	p.mu.Unlock()

	p.h.mu.Lock()
	watches := make([]*watch, 0, len(p.watches))
	for w := range p.watches {
		watches = append(watches, w)
	}
	p.h.mu.Unlock()

	e := Event{Type: EventServer, Data: ServerData{Reachable: reachable}}
	for _, w := range watches {
		w.broadcast(e)
	}
	if reachable {
		for _, w := range watches {
			w.restartNow(downSince)
		}
	}
}
