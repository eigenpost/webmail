package live

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// watch is one (account, folder) being watched.
type watch struct {
	h         *Hub
	key       string
	userID    string
	accountID string
	folder    string
	cancel    context.CancelFunc
	seq       uint64
	// after, when set, is the done channel of the watch this one replaced:
	// it connects once that one has released its session.
	after <-chan struct{}

	ready chan struct{} // closed once the first snapshot is taken
	done  chan struct{} // closed when the watch has ended
	// wake ends a restart backoff early: the server answers again.
	wake chan struct{}

	// refs, held, unrefAt and stopTimer are guarded by h.mu. held counts
	// the notifiers among refs.
	refs      int
	held      int
	unrefAt   time.Time // when refs last dropped to 0
	stopTimer *time.Timer

	mu sync.Mutex
	// cfg is the session config the watch connects with; a restart
	// replaces it with the account's current one.
	cfg   imap.SessionConfig
	subs  map[*subscriber]bool
	ring  *ring
	ended bool
	err   error

	// What the run loop is doing, for restartNow.
	phase       watchPhase
	connectedAt time.Time          // when the current session connected
	stopAttempt context.CancelFunc // ends the current attempt
	restart     bool               // the current attempt was ended by restartNow
}

// watchPhase is where a watch's run loop is.
type watchPhase int

func (h *Hub) newWatch(key, userID string, cfg imap.SessionConfig, folder string, after <-chan struct{}) *watch {
	ctx, cancel := context.WithCancel(h.ctx)
	h.watchSeq++
	w := &watch{
		h:         h,
		key:       key,
		userID:    userID,
		accountID: cfg.AccountID,
		cfg:       cfg,
		folder:    folder,
		cancel:    cancel,
		seq:       h.watchSeq,
		after:     after,
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
		wake:      make(chan struct{}, 1),
		subs:      make(map[*subscriber]bool),
		ring:      newRing(h.cfg.RecoveryWindow, h.nextID.Load()),
	}
	h.wg.Add(1)
	go w.run(ctx)
	return w
}

// config returns the session config the watch currently uses.
func (w *watch) config() (string, imap.SessionConfig) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.userID, w.cfg
}

// refresh reads the account's current settings before a restart. It
// reports false when the watch must end instead.
func (w *watch) refresh(ctx context.Context) bool {
	h := w.h
	if h.resolve == nil {
		return true
	}
	cfg, err := h.resolve(ctx, w.userID, w.accountID)
	if err != nil {
		if ctx.Err() == nil {
			h.logger.Info("live: watch ended: account could not be resolved", "accountID", w.accountID, "error", err)
		}
		return false
	}
	w.mu.Lock()
	w.cfg = cfg
	w.mu.Unlock()
	return true
}

// emit gives e the next id, keeps it for replay and sends it to every
// stream. A stream whose buffer is full is ended instead of blocking the
// watch; it reconnects with Last-Event-ID.
func (w *watch) emit(typ string, data any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	e := Event{ID: w.h.nextID.Add(1), Type: typ, Data: data}
	w.ring.add(e, w.h.now())
	for sub := range w.subs {
		if !sub.send(e) {
			delete(w.subs, sub)
			sub.drop()
		}
	}
}

// broadcast sends e, an event outside the replayable sequence (no id), to
// every stream, without keeping it. A stream whose buffer is full is ended,
// as in emit.
func (w *watch) broadcast(e Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for sub := range w.subs {
		if !sub.send(e) {
			delete(w.subs, sub)
			sub.drop()
		}
	}
}

// restartNow restarts the watch at once because its account's server
// answers again after not answering since downSince: a
// watch waiting out its restart backoff reconnects now, and one still on a
// session from before downSince reconnects, since that session may have
// missed changes. Either way it sends "reload". A watch connecting, or on a
// session made since, is left alone: it already sends "reload" if it had
// started.
func (w *watch) restartNow(downSince time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch w.phase {
	case phaseBackoff:
		select {
		case w.wake <- struct{}{}:
		default:
		}
	case phaseRunning:
		if w.connectedAt.After(downSince) {
			return
		}
		w.restart = true
		w.stopAttempt()
	case phaseBetween, phaseConnecting:
	}
}

