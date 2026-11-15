// Package pool keeps logged-in IMAP sessions open and lends them to
// requests, so a request no longer pays for a connect and login
// (specs/010-persistent-imap-connections).
//
// Rules (research.md §2–§5, data-model.md "Pool"):
//
//   - A Lease is one request's exclusive use of one session. Closing it
//     returns the session to its account's slot, unless the session is no
//     longer usable (a transport error or cancellation happened), the slot
//     is closing, or the pool is shut down; then the session is logged out.
//   - Freshness: every lease calls Session.ResetSelection,
//     so the request's first folder operation issues a fresh SELECT and sees
//     every change committed before the request began -- by other requests,
//     other connections or other mail clients. A selected folder's view is
//     never carried from one request to the next.
//   - Liveness: a session idle longer than LivenessAfter is NOOP-checked
//     before it is lent, and replaced if the check fails. One stale idle
//     session says nothing about the server; its replacement's connect
//     decides.
//   - Health (health.go, specs/013): each account is reachable or
//     unreachable. A connect or command the server did not answer marks it
//     unreachable, which cancels its in-flight leases; any answer marks it
//     reachable. While unreachable, Lease fails fast with a 502
//     (ErrNotAnswering) without dialing, except one trial lease per
//     UnreachableRecheck for an account not probed within ProbedRecently. Each change is logged once (Warn down, Info up)
//     and told to SubscribeHealth callers; nothing logs above Debug in
//     between (log.go).
//   - Probes (probe.go): Probe sends one NOOP, on an idle session or a
//     fresh connection, within ProbeTimeout, ungated by health; it is how
//     the live prober finds out the server is back. A command on a leased
//     session that makes no progress for StallAfter starts an early probe
//     on another connection, which fails the stalled lease fast if the
//     server is down.
//   - Sessions are keyed by account ID plus a fingerprint of the
//     credentials, so a session made with old credentials is never lent
//     after they change.
//   - The pool never calls a Session method while holding its own mutex.
package pool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// ErrClosed is returned by Lease after the pool was shut down.
var ErrClosed = errors.New("imap pool: closed")

// logoutTimeout bounds the LOGOUT sent to a session being closed.
const logoutTimeout = 2 * time.Second

