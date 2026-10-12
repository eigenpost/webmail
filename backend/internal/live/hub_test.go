package live

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/imaptest"
	"github.com/imapio/imapio/backend/internal/imap/pool"
)

type env struct {
	srv  *imaptest.Server
	pool *pool.Pool
	hub  *Hub
	cfg  imap.SessionConfig
	ctx  context.Context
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
	host, portStr, _ := net.SplitHostPort(srv.Addr())
	port, _ := strconv.Atoi(portStr)

	pcfg.PerAccount, pcfg.LivenessAfter = 4, time.Hour
	p := pool.New(pcfg)
	h := NewHub(Config{PollInterval: 50 * time.Millisecond, RecoveryWindow: time.Minute}, p, nil, hopts...)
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
		srv:  srv,
		pool: p,
		hub:  h,
		cfg:  imap.SessionConfig{AccountID: "acct-1", Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: "u", Secret: "p"},
		ctx:  ctx,
	}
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
	deadline := time.Now().Add(3 * time.Second)
	for e.srv.IdlingConnections() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the watch never started idling")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// next returns the next event that isn't of a skipped type.
func next(t *testing.T, sub *Subscription, skip ...string) Event {
	t.Helper()
	timeout := time.After(3 * time.Second)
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
			t.Fatal("no event within 3s")
		}
	}
}

func TestHub_SubscribersShareOneWatch(t *testing.T) {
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
	}
}

func TestHub_LastUnsubscribeStopsWatchAfterGrace(t *testing.T) {
	e := newEnv(t)
	a := e.subscribe(t, "INBOX", "")
	b := e.subscribe(t, "INBOX", "")
	a.Close()
	time.Sleep(100 * time.Millisecond)
	if n := e.hub.WatchCount(); n != 1 {
		t.Fatalf("WatchCount() = %d with one stream left, want 1", n)
	}
	b.Close()
	b.Close() // idempotent

	deadline := time.Now().Add(3 * time.Second)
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
	e := newEnv(t)
	if _, err := e.hub.Subscribe(e.ctx, "user-1", e.cfg, "Nope", ""); !errors.Is(err, imap.ErrFolderGone) {
		t.Fatalf("Subscribe(unknown folder) = %v, want ErrFolderGone", err)
	}
	if watching(e) != 0 {
		t.Fatalf("watching = %d after a failed subscribe, want 0", watching(e))
	}
}

func TestHub_InboxCountsWhileAnotherFolderIsOpen(t *testing.T) {
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "")

	// Let the poller record the starting counts, then change them.
	time.Sleep(100 * time.Millisecond)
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

// --- US5: changes made elsewhere ---

func TestHub_RemovedFromOutside(t *testing.T) {
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	e.srv.RemoveFromOutside("INBOX", 1)
	e.srv.PushUnilateral("* 1 EXPUNGE")

	ev := next(t, sub, EventFlagsMayHaveChanged)
	if ev.Type != EventRemoved || !reflect.DeepEqual(ev.Data.(UIDsData).UIDs, []uint32{1}) {
		t.Fatalf("event = %+v, want removed [1]", ev)
	}
}

func TestHub_FlagsWithCondstore(t *testing.T) {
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
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "")
	e.waitIdle(t)
	e.srv.RemoveFolderFromOutside("Work")
	e.srv.DropConnections() // the watch's next SELECT finds the folder gone

	ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox, EventReload)
	if ev.Type != EventFolderGone {
		t.Fatalf("event = %+v, want folderGone", ev)
	}
	select {
	case _, ok := <-sub.Events:
		if ok {
			t.Fatal("the subscription continued after folderGone")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the subscription did not end after folderGone")
	}
}

// --- US6: recovery ---

