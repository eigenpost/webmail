package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/live"
)

// fakeStore is the manager's store in memory.
type fakeStore struct {
	mu        sync.Mutex
	devices   map[string][]Device
	states    map[string]map[string]map[string]FolderState
	saves     []string // "user account folder validity next"
	reauth    map[string]bool
	cleared   []string
	successes map[string]int
	listErr   error
	listFails int // UsersWithDevices calls that returned listErr
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		devices:   map[string][]Device{},
		states:    map[string]map[string]map[string]FolderState{},
		reauth:    map[string]bool{},
		successes: map[string]int{},
	}
}

func (s *fakeStore) addDevice(userID, id string) Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := Device{ID: id, UserID: userID, Endpoint: "https://fcm.googleapis.com/fcm/send/" + id, Origin: "https://mail.example.com"}
	s.devices[userID] = append(s.devices[userID], d)
	return d
}

func (s *fakeStore) UsersWithDevices(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		s.listFails++
		return nil, s.listErr
	}
	var users []string
	for u, ds := range s.devices {
		if len(ds) > 0 {
			users = append(users, u)
		}
	}
	return users, nil
}

func (s *fakeStore) ListForUser(ctx context.Context, userID string) ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Device(nil), s.devices[userID]...), nil
}

func (s *fakeStore) DeleteEndpoint(ctx context.Context, endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for u, ds := range s.devices {
		kept := ds[:0:0]
		for _, d := range ds {
			if d.Endpoint != endpoint {
				kept = append(kept, d)
			}
		}
		s.devices[u] = kept
	}
	return nil
}

func (s *fakeStore) deviceCount(userID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.devices[userID])
}

func (s *fakeStore) MarkSuccess(ctx context.Context, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.successes[deviceID]++
	return nil
}

func (s *fakeStore) SaveFolderState(ctx context.Context, userID, accountID, folder string, uidValidity, uidNext uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, fmt.Sprintf("%s %s %s %d %d", userID, accountID, folder, uidValidity, uidNext))
	return nil
}

func (s *fakeStore) savesSoFar() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.saves...)
}

func (s *fakeStore) LoadFolderState(ctx context.Context, userID string) (map[string]map[string]FolderState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]map[string]FolderState{}
	for a, fs := range s.states[userID] {
		out[a] = map[string]FolderState{}
		for f, st := range fs {
			out[a][f] = st
		}
	}
	return out, nil
}

func (s *fakeStore) RecordReauth(ctx context.Context, accountID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reauth[accountID] {
		return false, nil
	}
	s.reauth[accountID] = true
	return true, nil
}

func (s *fakeStore) ClearReauth(ctx context.Context, accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reauth, accountID)
	s.cleared = append(s.cleared, accountID)
	return nil
}

// fakeSender records what it is given; a device in gone answers ErrGone.
type fakeSender struct {
	mu       sync.Mutex
	sent     []sentPush
	gone     map[string]bool
	delay    time.Duration
	inFlight atomic.Int32
	maxSeen  atomic.Int32
}

type sentPush struct {
	deviceID string
	payload  Payload
}

func (f *fakeSender) Send(ctx context.Context, d Device, keys *Keys, payload []byte) error {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxSeen.Load()
		if n <= m || f.maxSeen.CompareAndSwap(m, n) {
			break
		}
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentPush{deviceID: d.ID, payload: p})
	if f.gone[d.ID] {
		return ErrGone
	}
	return nil
}

func (f *fakeSender) pushes() []sentPush {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentPush(nil), f.sent...)
}

// fakeStreams hands out streams the test feeds.
type fakeStreams struct {
	mu     sync.Mutex
	opened map[string][]*fakeStream
	fail   int            // this many opens fail first
	taken  map[string]int // opens waitOpen returned
}

type fakeStream struct {
	events chan live.Event
	closed atomic.Bool
}

func newFakeStreams() *fakeStreams {
	return &fakeStreams{opened: map[string][]*fakeStream{}, taken: map[string]int{}}
}