// Pool lends logged-in IMAP sessions to requests. Create one with New and
// shut it down with Close.
type Pool struct {
	cfg Config

	// now and connect are replaced by tests.
	now     func() time.Time
	connect func(ctx context.Context, cfg imap.SessionConfig, watching bool) (*imap.Session, error)

	mu sync.Mutex
	// current maps an account key to the slot new leases use.
	current map[string]*accountSlot
	// slots holds every slot still owning sessions, including closing
	// ones that wait for their leased sessions to come back.
	slots map[*accountSlot]bool
	// total counts every session the pool owns: idle, leased, watching
	// and being connected.
	total int
	// globalWaiters wait for room under MaxTotal.
	globalWaiters []chan struct{}
	closed        bool
	// watchSeq orders watch sessions by registration.
	watchSeq uint64
	// health holds the accounts whose server is not answering, or that
	// have health subscribers (health.go).
	health map[string]*accountHealth
	// downs numbers the transitions to unreachable, across accounts, so
	// each outage has its own (health.go).
	downs uint64
	// probing holds the accounts with a probe running (probe.go).
	probing map[string]bool
	// probed holds when each account's last probe ended, so admitLocked
	// can tell a watched account (no trial leases) from an unwatched one.
	// The reaper drops entries older than ProbedRecently (probe.go).
	probed map[string]time.Time
	// quirks holds what sessions learnt about each server, by host:port
	// (quirksFor).
	quirks map[string]*imap.ServerQuirks
	// quiet holds the IDs of the accounts marked unreachable, read by
	// quietHandler without p.mu (health.go, log.go). Written under p.mu
	// with the health state.
	quiet sync.Map

	stop     chan struct{}
	reaperWG sync.WaitGroup

	// bgCtx ends when the pool closes; Warm's goroutines use it and are
	// counted in bgWG.
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// accountSlot holds one account's sessions for one set of credentials.
type accountSlot struct {
	key       string
	accountID string
	userID    string
	// cfg is the account's session config, for Warm.
	cfg imap.SessionConfig
	// warming is set while Warm is opening sessions for this slot.
	warming bool

	idle     []idleSession // LIFO: the warmest session is lent first
	inUse    int           // leased plus being connected
	watching int           // watch sessions, including ones being connected
	// probing counts probe connections being opened or checked; they may
	// take the slot one past PerAccount (probe.go).
	probing int
	// watchers are the open watch sessions, closed with the slot, each
	// with the order it registered in (the lowest is the oldest).
	watchers map[*imap.Session]uint64
	waiters  []chan struct{} // FIFO
	closing  bool
	// cancelers end this slot's in-flight leases and lease connects when
	// the account goes unreachable (health.go).
	cancelers map[*canceler]struct{}

	// Connect backoff after failures that aren't credential rejections.
	failures int
	retryAt  time.Time
	lastErr  error
}

type idleSession struct {
	s     *imap.Session
	since time.Time
}

func (sl *accountSlot) count() int {
	return len(sl.idle) + sl.inUse + sl.watching + sl.probing
}

// New starts a pool. Zero fields of cfg get their defaults.
func New(cfg Config) *Pool {
	cfg = cfg.withDefaults()
	p := &Pool{
		cfg:     cfg,
		now:     time.Now,
		current: make(map[string]*accountSlot),
		slots:   make(map[*accountSlot]bool),
		health:  make(map[string]*accountHealth),
		probing: make(map[string]bool),
		probed:  make(map[string]time.Time),
		quirks:  make(map[string]*imap.ServerQuirks),
		stop:    make(chan struct{}),
	}
	p.connect = p.dial
	p.bgCtx, p.bgCancel = context.WithCancel(context.Background())
	p.reaperWG.Add(1)
	go p.reap()
	return p
}

// Config returns the effective configuration.
func (p *Pool) Config() Config { return p.cfg }

func (p *Pool) dial(ctx context.Context, cfg imap.SessionConfig, watching bool) (*imap.Session, error) {
	s := &imap.Session{Logger: p.sessionLogger(cfg.AccountID), Quirks: p.quirksFor(cfg)}
	if watching {
		s.EnableUnilateralNotifications()
	}
	if err := s.Connect(ctx, cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// quirksFor returns the ServerQuirks shared by every session to cfg's
// server.
func (p *Pool) quirksFor(cfg imap.SessionConfig) *imap.ServerQuirks {
	key := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.quirks[key]
	if !ok {
		q = &imap.ServerQuirks{}
		p.quirks[key] = q
	}
	return q
}

// accountKey is the account ID plus a SHA-256 fingerprint of everything
// that decides which server and mailbox a session is logged in to. The
// fingerprint never leaves memory and is never logged.
func accountKey(cfg imap.SessionConfig) string {
	h := sha256.New()
	for _, part := range []string{cfg.Host, strconv.Itoa(cfg.Port), string(cfg.TLSMode), cfg.Username, cfg.Secret} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return cfg.AccountID + ":" + hex.EncodeToString(h.Sum(nil))
}

// slotLocked returns the current slot for cfg, creating it if needed.
func (p *Pool) slotLocked(userID string, cfg imap.SessionConfig) *accountSlot {
	key := accountKey(cfg)
	if sl, ok := p.current[key]; ok {
		return sl
	}
	sl := &accountSlot{key: key, accountID: cfg.AccountID, userID: userID, cfg: cfg}
	p.current[key] = sl
	p.slots[sl] = true
	return sl
}

// Lease lends a logged-in session for cfg's account to one request. It
// reuses an idle session when one exists, connects a new one when the
// account is under its limit, and otherwise waits, in arrival order, until
// one is returned or ctx ends. While the account's server is known not to
// answer it fails at once with an *imap.ErrUnavailable wrapping
// ErrNotAnswering (health.go). The caller must Close the lease.
func (p *Pool) Lease(ctx context.Context, userID string, cfg imap.SessionConfig) (*Lease, error) {
	// trial is set once the gate let this lease through to try an
	// unreachable server again (admitLocked).
	trial := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}
		if !trial {
			ok, isTrial := p.admitLocked(cfg.AccountID)
			if !ok {
				p.mu.Unlock()
				return nil, notAnswering()
			}
			trial = isTrial
		}
		sl := p.slotLocked(userID, cfg)

		// An idle session: check it outside the lock, then lend it. A trial
		// checks it whatever its age: the server was not answering.
		if n := len(sl.idle); n > 0 {
			is := sl.idle[n-1]
			sl.idle = sl.idle[:n-1]
			sl.inUse++
			p.mu.Unlock()

			if reason := p.checkIdle(ctx, sl.accountID, is, trial); reason != "" {
				p.discard(sl, is.s, reason)
				continue
			}
			is.s.ResetSelection()
			p.debug("imap pool: session reused", sl.accountID)
			return p.newLease(sl, is.s), nil
		}

		// Room for a new session under the account's limit.
		if sl.count() < p.cfg.PerAccount {
			if now := p.now(); now.Before(sl.retryAt) {
				err := sl.lastErr
				p.mu.Unlock()
				return nil, fmt.Errorf("imap pool: not reconnecting yet after a failed connect: %w", err)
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
					return nil, err
				}
				continue
			}
			sl.inUse++
			p.total++
			// The connect ends early if the account goes unreachable
			// meanwhile. A trial runs while it already is, and is the one
			// connect meant to find out.
			connCtx, cancel := context.WithCancelCause(ctx)
			var c *canceler
			if !trial {
				c = p.addCancelerLocked(sl, cancel)
			}
			p.mu.Unlock()

			s, err := p.connectFor(connCtx, sl, cfg, false)
			if c != nil {
				p.removeCanceler(sl, c)
			}
			byHealth := cancelledByHealth(ctx, connCtx)
			cancel(nil)
			if err != nil {
				if byHealth {
					return nil, notAnswering()
				}
				return nil, err
			}
			return p.newLease(sl, s), nil
		}

		// At the limit: wait for a session to come back.
		ch := make(chan struct{}, 1)
		sl.waiters = append(sl.waiters, ch)
		p.mu.Unlock()
		if err := p.wait(ctx, ch, func() { removeWaiterLocked(sl, ch) }); err != nil {
			return nil, err
		}
	}
}