func TestHub_ReplaysMissedEvents(t *testing.T) {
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
	uid2 := e.srv.AppendFromOutside("INBOX", imaptest.Message{Body: "two"})
	e.srv.PushUnilateral("* 4 EXISTS")
	next(t, keep, EventFlagsMayHaveChanged)
	e.waitIdle(t)
	e.srv.RemoveFromOutside("INBOX", 1)
	e.srv.PushUnilateral("* 1 EXPUNGE")
	next(t, keep, EventFlagsMayHaveChanged)

	again := e.subscribe(t, "INBOX", strconv.FormatUint(seen.ID, 10))
	got := []Event{next(t, again, EventFlagsMayHaveChanged), next(t, again, EventFlagsMayHaveChanged)}
	if got[0].Type != EventNew || !reflect.DeepEqual(got[0].Data.(UIDsData).UIDs, []uint32{uid2}) ||
		got[1].Type != EventRemoved || !reflect.DeepEqual(got[1].Data.(UIDsData).UIDs, []uint32{1}) {
		t.Fatalf("replayed %+v, want new [%d] then removed [1]", got, uid2)
	}
	if got[0].ID <= seen.ID || got[1].ID <= got[0].ID {
		t.Fatalf("event ids %d, %d after %d are not increasing", got[0].ID, got[1].ID, seen.ID)
	}
}

func TestHub_UnknownLastEventIDGetsReload(t *testing.T) {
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
	e := newEnv(t)
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)
	logins := e.srv.Logins()

	start := time.Now()
	e.srv.DropConnections()

	ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox)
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
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox); ev.Type != EventNew || ev.Data.(UIDsData).UIDs[0] != uid {
		t.Fatalf("event after the restart = %+v, want new [%d]", ev, uid)
	}
}

func TestHub_PollsWithoutIdle(t *testing.T) {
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
	searches := e.srv.CountCommand("UID SEARCH")
	time.Sleep(300 * time.Millisecond)
	if n := e.srv.CountCommand("UID SEARCH") - searches; n > 1 {
		t.Fatalf("%d UID SEARCHes while nothing changed, want none", n)
	}
}

// --- specs/011 R7: watch capacity and lifecycle ---

// ended waits for sub's channel to close, skipping events.
func ended(t *testing.T, sub *Subscription) {
	t.Helper()
	timeout := time.After(3 * time.Second)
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
// both keep streaming, and requests still get a session (specs/011 R7).
func TestHub_TwoFoldersStreamTogether(t *testing.T) {
	e := newEnv(t, fourFolders())
	inboxSub := e.subscribe(t, "INBOX", "")
	sent := e.subscribe(t, "Sent", "")

	staysOpen(t, inboxSub, 2*time.Second, "INBOX")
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
// within the grace period leaves the account's requests a session (B5).
func TestHub_QuickFolderSwitchesLeaveRoom(t *testing.T) {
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
// streams, and nothing reconnects (specs/011 B13).
func TestHub_LogoutStopsWatch(t *testing.T) {
	e := newEnv(t)
	sub := e.subscribe(t, "Work", "") // a non-inbox folder also runs the inbox poller
	e.waitIdle(t)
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
// old one, so the account is never marked needs_update (specs/011 B13).
func TestHub_CredentialUpdateNeverUsesOldCredentials(t *testing.T) {
	var current atomic.Value
	current.Store("p")
	var failures atomic.Int32
	onLogin := func(userID, accountID string, err error) {
		if err != nil {
			failures.Add(1)
		}
	}
	var e *env
	resolve := func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error) {
		cfg := e.cfg
		cfg.Secret = current.Load().(string)
		return cfg, nil
	}
	e = newEnvWith(t, pool.Config{OnLogin: onLogin}, []HubOption{WithResolver(resolve)})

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
	if ev := next(t, sub, EventFlagsMayHaveChanged, EventInbox); ev.Type != EventReload {
		t.Fatalf("event after the drop = %+v, want reload from the restarted watch", ev)
	}
	if n := failures.Load(); n != 0 {
		t.Fatalf("%d failed logins reported by the restart, want 0", n)
	}
}

func waitUntil(cond func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}