func (f *fakeStreams) Notifications(ctx context.Context, userID string) (*live.Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail > 0 {
		f.fail--
		return nil, errors.New("hub refused")
	}
	s := &fakeStream{events: make(chan live.Event, 8)}
	f.opened[userID] = append(f.opened[userID], s)
	return live.NewSubscription(s.events, func() { s.closed.Store(true) }), nil
}

func (f *fakeStreams) opens(userID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opened[userID])
}

func (f *fakeStreams) latest(t *testing.T, userID string) *fakeStream {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	ss := f.opened[userID]
	if len(ss) == 0 {
		t.Fatalf("no stream for %s", userID)
	}
	return ss[len(ss)-1]
}

// waitOpen waits for the next stream open of userID not waited for yet.
func (f *fakeStreams) waitOpen(t *testing.T, userID string) *fakeStream {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		f.mu.Lock()
		ss := f.opened[userID]
		if f.taken[userID] < len(ss) {
			s := ss[f.taken[userID]]
			f.taken[userID]++
			f.mu.Unlock()
			return s
		}
		f.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no stream opened for %s", userID)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type harness struct {
	m       *Manager
	store   *fakeStore
	sender  *fakeSender
	streams *fakeStreams
	prefs   func(ctx context.Context, userID string) (string, string, error)
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{store: newFakeStore(), sender: &fakeSender{gone: map[string]bool{}}, streams: newFakeStreams()}
	h.prefs = func(ctx context.Context, userID string) (string, string, error) { return "en", DetailFull, nil }
	keys, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	h.m = NewManager(h.store, h.sender, keys, func(ctx context.Context, userID string) (string, string, error) {
		return h.prefs(ctx, userID)
	}, quietLogger())
	h.m.minBackoff = 5 * time.Millisecond
	h.m.maxBackoff = 20 * time.Millisecond
	t.Cleanup(h.m.Close)
	return h
}

func (h *harness) start() { h.m.Start(context.Background(), h.streams) }

func arrival(subject string) live.Event {
	return live.Event{Type: live.EventArrived, Data: live.ArrivedData{
		Count: 1,
		Messages: []live.ArrivedMessage{{
			AccountID: "acct-1", Folder: "INBOX", UID: 42, UIDValidity: 7,
			From: live.Sender{Name: "Bob Example", Email: "bob@example.net"}, Subject: subject,
		}},
	}}
}

func counts(unseen ...uint32) live.Event {
	var d live.CountsData
	for i, u := range unseen {
		d.Folders = append(d.Folders, live.FolderUnseen{AccountID: "acct-1", Folder: fmt.Sprintf("F%d", i), Unseen: u})
	}
	return live.Event{Type: live.EventCounts, Data: d}
}

// eventually polls cond for up to 3 s.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// never checks cond stays false for d.
func never(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			t.Fatalf("unexpectedly: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) watching(userID string) bool {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	return h.m.watches[userID] != nil
}

func TestManager_ArrivalReachesEveryDevice(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for _, id := range []string{"d1", "d2", "d3"} {
		h.store.addDevice("alice", id)
	}
	h.start()
	s := h.streams.waitOpen(t, "alice")

	s.events <- counts(2, 1)
	s.events <- arrival("Lunch on Friday?")
	eventually(t, "a push to each device", func() bool { return len(h.sender.pushes()) == 3 })

	seen := map[string]bool{}
	for _, p := range h.sender.pushes() {
		seen[p.deviceID] = true
		want := Payload{Kind: KindArrived, Title: "Bob Example", Body: "Lunch on Friday?", Tag: "arrived:acct-1:INBOX", Badge: 3,
			Open: &Open{AccountID: "acct-1", Folder: "INBOX", UID: 42, UIDValidity: 7}}
		if p.payload.Kind != want.Kind || p.payload.Title != want.Title || p.payload.Body != want.Body ||
			p.payload.Tag != want.Tag || p.payload.Badge != want.Badge || p.payload.Open == nil || *p.payload.Open != *want.Open {
			t.Errorf("push to %s = %+v, want %+v", p.deviceID, p.payload, want)
		}
	}
	if len(seen) != 3 {
		t.Errorf("devices reached = %v, want d1, d2 and d3", seen)
	}
	eventually(t, "successes recorded", func() bool {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		return h.store.successes["d1"] == 1 && h.store.successes["d2"] == 1 && h.store.successes["d3"] == 1
	})
}

func TestManager_PreferencesApplyAtSendTime(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	var detail atomic.Value
	detail.Store(DetailFull)
	h.prefs = func(ctx context.Context, userID string) (string, string, error) {
		return "en", detail.Load().(string), nil
	}
	h.start()
	s := h.streams.waitOpen(t, "alice")

	s.events <- arrival("secret plans")
	eventually(t, "the first push", func() bool { return len(h.sender.pushes()) == 1 })
	detail.Store(DetailNone)
	s.events <- arrival("secret plans")
	eventually(t, "the second push", func() bool { return len(h.sender.pushes()) == 2 })

	if got := h.sender.pushes()[1].payload; got.Title != "New mail" || got.Body != "" {
		t.Errorf("push after choosing none = %+v, want only \"New mail\"", got)
	}
}

func TestManager_PreferencesUnreadableShowNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.prefs = func(ctx context.Context, userID string) (string, string, error) {
		return "", "", errors.New("database down")
	}
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- arrival("secret plans")
	eventually(t, "a push", func() bool { return len(h.sender.pushes()) == 1 })
	if got := h.sender.pushes()[0].payload; got.Title != "New mail" || got.Body != "" {
		t.Errorf("push without preferences = %+v, want only \"New mail\"", got)
	}
}

