package live

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// folderState is what a worker last read of one folder.
type folderState struct {
	uidValidity uint32
	uidNext     uint32
	unseen      uint32
}

// accountNotifier is a notifier's worker for one account. Each account has
// its own, so one slow or unreachable server never holds up another's
// notifications.
type accountNotifier struct {
	n           *notifier
	accountID   string
	cancel      context.CancelFunc
	unsubscribe func()
	// firstPending is guarded by n.mu.
	firstPending bool

	// resume holds the resume points by folder not yet used, until the
	// first round that reaches the server; only the worker's goroutine
	// uses it.
	resume map[string]FolderPosition

	wake      chan struct{} // choices changed, or the server answers again: a full round
	inboxWake chan struct{} // the held Inbox watch saw a change, or ended

	mu      sync.Mutex
	cfg     imap.SessionConfig
	folders []string
	// holdGen numbers the Inbox holds; inboxEnded is set when the current
	// one ended, so an old hold's end is not taken for the new one's.
	holdGen    int
	inboxEnded bool
}

// update gives the worker the account's current settings and choices.
func (w *accountNotifier) update(cfg imap.SessionConfig, folders []string) {
	w.mu.Lock()
	w.cfg, w.folders = cfg, folders
	w.mu.Unlock()
	signal(w.wake)
}

func (w *accountNotifier) settings() (imap.SessionConfig, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg, w.folders
}

// healthChanged is the pool's health callback; it must not block.
func (w *accountNotifier) healthChanged(reachable bool) {
	w.n.serverChanged(w, reachable)
}

// holdInbox holds the hub's Inbox watch of the account.
func (w *accountNotifier) holdInbox(cfg imap.SessionConfig, makeRoom bool) (func(), bool) {
	w.mu.Lock()
	w.holdGen++
	gen := w.holdGen
	w.inboxEnded = false
	w.mu.Unlock()
	return w.n.h.holdWatch(w.n.userID, cfg, "INBOX", makeRoom, func(e Event, ended bool) {
		if ended {
			w.mu.Lock()
			if w.holdGen == gen {
				w.inboxEnded = true
			}
			w.mu.Unlock()
		} else if e.Type == EventServer {
			// The account's health comes from the pool directly.
			return
		}
		signal(w.inboxWake)
	})
}

// takeInboxEnded reports, once, that the current Inbox hold ended.
func (w *accountNotifier) takeInboxEnded() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ended := w.inboxEnded
	w.inboxEnded = false
	return ended
}

// sameServer reports whether a and b log in to the same mailbox the same
// way (SessionConfig holds a func, so it can't be compared whole).
func sameServer(a, b imap.SessionConfig) bool {
	return a.Host == b.Host && a.Port == b.Port && a.TLSMode == b.TLSMode && a.Username == b.Username && a.Secret == b.Secret
}

// run watches the account until ctx ends.
func (w *accountNotifier) run(ctx context.Context) {
	h := w.n.h
	defer h.wg.Done()
	defer w.unsubscribe()

	var (
		release  func() // the Inbox hold, nil when none
		cfg      imap.SessionConfig
		chosen   []string
		roles    map[string]bool         // folders that never notify, by name; nil until read
		gone     = make(map[string]bool) // chosen folders the server says don't exist
		refused  bool                    // the credentials were refused: wait for new ones
		mayEvict = true                  // a first hold may end another watch; a retry may not
		state    = make(map[string]*folderState)
	)
	defer func() {
		if release != nil {
			release()
		}
	}()

	ticker := time.NewTicker(h.notifyEvery)
	defer ticker.Stop()
	reread, inboxOnly := true, false
	for {
		if reread {
			next, folders := w.settings()
			if !sameServer(next, cfg) {
				if release != nil {
					release()
					release = nil
				}
				refused, mayEvict = false, true
			}
			cfg, chosen = next, folders
			roles = nil
			clear(gone)
		}
		if release != nil && w.takeInboxEnded() {
			// Evicted, or the watch failed: the rounds cover the Inbox
			// until a watch can be held without ending another.
			release()
			release = nil
			mayEvict = false
		}

		if !refused {
			res := w.round(ctx, cfg, chosen, &roles, gone, state, inboxOnly)
			refused = res.refused
			wantInbox := !refused && slices.Contains(res.watched, "INBOX")
			switch {
			case release != nil && !wantInbox:
				release()
				release = nil
			case release == nil && wantInbox && !inboxOnly:
				// Not on the Inbox watch's own wake-ups: a watch that just
				// ended for refused credentials would be retried at once.
				if r, held := w.holdInbox(cfg, mayEvict); held {
					release = r
				}
			}
		}

		reread, inboxOnly = false, false
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.wake:
			reread = true
		case <-w.inboxWake:
			inboxOnly = true
		}
	}
}

