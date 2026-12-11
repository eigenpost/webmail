package live

import (
	"context"
	"errors"
	"maps"
	"net"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

type env struct {
	srv    *imaptest.Server
	pool   *pool.Pool
	probes *countingPool
	hub    *Hub
	cfg    imap.SessionConfig
	ctx    context.Context
}

// countingPool is the pool with its probes counted per account.
type countingPool struct {
	*pool.Pool
	mu     sync.Mutex
	probes map[string]int
	// hold, when set before the first watch, keeps probes from reaching
	// the pool until it is closed.
	hold chan struct{}
}

func (c *countingPool) Probe(ctx context.Context, userID string, cfg imap.SessionConfig) error {
	c.mu.Lock()
	c.probes[cfg.AccountID]++
	c.mu.Unlock()
	if c.hold != nil {
		select {
		case <-c.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.Pool.Probe(ctx, userID, cfg)
}

func (c *countingPool) count(accountID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.probes[accountID]
}

func folder(name string, uidValidity uint32, msgs ...imaptest.Message) imaptest.Folder {
	return imaptest.Folder{Name: name, Delimiter: "/", UIDValidity: uidValidity, Messages: msgs, RealFetch: true}
}

func newEnv(t *testing.T, opts ...imaptest.Option) *env {
	t.Helper()
	return newEnvWith(t, pool.Config{}, nil, opts...)
}

// newEnvWith is newEnv with pool settings (PerAccount and LivenessAfter
// get the test defaults) and hub options.
func newEnvWith(t *testing.T, pcfg pool.Config, hopts []HubOption, opts ...imaptest.Option) *env {
	t.Helper()
	if len(opts) == 0 {
		opts = []imaptest.Option{imaptest.WithFolders([]imaptest.Folder{
			folder("INBOX", 1, imaptest.Message{UID: 1, Body: "a"}, imaptest.Message{UID: 2, Body: "b"}),
			folder("Work", 2),
		})}
	}
	srv := imaptest.NewServer(t, opts...)
	t.Cleanup(srv.Close)

	pcfg.PerAccount, pcfg.LivenessAfter = 4, time.Hour
	p := pool.New(pcfg)
	counting := &countingPool{Pool: p, probes: make(map[string]int)}
	h := NewHub(Config{PollInterval: 50 * time.Millisecond, RecoveryWindow: time.Minute}, counting, nil, hopts...)
	h.debounce = 10 * time.Millisecond
	h.delayedIdleRefresh = 50 * time.Millisecond
	h.stopGrace = 50 * time.Millisecond
	h.inboxEvery = 30 * time.Millisecond
	h.maxBackoff = 100 * time.Millisecond
	t.Cleanup(func() {
		h.Close()
		_ = p.Close(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return &env{
		srv:    srv,
		pool:   p,
		probes: counting,
		hub:    h,
		cfg:    accountOn(srv, "acct-1"),
		ctx:    ctx,
	}
}

// accountOn is the session config of account accountID on srv.
func accountOn(srv *imaptest.Server, accountID string) imap.SessionConfig {
	host, portStr, _ := net.SplitHostPort(srv.Addr())
	port, _ := strconv.Atoi(portStr)
	return imap.SessionConfig{AccountID: accountID, Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: "u", Secret: "p"}
}

func (e *env) subscribe(t *testing.T, folder, lastEventID string) *Subscription {
	t.Helper()
	sub, err := e.hub.Subscribe(e.ctx, "user-1", e.cfg, folder, lastEventID)
	if err != nil {
		t.Fatalf("Subscribe(%s) error = %v", folder, err)
	}
	t.Cleanup(sub.Close)
	return sub
}

// waitIdle waits until the watch is idling, so a pushed notification
// reaches it.
func (e *env) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(eventWait)
	for e.srv.IdlingConnections() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the watch never started idling")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// eventWait bounds every wait for something the hub should do soon: generous, so a
// machine busy with other suites doesn't fail a test, and still far below the
// minute-long backoffs the tests rely on.
const eventWait = 10 * time.Second

// next returns the next event that isn't of a skipped type.
func next(t *testing.T, sub *Subscription, skip ...string) Event {
	t.Helper()
	timeout := time.After(eventWait)
	for {
		select {
		case e, ok := <-sub.Events:
			if !ok {
				t.Fatal("the subscription ended")
			}
			skipped := false
			for _, s := range skip {
				skipped = skipped || e.Type == s
			}
			if !skipped {
				return e
			}
		case <-timeout:
			t.Fatalf("no event within %v", eventWait)
		}
	}
}

func TestHub_SubscribersShareOneWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.subscribe(t, "INBOX", "")
	b := e.subscribe(t, "INBOX", "")

	if n := e.hub.WatchCount(); n != 1 {
		t.Fatalf("WatchCount() = %d, want 1", n)
	}
	if _, _, watching := e.pool.Stats("acct-1"); watching != 1 {
		t.Fatalf("watching sessions = %d, want 1", watching)
	}

	e.waitIdle(t)
	uid := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "new"})
	e.srv.PushUnilateral("* 3 EXISTS")

	for name, sub := range map[string]*Subscription{"a": a, "b": b} {
		ev := next(t, sub, EventFlagsMayHaveChanged)
		if ev.Type != EventNew || !reflect.DeepEqual(ev.Data.(UIDsData).UIDs, []uint32{uid}) {
			t.Fatalf("subscriber %s got %+v, want new [%d]", name, ev, uid)
		}
		if got := ev.Data.(UIDsData).Exists; got != 3 {
			t.Fatalf("subscriber %s: exists = %d, want 3", name, got)
		}
	}
}

func TestHub_LastUnsubscribeStopsWatchAfterGrace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.subscribe(t, "INBOX", "")
	b := e.subscribe(t, "INBOX", "")
	a.Close()
	// Past the grace period: one stream left keeps the watch.
	time.Sleep(2 * e.hub.stopGrace)
	if n := e.hub.WatchCount(); n != 1 {
		t.Fatalf("WatchCount() = %d with one stream left, want 1", n)
	}
	b.Close()
	b.Close() // idempotent

	deadline := time.Now().Add(eventWait)
	for e.hub.WatchCount() != 0 || watching(e) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("watch still running after the grace period: watches %d, watching sessions %d", e.hub.WatchCount(), watching(e))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func watching(e *env) int {
	_, _, w := e.pool.Stats("acct-1")
	return w
}

func TestHub_ResubscribeWithinGraceReusesWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.subscribe(t, "INBOX", "")
	a.Close()
	b := e.subscribe(t, "INBOX", "")
	_ = b
	if n := e.srv.CountCommand("IDLE"); n > 1 {
		t.Fatalf("IDLE count = %d, want the first watch reused", n)
	}
	if watching(e) != 1 {
		t.Fatalf("watching = %d, want 1", watching(e))
	}
}

func TestHub_UnknownFolderFails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.hub.Subscribe(e.ctx, "user-1", e.cfg, "Nope", ""); !errors.Is(err, imap.ErrFolderGone) {
		t.Fatalf("Subscribe(unknown folder) = %v, want ErrFolderGone", err)
	}
	if watching(e) != 0 {
		t.Fatalf("watching = %d after a failed subscribe, want 0", watching(e))
	}
}

func TestHub_InboxCountsWhileAnotherFolderIsOpen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "")

	// Let the poller record the starting counts, then change them. A second
	// STATUS means the first one's answer was read.
	if !waitUntil(func() bool { return e.srv.CountCommand("STATUS") >= 2 }) {
		t.Fatal("the inbox poller never ran")
	}
	e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "unread"})

	ev := next(t, sub, EventFlagsMayHaveChanged)
	if ev.Type != EventInbox {
		t.Fatalf("event = %+v, want inbox", ev)
	}
	if got := ev.Data.(InboxData); got.Messages != 3 || got.Unseen != 3 {
		t.Fatalf("inbox counts = %+v, want 3 messages, 3 unseen", got)
	}

	// Unchanged counts send nothing more.
	select {
	case ev := <-sub.Events:
		if ev.Type == EventInbox {
			t.Fatalf("a second inbox event without a change: %+v", ev)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

// --- Changes made elsewhere ---

func TestHub_RemovedFromOutside(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.RemoveFromOutside("INBOX", 1)
	e.srv.PushUnilateral("* 1 EXPUNGE")

	ev := next(t, sub, EventFlagsMayHaveChanged)
	if ev.Type != EventRemoved || !reflect.DeepEqual(ev.Data.(UIDsData).UIDs, []uint32{1}) {
		t.Fatalf("event = %+v, want removed [1]", ev)
	}
	if got := ev.Data.(UIDsData).Exists; got != 1 {
		t.Fatalf("exists = %d, want 1", got)
	}
}

// TestHub_ExistsIsTheCountAfterTheChange: each
// new and removed event carries the folder's count in step with the changes.
func TestHub_ExistsIsTheCountAfterTheChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	steps := []struct {
		name string
		act  func() string // changes the folder; returns the unilateral line
		want string
		n    uint32
	}{
		{"new", func() string {
			e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "c"})
			return "* 3 EXISTS"
		}, EventNew, 3},
		{"another new", func() string {
			e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "d"})
			return "* 4 EXISTS"
		}, EventNew, 4},
		{"removed", func() string {
			e.srv.RemoveFromOutside("INBOX", 1)
			return "* 1 EXPUNGE"
		}, EventRemoved, 3},
		{"removed again", func() string {
			e.srv.RemoveFromOutside("INBOX", 2)
			return "* 1 EXPUNGE"
		}, EventRemoved, 2},
	}
	for _, step := range steps {
		e.waitIdle(t)
		e.srv.PushUnilateral(step.act())
		ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox)
		if ev.Type != step.want {
			t.Fatalf("%s: event = %+v, want %s", step.name, ev, step.want)
		}
		if got := ev.Data.(UIDsData).Exists; got != step.n {
			t.Fatalf("%s: exists = %d, want %d", step.name, got, step.n)
		}
	}
}

