package push

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/live"
)

// ManagerStore is the part of Store the manager uses.
type ManagerStore interface {
	UsersWithDevices(ctx context.Context) ([]string, error)
	ListForUser(ctx context.Context, userID string) ([]Device, error)
	DeleteEndpoint(ctx context.Context, endpoint string) error
	MarkSuccess(ctx context.Context, deviceID string) error
	SaveFolderState(ctx context.Context, userID, accountID, folder string, uidValidity, uidNext uint32) error
	LoadFolderState(ctx context.Context, userID string) (map[string]map[string]FolderState, error)
	RecordReauth(ctx context.Context, accountID string) (bool, error)
	ClearReauth(ctx context.Context, accountID string) error
}

// Delivery sends one payload to one device; *Sender is the real one.
type Delivery interface {
	Send(ctx context.Context, d Device, keys *Keys, payload []byte) error
}

// Streams opens a user's notification stream; *live.Hub is the real one.
type Streams interface {
	Notifications(ctx context.Context, userID string) (*live.Subscription, error)
}

// PreferencesFunc reads, at send time, the language a person's pushes are
// worded in and their notifyDetail choice. Read per push, so a change applies
// to the next one without telling the manager.
type PreferencesFunc func(ctx context.Context, userID string) (lang, detail string, err error)

const (
	// sendsPerUser is how many pushes for one person are in flight at once.
	// Someone with many devices still gets them all quickly, and nobody's
	// devices can take every outgoing connection.
	sendsPerUser = 4
	// queuedArrivals is how many arrivals wait while the previous one is
	// still being sent. They come at most once per burst window, so this
	// fills only when push services are failing; the newest are then lost
	// rather than holding up the stream.
	queuedArrivals = 16
	// saveEvery is the shortest time between two saves of one folder's
	// position: enough for a restart to lose almost nothing, without a
	// write per folder per round.
	saveEvery = time.Minute
	// refreshEvery rewrites a position that hasn't moved, so a quiet folder's
	// saved point doesn't age past resumeMaxAge and get ignored.
	refreshEvery = time.Hour
	// resumeMaxAge is how old a remembered position may be and still be
	// resumed from. Past that, mail since then is old news: the counts show
	// it, and a notification for it would only surprise.
	resumeMaxAge = 24 * time.Hour
	// closeFlushTimeout bounds the last save of positions on shutdown.
	closeFlushTimeout = 5 * time.Second
	// storeTimeout bounds one database call made outside a request.
	storeTimeout = 10 * time.Second
)

// Manager keeps a notification stream open for every person with a push
// device, so the hub's notifier keeps watching their mail with every tab
// closed, and turns its arrivals into pushes to each of their devices.
type Manager struct {
	store   ManagerStore
	sender  Delivery
	keys    *Keys
	prefs   PreferencesFunc
	logger  *slog.Logger
	streams Streams

	// Tunables, replaced by tests.
	minBackoff time.Duration
	maxBackoff time.Duration
	saveTick   time.Duration
	now        func() time.Time

	mu      sync.Mutex
	ctx     context.Context // nil until Start
	cancel  context.CancelFunc
	closed  bool
	watches map[string]*watch
	wg      sync.WaitGroup
}

// NewManager returns a manager that sends with sender, signed by keys.
// Nothing runs until Start.
func NewManager(store ManagerStore, sender Delivery, keys *Keys, prefs PreferencesFunc, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		store:      store,
		sender:     sender,
		keys:       keys,
		prefs:      prefs,
		logger:     logger,
		minBackoff: time.Second,
		maxBackoff: 2 * time.Minute,
		saveTick:   10 * time.Second,
		now:        time.Now,
		watches:    make(map[string]*watch),
	}
}