func TestManager_AtMostFourSendsAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for i := range 10 {
		h.store.addDevice("alice", fmt.Sprintf("d%d", i))
	}
	h.sender.delay = 30 * time.Millisecond
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- arrival("hello")
	eventually(t, "every device", func() bool { return len(h.sender.pushes()) == 10 })
	if got := h.sender.maxSeen.Load(); got > sendsPerUser || got < 2 {
		t.Errorf("sends in flight at most %d, want 2..%d", got, sendsPerUser)
	}
}

func TestManager_GoneDeviceIsRemoved(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.store.addDevice("alice", "d2")
	h.sender.gone["d2"] = true
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- arrival("hello")

	eventually(t, "d2 deleted", func() bool { return h.store.deviceCount("alice") == 1 })
	if devices, _ := h.store.ListForUser(context.Background(), "alice"); devices[0].ID != "d1" {
		t.Errorf("devices left = %+v, want d1", devices)
	}
	never(t, "the stream closed with a device left", 100*time.Millisecond, s.closed.Load)
	if !h.watching("alice") {
		t.Error("alice no longer watched with a device left")
	}
}

func TestManager_LastDeviceGoneStopsStream(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.sender.gone["d1"] = true
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- arrival("hello")

	eventually(t, "the stream closed", s.closed.Load)
	eventually(t, "alice unwatched", func() bool { return !h.watching("alice") })
	never(t, "a stream opened again", 100*time.Millisecond, func() bool { return h.streams.opens("alice") > 1 })
}

func TestManager_DropAndEnsure(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.start()
	// Nobody has a device yet: Ensure finds none and stops.
	h.m.Ensure("alice")
	eventually(t, "alice unwatched without devices", func() bool { return !h.watching("alice") })
	if h.streams.opens("alice") != 0 {
		t.Fatal("a stream opened for a user without devices")
	}

	h.store.addDevice("alice", "d1")
	h.m.Ensure("alice")
	s := h.streams.waitOpen(t, "alice")
	h.m.Ensure("alice")
	never(t, "a second stream for one user", 50*time.Millisecond, func() bool { return h.streams.opens("alice") > 1 })

	h.m.Drop("alice")
	eventually(t, "the stream closed", s.closed.Load)
}

func TestManager_OffEndsStreamUntilEnsure(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- live.Event{Type: live.EventOff, Data: live.OffData{}}
	eventually(t, "the stream closed", s.closed.Load)
	never(t, "a stream opened while off", 100*time.Millisecond, func() bool { return h.streams.opens("alice") > 1 })

	h.m.Ensure("alice")
	h.streams.waitOpen(t, "alice")
}