// setPhase records where the run loop is; a new attempt passes its cancel.
func (w *watch) setPhase(phase watchPhase, stopAttempt context.CancelFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.phase = phase
	switch phase {
	case phaseConnecting:
		w.stopAttempt, w.restart = stopAttempt, false
	case phaseRunning:
		w.connectedAt = w.h.now()
	case phaseBackoff:
		// A wake from before this backoff is stale.
		select {
		case <-w.wake:
		default:
		}
	case phaseBetween:
	}
}

// endAttempt records that the current attempt is over and reports whether
// restartNow ended it.
func (w *watch) endAttempt() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	restart := w.restart
	w.phase, w.stopAttempt, w.restart = phaseBetween, nil, false
	return restart
}

// end stops delivering: every stream's channel is closed.
func (w *watch) end(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return
	}
	w.ended, w.err = true, err
	for sub := range w.subs {
		delete(w.subs, sub)
		sub.drop()
	}
}

// run keeps a session watching the folder until ctx ends, restarting with
// backoff after a failure. After a restart it sends "reload": changes made
// meanwhile are unknown.
func (w *watch) run(ctx context.Context) {
	h := w.h
	defer h.wg.Done()
	defer close(w.done)
	defer func() {
		h.mu.Lock()
		if h.watches[w.key] == w {
			delete(h.watches, w.key)
		}
		h.mu.Unlock()
	}()

	if w.after != nil {
		select {
		case <-w.after:
		case <-ctx.Done():
		}
	}

	inbox := h.joinInbox(w)
	defer h.leaveInbox(w, inbox)
	probe := h.joinProber(w)
	defer h.leaveProber(w, probe)

	started := false
	backoff := h.minBackoff
	for attempt := 0; ctx.Err() == nil; attempt++ {
		if attempt > 0 && !w.refresh(ctx) {
			break
		}
		userID, cfg := w.config()
		attemptCtx, stopAttempt := context.WithCancel(ctx)
		w.setPhase(phaseConnecting, stopAttempt)
		sess, release, err := h.pool.Watch(attemptCtx, userID, cfg)
		if err == nil {
			w.setPhase(phaseRunning, nil)
			var healthy bool
			healthy, err = w.watchOn(attemptCtx, sess, inbox, started)
			release()
			if healthy {
				started = true
				backoff = h.minBackoff
			}
		}
		restart := w.endAttempt()
		stopAttempt()
		if ctx.Err() != nil {
			break
		}
		if restart {
			// The server answers again: reconnect now, and send reload.
			continue
		}
		var reauth *imap.ErrReauthRequired
		switch {
		case errors.Is(err, imap.ErrFolderGone):
			if started {
				w.emit(EventFolderGone, FolderData{Folder: w.folder})
			}
			w.end(err)
			w.markReady()
			return
		case errors.As(err, &reauth), errors.Is(err, pool.ErrClosed):
			// The streams reconnect and resolve the account afresh.
			w.end(err)
			w.markReady()
			return
		}
		// While the account is unreachable the pool has logged why, once;
		// a retry per backoff would only repeat it.
		level := slog.LevelInfo
		if !h.pool.Reachable(w.accountID) {
			level = slog.LevelDebug
		}
		h.logger.Log(ctx, level, "live: watch interrupted; restarting", "accountID", w.accountID, "backoff", backoff.String(), "error", err)
		w.setPhase(phaseBackoff, nil)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-w.wake: // the server answers again
		}
		timer.Stop()
		w.setPhase(phaseBetween, nil)
		backoff = min(backoff*2, h.maxBackoff)
	}
	w.end(ctx.Err())
	w.markReady()
}

func (w *watch) markReady() {
	select {
	case <-w.ready:
	default:
		close(w.ready)
	}
}