// watch is one person's stream and what the manager remembers about it.
type watch struct {
	userID string
	cancel context.CancelFunc
	// wake ends the wait after "off": Ensure was called.
	wake chan struct{}
	// badge is the unseen total from the latest "counts".
	badge atomic.Int64
	// sends limits this person's pushes in flight.
	sends chan struct{}

	// Guarded by Manager.mu.
	positions map[posKey]*position
	resume    map[string]map[string]live.FolderPosition
}

type posKey struct {
	accountID string
	folder    string
}

// position is where the notifier stood in one folder, and what of it is
// saved.
type position struct {
	latest    FolderState
	latestAt  time.Time // zero until the notifier reported one
	saved     FolderState
	savedAt   time.Time // zero when unknown
	haveSaved bool
}

// Start opens the streams of everyone with a device, through streams, and
// keeps saving where their notifiers stand. Ensure and Drop work from now
// until Close. A second call does nothing.
func (m *Manager) Start(ctx context.Context, streams Streams) {
	m.mu.Lock()
	if m.ctx != nil || m.closed {
		m.mu.Unlock()
		return
	}
	m.streams = streams
	m.ctx, m.cancel = context.WithCancel(ctx)
	runCtx := m.ctx
	m.wg.Add(2)
	m.mu.Unlock()

	go m.saveLoop(runCtx)
	go m.startAll(runCtx)
}

// startAll ensures a stream for every user with a device, retrying the
// list while the database doesn't answer.
func (m *Manager) startAll(ctx context.Context) {
	defer m.wg.Done()
	backoff := m.minBackoff
	for {
		users, err := m.listUsers(ctx)
		if err == nil {
			for _, id := range users {
				m.Ensure(id)
			}
			m.logger.Info("push: watching mail for devices", "users", len(users))
			return
		}
		if ctx.Err() != nil {
			return
		}
		m.logger.Warn("push: listing the people with devices failed; retrying", "error", err, "wait", backoff)
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, m.maxBackoff)
	}
}

func (m *Manager) listUsers(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return m.store.UsersWithDevices(ctx)
}

// Ensure makes sure userID's stream runs: a device was added, or their
// choices changed and a stream ended by "off" may be wanted again. A user
// without devices gets nothing; the check is the stream's own first step.
func (m *Manager) Ensure(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.closed {
		return
	}
	if w := m.watches[userID]; w != nil {
		select {
		case w.wake <- struct{}{}:
		default:
		}
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	w := &watch{
		userID:    userID,
		cancel:    cancel,
		wake:      make(chan struct{}, 1),
		sends:     make(chan struct{}, sendsPerUser),
		positions: make(map[posKey]*position),
	}
	m.watches[userID] = w
	m.wg.Add(1)
	go m.run(ctx, w)
}

// Drop stops userID's stream: their last device is gone.
func (m *Manager) Drop(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.watches[userID]; w != nil {
		delete(m.watches, userID)
		w.cancel()
	}
}

// dropWatch stops w, unless a newer watch replaced it.
func (m *Manager) dropWatch(w *watch) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.watches[w.userID] == w {
		delete(m.watches, w.userID)
	}
	w.cancel()
}

// Close ends every stream and pushes in flight, then saves the positions
// not saved yet, so the next start resumes from where this one stopped.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	cancel := m.cancel
	watches := make([]*watch, 0, len(m.watches))
	for _, w := range m.watches {
		watches = append(watches, w)
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()

	ctx, cancelFlush := context.WithTimeout(context.Background(), closeFlushTimeout)
	defer cancelFlush()
	for _, w := range watches {
		m.savePositions(ctx, w, true)
	}
}

// Progress is the hub's progress hook: it remembers where the notifier of
// a watched user stands. It returns at once; the saving is saveLoop's.
func (m *Manager) Progress(userID, accountID, folder string, uidValidity, uidNext uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	w := m.watches[userID]
	if w == nil {
		// A notifier for browser tabs only: nobody resumes it.
		return
	}
	k := posKey{accountID: accountID, folder: folder}
	p := w.positions[k]
	if p == nil {
		p = &position{}
		w.positions[k] = p
	}
	p.latest = FolderState{UIDValidity: uidValidity, UIDNext: uidNext}
	p.latestAt = m.now()
}