func TestManager_RetriesAFailingStream(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.streams.fail = 3
	h.start()
	s := h.streams.waitOpen(t, "alice")

	// The hub ending a working stream (a sign-out elsewhere) opens it again.
	s.events <- counts(1)
	close(s.events)
	h.streams.waitOpen(t, "alice")
}

func TestManager_StartRetriesTheUserList(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.store.listErr = errors.New("database starting")
	h.start()
	eventually(t, "a failed user list", func() bool {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		return h.store.listFails > 0
	})
	h.store.mu.Lock()
	h.store.listErr = nil
	h.store.mu.Unlock()
	h.streams.waitOpen(t, "alice")
}

func TestManager_ReauthOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.store.addDevice("alice", "d2")
	h.start()
	s := h.streams.waitOpen(t, "alice")
	s.events <- counts(4)
	eventually(t, "the badge", func() bool {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		return h.m.watches["alice"].badge.Load() == 4
	})

	h.m.Reauth("alice", "acct-1", "alice@example.com")
	eventually(t, "a reauth push to each device", func() bool { return len(h.sender.pushes()) == 2 })
	h.m.Reauth("alice", "acct-1", "alice@example.com")
	never(t, "a second reauth push", 100*time.Millisecond, func() bool { return len(h.sender.pushes()) > 2 })
	p := h.sender.pushes()[0].payload
	if p.Kind != KindReauth || p.Tag != "reauth:acct-1" || p.Open != nil || p.Badge != 4 || !strings.Contains(p.Body, "alice@example.com") {
		t.Errorf("reauth push = %+v", p)
	}

	// Working again, then refused again: announced again.
	h.m.Restored("acct-1")
	eventually(t, "the notice cleared", func() bool {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		return !h.store.reauth["acct-1"]
	})
	h.m.Reauth("alice", "acct-1", "alice@example.com")
	eventually(t, "the second refusal announced", func() bool { return len(h.sender.pushes()) == 4 })
}

func TestManager_ReauthWithoutDevicesRecordsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.start()
	h.m.Reauth("bob", "acct-2", "bob@example.com")
	h.m.Close()
	if h.store.reauth["acct-2"] {
		t.Error("a notice recorded for a user without devices")
	}
}

func TestManager_CloseEndsEverything(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.store.addDevice("bob", "d2")
	h.sender.delay = time.Hour // a push in flight when Close comes
	h.start()
	a := h.streams.waitOpen(t, "alice")
	b := h.streams.waitOpen(t, "bob")
	a.events <- arrival("hello")
	eventually(t, "a push in flight", func() bool { return h.sender.inFlight.Load() == 1 })

	done := make(chan struct{})
	go func() {
		h.m.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close didn't return")
	}
	if !a.closed.Load() || !b.closed.Load() {
		t.Errorf("streams closed: alice %v, bob %v", a.closed.Load(), b.closed.Load())
	}
	h.m.Ensure("alice")
	h.m.Reauth("alice", "acct-1", "alice@example.com")
	if h.watching("alice") {
		t.Error("Ensure after Close started a stream")
	}
}

