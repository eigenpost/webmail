package pool

import (
	"context"
	"errors"
	"fmt"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Probes (specs/013 research.md R2): a NOOP that tells whether an
// account's mail server answers, on an idle session of the account or a
// fresh connection.
//
//   - A probe is not gated by the account's health and not held back by
//     the connect backoff: it is how the pool finds out the server is back.
//   - It may open one connection beyond PerAccount, so a busy account is
//     still checked, but stays under MaxTotal; at MaxTotal it is skipped.
//     An account runs one probe at a time.
//   - Its outcome sets health: an answer (OK, NO or BAD) marks the account
//     reachable; no answer within ProbeTimeout (connect included), a
//     refused or dropped connection marks it unreachable. A skipped probe,
//     a rejected login, the caller giving up and any other failure without
//     an answer change nothing.
//   - Early probe: a command on a leased session that makes no progress
//     for StallAfter starts one probe of its account on another connection
//     (Session.OnStall). If that probe fails, the account goes unreachable,
//     which cancels the stalled lease (health.go). Watch sessions never
//     start one: IDLE waits for news by design.
//   - An account probed within ProbedRecently gets no trial leases while
//     unreachable (health.go admitLocked): its prober is its way back.

// ErrProbeSkipped is returned, wrapping the reason, by a Probe that did not
// check the server for a reason on Imapio's side: the pool is closed
// (wraps ErrClosed), MaxTotal is reached, or another probe of the account
// is running. A skipped probe leaves the account's health as it was.
var ErrProbeSkipped = errors.New("imap pool: probe skipped")

var (
	errProbeRunning  = errors.New("another probe of this account is running")
	errProbeMaxTotal = errors.New("the pool's connection limit is reached")
	// errProbeDeadline is the cause of a probe's context ending at
	// ProbeTimeout, and is reported inside the *imap.ErrUnavailable then.
	errProbeDeadline = errors.New("imap pool: probe: mail server did not answer in time")
)

func probeSkipped(reason error) error {
	return fmt.Errorf("%w: %w", ErrProbeSkipped, reason)
}

// Probe checks whether cfg's account's mail server answers: a NOOP on one
// of the account's idle sessions, or else on a fresh connection, within
// ProbeTimeout in all (connect included). It returns nil when the server
// answered, an *imap.ErrUnavailable when it did not (the account is then
// marked unreachable), an error wrapping ErrProbeSkipped when it did not
// check (nothing changes), or ctx's error when the caller gave up first.
// A fresh connection is kept as an idle session afterwards while the
// account is under PerAccount, and closed otherwise.
func (p *Pool) Probe(ctx context.Context, userID string, cfg imap.SessionConfig) error {
	p.mu.Lock()
	if err := p.reserveProbeLocked(cfg.AccountID); err != nil {
		p.mu.Unlock()
		return err
	}
	p.mu.Unlock()
	defer p.endProbe(cfg.AccountID)
	return p.probe(ctx, userID, cfg)
}

// reserveProbeLocked claims accountID's single probe turn.
func (p *Pool) reserveProbeLocked(accountID string) error {
	if p.closed {
		return probeSkipped(ErrClosed)
	}
	if p.probing[accountID] {
		return probeSkipped(errProbeRunning)
	}
	p.probing[accountID] = true
	return nil
}

// endProbe gives back accountID's probe turn and records when it ended
// (Pool.probed), whatever the outcome: the account has a prober.
func (p *Pool) endProbe(accountID string) {
	p.mu.Lock()
	delete(p.probing, accountID)
	p.probed[accountID] = p.now()
	p.mu.Unlock()
}

// earlyProbe starts a probe of sl's account in the background, unless one
// is already running, the pool is closed, or sl is (its credentials
// changed: a probe with them would only test the old ones). It is a leased
// session's stall handler (newLease), so it never blocks.
func (p *Pool) earlyProbe(sl *accountSlot) {
	userID, cfg := sl.userID, sl.cfg
	p.mu.Lock()
	if sl.closing || p.reserveProbeLocked(cfg.AccountID) != nil {
		p.mu.Unlock()
		return
	}
	p.bgWG.Add(1)
	p.mu.Unlock()

	p.debug("imap pool: command stalled; probing the server", cfg.AccountID)
	go func() {
		defer p.bgWG.Done()
		defer p.endProbe(cfg.AccountID)
		if err := p.probe(p.bgCtx, userID, cfg); err != nil {
			p.debug("imap pool: early probe failed", cfg.AccountID, "error", err)
		}
	}()
}

// probe does Probe's work once the account's probe turn is claimed.
func (p *Pool) probe(ctx context.Context, userID string, cfg imap.SessionConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeoutCause(ctx, p.cfg.ProbeTimeout, errProbeDeadline)
	defer cancel()
	epoch := p.healthEpoch(cfg.AccountID)

	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return probeSkipped(ErrClosed)
		}
		sl := p.slotLocked(userID, cfg)

		// An idle session: borrowed as a lease would, for one NOOP, so a
		// waiting request gets it back within ProbeTimeout at worst.
		if n := len(sl.idle); n > 0 {
			is := sl.idle[n-1]
			sl.idle = sl.idle[:n-1]
			sl.inUse++
			p.mu.Unlock()

			err := is.s.Ping(probeCtx)
			if err == nil {
				p.release(sl, is.s)
				p.markReachable(sl.accountID, epoch)
				return nil
			}
			failed := is.s.ConnectionFailed()
			p.discard(sl, is.s, "probe failed")
			if probeCtx.Err() != nil || serverAnswered(err) {
				return p.probeFailed(ctx, probeCtx, sl.accountID, epoch, failed, err)
			}
			// It failed at once without an answer: one stale connection
			// (closed by the server or a NAT while idle) says little about
			// the server. The next idle session or a fresh connect decides.
			continue
		}

		// A fresh connection, beyond PerAccount if need be.
		if p.total >= p.cfg.MaxTotal {
			p.mu.Unlock()
			return probeSkipped(errProbeMaxTotal)
		}
		sl.probing++
		p.total++
		p.mu.Unlock()
		return p.probeFresh(ctx, probeCtx, sl, cfg, epoch)
	}
}

