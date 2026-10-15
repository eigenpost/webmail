package pool

import (
	"context"
	"sync"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Watch opens a dedicated session for watching one folder for live updates
// (specs/010 research.md §10). It counts against the account's limit like a
// lease, but is never lent to requests and is set up for IDLE
// notifications.
//
// An account has at most MaxWatches watching sessions (specs/011
// research.md R7). The live hub ends a watch itself before it needs one
// more; as a backstop, a Watch at the cap replaces the account's oldest
// watch session, which is aborted at once and stops counting, so watches
// can never take the places requests need. The replaced watch's next
// command fails; its release only logs it out.
//
// When the account is at its limit, an idle session is closed to make
// room; otherwise Watch waits like Lease. release logs the session out (it
// holds folder state, so it never goes back to the pool); it is safe to
// call more than once. CloseAccount, CloseUser and Close abort watch
// sessions, so the watcher's next command fails.
//
// Watch is not gated by the account's health (health.go): its connect
// tries the server even while it is marked unreachable, and a success
// marks it reachable again.
func (p *Pool) Watch(ctx context.Context, userID string, cfg imap.SessionConfig) (s *imap.Session, release func(), err error) {
	p.mu.Lock()
	// Room for this watch, which is not counted yet.
	replaced := p.takeOldestWatchersLocked(cfg.AccountID, p.MaxWatches()-1, nil)
	p.mu.Unlock()
	abortAll(replaced)

	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, nil, ErrClosed
		}
		sl := p.slotLocked(userID, cfg)

		// Make room by closing one of the account's idle sessions.
		if sl.count() >= p.cfg.PerAccount && len(sl.idle) > 0 {
			victim := sl.idle[0] // the coldest
			sl.idle = sl.idle[1:]
			p.total--
			p.mu.Unlock()
			p.closeSession(victim.s, sl.accountID, "making room for a watch")
			continue
		}

		if sl.count() < p.cfg.PerAccount {
			if now := p.now(); now.Before(sl.retryAt) {
				err := sl.lastErr
				p.mu.Unlock()
				return nil, nil, err
			}
			if p.total >= p.cfg.MaxTotal {
				if victim, ok := p.takeLRUIdleLocked(); ok {
					p.mu.Unlock()
					p.closeSession(victim.s, sl.accountID, "lru")
					continue
				}
				ch := make(chan struct{}, 1)
				p.globalWaiters = append(p.globalWaiters, ch)
				p.mu.Unlock()
				if err := p.wait(ctx, ch, func() { p.removeGlobalWaiterLocked(ch) }); err != nil {
					return nil, nil, err
				}
				continue
			}
			sl.watching++
			p.total++
			p.mu.Unlock()

			s, err := p.connectFor(ctx, sl, cfg, true)
			if err != nil {
				return nil, nil, err
			}
			p.mu.Lock()
			if sl.closing || p.closed {
				// Closed while connecting: don't hand it out.
				p.giveBackLocked(sl, true)
				p.mu.Unlock()
				p.closeSession(s, sl.accountID, "closed while connecting")
				return nil, nil, ErrClosed
			}
			// Watches that registered while this one connected may have
			// filled the cap again: the oldest give way.
			if sl.watchers == nil {
				sl.watchers = make(map[*imap.Session]uint64)
			}
			p.watchSeq++
			sl.watchers[s] = p.watchSeq
			replaced := p.takeOldestWatchersLocked(sl.accountID, p.MaxWatches(), s)
			p.mu.Unlock()
			abortAll(replaced)

			var once sync.Once
			return s, func() { once.Do(func() { p.releaseWatch(sl, s) }) }, nil
		}

		ch := make(chan struct{}, 1)
		sl.waiters = append(sl.waiters, ch)
		p.mu.Unlock()
		if err := p.wait(ctx, ch, func() { removeWaiterLocked(sl, ch) }); err != nil {
			return nil, nil, err
		}
	}
}

// releaseWatch logs a watch session out and, unless it was already
// replaced (and stopped counting then), frees its place.
//
// The watcher drives its session directly, so the pool learns how the
// watch went here: if its last command failed because the connection
// failed or the server stopped answering, the account is marked
// unreachable -- unless the pool itself cut the session off (replaced, its
// account closing, shutdown), which only looks like a dropped connection.
// A watcher stopping on its own context is a cancellation and changes
// nothing; its successes show at its next connect.
func (p *Pool) releaseWatch(sl *accountSlot, s *imap.Session) {
	failed := s.ConnectionFailed()
	p.mu.Lock()
	_, own := sl.watchers[s]
	if own {
		delete(sl.watchers, s)
		sl.watching--
		p.total--
		p.forgetIfEmptyLocked(sl)
		wakeOneLocked(sl)
		p.wakeGlobalLocked()
	}
	serverDown := failed && own && !sl.closing && !p.closed
	p.mu.Unlock()
	if serverDown {
		p.markUnreachable(sl.accountID)
	}
	p.closeSession(s, sl.accountID, "watch ended")
}

// MaxWatches is how many watching sessions one account may hold:
// PerAccount-2, at least one, so requests keep at least one session and
// usually two (specs/011 research.md R7).
func (p *Pool) MaxWatches() int {
	return max(1, p.cfg.PerAccount-2)
}

// takeOldestWatchersLocked stops counting accountID's oldest open watch
// sessions (in any of its slots, never keep) until the account holds at
// most limit watching sessions, those still connecting included. It
// returns them for the caller to abort after unlocking; their watchers'
// release then only logs them out.
func (p *Pool) takeOldestWatchersLocked(accountID string, limit int, keep *imap.Session) []*imap.Session {
	var taken []*imap.Session
	for {
		watching := 0
		var (
			oldestSlot *accountSlot
			oldest     *imap.Session
			oldestSeq  uint64
		)
		for sl := range p.slots {
			if sl.accountID != accountID {
				continue
			}
			watching += sl.watching
			for w, seq := range sl.watchers {
				if w != keep && (oldest == nil || seq < oldestSeq) {
					oldestSlot, oldest, oldestSeq = sl, w, seq
				}
			}
		}
		if watching <= limit || oldest == nil {
			return taken
		}
		delete(oldestSlot.watchers, oldest)
		oldestSlot.watching--
		p.total--
		taken = append(taken, oldest)
		wakeOneLocked(oldestSlot)
		p.wakeGlobalLocked()
		p.forgetIfEmptyLocked(oldestSlot)
	}
}

// abortAll closes the sockets of replaced watch sessions, so their
// watchers' next command fails.
func abortAll(sessions []*imap.Session) {
	for _, s := range sessions {
		s.Abort()
	}
}