func TestHub_FlagsWithCondstore(t *testing.T) {
	t.Parallel()
	e := newEnv(t,
		imaptest.WithCapabilities(append(append([]string{}, imaptest.DefaultCapabilities...), "CONDSTORE")),
		imaptest.WithFolders([]imaptest.Folder{folder("INBOX", 1, imaptest.Message{UID: 1, Body: "a"}, imaptest.Message{UID: 2, Body: "b"})}),
	)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.SetFlagsFromOutside("INBOX", 2, []string{`\Seen`})
	e.srv.PushUnilateral(`* 2 FETCH (FLAGS (\Seen))`)

	ev := next(t, sub)
	want := FlagsData{Folder: "INBOX", Changes: []FlagChange{{UID: 2, Flags: []string{`\Seen`}}}}
	if ev.Type != EventFlags || !reflect.DeepEqual(ev.Data, want) {
		t.Fatalf("event = %+v, want %+v", ev, want)
	}
}

func TestHub_FlagsMayHaveChangedWithoutCondstore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.SetFlagsFromOutside("INBOX", 2, []string{`\Seen`})
	e.srv.PushUnilateral(`* 2 FETCH (FLAGS (\Seen))`)

	if ev := next(t, sub); ev.Type != EventFlagsMayHaveChanged {
		t.Fatalf("event = %+v, want flagsMayHaveChanged", ev)
	}
}