// probeFresh connects a new session for sl, whose probing and p.total the
// caller already raised, and sends it a NOOP.
func (p *Pool) probeFresh(ctx, probeCtx context.Context, sl *accountSlot, cfg imap.SessionConfig, epoch uint64) error {
	s, err := p.connect(probeCtx, cfg, false)
	if err == nil || probeCtx.Err() == nil {
		if p.cfg.OnLogin != nil {
			p.cfg.OnLogin(sl.userID, sl.accountID, err)
		}
	}
	if err != nil {
		p.mu.Lock()
		p.dropProbeLocked(sl)
		var reauth *imap.ErrReauthRequired
		if errors.As(err, &reauth) && probeCtx.Err() == nil {
			// Rejected credentials say nothing about the server, but make
			// every session of the account suspect, as for a lease
			// (connectFor, FR-008).
			idle := p.closeSlotsLocked(func(o *accountSlot) bool { return o.accountID == sl.accountID })
			p.mu.Unlock()
			p.closeAll(idle, "reauth")
			return err
		}
		p.mu.Unlock()
		var unavailable *imap.ErrUnavailable
		return p.probeFailed(ctx, probeCtx, sl.accountID, epoch, errors.As(err, &unavailable), err)
	}

	if err := s.Ping(probeCtx); err != nil {
		failed := s.ConnectionFailed()
		p.mu.Lock()
		p.dropProbeLocked(sl)
		p.mu.Unlock()
		p.closeSession(s, sl.accountID, "probe failed")
		return p.probeFailed(ctx, probeCtx, sl.accountID, epoch, failed, err)
	}
	p.markReachable(sl.accountID, epoch)
	p.keepProbed(sl, s)
	return nil
}

// probeFailed turns a failed probe step into Probe's result and the
// account's health: the caller giving up changes nothing; no answer by the
// deadline, or a failed connection (serverDown), marks it unreachable; a
// NO or BAD is an answer and marks it reachable; any other failure got no
// answer and changes nothing.
func (p *Pool) probeFailed(ctx, probeCtx context.Context, accountID string, epoch uint64, serverDown bool, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case probeCtx.Err() != nil:
		p.debug("imap pool: probe got no answer in time", accountID, "timeout", p.cfg.ProbeTimeout.String(), "error", err)
		p.markUnreachable(accountID)
		return &imap.ErrUnavailable{Err: errProbeDeadline}
	case serverDown:
		p.markUnreachable(accountID)
		var unavailable *imap.ErrUnavailable
		if errors.As(err, &unavailable) {
			return err
		}
		return &imap.ErrUnavailable{Err: err}
	case serverAnswered(err):
		// The server answered, if not with OK: it is there.
		p.markReachable(accountID, epoch)
		return err
	default:
		p.debug("imap pool: probe failed without an answer; health unchanged", accountID, "error", err)
		return err
	}
}

// serverAnswered reports whether err is the server's tagged NO or BAD
// reply: it answered, if not with OK.
func serverAnswered(err error) bool {
	var answer *goimap.Error
	return errors.As(err, &answer)
}

// dropProbeLocked undoes the counting for a probe connection that failed.
func (p *Pool) dropProbeLocked(sl *accountSlot) {
	sl.probing--
	p.total--
	p.forgetIfEmptyLocked(sl)
	wakeOneLocked(sl)
	p.wakeGlobalLocked()
}

// keepProbed keeps a probe's healthy fresh session as an idle one while
// sl is under PerAccount and open, and closes it otherwise.
func (p *Pool) keepProbed(sl *accountSlot, s *imap.Session) {
	p.mu.Lock()
	sl.probing--
	sl.failures, sl.retryAt, sl.lastErr = 0, time.Time{}, nil
	if !p.closed && !sl.closing && sl.count() < p.cfg.PerAccount {
		sl.idle = append(sl.idle, idleSession{s: s, since: p.now()})
		wakeOneLocked(sl)
		p.wakeGlobalLocked()
		p.mu.Unlock()
		return
	}
	p.total--
	p.forgetIfEmptyLocked(sl)
	wakeOneLocked(sl)
	p.wakeGlobalLocked()
	p.mu.Unlock()
	p.closeSession(s, sl.accountID, "probe connection beyond the limit")
}