// connectFor connects a new session for sl, whose inUse (or watching) and
// p.total the caller already raised. On failure it lowers them again.
func (p *Pool) connectFor(ctx context.Context, sl *accountSlot, cfg imap.SessionConfig, watching bool) (*imap.Session, error) {
	epoch := p.healthEpoch(sl.accountID)
	s, err := p.login(ctx, sl.userID, cfg, watching)
	if err != nil && ctx.Err() != nil {
		// The request gave up; not the server's fault.
		p.mu.Lock()
		p.giveBackLocked(sl, watching)
		p.mu.Unlock()
		return nil, err
	}

	var reauth *imap.ErrReauthRequired
	p.mu.Lock()
	if err != nil {
		p.giveBackLocked(sl, watching)
		if errors.As(err, &reauth) {
			// The server rejected the credentials: every other session
			// of this account is suspect too.
			idle := p.closeSlotsLocked(func(o *accountSlot) bool { return o.accountID == sl.accountID })
			p.mu.Unlock()
			p.closeAll(idle, "reauth")
			return nil, err
		}
		var unavailable *imap.ErrUnavailable
		serverDown := errors.As(err, &unavailable)
		sl.failures++
		backoff := time.Second << min(sl.failures-1, 10)
		if backoff > p.cfg.MaxBackoff {
			backoff = p.cfg.MaxBackoff
		}
		sl.retryAt = p.now().Add(backoff)
		sl.lastErr = err
		// Waiters re-check and get the error instead of piling up.
		wakeAllLocked(sl)
		p.mu.Unlock()
		p.debug("imap pool: connect failed; backing off", sl.accountID, "backoff", backoff.String())
		if serverDown {
			// Refused, dropped or timed out: the server did not answer.
			// Other failures (a bad TLS mode) say nothing about it.
			p.markUnreachable(sl.accountID)
		}
		return nil, err
	}
	sl.failures, sl.retryAt, sl.lastErr = 0, time.Time{}, nil
	p.mu.Unlock()
	p.markReachable(sl.accountID, epoch)
	p.debug("imap pool: session opened", sl.accountID, "watching", watching)
	return s, nil
}

