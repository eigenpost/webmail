package live

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/pool"
)

// A notifier serves one user's notification streams, across every account
// of theirs, while at least one stream is open:
//
//   - each account's Inbox, when notified, through the hub's watch on it,
//     held as a subscriber: a watch already open for the screen is shared,
//     and new mail is seen as soon as the server says so;
//   - every notified folder, the Inbox too, through one STATUS round every
//     notifyEvery on a normal pooled session, which also catches what a
//     watch missed and keeps unseen counts current;
//   - a rise in UIDNEXT means arrivals, read by UID with ENVELOPE and FLAGS;
//     one notifies unless it is already \Seen or comes from one of the
//     person's own addresses;
//   - arrivals within notifyBurst of the first are sent as one "arrived".
//
// It starts from fresh STATUS counts, so mail that came while no stream was
// open does not notify late, unless its choices carry a resume point for a
// folder: then the mail since that point notifies, as one burst. It ends
// with its last stream, or with "off" when the person turns notifications
// off.

// Notification stream event types. Like EventServer they carry no id and
// are never replayed: a reconnecting stream starts from fresh counts.
const (
	EventArrived = "arrived"
	EventCounts  = "counts"
	EventOff     = "off"
)

// maxArrivedListed is how many messages one "arrived" names; its count
// covers them all.
const maxArrivedListed = 5

// defaultResumeLimit is how many UIDs back a resumed folder is read at most.
// A long outage, or a resume point from a mailbox that took a big import,
// would otherwise mean fetching every envelope since: the notification
// says how many of the newest arrived, and older mail shows in the counts.
const defaultResumeLimit = 200

// initialCountsWait is how long a new notifier waits for every account's
// first round before sending "counts" with what it has: one slow server
// doesn't hold back the others' counts.
const initialCountsWait = 5 * time.Second

// Sender is who an arrived message is from.
type Sender struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// ArrivedMessage is one message an "arrived" names.
type ArrivedMessage struct {
	AccountID   string `json:"accountId"`
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
	From        Sender `json:"from"`
	Subject     string `json:"subject"`
}

// ArrivedData is the payload of "arrived": the newest messages, newest
// first, and how many arrived in all.
type ArrivedData struct {
	Messages []ArrivedMessage `json:"messages"`
	Count    int              `json:"count"`
}

// FolderUnseen is one notified folder's unseen count.
type FolderUnseen struct {
	AccountID string `json:"accountId"`
	Folder    string `json:"folder"`
	Unseen    uint32 `json:"unseen"`
}

// CountsData is the payload of "counts": every notified folder whose
// count is known, so the client can replace what it had.
type CountsData struct {
	Folders []FolderUnseen `json:"folders"`
}

// AccountServerData is the payload of a notification stream's "server".
type AccountServerData struct {
	AccountID string `json:"accountId"`
	Reachable bool   `json:"reachable"`
}

// OffData is the payload of "off": an empty object.
type OffData struct{}

// NotifyAccount is one account a notifier watches.
type NotifyAccount struct {
	Config imap.SessionConfig
	// Folders are the folders the person wants to hear about, by server
	// name, before the hub drops the folders that never notify.
	Folders []string
}

// FolderPosition is where a notifier stood in a folder: mail from UIDNext
// on, under UIDValidity, was not handled yet.
type FolderPosition struct {
	UIDValidity uint32
	UIDNext     uint32
}

// NotifyChoices is what a notifier watches for one user.
type NotifyChoices struct {
	// On is false when the person has notifications turned off.
	On       bool
	Accounts []NotifyAccount
	// Own holds the person's own addresses, lower-cased: mail from them
	// never notifies.
	Own map[string]bool
	// Resume holds, by account id and then folder server name, where an
	// earlier notifier stood. It is used only when a notifier starts, by
	// each folder's first read: mail that arrived since, under the same
	// UIDVALIDITY, notifies instead of being taken as already there. Left
	// out on a reload, and nil for a notifier that should start fresh.
	Resume map[string]map[string]FolderPosition
}