// ResumeFor is where userID's notifier should resume, for the hub's notify
// source: nil for a user the manager doesn't watch, who starts fresh.
func (m *Manager) ResumeFor(userID string) map[string]map[string]live.FolderPosition {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.watches[userID]
	if w == nil || len(w.resume) == 0 {
		return nil
	}
	out := make(map[string]map[string]live.FolderPosition, len(w.resume))
	for account, folders := range w.resume {
		out[account] = maps.Clone(folders)
	}
	return out
}

// Reauth tells userID's devices, once, that accountID's password was
// refused, so its mail stopped notifying. It returns at once: it's called
// from the login path.
func (m *Manager) Reauth(userID, accountID, address string) {
	ctx, ok := m.background()
	if !ok {
		return
	}
	go func() {
		defer m.wg.Done()
		if err := m.reauth(ctx, userID, accountID, address); err != nil && ctx.Err() == nil {
			m.logger.Warn("push: sending the sign-in-again push failed", "userId", userID, "accountId", accountID, "error", err)
		}
	}()
}

// Notice tells every device of userID's about n, a scheduled message that
// wasn't sent. It returns at once: the scheduler calls it mid-send. Without
// a device it does nothing.
func (m *Manager) Notice(userID string, n Notice) {
	ctx, ok := m.background()
	if !ok {
		return
	}
	go func() {
		defer m.wg.Done()
		if err := m.notice(ctx, userID, n); err != nil && ctx.Err() == nil {
			m.logger.Warn("push: sending a not-sent push failed", "userId", userID, "accountId", n.AccountID, "error", err)
		}
	}()
}

// Restored forgets accountID's announcement once its password works again,
// so a later refusal is announced afresh. It returns at once.
func (m *Manager) Restored(accountID string) {
	ctx, ok := m.background()
	if !ok {
		return
	}
	go func() {
		defer m.wg.Done()
		ctx, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		if err := m.store.ClearReauth(ctx, accountID); err != nil && ctx.Err() == nil {
			m.logger.Warn("push: clearing a sign-in-again notice failed", "accountId", accountID, "error", err)
		}
	}()
}

// background is the context for work started outside a stream, counted in
// wg; false once closed or before Start.
func (m *Manager) background() (context.Context, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.closed {
		return nil, false
	}
	m.wg.Add(1)
	return m.ctx, true
}

func (m *Manager) reauth(ctx context.Context, userID, accountID, address string) error {
	devices, err := m.listDevices(ctx, userID)
	if err != nil || len(devices) == 0 {
		return err
	}
	recordCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	recorded, err := m.store.RecordReauth(recordCtx, accountID)
	cancel()
	if err != nil {
		return err
	}
	if !recorded {
		return nil
	}
	lang, _ := m.preferences(ctx, userID)
	badge, sends := m.badgeAndSends(userID)
	payload, err := BuildReauth(accountID, address, lang, badge)
	if err != nil {
		return err
	}
	m.sendAll(ctx, userID, devices, sends, payload)
	return nil
}

func (m *Manager) notice(ctx context.Context, userID string, n Notice) error {
	devices, err := m.listDevices(ctx, userID)
	if err != nil || len(devices) == 0 {
		return err
	}
	lang, detail := m.preferences(ctx, userID)
	badge, sends := m.badgeAndSends(userID)
	payload, err := buildNoticeFitting(n, detail, lang, badge)
	if err != nil {
		return err
	}
	m.sendAll(ctx, userID, devices, sends, payload)
	return nil
}

// badgeAndSends is the badge a push outside the stream carries, and the
// in-flight limit it shares with the person's stream when they have one.
func (m *Manager) badgeAndSends(userID string) (int, chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.watches[userID]; w != nil {
		return int(w.badge.Load()), w.sends
	}
	return 0, make(chan struct{}, sendsPerUser)
}