func TestHub_FolderGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "")
	e.waitIdle(t)
	e.srv.RemoveFolderFromOutside("Work")
	e.srv.DropConnections() // the watch's next SELECT finds the folder gone

	ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventReload, EventServer)
	if ev.Type != EventFolderGone {
		t.Fatalf("event = %+v, want folderGone", ev)
	}
	select {
	case _, ok := <-sub.Events:
		if ok {
			t.Fatal("the subscription continued after folderGone")
		}
	case <-time.After(eventWait):
		t.Fatal("the subscription did not end after folderGone")
	}
}

// --- Recovery ---

func TestHub_ReplaysMissedEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	keep := e.subscribe(t, "INBOX", "") // holds the watch while the other stream is away
	_ = keep

	first := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "one"})
	e.srv.PushUnilateral("* 3 EXISTS")
	seen := next(t, first, EventFlagsMayHaveChanged)
	first.Close()

	// Two changes while the stream is gone.
	e.waitIdle(t)
	// The inbox count updates that go with each change come as events of their own, sometimes
	// before the change's event under load; this test is about new and removed, so they're skipped.
	uid2 := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "two"})
	e.srv.PushUnilateral("* 4 EXISTS")
	next(t, keep, EventFlagsMayHaveChanged, EventInbox)
	e.waitIdle(t)
	e.srv.RemoveFromOutside("INBOX", 1)
	e.srv.PushUnilateral("* 1 EXPUNGE")
	next(t, keep, EventFlagsMayHaveChanged, EventInbox)

	again := e.subscribe(t, "INBOX", strconv.FormatUint(seen.ID, 10))
	got := []Event{next(t, again, EventFlagsMayHaveChanged, EventInbox), next(t, again, EventFlagsMayHaveChanged, EventInbox)}
	if got[0].Type != EventNew || !reflect.DeepEqual(got[0].Data.(UIDsData).UIDs, []uint32{uid2}) ||
		got[1].Type != EventRemoved || !reflect.DeepEqual(got[1].Data.(UIDsData).UIDs, []uint32{1}) {
		t.Fatalf("replayed %+v, want new [%d] then removed [1]", got, uid2)
	}
	if got[0].ID <= seen.ID || got[1].ID <= got[0].ID {
		t.Fatalf("event ids %d, %d after %d are not increasing", got[0].ID, got[1].ID, seen.ID)
	}
	// A replayed event keeps the count it was sent with: 2 + 2 - 1 after the
	// removal. The two changes can land in one delta, and then both carry it.
	if a, b := got[0].Data.(UIDsData).Exists, got[1].Data.(UIDsData).Exists; b != 3 || (a != 3 && a != 4) {
		t.Fatalf("replayed exists = %d then %d, want 3 or 4 then 3", a, b)
	}
}

func TestHub_UnknownLastEventIDGetsReload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, id := range []string{"0", "1", "not-a-number"} {
		sub := e.subscribe(t, "INBOX", id)
		if ev := next(t, sub); ev.Type != EventReload {
			t.Fatalf("Last-Event-ID %q: first event %+v, want reload", id, ev)
		}
		sub.Close()
	}
}

func TestHub_RestartsAfterDropAndSendsReload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	logins := e.srv.Logins()

	start := time.Now()
	e.srv.DropConnections()

	ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventServer)
	if ev.Type != EventReload {
		t.Fatalf("event after the connection dropped = %+v, want reload", ev)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("restart took %v", took)
	}
	if e.srv.Logins() <= logins {
		t.Fatal("the watch did not reconnect")
	}

	// And it keeps watching.
	e.waitIdle(t)
	uid := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "after"})
	e.srv.PushUnilateral("* 3 EXISTS")
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventServer); ev.Type != EventNew || ev.Data.(UIDsData).UIDs[0] != uid {
		t.Fatalf("event after the restart = %+v, want new [%d]", ev, uid)
	}
}