func TestManager_ResumeAndProgress(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	var clock atomic.Int64
	base := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	clock.Store(base.UnixNano())
	h.m.now = func() time.Time { return time.Unix(0, clock.Load()) }
	h.m.saveTick = 5 * time.Millisecond
	advance := func(d time.Duration) { clock.Add(int64(d)) }

	h.store.addDevice("alice", "d1")
	h.store.states["alice"] = map[string]map[string]FolderState{"acct-1": {"INBOX": {UIDValidity: 7, UIDNext: 40}, "Work": {UIDValidity: 3, UIDNext: 9}}}
	h.start()
	h.streams.waitOpen(t, "alice")

	want := map[string]map[string]live.FolderPosition{"acct-1": {"INBOX": {UIDValidity: 7, UIDNext: 40}, "Work": {UIDValidity: 3, UIDNext: 9}}}
	if got := h.m.ResumeFor("alice"); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ResumeFor(alice) = %v, want %v", got, want)
	}
	if got := h.m.ResumeFor("bob"); got != nil {
		t.Errorf("ResumeFor(bob), not watched = %v, want nil", got)
	}

	// The first report writes; more within the minute wait.
	h.m.Progress("alice", "acct-1", "INBOX", 7, 41)
	h.m.Progress("bob", "acct-9", "INBOX", 1, 5) // not watched: ignored
	eventually(t, "the first save", func() bool { return len(h.store.savesSoFar()) == 1 })
	h.m.Progress("alice", "acct-1", "INBOX", 7, 42)
	h.m.Progress("alice", "acct-1", "INBOX", 7, 43)
	never(t, "a save within the minute", 50*time.Millisecond, func() bool { return len(h.store.savesSoFar()) > 1 })
	advance(saveEvery)
	eventually(t, "the save after a minute", func() bool { return len(h.store.savesSoFar()) == 2 })
	if got := h.store.savesSoFar(); got[0] != "alice acct-1 INBOX 7 41" || got[1] != "alice acct-1 INBOX 7 43" {
		t.Errorf("saves = %v", got)
	}

	// The next stream resumes from what this process saw, Work from the store.
	s := h.streams.latest(t, "alice")
	s.events <- counts(0)
	close(s.events)
	h.streams.waitOpen(t, "alice")
	want["acct-1"]["INBOX"] = live.FolderPosition{UIDValidity: 7, UIDNext: 43}
	if got := h.m.ResumeFor("alice"); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ResumeFor(alice) after a restart = %v, want %v", got, want)
	}

	// Close saves what moved since.
	h.m.Progress("alice", "acct-1", "INBOX", 7, 44)
	h.m.Close()
	got := h.store.savesSoFar()
	if got[len(got)-1] != "alice acct-1 INBOX 7 44" {
		t.Errorf("saves after Close = %v, want the last one 7 44", got)
	}
	for _, s := range got {
		if strings.HasPrefix(s, "bob") {
			t.Errorf("an unwatched user's position was saved: %v", got)
		}
	}
}

func TestBuildArrivedFitting(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("<Résumé & more> ", 200)
	data := live.ArrivedData{Count: 1, Messages: []live.ArrivedMessage{{
		AccountID: "acct-1", Folder: "INBOX", UID: 1, UIDValidity: 1,
		From: live.Sender{Name: long, Email: "bob@example.net"}, Subject: long,
	}}}
	payload, err := buildArrivedFitting(data, DetailFull, "en", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) > MaxPayload {
		t.Fatalf("payload is %d bytes, over %d", len(payload), MaxPayload)
	}
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(p.Body, "…") || !strings.HasPrefix(p.Body, "<Résumé") {
		t.Errorf("body = %q, want the subject cut short", p.Body)
	}
	if data.Messages[0].Subject != long {
		t.Error("the caller's arrival was changed")
	}
}

func TestManager_NoticeReachesEveryDevice(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.store.addDevice("alice", "d1")
	h.store.addDevice("alice", "d2")
	h.start()
	h.streams.waitOpen(t, "alice")

	h.m.Notice("alice", Notice{AccountID: "acct-1", Folder: "Scheduled", UID: 12, UIDValidity: 3, Subject: strings.Repeat("Long subject ", 1000)})
	eventually(t, "a notice to each device", func() bool { return len(h.sender.pushes()) == 2 })
	p := h.sender.pushes()[0].payload
	if p.Kind != KindNotice || p.Title != "Not sent" || p.Tag != "scheduled:acct-1:12" || p.Open == nil || p.Open.Folder != "Scheduled" || p.Open.UID != 12 {
		t.Errorf("notice push = %+v", p)
	}
	if !strings.HasSuffix(p.Body, "…") {
		t.Errorf("a subject too long for a push was not shortened: %d bytes", len(p.Body))
	}
}

func TestManager_NoticeWithoutDevicesSendsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.start()
	h.m.Notice("bob", Notice{AccountID: "acct-2", Folder: "Scheduled", UID: 1, UIDValidity: 1})
	h.m.Close()
	if n := len(h.sender.pushes()); n != 0 {
		t.Errorf("%d pushes without a device", n)
	}
}