// streamEnd is why one stream stopped.
type streamEnd int

const (
	endStopped   streamEnd = iota // the watch is stopping
	endNoDevices                  // nobody to push to
	endOff                        // notifications turned off
	endClosed                     // the hub ended a stream that worked
	endFailed                     // it couldn't open, or ended at once
)

// run holds w's stream until w stops, opening it again after it ends.
func (m *Manager) run(ctx context.Context, w *watch) {
	defer m.wg.Done()
	defer m.dropWatch(w)

	queue := make(chan live.ArrivedData, queuedArrivals)
	var delivering sync.WaitGroup
	delivering.Add(1)
	go func() {
		defer delivering.Done()
		for data := range queue {
			m.deliver(ctx, w, data)
		}
	}()
	defer func() {
		close(queue)
		delivering.Wait()
	}()

	backoff := m.minBackoff
	for {
		end, err := m.stream(ctx, w, queue)
		switch end {
		case endStopped, endNoDevices:
			return
		case endOff:
			backoff = m.minBackoff
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			continue
		case endClosed:
			// It worked until now (the person signed out somewhere, or it
			// fell behind): open it again soon.
			backoff = m.minBackoff
		case endFailed:
			if ctx.Err() != nil {
				return
			}
			m.logger.Warn("push: notification stream failed; retrying", "userId", w.userID, "error", err, "wait", backoff)
		}
		if !sleep(ctx, backoff) {
			return
		}
		if end == endFailed {
			backoff = min(backoff*2, m.maxBackoff)
		}
	}
}

// stream opens one stream of w's and reads it until it ends.
func (m *Manager) stream(ctx context.Context, w *watch, queue chan<- live.ArrivedData) (streamEnd, error) {
	devices, err := m.listDevices(ctx, w.userID)
	if err != nil {
		if ctx.Err() != nil {
			return endStopped, nil
		}
		return endFailed, err
	}
	if len(devices) == 0 {
		return endNoDevices, nil
	}
	m.prepareResume(ctx, w)

	sub, err := m.streams.Notifications(ctx, w.userID)
	if err != nil {
		if ctx.Err() != nil {
			return endStopped, nil
		}
		return endFailed, err
	}
	defer sub.Close()
	received := false
	for {
		select {
		case <-ctx.Done():
			return endStopped, nil
		case e, ok := <-sub.Events:
			if !ok {
				if received {
					return endClosed, nil
				}
				return endFailed, errors.New("the stream ended before its first event")
			}
			received = true
			switch e.Type {
			case live.EventOff:
				return endOff, nil
			case live.EventCounts:
				if d, ok := e.Data.(live.CountsData); ok {
					w.badge.Store(int64(unseenTotal(d)))
				}
			case live.EventArrived:
				d, ok := e.Data.(live.ArrivedData)
				if !ok {
					continue
				}
				select {
				case queue <- d:
				default:
					m.logger.Warn("push: arrivals waiting too long to be sent; dropping one", "userId", w.userID)
				}
			}
		}
	}
}

func unseenTotal(d live.CountsData) int {
	total := 0
	for _, f := range d.Folders {
		total += int(f.Unseen)
	}
	return total
}

