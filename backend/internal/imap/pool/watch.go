package pool

import (
	"context"
	"sync"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Watch opens a dedicated session for watching one folder for live updates
// (specs/010 research.md §10). It counts against the account's limit like a
// lease, but is never lent to requests and is set up for IDLE
// notifications. When the account is at its limit, an idle session is
// closed to make room; otherwise Watch waits like Lease. release logs the
// session out (it holds folder state, so it never goes back to the pool);
// it is safe to call more than once. CloseAccount, CloseUser and Close
// abort watch sessions, so the watcher's next command fails.
func (p *Pool) Watch(ctx context.Context, userID string, cfg imap.SessionConfig) (s *imap.Session, release func(), err error) {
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
				p.mu.Unlock()
				p.releaseWatch(sl, s)
				return nil, nil, ErrClosed
			}
			if sl.watchers == nil {
				sl.watchers = make(map[*imap.Session]bool)
			}
			sl.watchers[s] = true
			p.mu.Unlock()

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

// releaseWatch logs a watch session out and frees its place.
func (p *Pool) releaseWatch(sl *accountSlot, s *imap.Session) {
	p.mu.Lock()
	delete(sl.watchers, s)
	sl.watching--
	p.total--
	p.forgetIfEmptyLocked(sl)
	wakeOneLocked(sl)
	p.wakeGlobalLocked()
	p.mu.Unlock()
	p.closeSession(s, sl.accountID, "watch ended")
}