func TestHub_PollsWithoutIdle(t *testing.T) {
	t.Parallel()
	e := newEnv(t,
		imaptest.WithCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "UIDPLUS"}),
		imaptest.WithFolders([]imaptest.Folder{folder("INBOX", 1, imaptest.Message{UID: 1, Body: "a"})}),
	)
	sub := e.subscribe(t, "INBOX", "")
	uid := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "polled"})
	if ev := next(t, sub, EventFlagsMayHaveChanged); ev.Type != EventNew || ev.Data.(UIDsData).UIDs[0] != uid {
		t.Fatalf("event = %+v, want new [%d] from polling", ev, uid)
	}
	if n := e.srv.CountCommand("IDLE"); n != 0 {
		t.Fatalf("IDLE count = %d on a server without IDLE", n)
	}
}

// TestHub_DelayedIdleServerIsCheckedOften: on Gmail (X-GM-EXT-1), whose IDLE
// notifications come late or never, a change is found without one.
func TestHub_DelayedIdleServerIsCheckedOften(t *testing.T) {
	t.Parallel()
	e := newEnv(t,
		imaptest.WithCapabilities(append(append([]string{}, imaptest.DefaultCapabilities...), "CONDSTORE", "X-GM-EXT-1")),
		imaptest.WithFolders([]imaptest.Folder{folder("INBOX", 1, imaptest.Message{UID: 1, Body: "a"})}),
	)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	uid := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "silent"}) // no notification pushed
	if ev := next(t, sub, EventInbox); ev.Type != EventNew || ev.Data.(UIDsData).UIDs[0] != uid {
		t.Fatalf("event = %+v, want new [%d]", ev, uid)
	}
	// Quiet checks cost one SELECT, not a UID SEARCH each.
	searches, selects := e.srv.CountCommand("UID SEARCH"), e.srv.CountCommand("SELECT")
	if !waitUntil(func() bool { return e.srv.CountCommand("SELECT") >= selects+3 }) {
		t.Fatal("no quiet checks while nothing changed")
	}
	if n := e.srv.CountCommand("UID SEARCH") - searches; n > 1 {
		t.Fatalf("%d UID SEARCHes while nothing changed, want none", n)
	}
}

// --- Watch capacity and lifecycle ---

// ended waits for sub's channel to close, skipping events.
func ended(t *testing.T, sub *Subscription) {
	t.Helper()
	timeout := time.After(eventWait)
	for {
		select {
		case _, ok := <-sub.Events:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("the subscription did not end")
		}
	}
}

// staysQuiet checks that no login reaches the server for a while longer
// than the hub's restart backoff.
func staysQuiet(t *testing.T, e *env, logins int, what string) {
	t.Helper()
	time.Sleep(4 * e.hub.maxBackoff)
	if n := e.srv.Logins(); n != logins {
		t.Fatalf("%s: %d logins afterwards, want none", what, n-logins)
	}
	if n := e.hub.WatchCount(); n != 0 {
		t.Fatalf("%s: %d watches still running, want 0", what, n)
	}
	if w := watching(e); w != 0 {
		t.Fatalf("%s: %d watching sessions, want 0", what, w)
	}
}

func fourFolders() imaptest.Option {
	return imaptest.WithFolders([]imaptest.Folder{
		folder("INBOX", 1), folder("Sent", 2), folder("Drafts", 3), folder("Archive", 4),
	})
}

// staysOpen fails if sub ends, or its watch restarts (a reconnect sends
// reload), within d.
func staysOpen(t *testing.T, sub *Subscription, d time.Duration, name string) {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev, ok := <-sub.Events:
			if !ok {
				t.Fatalf("the %s stream ended", name)
			}
			if ev.Type == EventReload {
				t.Fatalf("the %s watch restarted: %+v", name, ev)
			}
		case <-timeout:
			return
		}
	}
}

// leaseAtOnce checks the account still gets a request session within 1 s.
func leaseAtOnce(t *testing.T, e *env) {
	t.Helper()
	ctx, cancel := context.WithTimeout(e.ctx, time.Second)
	defer cancel()
	l, err := e.pool.Lease(ctx, "user-1", e.cfg)
	if err != nil {
		t.Fatalf("Lease() = %v, want a session at once", err)
	}
	if err := l.Close(ctx); err != nil {
		t.Fatalf("Lease.Close() = %v", err)
	}
}

// TestHub_TwoFoldersStreamTogether: two tabs on two folders of one account
// both keep streaming, and requests still get a session.
func TestHub_TwoFoldersStreamTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fourFolders())
	inboxSub := e.subscribe(t, "INBOX", "")
	sent := e.subscribe(t, "Sent", "")

	// Five times the longest hub timer (the restart backoff).
	staysOpen(t, inboxSub, 5*e.hub.maxBackoff, "INBOX")
	// Sent's buffered channel still holds anything sent meanwhile,
	// including its close.
	staysOpen(t, sent, 100*time.Millisecond, "Sent")

	if n, w := e.hub.WatchCount(), watching(e); n != 2 || w != 2 {
		t.Fatalf("watches %d, watching sessions %d; want 2, 2", n, w)
	}
	leaseAtOnce(t, e)
}

