package pool

import "time"

// reap closes sessions that have been idle longer than IdleTimeout, every
// ReapInterval, until the pool is closed.
func (p *Pool) reap() {
	defer p.reaperWG.Done()
	t := time.NewTicker(p.cfg.ReapInterval)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.reapOnce()
		}
	}
}

// reapOnce closes every idle session past IdleTimeout and forgets probes
// older than ProbedRecently.
func (p *Pool) reapOnce() {
	now := p.now()
	var expired []idleSession
	p.mu.Lock()
	for sl := range p.slots {
		kept := sl.idle[:0]
		for _, is := range sl.idle {
			if now.Sub(is.since) > p.cfg.IdleTimeout {
				expired = append(expired, is)
				p.total--
				continue
			}
			kept = append(kept, is)
		}
		sl.idle = kept
		if len(sl.idle) == 0 && sl.inUse == 0 && sl.watching == 0 && sl.probing == 0 && !now.Before(sl.retryAt) {
			// Nothing left: drop the slot so idle accounts cost nothing.
			if p.current[sl.key] == sl {
				delete(p.current, sl.key)
			}
			delete(p.slots, sl)
		}
	}
	for accountID, at := range p.probed {
		if now.Sub(at) >= p.cfg.ProbedRecently {
			delete(p.probed, accountID)
		}
	}
	if len(expired) > 0 {
		p.wakeGlobalLocked()
	}
	p.mu.Unlock()
	p.closeAll(expired, "idle")
}