// login connects and logs in with cfg, unless StartLogin refuses it, and
// reports the result to StartLogin's done.
func (p *Pool) login(ctx context.Context, userID string, cfg imap.SessionConfig, watching bool) (*imap.Session, error) {
	var done func(error)
	if p.cfg.StartLogin != nil {
		var err error
		if done, err = p.cfg.StartLogin(userID, cfg); err != nil {
			return nil, err
		}
	}
	s, err := p.connect(ctx, cfg, watching)
	if done != nil && (err == nil || ctx.Err() == nil) {
		done(err)
	}
	return s, err
}

// giveBackLocked undoes the counting for a session that was never opened.
func (p *Pool) giveBackLocked(sl *accountSlot, watching bool) {
	if watching {
		sl.watching--
	} else {
		sl.inUse--
	}
	p.total--
	p.forgetIfEmptyLocked(sl)
	wakeOneLocked(sl)
	p.wakeGlobalLocked()
}

// checkIdle decides whether an idle session can be lent: it must still be
// usable, and one idle longer than LivenessAfter (or any, with force) must
// answer a NOOP. It returns the reason to replace it, or "".
//
// A NOOP that answers marks the account reachable. One that fails changes
// nothing: one stale connection (a dead NAT entry) says little about the
// server, and the replacement's connect decides.
func (p *Pool) checkIdle(ctx context.Context, accountID string, is idleSession, force bool) string {
	if !is.s.Usable() {
		return "broken"
	}
	if force || p.now().Sub(is.s.LastUsed()) > p.cfg.LivenessAfter {
		epoch := p.healthEpoch(accountID)
		if err := is.s.Ping(ctx); err != nil {
			return "liveness check failed"
		}
		p.markReachable(accountID, epoch)
	}
	return ""
}

// wait blocks until ch is signalled or ctx ends. On ctx's end it runs
// remove (under p.mu) and, if the signal had already been sent, passes it
// on so no other waiter misses it.
func (p *Pool) wait(ctx context.Context, ch chan struct{}, remove func()) error {
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		p.mu.Lock()
		remove()
		select {
		case <-ch:
			// Signalled meanwhile: hand the wake-up on.
			for sl := range p.slots {
				wakeOneLocked(sl)
			}
			p.wakeGlobalLocked()
		default:
		}
		p.mu.Unlock()
		return ctx.Err()
	}
}

func removeWaiterLocked(sl *accountSlot, ch chan struct{}) {
	for i, w := range sl.waiters {
		if w == ch {
			sl.waiters = append(sl.waiters[:i], sl.waiters[i+1:]...)
			return
		}
	}
}

func (p *Pool) removeGlobalWaiterLocked(ch chan struct{}) {
	for i, w := range p.globalWaiters {
		if w == ch {
			p.globalWaiters = append(p.globalWaiters[:i], p.globalWaiters[i+1:]...)
			return
		}
	}
}