// TestHub_ThirdFolderEndsGraceWatch: at the cap, a new folder ends a watch
// without streams, not one a tab is showing.
func TestHub_ThirdFolderEndsGraceWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fourFolders())
	e.hub.stopGrace = time.Minute // the closed stream's watch stays in grace
	first := e.subscribe(t, "INBOX", "")
	sent := e.subscribe(t, "Sent", "")
	first.Close()
	drafts := e.subscribe(t, "Drafts", "")

	staysOpen(t, sent, 500*time.Millisecond, "Sent")
	if !waitUntil(func() bool { return e.hub.WatchCount() == 2 && watching(e) == 2 }) {
		t.Fatalf("watches %d, watching sessions %d; want 2, 2", e.hub.WatchCount(), watching(e))
	}
	staysOpen(t, drafts, 100*time.Millisecond, "Drafts")
	leaseAtOnce(t, e)
}

// TestHub_ThirdFolderEndsOldestWhenAllShown: with every watch showing in a
// tab, the oldest ends; its stream closes and the client reconnects.
func TestHub_ThirdFolderEndsOldestWhenAllShown(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fourFolders())
	first := e.subscribe(t, "INBOX", "")
	sent := e.subscribe(t, "Sent", "")
	drafts := e.subscribe(t, "Drafts", "")

	ended(t, first)
	staysOpen(t, sent, 500*time.Millisecond, "Sent")
	staysOpen(t, drafts, 100*time.Millisecond, "Drafts")
	if !waitUntil(func() bool { return e.hub.WatchCount() == 2 && watching(e) == 2 }) {
		t.Fatalf("watches %d, watching sessions %d; want 2, 2", e.hub.WatchCount(), watching(e))
	}
	leaseAtOnce(t, e)
}

// TestHub_QuickFolderSwitchesLeaveRoom: clicking through four folders
// within the grace period leaves the account's requests a session.
func TestHub_QuickFolderSwitchesLeaveRoom(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fourFolders())
	e.hub.stopGrace = time.Minute
	var last *Subscription
	for _, f := range []string{"INBOX", "Sent", "Drafts", "Archive"} {
		if last != nil {
			last.Close()
		}
		last = e.subscribe(t, f, "")
	}
	if !waitUntil(func() bool { return e.hub.WatchCount() == 2 && watching(e) == 2 }) {
		t.Fatalf("watches %d, watching sessions %d; want 2, 2", e.hub.WatchCount(), watching(e))
	}
	staysOpen(t, last, 200*time.Millisecond, "Archive")
	leaseAtOnce(t, e)
}

// TestHub_LogoutStopsWatch: logout ends the user's watches and their
// streams, and nothing reconnects.
func TestHub_LogoutStopsWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "") // a non-inbox folder also runs the inbox poller
	e.waitIdle(t)
	// The poller's first round logs in on a session of its own; count
	// logins once it has, so only one after logout shows.
	if !waitUntil(func() bool { return e.srv.CountCommand("STATUS") >= 1 }) {
		t.Fatal("the inbox poller never ran")
	}
	logins := e.srv.Logins()

	if err := e.hub.CloseUser(e.ctx, "user-1"); err != nil {
		t.Fatalf("hub.CloseUser() = %v", err)
	}
	if err := e.pool.CloseUser(e.ctx, "user-1"); err != nil {
		t.Fatalf("pool.CloseUser() = %v", err)
	}
	ended(t, sub)
	staysQuiet(t, e, logins, "after logout")
}

// TestHub_AccountRemovalStopsWatch: removing the account ends its watch;
// a restart that finds the account gone ends it too.
func TestHub_AccountRemovalStopsWatch(t *testing.T) {
	t.Parallel()
	resolve := func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error) {
		return imap.SessionConfig{}, errors.New("account not found")
	}
	e := newEnvWith(t, pool.Config{}, []HubOption{WithResolver(resolve)})
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	logins := e.srv.Logins()

	if err := e.hub.CloseAccount(e.ctx, "acct-1"); err != nil {
		t.Fatalf("hub.CloseAccount() = %v", err)
	}
	if err := e.pool.CloseAccount(e.ctx, "acct-1"); err != nil {
		t.Fatalf("pool.CloseAccount() = %v", err)
	}
	ended(t, sub)
	staysQuiet(t, e, logins, "after removal")

	// A watch whose session drops after the account is gone doesn't come
	// back either.
	sub = e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	logins = e.srv.Logins()
	e.srv.DropConnections()
	ended(t, sub)
	staysQuiet(t, e, logins, "after a drop with the account gone")
}