// prepareResume works out where w's next notifier resumes: the latest
// positions this process saw, else the saved ones, each only while recent.
// A failed read is logged; the notifier then resumes from what is in
// memory, or starts fresh.
func (m *Manager) prepareResume(ctx context.Context, w *watch) {
	loadCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	saved, err := m.store.LoadFolderState(loadCtx, w.userID)
	cancel()
	if err != nil && ctx.Err() == nil {
		m.logger.Warn("push: reading where watching left off failed; starting fresh", "userId", w.userID, "error", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for account, folders := range saved {
		for folder, s := range folders {
			k := posKey{accountID: account, folder: folder}
			p := w.positions[k]
			if p == nil {
				p = &position{}
				w.positions[k] = p
			}
			if !p.haveSaved {
				p.saved, p.haveSaved = s, true
			}
		}
	}
	resume := make(map[string]map[string]live.FolderPosition)
	for k, p := range w.positions {
		var s FolderState
		switch {
		case !p.latestAt.IsZero() && now.Sub(p.latestAt) < resumeMaxAge:
			s = p.latest
		case p.haveSaved && p.latestAt.IsZero():
			// The store only returns positions recent enough to resume.
			s = p.saved
		default:
			continue
		}
		if resume[k.accountID] == nil {
			resume[k.accountID] = make(map[string]live.FolderPosition)
		}
		resume[k.accountID][k.folder] = live.FolderPosition{UIDValidity: s.UIDValidity, UIDNext: s.UIDNext}
	}
	w.resume = resume
}

// deliver pushes one arrival to every device of w's person.
func (m *Manager) deliver(ctx context.Context, w *watch, data live.ArrivedData) {
	devices, err := m.listDevices(ctx, w.userID)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Warn("push: listing devices failed; an arrival goes unsent", "userId", w.userID, "error", err)
		}
		return
	}
	if len(devices) == 0 {
		m.dropWatch(w)
		return
	}
	lang, detail := m.preferences(ctx, w.userID)
	payload, err := buildArrivedFitting(data, detail, lang, int(w.badge.Load()))
	if err != nil {
		m.logger.Warn("push: building an arrival push failed", "userId", w.userID, "error", err)
		return
	}
	if m.sendAll(ctx, w.userID, devices, w.sends, payload) {
		remaining, err := m.listDevices(ctx, w.userID)
		if err != nil {
			if ctx.Err() == nil {
				m.logger.Warn("push: listing devices failed", "userId", w.userID, "error", err)
			}
			return
		}
		if len(remaining) == 0 {
			m.dropWatch(w)
		}
	}
}

// sendAll sends payload to every device, at most cap(sends) at once, and
// reports whether a push service said a device is gone (it is deleted).
func (m *Manager) sendAll(ctx context.Context, userID string, devices []Device, sends chan struct{}, payload []byte) (gone bool) {
	var (
		wg      sync.WaitGroup
		goneAny atomic.Bool
	)
	for _, d := range devices {
		select {
		case sends <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return goneAny.Load()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sends }()
			if m.sendOne(ctx, userID, d, payload) {
				goneAny.Store(true)
			}
		}()
	}
	wg.Wait()
	return goneAny.Load()
}

// sendOne sends to one device and records the outcome; true when the
// device is gone. Logs name the device by id: its endpoint identifies it to
// its push service.
func (m *Manager) sendOne(ctx context.Context, userID string, d Device, payload []byte) (gone bool) {
	err := m.sender.Send(ctx, d, m.keys, payload)
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	switch {
	case err == nil:
		if err := m.store.MarkSuccess(storeCtx, d.ID); err != nil {
			m.logger.Warn("push: recording a delivered push failed", "deviceId", d.ID, "error", err)
		}
		return false
	case errors.Is(err, ErrGone):
		if err := m.store.DeleteEndpoint(storeCtx, d.Endpoint); err != nil {
			m.logger.Warn("push: deleting a device its push service no longer knows failed", "deviceId", d.ID, "error", err)
		} else {
			m.logger.Info("push: device gone; deleted", "userId", userID, "deviceId", d.ID)
		}
		return true
	case ctx.Err() != nil:
		return false
	default:
		m.logger.Warn("push: a push wasn't delivered", "userId", userID, "deviceId", d.ID, "error", err)
		return false
	}
}

func (m *Manager) listDevices(ctx context.Context, userID string) ([]Device, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return m.store.ListForUser(ctx, userID)
}

