// Package live watches open folders for changes and fans them out to the
// browser streams that show them.
//
// One watch runs per (account, folder), shared by every stream open on it,
// and an account has at most the pool's MaxWatches watches: opening one
// more folder ends a watch in its grace period (no streams), else the
// oldest one.
// It holds a dedicated pooled session, idles on the folder (or polls, on a
// server without IDLE), and on each wake-up works out the delta itself
// (imap.Session.FolderDelta) -- the server's own notifications are only
// triggers. Events carry hub-wide increasing ids and are kept for the
// recovery window, so a stream that reconnects with Last-Event-ID gets what
// it missed, or "reload" when that can't be known.
//
// While an account has a watch, a prober (prober.go) checks
// that its mail server answers and sends "server" to its streams when that
// changes; such events carry no id and are not replayed.
package live

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// Event types.
const (
	EventNew                 = "new"
	EventRemoved             = "removed"
	EventFlags               = "flags"
	EventFlagsMayHaveChanged = "flagsMayHaveChanged"
	EventInbox               = "inbox"
	EventReload              = "reload"
	EventFolderGone          = "folderGone"
	// EventServer tells whether the account's mail server answers.
	// It is state, not history: it
	// carries no id and is never replayed.
	EventServer = "server"
)

// Event is one change pushed to a stream. Data marshals to the event's
// JSON payload. ID is 0 for an event outside the replayable sequence
// (EventServer): it is written without an id, is not kept for replay and
// leaves the stream's Last-Event-ID alone.
type Event struct {
	ID   uint64
	Type string
	Data any
}

// UIDsData is the payload of "new" and "removed". Exists is the folder's
// message count after the change.
type UIDsData struct {
	Folder string   `json:"folder"`
	UIDs   []uint32 `json:"uids"`
	Exists uint32   `json:"exists"`
}

// FlagChange is one entry of FlagsData.
type FlagChange struct {
	UID   uint32   `json:"uid"`
	Flags []string `json:"flags"`
}

// FlagsData is the payload of "flags".
type FlagsData struct {
	Folder  string       `json:"folder"`
	Changes []FlagChange `json:"changes"`
}

// FolderData is the payload of "flagsMayHaveChanged" and "folderGone".
type FolderData struct {
	Folder string `json:"folder"`
}

// InboxData is the payload of "inbox".
type InboxData struct {
	Messages uint32 `json:"messages"`
	Unseen   uint32 `json:"unseen"`
}

// ReloadData is the payload of "reload".
type ReloadData struct {
	Folder string `json:"folder"`
	Reason string `json:"reason"`
}

// ServerData is the payload of "server".
type ServerData struct {
	Reachable bool `json:"reachable"`
}

// Pool is what the hub needs from the IMAP pool.
type Pool interface {
	Watch(ctx context.Context, userID string, cfg imap.SessionConfig) (*imap.Session, func(), error)
	Lease(ctx context.Context, userID string, cfg imap.SessionConfig) (*pool.Lease, error)
	// MaxWatches is how many watch sessions one account may hold.
	MaxWatches() int
	// Probe checks whether the account's server answers (a NOOP), updating
	// its health; an error wrapping pool.ErrProbeSkipped means it did not
	// check this time.
	Probe(ctx context.Context, userID string, cfg imap.SessionConfig) error
	// Reachable reports the account's health as the pool knows it.
	Reachable(accountID string) bool
	// SubscribeHealth calls fn on every change of the account's health, in
	// order, outside the pool's lock; fn must not block.
	SubscribeHealth(accountID string, fn func(reachable bool)) (unsubscribe func())
}

// Resolver returns an account's current IMAP settings, read from the
// store, for a watch that restarts after an error: the credentials may have
// changed since its first stream opened. An error (the
// account was removed, or can't be read) ends the watch; its streams end
// and reconnect, resolving the account through the request path.
type Resolver func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error)

// HubOption configures NewHub.
type HubOption func(*Hub)

// WithNotifySource lets the hub serve notification streams (notifier.go),
// reading each user's choices from source.
func WithNotifySource(source NotifySource) HubOption {
	return func(h *Hub) { h.notifySource = source }
}