// TestHub_CredentialUpdateNeverUsesOldCredentials: after the password
// changes, neither the closed watch nor a restarted one logs in with the
// old one, so the account is never marked needs_update.
func TestHub_CredentialUpdateNeverUsesOldCredentials(t *testing.T) {
	t.Parallel()
	var current atomic.Value
	current.Store("p")
	var failures atomic.Int32
	startLogin := func(string, imap.SessionConfig) (func(error), error) {
		return func(err error) {
			if err != nil {
				failures.Add(1)
			}
		}, nil
	}
	var e *env
	resolve := func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error) {
		cfg := e.cfg
		cfg.Secret = current.Load().(string)
		return cfg, nil
	}
	e = newEnvWith(t, pool.Config{StartLogin: startLogin}, []HubOption{WithResolver(resolve)})

	// The credentials are updated: the hub and the pool close the account.
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	logins := e.srv.Logins()
	e.srv.SetPassword("p2")
	current.Store("p2")
	if err := e.hub.CloseAccount(e.ctx, "acct-1"); err != nil {
		t.Fatalf("hub.CloseAccount() = %v", err)
	}
	if err := e.pool.CloseAccount(e.ctx, "acct-1"); err != nil {
		t.Fatalf("pool.CloseAccount() = %v", err)
	}
	ended(t, sub)
	staysQuiet(t, e, logins, "after the credential update")
	if n := failures.Load(); n != 0 {
		t.Fatalf("%d failed logins reported after the credential update, want 0", n)
	}

	// A watch opened with the old credentials before the update (its
	// stream raced it) restarts with the new ones after a drop.
	e.srv.SetPassword("p")
	current.Store("p")
	sub = e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.SetPassword("p2")
	current.Store("p2")
	e.srv.DropConnections()
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventServer); ev.Type != EventReload {
		t.Fatalf("event after the drop = %+v, want reload from the restarted watch", ev)
	}
	if n := failures.Load(); n != 0 {
		t.Fatalf("%d failed logins reported by the restart, want 0", n)
	}
}

func waitUntil(cond func() bool) bool {
	deadline := time.Now().Add(eventWait)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// --- Server state ---

// serverEvent waits for sub's next "server" event, skipping the others,
// and checks it carries no id.
func serverEvent(t *testing.T, sub *Subscription) bool {
	t.Helper()
	timeout := time.After(eventWait)
	for {
		select {
		case ev, ok := <-sub.Events:
			if !ok {
				t.Fatal("the subscription ended")
			}
			if ev.Type != EventServer {
				continue
			}
			if ev.ID != 0 {
				t.Fatalf("server event has id %d, want none", ev.ID)
			}
			return ev.Data.(ServerData).Reachable
		case <-timeout:
			t.Fatal("no server event within 3s")
		}
	}
}

// noServerEvent fails if sub gets a "server" event within d.
func noServerEvent(t *testing.T, sub *Subscription, d time.Duration, what string) {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev, ok := <-sub.Events:
			if ok && ev.Type == EventServer {
				t.Fatalf("%s: unexpected server event %+v", what, ev)
			}
		case <-timeout:
			return
		}
	}
}

// inBackoff reports whether one of h's watches is waiting out its restart
// backoff.
func inBackoff(h *Hub) bool {
	h.mu.Lock()
	watches := slices.Collect(maps.Values(h.watches))
	h.mu.Unlock()
	for _, w := range watches {
		w.mu.Lock()
		phase := w.phase
		w.mu.Unlock()
		if phase == phaseBackoff {
			return true
		}
	}
	return false
}

func proberCount(h *Hub) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.probers)
}

// TestHub_ProberFollowsWatches: an account is probed while it has a watch,
// once however many folders are open, and no longer after its last watch
// ends.
func TestHub_ProberFollowsWatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond

	time.Sleep(5 * e.hub.cfg.ProbeInterval)
	if n := e.probes.count("acct-1"); n != 0 {
		t.Fatalf("%d probes before any watch, want 0", n)
	}

	inbox := e.subscribe(t, "INBOX", "")
	work := e.subscribe(t, "Work", "")
	if n := proberCount(e.hub); n != 1 {
		t.Fatalf("%d probers for one account with two watches, want 1", n)
	}
	if !waitUntil(func() bool { return e.probes.count("acct-1") >= 3 }) {
		t.Fatalf("%d probes while watched, want them every interval", e.probes.count("acct-1"))
	}

	inbox.Close()
	if !waitUntil(func() bool { return e.hub.WatchCount() == 1 }) {
		t.Fatalf("%d watches after the INBOX watch's grace, want 1", e.hub.WatchCount())
	}
	if n := proberCount(e.hub); n != 1 {
		t.Fatalf("%d probers with one watch left, want 1", n)
	}

	work.Close()
	if !waitUntil(func() bool { return e.hub.WatchCount() == 0 && proberCount(e.hub) == 0 }) {
		t.Fatalf("watches %d, probers %d after the last stream closed; want 0, 0", e.hub.WatchCount(), proberCount(e.hub))
	}
	after := e.probes.count("acct-1")
	time.Sleep(5 * e.hub.cfg.ProbeInterval)
	if n := e.probes.count("acct-1") - after; n != 0 {
		t.Fatalf("%d probes after the last watch ended, want 0", n)
	}
}

// TestHub_NoServerEventWhileHealthy: probes that answer send nothing.
func TestHub_NoServerEventWhileHealthy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond
	sub := e.subscribe(t, "INBOX", "")
	if !waitUntil(func() bool { return e.probes.count("acct-1") >= 3 }) {
		t.Fatal("the account was not probed")
	}
	noServerEvent(t, sub, 200*time.Millisecond, "healthy server")
}

