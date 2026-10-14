package pool

import (
	"context"
	"errors"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Account health (specs/013 research.md R1, data-model.md "Account
// health"): one state per account, reachable (the default) or unreachable.
//
//   - A connect, or a command on a leased or watching session, that fails
//     because the server did not answer (refused or dropped connection, a
//     handshake or command timeout) marks the account unreachable. A
//     rejected login, a NO or BAD answer, the caller's own cancellation and
//     Imapio-side limits (no free slot, MaxTotal, shutdown) change nothing.
//   - A connect or command the server answered (OK, or for a probe also NO
//     or BAD) marks it reachable, and clears the connect backoff of its
//     slots: the server answers again. Only an attempt started while the
//     account was already unreachable counts (healthEpoch): an answer to
//     one started before is older than the failure that marked it, so a
//     reply that crossed the outage never ends it. A failure that got no
//     answer (a cancellation, a closed connection, a deadline) never marks
//     it reachable.
//   - While unreachable, Lease fails at once with an *imap.ErrUnavailable
//     wrapping ErrNotAnswering, without dialing. Watch is not gated: its
//     restarts, like probes, find out when the server is back. Once
//     UnreachableRecheck has passed since the last failure one lease is let
//     through to try, so an account nobody probes recovers too. An account
//     with a probe running or one ended within ProbedRecently gets no
//     trial: the prober finds out when it is back, and its requests keep
//     failing fast (FR-003).
//   - Going unreachable cancels the account's in-flight leases (and leases
//     still connecting), which then fail with the same error.
//
// Subscribers hear every change once, in order, outside the pool mutex.
//
// Logging (specs/013 T008): each change logs one line, a Warn when the
// account goes unreachable and an Info when it answers again, with the
// account ID and host. While it is unreachable nothing it does logs above
// Debug: gated leases log nothing, and the sessions' own lines from
// failing probes, trial leases, watch restarts and cancelled leases are
// lowered to Debug (quietHandler).

// ErrNotAnswering is wrapped in the *imap.ErrUnavailable (502
// imap_unavailable) that Lease returns at once, and that in-flight lease
// calls fail with, while an account's mail server is known not to answer.
var ErrNotAnswering = errors.New("imap pool: mail server not answering")

// The two health transition log lines.
const (
	msgNotAnswering   = "imap pool: mail server not answering; failing requests fast"
	msgAnsweringAgain = "imap pool: mail server answering again"
)

// notAnswering is the error a gated or cancelled lease reports.
func notAnswering() error {
	return &imap.ErrUnavailable{Err: ErrNotAnswering}
}

// accountHealth is one account's health. Guarded by Pool.mu.
type accountHealth struct {
	unreachable bool
	// down is the number (Pool.downs) of the account's current outage while
	// it is unreachable.
	down uint64
	// since is when the state last changed.
	since time.Time
	// checked is the last time the server was found not answering, or a
	// lease was let through to try it again (UnreachableRecheck).
	checked time.Time

	subs   map[uint64]func(reachable bool)
	nextID uint64
	// queue holds changes not yet delivered; notifying is set while one
	// goroutine delivers them, so subscribers see them in order.
	queue     []bool
	notifying bool
}

// canceler cancels one in-flight lease or connect when its account goes
// unreachable. Registered in its slot's cancelers.
type canceler struct {
	cancel context.CancelCauseFunc
}

// Reachable reports whether accountID's mail server is answering, as far as
// the pool knows: true unless a connect or command found it not answering
// and nothing has succeeded since.
func (p *Pool) Reachable(accountID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.health[accountID]
	return h == nil || !h.unreachable
}

// SubscribeHealth calls fn with the new state every time accountID's
// health changes, once per change, in order, outside the pool mutex (fn
// may call the pool, but must not block: it runs on the goroutine whose
// connect or command changed the state). It does not call fn for the
// current state; use Reachable. unsubscribe stops further calls; a
// delivery already under way may still arrive.
func (p *Pool) SubscribeHealth(accountID string, fn func(reachable bool)) (unsubscribe func()) {
	p.mu.Lock()
	h := p.healthLocked(accountID)
	h.nextID++
	id := h.nextID
	if h.subs == nil {
		h.subs = make(map[uint64]func(bool))
	}
	h.subs[id] = fn
	p.mu.Unlock()

	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if h := p.health[accountID]; h != nil {
			delete(h.subs, id)
			p.forgetHealthLocked(accountID, h)
		}
	}
}

// healthLocked returns accountID's health entry, creating it.
func (p *Pool) healthLocked(accountID string) *accountHealth {
	h := p.health[accountID]
	if h == nil {
		h = &accountHealth{}
		p.health[accountID] = h
	}
	return h
}

// forgetHealthLocked drops an entry that holds nothing but the default, so
// accounts nobody watches cost nothing.
func (p *Pool) forgetHealthLocked(accountID string, h *accountHealth) {
	if !h.unreachable && len(h.subs) == 0 && !h.notifying && len(h.queue) == 0 {
		delete(p.health, accountID)
	}
}

// unreachableLocked reports whether accountID is marked unreachable.
func (p *Pool) unreachableLocked(accountID string) bool {
	h := p.health[accountID]
	return h != nil && h.unreachable
}

// admitLocked decides whether a lease for accountID may go to the server.
// While the account is reachable it may. While unreachable it may not,
// except as a trial once UnreachableRecheck has passed since the last
// failure and no probe of the account is running or ended within
// ProbedRecently; admitting a trial restarts that wait, so one lease tries
// at a time.
func (p *Pool) admitLocked(accountID string) (ok, trial bool) {
	h := p.health[accountID]
	if h == nil || !h.unreachable {
		return true, false
	}
	now := p.now()
	if now.Sub(h.checked) < p.cfg.UnreachableRecheck {
		return false, false
	}
	if p.probing[accountID] {
		return false, false
	}
	if at, ok := p.probed[accountID]; ok && now.Sub(at) < p.cfg.ProbedRecently {
		return false, false
	}
	h.checked = now
	return true, true
}

// healthEpoch returns what an attempt to reach accountID's server, started
// now, passes to markReachable when the server answers it: the account's
// current outage, or 0 while it is reachable.
func (p *Pool) healthEpoch(accountID string) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if h := p.health[accountID]; h != nil && h.unreachable {
		return h.down
	}
	return 0
}