func wakeOneLocked(sl *accountSlot) {
	if len(sl.waiters) == 0 {
		return
	}
	ch := sl.waiters[0]
	sl.waiters = sl.waiters[1:]
	ch <- struct{}{}
}

func wakeAllLocked(sl *accountSlot) {
	for _, ch := range sl.waiters {
		ch <- struct{}{}
	}
	sl.waiters = nil
}

func (p *Pool) wakeGlobalLocked() {
	if len(p.globalWaiters) == 0 {
		return
	}
	ch := p.globalWaiters[0]
	p.globalWaiters = p.globalWaiters[1:]
	ch <- struct{}{}
}

// takeLRUIdleLocked removes the least recently used idle session of any
// account, for the global cap.
func (p *Pool) takeLRUIdleLocked() (idleSession, bool) {
	var (
		victimSlot *accountSlot
		victimIdx  = -1
	)
	for sl := range p.slots {
		for i, is := range sl.idle {
			if victimIdx < 0 || is.since.Before(victimSlot.idle[victimIdx].since) {
				victimSlot, victimIdx = sl, i
			}
		}
	}
	if victimIdx < 0 {
		return idleSession{}, false
	}
	is := victimSlot.idle[victimIdx]
	victimSlot.idle = append(victimSlot.idle[:victimIdx], victimSlot.idle[victimIdx+1:]...)
	p.total--
	p.forgetIfEmptyLocked(victimSlot)
	return is, true
}

// release takes back a leased session: idle again if it is still usable
// and its slot is open, otherwise closed.
func (p *Pool) release(sl *accountSlot, s *imap.Session) {
	usable := s.Usable()

	p.mu.Lock()
	if usable && !sl.closing && !p.closed {
		sl.inUse--
		sl.idle = append(sl.idle, idleSession{s: s, since: p.now()})
		wakeOneLocked(sl)
		p.wakeGlobalLocked()
		p.mu.Unlock()
		return
	}
	reason := "broken"
	switch {
	case p.closed:
		reason = "shutdown"
	case sl.closing:
		reason = "closing"
	}
	p.mu.Unlock()
	p.discard(sl, s, reason)
}

// discard closes a leased session and frees its place in sl.
func (p *Pool) discard(sl *accountSlot, s *imap.Session, reason string) {
	p.mu.Lock()
	sl.inUse--
	p.total--
	p.forgetIfEmptyLocked(sl)
	wakeOneLocked(sl)
	p.wakeGlobalLocked()
	p.mu.Unlock()
	p.closeSession(s, sl.accountID, reason)
}

// forgetIfEmptyLocked drops a closing slot once it owns no sessions.
func (p *Pool) forgetIfEmptyLocked(sl *accountSlot) {
	if sl.closing && sl.count() == 0 {
		delete(p.slots, sl)
	}
}

// closeSession logs s out (bounded by logoutTimeout) and closes it. A
// failed logout is logged, not returned: the session is gone either way.
// It is a Warn when the session looked healthy (the server or network
// misbehaved) and a Debug when it was already broken, where failing is
// expected.
func (p *Pool) closeSession(s *imap.Session, accountID, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), logoutTimeout)
	defer cancel()
	healthy := s.Usable()
	if err := s.Logout(ctx); err != nil {
		if healthy {
			p.cfg.Logger.Warn("imap pool: logout failed", "accountID", accountID, "reason", reason, "error", err)
		} else {
			p.debug("imap pool: logout of unusable session failed", accountID, "reason", reason, "error", err)
		}
	}
	p.debug("imap pool: session closed", accountID, "reason", reason)
}

func (p *Pool) closeAll(sessions []idleSession, reason string) {
	var wg sync.WaitGroup
	for _, is := range sessions {
		wg.Add(1)
		go func(is idleSession) {
			defer wg.Done()
			p.closeSession(is.s, "", reason)
		}(is)
	}
	wg.Wait()
}