// TestHub_ServerEventsReachEveryStreamOfTheAccount: the server stops and
// starts answering; every stream of that account hears both, without ids
// and before the restarted watch's reload; another account's stream hears
// nothing; and a stream resuming with Last-Event-ID gets no server event
// replayed.
func TestHub_ServerEventsReachEveryStreamOfTheAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond
	other := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{folder("INBOX", 1)}))
	t.Cleanup(other.Close)

	inbox := e.subscribe(t, "INBOX", "")
	work := e.subscribe(t, "Work", "")
	elsewhere, err := e.hub.Subscribe(e.ctx, "user-1", accountOn(other, "acct-2"), "INBOX", "")
	if err != nil {
		t.Fatalf("Subscribe(acct-2) = %v", err)
	}
	t.Cleanup(elsewhere.Close)

	// An event before the outage, to resume from.
	e.waitIdle(t)
	uid := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "before"})
	e.srv.PushUnilateral("* 3 EXISTS")
	// The Inbox count poller runs too (Work is open) and may come first.
	before := next(t, inbox, EventFlagsMayHaveChanged, EventInbox)
	if before.Type != EventNew || before.Data.(UIDsData).UIDs[0] != uid {
		t.Fatalf("event = %+v, want new [%d]", before, uid)
	}

	e.srv.SetRefuseConnections(true)
	e.srv.DropConnections()
	for name, sub := range map[string]*Subscription{"INBOX": inbox, "Work": work} {
		if serverEvent(t, sub) {
			t.Fatalf("%s: first server event says reachable, want not", name)
		}
	}
	if e.hub.Reachable("acct-1") {
		t.Fatal("hub.Reachable(acct-1) = true while the server refuses connections")
	}
	// A stream opening now on a running watch opens; the handler tells it.
	late := e.subscribe(t, "INBOX", "")

	e.srv.SetRefuseConnections(false)
	for name, sub := range map[string]*Subscription{"INBOX": inbox, "Work": work, "late INBOX": late} {
		if !serverEvent(t, sub) {
			t.Fatalf("%s: server event after recovery says not reachable", name)
		}
		if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventServer); ev.Type != EventReload {
			t.Fatalf("%s: event after recovery = %+v, want reload", name, ev)
		}
	}
	noServerEvent(t, elsewhere, 100*time.Millisecond, "another account")

	resumed := e.subscribe(t, "INBOX", strconv.FormatUint(before.ID, 10))
	ev := next(t, resumed, EventFlagsMayHaveChanged, EventInbox)
	if ev.Type != EventReload || ev.ID <= before.ID {
		t.Fatalf("replay after the outage = %+v, want the reload (and no server event)", ev)
	}
	noServerEvent(t, resumed, 100*time.Millisecond, "replay")
}

// TestHub_RecoveryWakesBackedOffWatch: a watch waiting out a long restart
// backoff reconnects as soon as a probe finds the server back, and sends
// reload (vector "Server answers again after backed-off watch" in
// docs/api/live-and-notifications.md#test-vectors-server-state).
func TestHub_RecoveryWakesBackedOffWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond
	e.hub.minBackoff, e.hub.maxBackoff = time.Minute, time.Minute
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)

	e.srv.SetRefuseConnections(true)
	e.srv.DropConnections()
	if serverEvent(t, sub) {
		t.Fatal("server event says reachable after the drop")
	}
	if !waitUntil(func() bool { return inBackoff(e.hub) }) {
		t.Fatal("the watch never entered its restart backoff")
	}

	start := time.Now()
	e.srv.SetRefuseConnections(false)
	if !serverEvent(t, sub) {
		t.Fatal("server event after recovery says not reachable")
	}
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox); ev.Type != EventReload {
		t.Fatalf("event after recovery = %+v, want reload", ev)
	}
	// At once means well inside the watch's minute of backoff, with room for a busy machine.
	if took := time.Since(start); took > eventWait {
		t.Fatalf("reload came %v after recovery, want at once", took)
	}
}

// TestHub_RecoveryRestartsWatchOnOldSession: a probe finds the server not
// answering while the watch still idles on its connection; when the server
// answers again the watch restarts at once and sends reload, so changes it
// may have missed are caught up.
func TestHub_RecoveryRestartsWatchOnOldSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond
	e.hub.minBackoff, e.hub.maxBackoff = time.Minute, time.Minute
	// A probe before the refusal would keep its fresh connection as an idle
	// session, and later probes would answer on it: hold them until then.
	e.probes.hold = make(chan struct{})
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)

	e.srv.SetRefuseConnections(true) // the probe's fresh connection fails; the watch's stays
	close(e.probes.hold)
	if serverEvent(t, sub) {
		t.Fatal("server event says reachable while probes fail")
	}
	logins := e.srv.Logins()
	e.srv.SetRefuseConnections(false)
	if !serverEvent(t, sub) {
		t.Fatal("server event after recovery says not reachable")
	}
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox); ev.Type != EventReload {
		t.Fatalf("event after recovery = %+v, want reload", ev)
	}
	if e.srv.Logins() <= logins {
		t.Fatal("the watch did not reconnect")
	}
}