// NotifySource reads a user's choices afresh: when a stream opens and
// whenever ChoicesChanged says they changed.
type NotifySource func(ctx context.Context, userID string) (NotifyChoices, error)

// errNoNotifications is returned by Notifications on a hub built without
// WithNotifySource.
var errNoNotifications = errors.New("live: notification streams are not configured")

// Notifications opens a notification stream for userID, joining the
// user's notifier or starting one. With notifications turned off the
// stream holds only "off" and ends.
func (h *Hub) Notifications(ctx context.Context, userID string) (*Subscription, error) {
	if h.notifySource == nil {
		return nil, errNoNotifications
	}
	h.mu.Lock()
	if h.ctx.Err() != nil {
		h.mu.Unlock()
		return nil, errors.New("live: hub closed")
	}
	if n := h.notifiers[userID]; n != nil {
		sub := h.joinLocked(n)
		h.mu.Unlock()
		return sub, nil
	}
	h.mu.Unlock()

	choices, err := h.notifySource(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !choices.On {
		ch := make(chan Event, 1)
		ch <- Event{Type: EventOff, Data: OffData{}}
		close(ch)
		return NewSubscription(ch, func() {}), nil
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil {
		return nil, errors.New("live: hub closed")
	}
	n := h.notifiers[userID]
	if n == nil {
		// Another stream of the user may have started one meanwhile.
		n = h.newNotifier(userID, choices)
		h.notifiers[userID] = n
	}
	return h.joinLocked(n), nil
}

// ChoicesChanged makes userID's notifier, if any, read the user's choices
// again: their preferences or accounts changed.
func (h *Hub) ChoicesChanged(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := h.notifiers[userID]; n != nil {
		n.requestReload()
	}
}

// reloadNotifiers makes every notifier matching match read its user's
// choices again.
func (h *Hub) reloadNotifiers(match func(*notifier) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, n := range h.notifiers {
		if match(n) {
			n.requestReload()
		}
	}
}

// endNotifier ends userID's notifier and its streams, which reconnect.
func (h *Hub) endNotifier(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.notifiers[userID]
	if n == nil {
		return
	}
	delete(h.notifiers, userID)
	n.endStreams(nil)
	n.cancel()
}

// joinLocked adds a stream to n. The caller holds h.mu, under which a
// notifier in h.notifiers is still serving.
func (h *Hub) joinLocked(n *notifier) *Subscription {
	ch := make(chan Event, subscriberBuffer)
	n.mu.Lock()
	if n.closed {
		// Only while the hub closes: the stream ends at once.
		n.mu.Unlock()
		close(ch)
		return NewSubscription(ch, func() {})
	}
	n.streams[ch] = true
	if n.countsSent {
		ch <- Event{Type: EventCounts, Data: n.countsLocked()}
	}
	n.mu.Unlock()
	return NewSubscription(ch, func() { h.leave(n, ch) })
}

// leave removes a stream; the last one stops the notifier.
func (h *Hub) leave(n *notifier, ch chan Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n.mu.Lock()
	if n.streams[ch] {
		delete(n.streams, ch)
		close(ch)
	}
	last := len(n.streams) == 0
	n.mu.Unlock()
	if last && h.notifiers[n.userID] == n {
		delete(h.notifiers, n.userID)
		n.cancel()
	}
}

// folderKey names one notified folder of one account.
type folderKey struct {
	accountID string
	folder    string
}

type notifier struct {
	h      *Hub
	userID string
	// ctx ends with the notifier, and with it every worker.
	ctx    context.Context
	cancel context.CancelFunc

	reload        chan struct{} // the choices changed
	countsChanged chan struct{} // a folder's unseen count changed
	arrived       chan struct{} // pending has new arrivals

	// workers is used by the run goroutine alone.
	workers map[string]*accountNotifier

	mu      sync.Mutex
	streams map[chan Event]bool
	closed  bool
	// accounts are the running workers by account id, for telling a
	// replaced worker's late reports from current ones.
	accounts map[string]*accountNotifier
	own      map[string]bool
	// counts holds every notified folder's last unseen count.
	counts     map[folderKey]uint32
	countsSent bool
	// firstRounds counts workers that haven't finished their first round.
	firstRounds int
	// reachable is what the streams were last told, or the pool's state
	// when the account's worker started.
	reachable map[string]bool
	// pending holds the newest arrivals since the last "arrived", oldest
	// first; pendingCount counts them all.
	pending      []ArrivedMessage
	pendingCount int
}

// newNotifier starts a notifier with choices. The caller holds h.mu.
func (h *Hub) newNotifier(userID string, choices NotifyChoices) *notifier {
	ctx, cancel := context.WithCancel(h.ctx)
	n := &notifier{
		h:             h,
		userID:        userID,
		ctx:           ctx,
		cancel:        cancel,
		reload:        make(chan struct{}, 1),
		countsChanged: make(chan struct{}, 1),
		arrived:       make(chan struct{}, 1),
		workers:       make(map[string]*accountNotifier),
		streams:       make(map[chan Event]bool),
		accounts:      make(map[string]*accountNotifier),
		counts:        make(map[folderKey]uint32),
		reachable:     make(map[string]bool),
	}
	h.wg.Add(1)
	go n.run(ctx, choices)
	return n
}

func (n *notifier) requestReload() { signal(n.reload) }

// watches reports whether accountID is one of n's accounts.
func (n *notifier) watches(accountID string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.accounts[accountID] != nil
}

// signal wakes whoever waits on ch without blocking; ch has room for one.
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (n *notifier) run(ctx context.Context, choices NotifyChoices) {
	h := n.h
	defer h.wg.Done()
	defer n.endStreams(nil)
	defer n.cancel()

	n.apply(choices, choices.Resume)
	// With no account to wait for, "counts" (empty) goes out now.
	n.sendCounts(false)
	initial := time.NewTimer(initialCountsWait)
	defer initial.Stop()
	var (
		burst  *time.Timer
		burstC <-chan time.Time
	)
	defer func() {
		if burst != nil {
			burst.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.reload:
			choices, err := h.notifySource(ctx, n.userID)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				h.logger.Warn("live: notifier: reading the choices failed; keeping the last ones", "error", err)
				continue
			}
			if !choices.On {
				n.off()
				return
			}
			// The workers already running know where they stand; any
			// added now start fresh.
			n.apply(choices, nil)
		case <-initial.C:
			n.sendCounts(true)
		case <-n.countsChanged:
			n.sendCounts(false)
		case <-n.arrived:
			if burstC == nil {
				burst = time.NewTimer(h.notifyBurst)
				burstC = burst.C
			}
		case <-burstC:
			burstC = nil
			n.flushArrived()
		}
	}
}

// apply starts, updates and stops account workers to match choices. A
// worker it starts resumes from resume's points for its account.
func (n *notifier) apply(choices NotifyChoices, resume map[string]map[string]FolderPosition) {
	n.mu.Lock()
	n.own = choices.Own
	n.mu.Unlock()

	current := make(map[string]bool, len(choices.Accounts))
	for _, account := range choices.Accounts {
		id := account.Config.AccountID
		current[id] = true
		folders := normalizeFolders(account.Folders)
		if w := n.workers[id]; w != nil {
			w.update(account.Config, folders)
			continue
		}
		n.workers[id] = n.startWorker(account.Config, folders, normalizePositions(resume[id]))
	}
	for id, w := range n.workers {
		if current[id] {
			continue
		}
		delete(n.workers, id)
		w.cancel()
		n.mu.Lock()
		delete(n.accounts, id)
		delete(n.reachable, id)
		if w.firstPending {
			n.firstRounds--
		}
		n.dropCountsLocked(id)
		n.mu.Unlock()
		signal(n.countsChanged)
	}
}

// normalizeFolders spells the Inbox "INBOX" (its name in any case is the
// Inbox) and drops repeats.
func normalizeFolders(folders []string) []string {
	out := make([]string, 0, len(folders))
	for _, f := range folders {
		if strings.EqualFold(f, "INBOX") {
			f = "INBOX"
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// normalizePositions spells the Inbox's key "INBOX", like normalizeFolders,
// in a copy the worker owns.
func normalizePositions(points map[string]FolderPosition) map[string]FolderPosition {
	if len(points) == 0 {
		return nil
	}
	out := make(map[string]FolderPosition, len(points))
	for f, p := range points {
		if strings.EqualFold(f, "INBOX") {
			f = "INBOX"
		}
		out[f] = p
	}
	return out
}

// dropCountsLocked forgets accountID's counts and reports whether any were
// known. The caller holds n.mu.
func (n *notifier) dropCountsLocked(accountID string) bool {
	dropped := false
	for k := range n.counts {
		if k.accountID == accountID {
			delete(n.counts, k)
			dropped = true
		}
	}
	return dropped
}

// countsLocked is the "counts" payload. The caller holds n.mu.
func (n *notifier) countsLocked() CountsData {
	folders := make([]FolderUnseen, 0, len(n.counts))
	for k, unseen := range n.counts {
		folders = append(folders, FolderUnseen{AccountID: k.accountID, Folder: k.folder, Unseen: unseen})
	}
	slices.SortFunc(folders, func(a, b FolderUnseen) int {
		return cmp.Or(cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.Folder, b.Folder))
	})
	return CountsData{Folders: folders}
}

// sendCounts sends "counts" to every stream: the first time once every
// account finished its first round, or when force says the wait is over;
// after that on every change.
func (n *notifier) sendCounts(force bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.countsSent && !force && n.firstRounds > 0 {
		return
	}
	if force && n.countsSent {
		return
	}
	n.countsSent = true
	n.broadcastLocked(Event{Type: EventCounts, Data: n.countsLocked()})
}

// flushArrived sends the arrivals gathered since the last "arrived".
func (n *notifier) flushArrived() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pendingCount == 0 {
		return
	}
	messages := slices.Clone(n.pending)
	slices.Reverse(messages)
	data := ArrivedData{Messages: messages, Count: n.pendingCount}
	n.pending, n.pendingCount = nil, 0
	n.broadcastLocked(Event{Type: EventArrived, Data: data})
}

// broadcastLocked sends e to every stream. A stream too far behind to take
// it is ended; it reconnects. The caller holds n.mu.
func (n *notifier) broadcastLocked(e Event) {
	for ch := range n.streams {
		select {
		case ch <- e:
		default:
			delete(n.streams, ch)
			close(ch)
		}
	}
}

// off ends every stream with "off" and takes n out of the hub, so a new
// stream reads the choices afresh.
func (n *notifier) off() {
	n.h.mu.Lock()
	defer n.h.mu.Unlock()
	if n.h.notifiers[n.userID] == n {
		delete(n.h.notifiers, n.userID)
	}
	e := Event{Type: EventOff, Data: OffData{}}
	n.endStreams(&e)
}

// endStreams closes every stream, after last when it is set and fits.
func (n *notifier) endStreams(last *Event) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	for ch := range n.streams {
		if last != nil {
			select {
			case ch <- *last:
			default:
			}
		}
		delete(n.streams, ch)
		close(ch)
	}
}

// startWorker starts the worker of one account. It runs on n.run's
// goroutine.
func (n *notifier) startWorker(cfg imap.SessionConfig, folders []string, resume map[string]FolderPosition) *accountNotifier {
	h := n.h
	ctx, cancel := context.WithCancel(n.ctx)
	w := &accountNotifier{
		n:            n,
		accountID:    cfg.AccountID,
		cancel:       cancel,
		firstPending: true,
		wake:         make(chan struct{}, 1),
		inboxWake:    make(chan struct{}, 1),
		cfg:          cfg,
		folders:      folders,
		resume:       resume,
	}
	// Subscribe before reading the state, holding n.mu so a change
	// delivered meanwhile waits and is then compared with it.
	n.mu.Lock()
	n.accounts[w.accountID] = w
	n.firstRounds++
	w.unsubscribe = h.pool.SubscribeHealth(w.accountID, w.healthChanged)
	n.reachable[w.accountID] = h.pool.Reachable(w.accountID)
	n.mu.Unlock()
	h.wg.Add(1)
	go w.run(ctx)
	return w
}

// setCounts replaces w's account's counts with counts, the folders known
// after a round, and ends w's first round.
func (n *notifier) setCounts(w *accountNotifier, counts map[string]uint32) {
	n.mu.Lock()
	if n.accounts[w.accountID] != w {
		n.mu.Unlock()
		return
	}
	changed := false
	for k, unseen := range n.counts {
		if k.accountID != w.accountID {
			continue
		}
		if now, ok := counts[k.folder]; !ok || now != unseen {
			changed = true
		}
	}
	for folder, unseen := range counts {
		k := folderKey{accountID: w.accountID, folder: folder}
		if old, ok := n.counts[k]; !ok || old != unseen {
			changed = true
		}
	}
	if changed {
		n.dropCountsLocked(w.accountID)
		for folder, unseen := range counts {
			n.counts[folderKey{accountID: w.accountID, folder: folder}] = unseen
		}
	}
	first := w.firstPending
	if first {
		w.firstPending = false
		n.firstRounds--
	}
	n.mu.Unlock()
	if changed || first {
		signal(n.countsChanged)
	}
}

// addArrivals gathers what w found in folder for the next "arrived".
func (n *notifier) addArrivals(w *accountNotifier, folder string, uidValidity uint32, found imap.Arrivals) {
	n.mu.Lock()
	if n.accounts[w.accountID] != w {
		n.mu.Unlock()
		return
	}
	for _, a := range found.Latest {
		m := ArrivedMessage{AccountID: w.accountID, Folder: folder, UID: a.UID, UIDValidity: uidValidity, Subject: a.Subject}
		if len(a.From) > 0 {
			m.From = Sender{Name: a.From[0].Name, Email: emailOf(a.From[0])}
		}
		n.pending = append(n.pending, m)
	}
	if extra := len(n.pending) - maxArrivedListed; extra > 0 {
		n.pending = slices.Delete(n.pending, 0, extra)
	}
	n.pendingCount += found.Count
	n.mu.Unlock()
	signal(n.arrived)
}

// notifies is the rule for one arrival: not already read, and not from
// one of the person's own addresses.
func (n *notifier) notifies() func(imap.Arrival) bool {
	n.mu.Lock()
	own := n.own
	n.mu.Unlock()
	return func(a imap.Arrival) bool {
		if a.Seen {
			return false
		}
		for _, from := range a.From {
			if own[strings.ToLower(emailOf(from))] {
				return false
			}
		}
		return true
	}
}

// emailOf is a's address, or "" for a group or an address without a host.
func emailOf(a imap.Address) string {
	if a.Mailbox == "" || a.Host == "" {
		return ""
	}
	return a.Mailbox + "@" + a.Host
}

// serverChanged tells the streams that w's account's server stopped or
// started answering, and has w catch up when it answers again.
func (n *notifier) serverChanged(w *accountNotifier, reachable bool) {
	n.mu.Lock()
	if n.accounts[w.accountID] != w || n.reachable[w.accountID] == reachable {
		n.mu.Unlock()
		return
	}
	n.reachable[w.accountID] = reachable
	n.broadcastLocked(Event{Type: EventServer, Data: AccountServerData{AccountID: w.accountID, Reachable: reachable}})
	n.mu.Unlock()
	if reachable {
		signal(w.wake)
	}
}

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

	if *roles == nil && slices.ContainsFunc(chosen, func(f string) bool { return f != "INBOX" }) {
		silent, err := lease.SilentFolders(ctx)
		if err != nil {
			if ctx.Err() == nil {
				h.logger.Debug("live: notifier: reading folder roles failed", "accountID", w.accountID, "error", err)
			}
		} else {
			found := make(map[string]bool, len(silent))
			for _, name := range silent {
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
// Trash, Sent, Drafts, and All mail, Starred and Important; all but the Inbox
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
		found, err := lease.NewArrivals(ctx, folder, c.UIDValidity, s.uidNext, notifies, maxArrivedListed)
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