// NotifyProgress is told where a notifier stands in one folder: after
// every round of STATUS reads, once per folder it read, with the folder's
// UIDVALIDITY and the UIDNEXT up to which arrivals are handled. It runs on
// the account's worker, so it must return quickly; it is called often and
// the caller decides how much of it to keep.
type NotifyProgress func(userID, accountID, folder string, uidValidity, uidNext uint32)

// WithNotifyProgress has the hub report every notifier's position in each
// folder to fn, so a notifier started later can resume from it
// (NotifyChoices.Resume).
func WithNotifyProgress(fn NotifyProgress) HubOption {
	return func(h *Hub) { h.notifyProgress = fn }
}

// QuietFolders names an account's folders that never notify beyond those
// its server's folder roles name, such as the folder the bundled mail server
// sets refused mail aside in. An error leaves the account's roles unknown,
// so only its Inbox notifies until a later round reads them.
type QuietFolders func(ctx context.Context, userID, accountID string) ([]string, error)

// WithQuietFolders has the notifiers leave quiet's folders out, of
// notifications and of the unseen counts alike, as they do Spam.
func WithQuietFolders(quiet QuietFolders) HubOption {
	return func(h *Hub) { h.quietFolders = quiet }
}

// WithMuter has the hub's watches and notifiers mute replies to muted
// conversations with m, shared with the list loads so none of them reads
// the same new mail twice. Without it the hub keeps a Muter of its own.
func WithMuter(m *Muter) HubOption {
	return func(h *Hub) { h.muter = m }
}

// WithResolver makes restarted watches use resolve's current settings
// instead of the ones their first stream brought.
func WithResolver(resolve Resolver) HubOption {
	return func(h *Hub) { h.resolve = resolve }
}

// subscriberBuffer is how many events a slow stream may fall behind before
// it is ended; it reconnects with Last-Event-ID and gets them replayed.
const subscriberBuffer = 64

// Hub runs the watches. Create one with NewHub and stop it with Close.
type Hub struct {
	cfg     Config
	pool    Pool
	logger  *slog.Logger
	resolve Resolver
	// notifySource is nil when the hub serves no notification streams.
	notifySource NotifySource
	// notifyProgress is nil when nobody wants the notifiers' positions.
	notifyProgress NotifyProgress
	// muter mutes replies to muted conversations as they arrive.
	muter *Muter
	// quietFolders is nil when the folder roles alone decide.
	quietFolders QuietFolders

	// Tunables, replaced by tests.
	idleRefresh time.Duration // re-issue IDLE this often (Gmail ends idles at ~10 min)
	// delayedIdleRefresh replaces idleRefresh on servers whose IDLE
	// notifications come late (Gmail, imap.Session.IdleNotificationsDelayed):
	// the watcher re-checks this often, with a cheap SELECT when nothing
	// changed, so a change shows within 10 s.
	delayedIdleRefresh time.Duration
	debounce           time.Duration // wait this long after a wake-up, to batch changes
	stopGrace          time.Duration // keep a watch this long after its last stream closes
	inboxEvery         time.Duration // inbox count poll while another folder is open
	minBackoff         time.Duration // first wait between watch restarts
	maxBackoff         time.Duration // cap between watch restarts (30 s by default)
	notifyEvery        time.Duration // STATUS round of a notifier's folders without a watch
	notifyBurst        time.Duration // arrivals this close together make one notification
	notifyResumeLimit  uint32        // how many UIDs back a resumed folder is read at most
	now                func() time.Time

	nextID atomic.Uint64

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	watchSeq uint64 // orders watches by creation
	watches  map[string]*watch
	inboxes  map[string]*inboxPoller
	probers  map[string]*prober
	// notifiers holds one notifier per user with a notification stream
	// open, by user id.
	notifiers map[string]*notifier

	// moved is the mail this server's own moves put into a folder, which
	// is no news to anyone: see MovedIn.
	moved movedIn
}