// TestHub_NewFolderFailsFastWhileUnreachable is the fail fast of
// docs/api/live-and-notifications.md#server-state for
// the events route: opening a folder not yet watched while the account's
// server is not answering fails at once with imap_unavailable; the watch
// stays in its grace period so the account is still probed, and once the
// server answers a new stream opens.
func TestHub_NewFolderFailsFastWhileUnreachable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hub.cfg.ProbeInterval = 20 * time.Millisecond
	e.hub.stopGrace = time.Minute
	inbox := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)

	e.srv.SetRefuseConnections(true)
	e.srv.DropConnections()
	if serverEvent(t, inbox) {
		t.Fatal("server event says reachable after the drop")
	}
	inbox.Close()

	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	sub, err := e.hub.Subscribe(ctx, "user-1", e.cfg, "Work", "")
	if err == nil {
		sub.Close()
		t.Fatal("Subscribe(Work) while unreachable succeeded, want imap_unavailable")
	}
	var unavailable *imap.ErrUnavailable
	if !errors.As(err, &unavailable) || !errors.Is(err, pool.ErrNotAnswering) {
		t.Fatalf("Subscribe(Work) while unreachable = %v, want an *imap.ErrUnavailable wrapping pool.ErrNotAnswering", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Subscribe(Work) failed after %v, want at once", took)
	}

	probes := e.probes.count("acct-1")
	if !waitUntil(func() bool { return e.probes.count("acct-1") >= probes+3 }) {
		t.Fatal("the account was not probed after the failed subscribe")
	}

	e.srv.SetRefuseConnections(false)
	if !waitUntil(func() bool { return e.hub.Reachable("acct-1") }) {
		t.Fatal("the account did not recover")
	}
	e.subscribe(t, "Work", "")
}

// TestHub_PausedServerStaysUnreachableUntilItAnswers is a server that
// freezes (`docker pause`): its port still accepts connections, but no
// greeting or reply comes, and nothing is closed. With a watch idling and
// an idle request session in the pool, a request stalls, the early and
// periodic probes find no answer, and the account goes unreachable once and
// stays so for many probe rounds; nothing that did not get an answer marks
// it reachable. Once the server answers again, the next probe round finds
// it back.
func TestHub_PausedServerStaysUnreachableUntilItAnswers(t *testing.T) {
	t.Parallel()
	const (
		interval     = 100 * time.Millisecond
		probeTimeout = 300 * time.Millisecond
	)
	e := newEnvWith(t, pool.Config{StallAfter: 100 * time.Millisecond, ProbeTimeout: probeTimeout}, nil)
	e.hub.cfg.ProbeInterval = interval
	var mu sync.Mutex
	var changes []bool
	unsubscribe := e.pool.SubscribeHealth("acct-1", func(reachable bool) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, reachable)
	})
	t.Cleanup(unsubscribe)
	got := func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return append([]bool(nil), changes...)
	}

	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	// Idle request sessions in the pool, as a browser leaves them.
	var leases []*pool.Lease
	for range 2 {
		l, err := e.pool.Lease(e.ctx, "user-1", e.cfg)
		if err != nil {
			t.Fatalf("Lease() = %v", err)
		}
		if _, _, err := l.ListFolders(e.ctx); err != nil {
			t.Fatalf("ListFolders() = %v", err)
		}
		leases = append(leases, l)
	}
	for _, l := range leases {
		if err := l.Close(e.ctx); err != nil {
			t.Fatalf("Close() = %v", err)
		}
	}

	e.srv.SetPaused(true)
	t.Cleanup(func() { e.srv.SetPaused(false) })

	// A request on the frozen server stalls, and fails once a probe finds
	// no answer.
	reqErr := make(chan error, 1)
	go func() {
		l, err := e.pool.Lease(e.ctx, "user-1", e.cfg)
		if err != nil {
			reqErr <- err
			return
		}
		_, _, err = l.ListFolders(e.ctx)
		if cerr := l.Close(e.ctx); cerr != nil && err == nil {
			err = cerr
		}
		reqErr <- err
	}()
	select {
	case err := <-reqErr:
		if !errors.Is(err, pool.ErrNotAnswering) {
			t.Fatalf("request on the paused server = %v, want ErrNotAnswering", err)
		}
	case <-time.After(eventWait):
		t.Fatalf("request on the paused server still running after %v", eventWait)
	}
	if serverEvent(t, sub) {
		t.Fatal("first server event says reachable on a paused server")
	}

	// Many probe rounds while paused: still unreachable, no change.
	probes := e.probes.count("acct-1")
	if !waitUntil(func() bool { return e.probes.count("acct-1") >= probes+5 }) {
		t.Fatal("the account was not probed while paused")
	}
	if c := got(); !reflect.DeepEqual(c, []bool{false}) {
		t.Fatalf("health changes while paused = %v, want [false]", c)
	}
	if e.hub.Reachable("acct-1") {
		t.Fatal("Reachable() = true while the server is paused")
	}
	noServerEvent(t, sub, 2*probeTimeout, "paused server")

	// Resumed: back within one probe round. Counted in rounds, not wall
	// time, so a loaded machine cannot fail it: the probe waiting at resume
	// may still time out, and the next one must find the server.
	resumedAt := e.probes.count("acct-1")
	e.srv.SetPaused(false)
	if !serverEvent(t, sub) {
		t.Fatal("server event after resume says not reachable")
	}
	if n := e.probes.count("acct-1") - resumedAt; n > 2 {
		t.Fatalf("reachable after %d probe rounds since resume, want within one", n)
	}
	if c := got(); !reflect.DeepEqual(c, []bool{false, true}) {
		t.Fatalf("health changes = %v, want [false true]", c)
	}
}