// roundResult is what one round found.
type roundResult struct {
	// watched are the folders the account notifies for now.
	watched []string
	// refused is set when the server refused the account's credentials.
	refused bool
}

// round reads the account's notified folders on one pooled session (the
// Inbox alone when inboxOnly), records arrivals, and reports the counts.
// roles is read on the first round that needs it; folders the server says
// don't exist are added to gone and dropped.
func (w *accountNotifier) round(ctx context.Context, cfg imap.SessionConfig, chosen []string, roles *map[string]bool, gone map[string]bool, state map[string]*folderState, inboxOnly bool) roundResult {
	n := w.n
	h := n.h
	var res roundResult
	if len(chosen) == 0 {
		clear(state)
		n.setCounts(w, nil)
		return res
	}

	// The quiet folders come from outside the mail server, so they are
	// read before a session is held.
	needRoles := *roles == nil && slices.ContainsFunc(chosen, func(f string) bool { return f != "INBOX" })
	var quiet []string
	var quietErr error
	if needRoles && h.quietFolders != nil {
		quiet, quietErr = h.quietFolders(ctx, n.userID, w.accountID)
		if quietErr != nil && ctx.Err() == nil {
			h.logger.Debug("live: notifier: reading quiet folders failed", "accountID", w.accountID, "error", quietErr)
		}
	}

	lease, err := h.pool.Lease(ctx, n.userID, cfg)
	if err != nil {
		var reauth *imap.ErrReauthRequired
		res.refused = errors.As(err, &reauth)
		if res.refused {
			h.logger.Info("live: notifier: credentials refused; waiting for new ones", "accountID", w.accountID)
		} else if ctx.Err() == nil {
			h.logger.Debug("live: notifier: no session", "accountID", w.accountID, "error", err)
		}
		res.watched = watchedFolders(chosen, *roles, gone)
		n.setCounts(w, countsOf(state))
		return res
	}
	defer func() {
		if cerr := lease.Close(ctx); cerr != nil {
			h.logger.Debug("live: notifier: release session", "accountID", w.accountID, "error", cerr)
		}
	}()

	if needRoles && quietErr == nil {
		silent, err := lease.SilentFolders(ctx)
		if err != nil {
			if ctx.Err() == nil {
				h.logger.Debug("live: notifier: reading folder roles failed", "accountID", w.accountID, "error", err)
			}
		} else {
			found := make(map[string]bool, len(silent)+len(quiet))
			for _, name := range slices.Concat(silent, quiet) {
				found[name] = true
			}
			*roles = found
		}
	}

	res.watched = watchedFolders(chosen, *roles, gone)
	for folder := range state {
		if !slices.Contains(res.watched, folder) {
			delete(state, folder)
		}
	}
	notifies := n.notifies()
	for _, folder := range res.watched {
		if inboxOnly && folder != "INBOX" {
			continue
		}
		if w.check(ctx, lease, folder, state, notifies) {
			gone[folder] = true
		}
	}
	res.watched = slices.DeleteFunc(res.watched, func(f string) bool { return gone[f] })
	if !inboxOnly {
		// A point for a folder this round didn't read, or read without
		// success, is not kept for later: by then its mail is old.
		w.resume = nil
	}
	n.setCounts(w, countsOf(state))
	w.reportProgress(ctx, state, inboxOnly)
	return res
}