// NewHub returns a hub using p for its sessions.
func NewHub(cfg Config, p Pool, logger *slog.Logger, opts ...HubOption) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.RecoveryWindow <= 0 {
		cfg.RecoveryWindow = DefaultRecoveryWindow
	}
	if cfg.ProbeInterval <= 0 {
		cfg.ProbeInterval = DefaultProbeInterval
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &Hub{
		cfg:                cfg,
		pool:               p,
		logger:             logger,
		idleRefresh:        9 * time.Minute,
		delayedIdleRefresh: 5 * time.Second,
		debounce:           300 * time.Millisecond,
		stopGrace:          60 * time.Second,
		inboxEvery:         30 * time.Second,
		minBackoff:         time.Second,
		maxBackoff:         10 * time.Second,
		notifyEvery:        30 * time.Second,
		notifyBurst:        2 * time.Second,
		notifyResumeLimit:  defaultResumeLimit,
		now:                time.Now,
		ctx:                ctx,
		cancel:             cancel,
		watches:            make(map[string]*watch),
		inboxes:            make(map[string]*inboxPoller),
		probers:            make(map[string]*prober),
		notifiers:          make(map[string]*notifier),
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.muter == nil {
		h.muter = NewMuter()
	}
	// Ids start from the clock, so they keep increasing across restarts of
	// the server and a stale Last-Event-ID is never mistaken for a new one.
	h.nextID.Store(uint64(time.Now().UnixMilli()))
	return h
}

// Close stops every watch and ends every stream.
func (h *Hub) Close() {
	h.cancel()
	h.wg.Wait()
}

// CloseAccount ends every watch of accountID and its inbox poller, and
// waits (until ctx ends) for them to stop, without restarting them: their
// streams end. Used, before the pool closes the account's sessions, when
// its credentials change or it is removed, so a watch never
// reconnects with the old credentials.
func (h *Hub) CloseAccount(ctx context.Context, accountID string) error {
	err := h.endWatches(ctx, func(w *watch) bool { return w.accountID == accountID })
	// A notifier watching the account reads its accounts again: the
	// account is gone, or connects with its new credentials.
	h.reloadNotifiers(func(n *notifier) bool { return n.watches(accountID) })
	return err
}

// CloseUser ends every watch of userID's accounts, as CloseAccount does,
// for logout.
func (h *Hub) CloseUser(ctx context.Context, userID string) error {
	h.endNotifier(userID)
	return h.endWatches(ctx, func(w *watch) bool { return w.userID == userID })
}

// endWatches stops every watch matching match and waits for them and their
// accounts' inbox pollers and probers to finish.
func (h *Hub) endWatches(ctx context.Context, match func(*watch) bool) error {
	h.mu.Lock()
	var done []<-chan struct{}
	for key, w := range h.watches {
		if !match(w) {
			continue
		}
		delete(h.watches, key)
		w.cancel()
		done = append(done, w.done)
		if p := h.inboxes[w.accountID]; p != nil {
			delete(h.inboxes, w.accountID)
			p.cancel()
			done = append(done, p.done)
		}
		if p := h.probers[w.accountID]; p != nil {
			delete(h.probers, w.accountID)
			p.stopLocked()
			done = append(done, p.done)
		}
	}
	h.mu.Unlock()
	for _, d := range done {
		select {
		case <-d:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// endAccountLocked stops every watch of accountID without
// waiting: their streams end. The caller holds h.mu.
func (h *Hub) endAccountLocked(accountID string) {
	for key, w := range h.watches {
		if w.accountID == accountID {
			delete(h.watches, key)
			w.cancel()
		}
	}
}

// makeRoomLocked ends one of accountID's watches when the account is at
// its cap: the one longest in its grace period (no open streams), else the
// oldest. It returns the ended watch's done channel, or nil. The caller
// holds h.mu.
func (h *Hub) makeRoomLocked(accountID string) <-chan struct{} {
	var (
		n      int
		victim *watch
	)
	for _, w := range h.watches {
		if w.accountID != accountID {
			continue
		}
		n++
		if victim == nil || evictBefore(w, victim) {
			victim = w
		}
	}
	if n < h.pool.MaxWatches() || victim == nil {
		return nil
	}
	delete(h.watches, victim.key)
	victim.cancel()
	return victim.done
}

// evictBefore reports whether a should end before b: a watch no notifier
// holds before one a notifier holds, then a watch without streams before
// one with, then the longer unreferenced, then the older. A notifier's
// Inbox watch goes last because it is what makes new mail notify within
// seconds; a folder on screen can reconnect.
func evictBefore(a, b *watch) bool {
	if (a.held == 0) != (b.held == 0) {
		return a.held == 0
	}
	if (a.refs == 0) != (b.refs == 0) {
		return a.refs == 0
	}
	if a.refs == 0 && !a.unrefAt.Equal(b.unrefAt) {
		return a.unrefAt.Before(b.unrefAt)
	}
	return a.seq < b.seq
}

// Subscription is one stream's view of a watch.
type Subscription struct {
	// Events delivers the stream's events; it is closed when the watch
	// ends (the folder is gone, the account's credentials stopped working,
	// the hub closed) or the stream fell too far behind.
	Events <-chan Event
	close  func()
}

// Close ends the subscription. Safe to call more than once.
func (s *Subscription) Close() { s.close() }

// Subscribe opens a stream on folder of cfg's account. It returns once the
// watch has its first view of the folder (so an unknown folder fails here
// with imap.ErrFolderGone) or ctx ends. With lastEventID it first replays
// what the stream missed, or sends "reload" when that is unknown.
func (h *Hub) Subscribe(ctx context.Context, userID string, cfg imap.SessionConfig, folder, lastEventID string) (*Subscription, error) {
	key := cfg.AccountID + "\x00" + folder

	h.mu.Lock()
	if h.ctx.Err() != nil {
		h.mu.Unlock()
		return nil, errors.New("live: hub closed")
	}
	w, ok := h.watches[key]
	if !ok {
		// At the account's cap a watch ends first (its streams close and
		// reconnect, docs/api/live-and-notifications.md#folder-events), so watches never hold the
		// sessions the account's requests need. The new watch connects
		// once that one has given its session back.
		after := h.makeRoomLocked(cfg.AccountID)
		w = h.newWatch(key, userID, cfg, folder, after)
		h.watches[key] = w
	}
	w.refs++
	if w.stopTimer != nil {
		w.stopTimer.Stop()
		w.stopTimer = nil
	}
	h.mu.Unlock()

	// A folder whose watch has no first view yet can't get one while the
	// account's server is not answering: fail at once (502 imap_unavailable)
	// instead of waiting it out. The
	// watch keeps trying in its grace period, so the account is still
	// probed and a later stream opens once the server answers.
	select {
	case <-w.ready:
	default:
		if !h.pool.Reachable(cfg.AccountID) {
			h.unref(w)
			return nil, &imap.ErrUnavailable{Err: pool.ErrNotAnswering}
		}
	}

	select {
	case <-w.ready:
	case <-w.done:
	case <-ctx.Done():
		h.unref(w)
		return nil, ctx.Err()
	}

	sub := &subscriber{ch: make(chan Event, subscriberBuffer)}
	w.mu.Lock()
	if w.ended {
		err := w.err
		w.mu.Unlock()
		h.unref(w)
		if err == nil {
			err = errors.New("live: watch ended")
		}
		return nil, err
	}
	if lastEventID != "" {
		id, err := strconv.ParseUint(strings.TrimSpace(lastEventID), 10, 64)
		missed, ok := w.ring.since(id, h.now())
		if err != nil || !ok {
			sub.ch <- Event{ID: w.ring.lastID(), Type: EventReload, Data: ReloadData{Folder: folder, Reason: "missed events unavailable"}}
		} else {
			for _, e := range missed {
				if len(sub.ch) == cap(sub.ch) {
					break // more than a stream buffers: it reconnects again
				}
				sub.ch <- e
			}
		}
	}
	w.subs[sub] = true
	w.mu.Unlock()

	var once sync.Once
	return &Subscription{
		Events: sub.ch,
		close: func() {
			once.Do(func() {
				w.mu.Lock()
				if w.subs[sub] {
					delete(w.subs, sub)
					sub.drop()
				}
				w.mu.Unlock()
				h.unref(w)
			})
		},
	}, nil
}

// holdWatch puts a notifier on folder's watch, starting the watch when
// there is none: deliver gets every event the watch sends, and ended once
// when the watch ends (or the account's credentials stop working, or it is
// evicted). Unlike Subscribe it neither waits for the watch's first view
// nor replays anything: a notifier uses the events only as a sign to look.
// Without makeRoom it starts no watch when the account is at its cap, so a
// notifier whose watch was evicted for a folder on screen does not evict
// that one in turn. ok is false when nothing was held.
func (h *Hub) holdWatch(userID string, cfg imap.SessionConfig, folder string, makeRoom bool, deliver func(e Event, ended bool)) (release func(), ok bool) {
	key := cfg.AccountID + "\x00" + folder

	h.mu.Lock()
	if h.ctx.Err() != nil {
		h.mu.Unlock()
		return nil, false
	}
	w, exists := h.watches[key]
	if !exists {
		if !makeRoom && h.accountWatchesLocked(cfg.AccountID) >= h.pool.MaxWatches() {
			h.mu.Unlock()
			return nil, false
		}
		after := h.makeRoomLocked(cfg.AccountID)
		w = h.newWatch(key, userID, cfg, folder, after)
		h.watches[key] = w
	}
	w.refs++
	w.held++
	if w.stopTimer != nil {
		w.stopTimer.Stop()
		w.stopTimer = nil
	}
	h.mu.Unlock()

	letGo := func() {
		h.mu.Lock()
		w.held--
		h.mu.Unlock()
		h.unref(w)
	}
	sub := &subscriber{deliver: deliver}
	w.mu.Lock()
	if w.ended {
		w.mu.Unlock()
		letGo()
		return nil, false
	}
	w.subs[sub] = true
	w.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			delete(w.subs, sub)
			w.mu.Unlock()
			letGo()
		})
	}, true
}

// accountWatchesLocked counts accountID's watches. The caller holds h.mu.
func (h *Hub) accountWatchesLocked(accountID string) int {
	n := 0
	for _, w := range h.watches {
		if w.accountID == accountID {
			n++
		}
	}
	return n
}

// unref drops one stream's hold on w; the last one stops it after
// stopGrace (a quick reload or folder switch back reuses it).
func (h *Hub) unref(w *watch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.refs--
	if w.refs > 0 {
		return
	}
	w.unrefAt = h.now()
	if w.stopTimer != nil {
		w.stopTimer.Stop()
	}
	w.stopTimer = time.AfterFunc(h.stopGrace, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if w.refs == 0 && h.watches[w.key] == w {
			delete(h.watches, w.key)
			w.cancel()
		}
	})
}