// markReachable records that accountID's server answered an attempt
// started at epoch (healthEpoch). An attempt started before the current
// outage changes nothing: its answer predates the failure that began it.
func (p *Pool) markReachable(accountID string, epoch uint64) {
	p.mu.Lock()
	h := p.health[accountID]
	if h == nil || !h.unreachable {
		p.mu.Unlock()
		return
	}
	if h.down != epoch {
		p.mu.Unlock()
		p.debug("imap pool: answer to an attempt from before the outage; still not answering", accountID)
		return
	}
	h.unreachable = false
	down := p.now().Sub(h.since)
	h.since = p.now()
	p.quiet.Delete(accountID)
	host := p.hostLocked(accountID)
	// The server answers: no reason to hold back reconnects.
	for sl := range p.slots {
		if sl.accountID == accountID {
			sl.failures, sl.retryAt, sl.lastErr = 0, time.Time{}, nil
		}
	}
	deliver := p.queueChangeLocked(h, true)
	p.mu.Unlock()
	p.cfg.Logger.Info(msgAnsweringAgain, "accountID", accountID, "host", host, "down", down.Round(time.Second).String())
	if deliver {
		p.deliver(accountID, h)
	}
}

// markUnreachable records that accountID's server did not answer. On the
// change it cancels the account's in-flight leases and connects, and wakes
// its waiting leases, which then fail at the gate.
func (p *Pool) markUnreachable(accountID string) {
	p.mu.Lock()
	h := p.healthLocked(accountID)
	h.checked = p.now()
	if h.unreachable {
		p.mu.Unlock()
		return
	}
	h.unreachable = true
	p.downs++
	h.down = p.downs
	h.since = h.checked
	p.quiet.Store(accountID, struct{}{})
	host := p.hostLocked(accountID)
	var cancels []context.CancelCauseFunc
	for sl := range p.slots {
		if sl.accountID != accountID {
			continue
		}
		for c := range sl.cancelers {
			cancels = append(cancels, c.cancel)
		}
		wakeAllLocked(sl)
	}
	deliver := p.queueChangeLocked(h, false)
	p.mu.Unlock()
	p.cfg.Logger.Warn(msgNotAnswering, "accountID", accountID, "host", host)

	for _, cancel := range cancels {
		cancel(notAnswering())
	}
	if deliver {
		p.deliver(accountID, h)
	}
}

// hostLocked returns the mail server host of accountID's sessions, for the
// transition log lines, or "" if the pool holds no slot for it.
func (p *Pool) hostLocked(accountID string) string {
	for sl := range p.slots {
		if sl.accountID == accountID {
			return sl.cfg.Host
		}
	}
	return ""
}

// queueChangeLocked queues a change for h's subscribers and reports
// whether the caller must deliver it (no other delivery is under way).
func (p *Pool) queueChangeLocked(h *accountHealth, reachable bool) bool {
	h.queue = append(h.queue, reachable)
	if h.notifying {
		return false
	}
	h.notifying = true
	return true
}

// deliver hands h's queued changes to its subscribers, in order, outside
// the pool mutex, until the queue is empty.
func (p *Pool) deliver(accountID string, h *accountHealth) {
	for {
		p.mu.Lock()
		if len(h.queue) == 0 {
			h.notifying = false
			p.forgetHealthLocked(accountID, h)
			p.mu.Unlock()
			return
		}
		reachable := h.queue[0]
		h.queue = h.queue[1:]
		fns := make([]func(bool), 0, len(h.subs))
		for _, fn := range h.subs {
			fns = append(fns, fn)
		}
		p.mu.Unlock()
		for _, fn := range fns {
			fn(reachable)
		}
	}
}

// addCancelerLocked registers cancel to be called when sl's account goes
// unreachable. If it already is, cancel is called at once.
func (p *Pool) addCancelerLocked(sl *accountSlot, cancel context.CancelCauseFunc) *canceler {
	c := &canceler{cancel: cancel}
	if sl.cancelers == nil {
		sl.cancelers = make(map[*canceler]struct{})
	}
	sl.cancelers[c] = struct{}{}
	if p.unreachableLocked(sl.accountID) {
		cancel(notAnswering())
	}
	return c
}

func (p *Pool) removeCanceler(sl *accountSlot, c *canceler) {
	p.mu.Lock()
	delete(sl.cancelers, c)
	p.mu.Unlock()
}

// cancelledByHealth reports whether ctx ended because its account went
// unreachable while parent (the caller's context) is still live.
func cancelledByHealth(parent, ctx context.Context) bool {
	return parent.Err() == nil && ctx.Err() != nil && errors.Is(context.Cause(ctx), ErrNotAnswering)
}