// reportProgress tells the hub's progress hook where w stands in each
// folder this round read.
func (w *accountNotifier) reportProgress(ctx context.Context, state map[string]*folderState, inboxOnly bool) {
	h := w.n.h
	if h.notifyProgress == nil || ctx.Err() != nil {
		return
	}
	for folder, s := range state {
		if inboxOnly && folder != "INBOX" {
			continue
		}
		h.notifyProgress(w.n.userID, w.accountID, folder, s.uidValidity, s.uidNext)
	}
}

// watchedFolders is chosen without the folders that never notify (Spam,
// Trash, Sent, Drafts, All mail, Starred and Important, and the quiet
// folders such as the bundled server's Rejects; all but the Inbox
// while the roles are unknown) and
// those that are gone.
func watchedFolders(chosen []string, roles, gone map[string]bool) []string {
	out := make([]string, 0, len(chosen))
	for _, f := range chosen {
		switch {
		case gone[f]:
		case f == "INBOX":
			out = append(out, f)
		case roles == nil, roles[f]:
		default:
			out = append(out, f)
		}
	}
	return out
}

// countsOf is the unseen count of every folder in state.
func countsOf(state map[string]*folderState) map[string]uint32 {
	out := make(map[string]uint32, len(state))
	for folder, s := range state {
		out[folder] = s.unseen
	}
	return out
}

// check reads one folder's STATUS and, when UIDNEXT rose, the messages
// that arrived. The first read of a folder, or one after its UIDVALIDITY
// changed, only records where it stands, unless the folder has a resume
// point under the same UIDVALIDITY: then it reads what arrived since. It
// reports true when the folder doesn't exist.
func (w *accountNotifier) check(ctx context.Context, lease *pool.Lease, folder string, state map[string]*folderState, notifies func(imap.Arrival) bool) (missing bool) {
	h := w.n.h
	c, err := lease.FolderCounts(ctx, folder)
	if err != nil {
		if imap.IsNonexistent(err) {
			delete(state, folder)
			return true
		}
		if ctx.Err() == nil {
			h.logger.Debug("live: notifier: status failed", "accountID", w.accountID, "folder", folder, "error", err)
		}
		return false
	}
	s := state[folder]
	if s == nil || s.uidValidity != c.UIDValidity {
		s = &folderState{uidValidity: c.UIDValidity, uidNext: c.UIDNext, unseen: c.Unseen}
		state[folder] = s
		p, ok := w.resume[folder]
		delete(w.resume, folder)
		if !ok || p.UIDValidity != c.UIDValidity || p.UIDNext >= c.UIDNext {
			return false
		}
		from := p.UIDNext
		if limit := h.notifyResumeLimit; c.UIDNext-from > limit {
			from = c.UIDNext - limit
		}
		s.uidNext = from
	}
	if c.UIDNext > s.uidNext {
		// A reply to a muted conversation is marked read before it is
		// read here, so it never notifies. When the check fails the mail
		// notifies as usual: better a muted reply heard than new mail lost.
		muted, err := h.muter.Check(ctx, lease, w.accountID, folder, c.UIDValidity, s.uidNext)
		if err != nil && ctx.Err() == nil {
			h.logger.Debug("live: notifier: mute check failed", "accountID", w.accountID, "folder", folder, "error", err)
		}
		// What the person moved in from here (an Undo, Not spam) is no news.
		counts := func(a imap.Arrival) bool {
			return notifies(a) && !slices.Contains(muted, a.UID) && !h.wasMovedIn(w.accountID, folder, c.UIDValidity, a.UID)
		}
		found, err := lease.NewArrivals(ctx, folder, c.UIDValidity, s.uidNext, counts, maxArrivedListed)
		var stale *imap.ErrUIDValidityChanged
		switch {
		case errors.As(err, &stale):
			// Renumbered since the STATUS: start over next round.
			delete(state, folder)
			return false
		case err != nil:
			// Tried again next round, from the same UID.
			if ctx.Err() == nil {
				h.logger.Debug("live: notifier: reading arrivals failed", "accountID", w.accountID, "folder", folder, "error", err)
			}
		default:
			if found.Count > 0 {
				w.n.addArrivals(w, folder, c.UIDValidity, found)
			}
			// Mail that came after the STATUS was read too; it must not
			// count again next round.
			s.uidNext = max(c.UIDNext, found.Highest+1)
		}
	}
	s.unseen = c.Unseen
	return false
}