// Stats reports accountID's sessions across all its slots: idle, leased
// (including ones being connected) and watching.
func (p *Pool) Stats(accountID string) (idle, inUse, watching int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for sl := range p.slots {
		if sl.accountID != accountID {
			continue
		}
		idle += len(sl.idle)
		inUse += sl.inUse
		watching += sl.watching
	}
	return idle, inUse, watching
}

// Total reports how many sessions the pool owns.
func (p *Pool) Total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.total
}

// Close shuts the pool down: idle sessions are logged out now, leased ones
// when they are returned, and waiting leases get ErrClosed.
func (p *Pool) Close(ctx context.Context) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	close(p.stop)
	idle := p.closeSlotsLocked(func(*accountSlot) bool { return true })
	for _, ch := range p.globalWaiters {
		ch <- struct{}{}
	}
	p.globalWaiters = nil
	p.mu.Unlock()

	p.reaperWG.Wait()
	p.bgCancel()
	p.bgWG.Wait()
	done := make(chan struct{})
	go func() {
		p.closeAll(idle, "shutdown")
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// closeSlotsLocked marks every slot matching match as closing, takes its
// idle sessions out of the pool and wakes its waiters, who then get a
// fresh slot. Leased and watching sessions are closed when they come back.
// The caller closes the returned sessions after unlocking.
func (p *Pool) closeSlotsLocked(match func(*accountSlot) bool) []idleSession {
	var idle []idleSession
	for sl := range p.slots {
		if !match(sl) {
			continue
		}
		sl.closing = true
		if p.current[sl.key] == sl {
			delete(p.current, sl.key)
		}
		idle = append(idle, sl.idle...)
		p.total -= len(sl.idle)
		sl.idle = nil
		// Watch sessions end now; their watcher sees the error and releases
		// them (which frees their places).
		for w := range sl.watchers {
			go w.Abort() // never block on a socket while holding p.mu
		}
		wakeAllLocked(sl)
		p.forgetIfEmptyLocked(sl)
	}
	if len(idle) > 0 {
		p.wakeGlobalLocked()
	}
	return idle
}

func (p *Pool) debug(msg, accountID string, attrs ...any) {
	p.cfg.Logger.Debug(msg, append([]any{"accountID", accountID}, attrs...)...)
}

// Warm opens sessions for accountID in the background, until the account
// holds n (idle, leased and watching together; at most its limit). It uses
// the credentials of the account's current slot and does nothing for an
// account the pool hasn't lent a session for yet, or one already warming.
// A request that would gain from several sessions (deferred previews) asks
// for them here instead of opening them itself, so it never waits on a
// login (specs/010 SC-003).
func (p *Pool) Warm(accountID string, n int) {
	p.mu.Lock()
	var sl *accountSlot
	for _, s := range p.current {
		if s.accountID == accountID {
			sl = s
			break
		}
	}
	n = min(n, p.cfg.PerAccount)
	if sl == nil || p.closed || sl.warming || sl.count() >= n {
		p.mu.Unlock()
		return
	}
	sl.warming = true
	p.bgWG.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.bgWG.Done()
		defer func() {
			p.mu.Lock()
			sl.warming = false
			p.mu.Unlock()
		}()
		for {
			p.mu.Lock()
			if p.closed || sl.closing || sl.count() >= n || p.total >= p.cfg.MaxTotal || p.now().Before(sl.retryAt) || p.unreachableLocked(sl.accountID) {
				p.mu.Unlock()
				return
			}
			sl.inUse++
			p.total++
			p.mu.Unlock()

			s, err := p.connectFor(p.bgCtx, sl, sl.cfg, false)
			if err != nil {
				return
			}
			p.debug("imap pool: session opened ahead of need", sl.accountID)
			p.release(sl, s)
		}
	}()
}