// Reachable reports whether accountID's mail server answers, as far as the
// pool knows: a stream that opens while it does not is told so
// at once.
func (h *Hub) Reachable(accountID string) bool {
	return h.pool.Reachable(accountID)
}

// WatchCount reports how many watches are running (for tests).
func (h *Hub) WatchCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.watches)
}

// subscriber is one stream's place on a watch: a browser stream's channel,
// or a notifier's deliver function (holdWatch).
type subscriber struct {
	ch chan Event
	// deliver, when set, takes each event instead of ch, and is called once
	// with ended true when the subscriber is dropped. It runs under the
	// watch's lock, so it must not block or call back into the hub.
	deliver func(e Event, ended bool)
}

// send gives e to sub, and reports false when sub must be dropped: a
// channel too full to take it.
func (sub *subscriber) send(e Event) bool {
	if sub.deliver != nil {
		sub.deliver(e, false)
		return true
	}
	select {
	case sub.ch <- e:
		return true
	default:
		return false
	}
}

// drop tells sub it gets nothing more.
func (sub *subscriber) drop() {
	if sub.deliver != nil {
		sub.deliver(Event{}, true)
		return
	}
	close(sub.ch)
}

const (
	phaseBetween    watchPhase = iota // between attempts
	phaseConnecting                   // waiting for its session
	phaseRunning                      // watching on a session
	phaseBackoff                      // waiting to restart after a failure
)

// NewSubscription wraps an event channel and its close function, for
// adapters and tests that feed a stream without a Hub.
func NewSubscription(events <-chan Event, close func()) *Subscription {
	var once sync.Once
	return &Subscription{Events: events, close: func() { once.Do(close) }}
}