// watchOn watches on one session until it fails. healthy reports whether it
// got as far as a first snapshot (the restart backoff then resets).
func (w *watch) watchOn(ctx context.Context, sess *imap.Session, inbox *inboxPoller, restarted bool) (healthy bool, err error) {
	h := w.h
	state, _, err := sess.FolderDelta(ctx, w.folder, nil)
	if err != nil {
		return false, err
	}
	if restarted {
		w.emit(EventReload, ReloadData{Folder: w.folder, Reason: "watch restarted"})
	}
	w.markReady()

	idle := sess.SupportsIdle()
	refresh := h.idleRefresh
	if sess.IdleNotificationsDelayed() {
		refresh = h.delayedIdleRefresh
	}
	var ticker *time.Ticker
	if !idle {
		ticker = time.NewTicker(h.cfg.PollInterval)
		defer ticker.Stop()
	}
	for {
		woken := true
		if idle {
			woken, err = sess.WaitForChange(ctx, refresh)
			if err != nil {
				return true, err
			}
		} else {
			select {
			case <-ctx.Done():
				return true, ctx.Err()
			case <-ticker.C:
			}
		}
		if woken && h.debounce > 0 {
			select {
			case <-ctx.Done():
				return true, ctx.Err()
			case <-time.After(h.debounce):
			}
		}

		next, delta, err := sess.FolderDelta(ctx, w.folder, &state)
		if err != nil {
			return true, err
		}
		state = next
		if len(delta.New) > 0 && !delta.Reset {
			w.muteNew(ctx, state.UIDValidity, slices.Min(delta.New))
		}
		if w.emitDelta(delta, uint32(len(state.UIDs)), woken) && inbox != nil && strings.EqualFold(w.folder, "INBOX") {
			inbox.pollNow()
		}
	}
}

// emitDelta sends delta's events and reports whether anything changed.
// exists is the folder's message count in the state the delta led to; it
// rides on "new" and "removed". Without CONDSTORE a hint is sent only after
// an actual wake-up, not after the periodic IDLE refresh.
func (w *watch) emitDelta(d imap.FolderDelta, exists uint32, woken bool) bool {
	if d.Reset {
		w.emit(EventReload, ReloadData{Folder: w.folder, Reason: "folder reset"})
		return true
	}
	changed := false
	if len(d.New) > 0 {
		w.emit(EventNew, UIDsData{Folder: w.folder, UIDs: d.New, Exists: exists})
		changed = true
	}
	if len(d.Removed) > 0 {
		w.emit(EventRemoved, UIDsData{Folder: w.folder, UIDs: d.Removed, Exists: exists})
		changed = true
	}
	if len(d.Flags) > 0 {
		changes := make([]FlagChange, 0, len(d.Flags))
		for _, c := range d.Flags {
			changes = append(changes, FlagChange{UID: c.UID, Flags: c.Flags})
		}
		w.emit(EventFlags, FlagsData{Folder: w.folder, Changes: changes})
		changed = true
	}
	if d.FlagsUnknown && woken {
		w.emit(EventFlagsMayHaveChanged, FolderData{Folder: w.folder})
		changed = true
	}
	return changed
}

// muteCheckTimeout bounds the mute check of a watch's new mail, so a
// slow server delays the "new" event by at most this much.
const muteCheckTimeout = 15 * time.Second

// muteNew mutes the new mail from fromUID up that replies to a muted
// conversation, before "new" is sent, so the screen shows it already read.
// It runs on a session of its own: the watch's session must stay on its
// folder. A failure is logged and the mail shows as it came.
func (w *watch) muteNew(parent context.Context, uidValidity, fromUID uint32) {
	h := w.h
	ctx, cancel := context.WithTimeout(parent, muteCheckTimeout)
	defer cancel()
	userID, cfg := w.config()
	lease, err := h.pool.Lease(ctx, userID, cfg)
	if err != nil {
		if parent.Err() == nil {
			h.logger.Debug("live: watch: no session for the mute check", "accountID", w.accountID, "error", err)
		}
		return
	}
	defer func() {
		if cerr := lease.Close(ctx); cerr != nil {
			h.logger.Debug("live: watch: release session", "accountID", w.accountID, "error", cerr)
		}
	}()
	if _, err := h.muter.Check(ctx, lease, w.accountID, w.folder, uidValidity, fromUID); err != nil && parent.Err() == nil {
		h.logger.Debug("live: watch: mute check failed", "accountID", w.accountID, "folder", w.folder, "error", err)
	}
}