// preferences reads the person's language and detail. When they can't be
// read the push still goes out, in English and showing nothing of the
// message: nobody's choice to hide it is ever overridden.
func (m *Manager) preferences(ctx context.Context, userID string) (lang, detail string) {
	if m.prefs == nil {
		return "", DetailNone
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	lang, detail, err := m.prefs(ctx, userID)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Warn("push: reading preferences failed; sending without detail", "userId", userID, "error", err)
		}
		return "", DetailNone
	}
	return lang, detail
}

// saveLoop saves the watched users' positions as they move, each folder
// at most once per saveEvery.
func (m *Manager) saveLoop(ctx context.Context) {
	defer m.wg.Done()
	t := time.NewTicker(m.saveTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			watches := make([]*watch, 0, len(m.watches))
			for _, w := range m.watches {
				watches = append(watches, w)
			}
			m.mu.Unlock()
			for _, w := range watches {
				m.savePositions(ctx, w, false)
			}
		}
	}
}

// savePositions writes w's positions that are due, or with all every one
// that moved since its last save (on shutdown).
func (m *Manager) savePositions(ctx context.Context, w *watch, all bool) {
	type write struct {
		k posKey
		s FolderState
	}
	var due []write
	m.mu.Lock()
	now := m.now()
	for k, p := range w.positions {
		if p.latestAt.IsZero() {
			continue
		}
		moved := !p.haveSaved || p.saved != p.latest
		switch {
		case all && moved:
		case !all && moved && now.Sub(p.savedAt) >= saveEvery:
		case !all && now.Sub(p.savedAt) >= refreshEvery:
		default:
			continue
		}
		due = append(due, write{k: k, s: p.latest})
	}
	m.mu.Unlock()

	for _, d := range due {
		saveCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		err := m.store.SaveFolderState(saveCtx, w.userID, d.k.accountID, d.k.folder, d.s.UIDValidity, d.s.UIDNext)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				m.logger.Warn("push: saving where watching stands failed", "userId", w.userID, "accountId", d.k.accountID, "error", err)
			}
			continue
		}
		m.mu.Lock()
		if p := w.positions[d.k]; p != nil {
			p.saved, p.haveSaved, p.savedAt = d.s, true, now
		}
		m.mu.Unlock()
	}
}

// buildArrivedFitting is BuildArrived, shortening the subject and sender
// name until the payload fits the padded record: a long subject still
// notifies, cut short.
func buildArrivedFitting(data live.ArrivedData, detail, lang string, badge int) ([]byte, error) {
	data.Messages = append([]live.ArrivedMessage(nil), data.Messages...)
	for {
		payload, err := BuildArrived(data, detail, lang, badge)
		if err != nil || len(payload) <= MaxPayload {
			return payload, err
		}
		shortened := false
		for i := range data.Messages {
			msg := &data.Messages[i]
			if s, ok := halve(msg.Subject); ok {
				msg.Subject, shortened = s, true
			}
			if s, ok := halve(msg.From.Name); ok {
				msg.From.Name, shortened = s, true
			}
			if s, ok := halve(msg.From.Email); ok && msg.From.Name == "" {
				msg.From.Email, shortened = s, true
			}
		}
		if !shortened {
			return nil, ErrPayloadTooLarge
		}
	}
}

// buildNoticeFitting is BuildNotice, shortening a long subject until the
// payload fits.
func buildNoticeFitting(n Notice, detail, lang string, badge int) ([]byte, error) {
	for {
		payload, err := BuildNotice(n, detail, lang, badge)
		if err != nil || len(payload) <= MaxPayload {
			return payload, err
		}
		s, ok := halve(n.Subject)
		if !ok {
			return nil, ErrPayloadTooLarge
		}
		n.Subject = s
	}
}

// halve cuts s to about half its characters, ending in an ellipsis; false
// when it is already too short to cut.
func halve(s string) (string, bool) {
	n := utf8.RuneCountInString(s)
	if n <= 8 {
		return s, false
	}
	keep := n / 2
	i := 0
	for pos := range s {
		if i == keep {
			return s[:pos] + "…", true
		}
		i++
	}
	return s, false
}

// sleep waits d, false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
