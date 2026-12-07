package live

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// testBurst is the notifier's burst window in these tests: long enough that
// mail appended 100 ms apart lands in one burst, short enough that waiting
// it out stays cheap.
const testBurst = 500 * time.Millisecond

// choicesSource is a NotifySource whose answer a test can change.
type choicesSource struct {
	mu      sync.Mutex
	choices NotifyChoices
}

func (s *choicesSource) get(ctx context.Context, userID string) (NotifyChoices, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.choices, nil
}

func (s *choicesSource) set(c NotifyChoices) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.choices = c
}

// notifyServerFolders is alice's mailbox: an Inbox with two unread
// messages, the first <a@example.com> in a conversation she muted, a Spam
// folder, Gmail's All mail, the bundled server's Rejects and DMARC report
// folder, and an ordinary folder.
func notifyServerFolders() []imaptest.Folder {
	return []imaptest.Folder{
		folder("INBOX", 7,
			imaptest.Message{UID: 1, From: []string{"Bob <bob@example.net>"}, Subject: "one", MessageID: "a@example.com", Flags: []string{"$Muted"}, Body: "a"},
			imaptest.Message{UID: 2, From: []string{"Bob <bob@example.net>"}, Subject: "two", Body: "b"}),
		{Name: "Spam", Delimiter: "/", Attributes: []string{`\Junk`}, UIDValidity: 8, RealFetch: true},
		{Name: "All Mail", Delimiter: "/", Attributes: []string{`\All`}, UIDValidity: 9, RealFetch: true},
		folder("Work", 10),
		folder("Rejects", 11),
		folder("DMARC", 12),
	}
}

// quietRejects names acct-1's Rejects and DMARC report folder as quiet, as
// the bundled server's lookup does.
func quietRejects(_ context.Context, _, accountID string) ([]string, error) {
	if accountID == "acct-1" {
		return []string{"DMARC", "Rejects"}, nil
	}
	return nil, nil
}

// newNotifyEnv is a hub serving notification streams from src, on a fake
// server whose STATUS reports the live UIDNEXT, with rounds every 30 ms and
// testBurst as the burst window. acct-1's Rejects and DMARC are quiet.
func newNotifyEnv(t *testing.T, src *choicesSource) *env {
	t.Helper()
	e := newEnvWith(t, pool.Config{}, []HubOption{WithNotifySource(src.get), WithQuietFolders(quietRejects)},
		imaptest.WithFolders(notifyServerFolders()), imaptest.WithLiveStatusUIDNext())
	e.hub.notifyEvery = 30 * time.Millisecond
	e.hub.notifyBurst = testBurst
	return e
}

func (e *env) notifications(t *testing.T) *Subscription {
	t.Helper()
	sub, err := e.hub.Notifications(e.ctx, "user-1")
	if err != nil {
		t.Fatalf("Notifications() error = %v", err)
	}
	t.Cleanup(sub.Close)
	return sub
}

// mergeCounts records a "counts" event's folders in counts.
func mergeCounts(counts map[folderKey]uint32, d CountsData) {
	for _, f := range d.Folders {
		counts[folderKey{accountID: f.AccountID, folder: f.Folder}] = f.Unseen
	}
}

func bob(subject string) imaptest.Message {
	return imaptest.Message{From: []string{"Bob <bob@example.net>"}, Subject: subject, Body: "x"}
}

// TestNotifier_Vectors runs the Vectors table of the notifications
// contract on the fake server.
func TestNotifier_Vectors(t *testing.T) {
	t.Parallel()
	forty := make([]imaptest.Message, 40)
	for i := range forty {
		forty[i] = bob(fmt.Sprintf("bulk %d", i+1))
	}
	tests := []struct {
		name string
		// chosen are acct-1's notified folders; silentAccount adds acct-2,
		// on the same mailbox, with notifyFolders [].
		chosen        []string
		silentAccount bool
		to            string
		msgs          []imaptest.Message
		spacing       time.Duration
		// wantArrived is false when no "arrived" may come; then wantUIDs and
		// wantCount are unused.
		wantArrived bool
		wantUIDs    []uint32 // listed, newest first
		wantCount   int
		wantCounts  map[folderKey]uint32
		// neverRead is a folder no command may name. Work, chosen beside
		// it, is watched only once the folder roles are read, so its count
		// shows the roles were known.
		neverRead string
	}{
		{
			name: "one message", chosen: []string{"INBOX"}, to: "INBOX",
			msgs:        []imaptest.Message{bob("hello")},
			wantArrived: true, wantUIDs: []uint32{3}, wantCount: 1,
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 3},
		},
		{
			name: "three within the burst", chosen: []string{"INBOX"}, to: "INBOX",
			msgs: []imaptest.Message{bob("a"), bob("b"), bob("c")}, spacing: 100 * time.Millisecond,
			wantArrived: true, wantUIDs: []uint32{5, 4, 3}, wantCount: 3,
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 5},
		},
		{
			name: "forty at once", chosen: []string{"INBOX"}, to: "INBOX",
			msgs:        forty,
			wantArrived: true, wantUIDs: []uint32{42, 41, 40, 39, 38}, wantCount: 40,
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 42},
		},
		{
			name: "from her own address", chosen: []string{"INBOX"}, to: "INBOX",
			msgs:       []imaptest.Message{{From: []string{"Alice <Alice@Example.org>"}, Subject: "note to self", Body: "x"}},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 3},
		},
		{
			name: "already seen", chosen: []string{"INBOX"}, to: "INBOX",
			msgs:       []imaptest.Message{{From: []string{"Bob <bob@example.net>"}, Subject: "read", Flags: []string{`\Seen`}, Body: "x"}},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2},
		},
		{
			name: "a reply to a muted conversation", chosen: []string{"INBOX"}, to: "INBOX",
			msgs:       []imaptest.Message{{From: []string{"Bob <bob@example.net>"}, Subject: "Re: one", Body: "In-Reply-To: <a@example.com>\r\nSubject: Re: one\r\n\r\nx"}},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2},
		},
		{
			name: "spam", chosen: []string{"INBOX", "Work", "Spam"}, to: "Spam",
			msgs:       []imaptest.Message{bob("offer")},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2, {"acct-1", "Work"}: 0},
			neverRead:  "Spam",
		},
		{
			name: "rejects on the bundled server", chosen: []string{"INBOX", "Work", "Rejects"}, to: "Rejects",
			msgs:       []imaptest.Message{bob("refused")},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2, {"acct-1", "Work"}: 0},
			neverRead:  "Rejects",
		},
		{
			name: "reports on the bundled server", chosen: []string{"INBOX", "Work", "DMARC"}, to: "DMARC",
			msgs:       []imaptest.Message{bob("report")},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2, {"acct-1", "Work"}: 0},
			neverRead:  "DMARC",
		},
		{
			name: "all mail chosen", chosen: []string{"INBOX", "Work", "All Mail"}, to: "All Mail",
			msgs:       []imaptest.Message{bob("copy")},
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 2, {"acct-1", "Work"}: 0},
			neverRead:  "All Mail",
		},
		{
			name: "account with no folders", chosen: []string{"INBOX"}, silentAccount: true, to: "INBOX",
			msgs:        []imaptest.Message{bob("for acct-1 only")},
			wantArrived: true, wantUIDs: []uint32{3}, wantCount: 1,
			wantCounts: map[folderKey]uint32{{"acct-1", "INBOX"}: 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each case runs on its own server and hub.
			t.Parallel()
			src := &choicesSource{}
			e := newNotifyEnv(t, src)
			choices := NotifyChoices{
				On:       true,
				Accounts: []NotifyAccount{{Config: e.cfg, Folders: tt.chosen}},
				Own:      map[string]bool{"alice@example.org": true},
			}
			if tt.silentAccount {
				choices.Accounts = append(choices.Accounts, NotifyAccount{Config: accountOn(e.srv, "acct-2"), Folders: []string{}})
			}
			src.set(choices)
			sub := e.notifications(t)

			counts := make(map[folderKey]uint32)
			first := next(t, sub)
			if first.Type != EventCounts {
				t.Fatalf("first event = %+v, want counts", first)
			}
			mergeCounts(counts, first.Data.(CountsData))
			// Before the mail comes: the wanted folders, the Inbox at its two.
			firstWant := maps.Clone(tt.wantCounts)
			firstWant[folderKey{"acct-1", "INBOX"}] = 2
			if want := firstWant; !reflect.DeepEqual(counts, want) {
				t.Fatalf("first counts = %v, want %v", counts, want)
			}

			for i, m := range tt.msgs {
				if i > 0 && tt.spacing > 0 {
					time.Sleep(tt.spacing)
				}
				e.srv.AppendFromOutside(tt.to, m)
			}
			statusBefore := e.srv.CountCommand("STATUS")

			// Read until a round started after the last append, the counts
			// are as wanted and any wanted "arrived" came; then for one
			// more burst window, so a second "arrived" would show.
			var arrived []ArrivedData
			deadline := time.After(5 * time.Second)
			poll := time.NewTicker(10 * time.Millisecond)
			defer poll.Stop()
			var quiet <-chan time.Time
		read:
			for {
				select {
				case ev, ok := <-sub.Events:
					if !ok {
						t.Fatal("the stream ended")
					}
					switch ev.Type {
					case EventCounts:
						mergeCounts(counts, ev.Data.(CountsData))
					case EventArrived:
						arrived = append(arrived, ev.Data.(ArrivedData))
					}
				case <-poll.C:
					done := e.srv.CountCommand("STATUS") >= statusBefore+3 &&
						reflect.DeepEqual(counts, tt.wantCounts) &&
						(!tt.wantArrived || len(arrived) > 0)
					if done && quiet == nil {
						quiet = time.After(testBurst + 200*time.Millisecond)
					}
				case <-quiet:
					break read
				case <-deadline:
					t.Fatalf("gave up: counts %v (want %v), arrived %+v", counts, tt.wantCounts, arrived)
				}
			}

			if !tt.wantArrived {
				if len(arrived) != 0 {
					t.Fatalf("arrived = %+v, want none", arrived)
				}
			} else {
				if len(arrived) != 1 {
					t.Fatalf("arrived = %+v, want one event", arrived)
				}
				got := arrived[0]
				if got.Count != tt.wantCount {
					t.Errorf("count = %d, want %d", got.Count, tt.wantCount)
				}
				var uids []uint32
				for _, m := range got.Messages {
					uids = append(uids, m.UID)
					if m.AccountID != "acct-1" || m.Folder != "INBOX" || m.UIDValidity != 7 {
						t.Errorf("message %+v, want acct-1 INBOX under UIDVALIDITY 7", m)
					}
					if m.From != (Sender{Name: "Bob", Email: "bob@example.net"}) {
						t.Errorf("from = %+v, want Bob <bob@example.net>", m.From)
					}
				}
				if !slices.Equal(uids, tt.wantUIDs) {
					t.Errorf("listed UIDs = %v, want %v", uids, tt.wantUIDs)
				}
				if tt.name == "one message" && got.Messages[0].Subject != "hello" {
					t.Errorf("subject = %q, want hello", got.Messages[0].Subject)
				}
			}
			if tt.neverRead != "" {
				for _, line := range e.srv.Lines() {
					if strings.Contains(line, tt.neverRead) {
						t.Errorf("command %q names %s, which never notifies", line, tt.neverRead)
					}
				}
			}
		})
	}
}

// TestNotifier_OffAtConnect: with notifications off a stream holds only
// "off" and ends.
func TestNotifier_OffAtConnect(t *testing.T) {
	t.Parallel()
	src := &choicesSource{}
	e := newNotifyEnv(t, src)
	sub := e.notifications(t)
	if ev := next(t, sub); ev.Type != EventOff {
		t.Fatalf("event = %+v, want off", ev)
	}
	select {
	case ev, ok := <-sub.Events:
		if ok {
			t.Fatalf("event after off = %+v, want the stream closed", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the stream stayed open after off")
	}
}

// TestNotifier_TurnedOffEndsStream: turning notifications off while a
// stream is open ends it with "off", and a new stream reads the choices
// afresh.
func TestNotifier_TurnedOffEndsStream(t *testing.T) {
	t.Parallel()
	src := &choicesSource{}
	e := newNotifyEnv(t, src)
	on := NotifyChoices{On: true, Accounts: []NotifyAccount{{Config: e.cfg, Folders: []string{"INBOX"}}}}
	src.set(on)
	sub := e.notifications(t)
	if ev := next(t, sub); ev.Type != EventCounts {
		t.Fatalf("first event = %+v, want counts", ev)
	}

	src.set(NotifyChoices{On: false})
	e.hub.ChoicesChanged("user-1")
	if ev := next(t, sub, EventCounts, EventServer); ev.Type != EventOff {
		t.Fatalf("event = %+v, want off", ev)
	}
	select {
	case _, ok := <-sub.Events:
		if ok {
			t.Fatal("the stream went on after off")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the stream stayed open after off")
	}

	src.set(on)
	again := e.notifications(t)
	if ev := next(t, again); ev.Type != EventCounts {
		t.Fatalf("first event of a new stream = %+v, want counts", ev)
	}
}

func TestWatchedFolders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		chosen []string
		roles  map[string]bool
		gone   map[string]bool
		want   []string
	}{
		{name: "roles unknown keeps only the inbox", chosen: []string{"INBOX", "Work", "Spam"}, want: []string{"INBOX"}},
		{name: "silent folders dropped", chosen: []string{"INBOX", "Work", "Spam", "All Mail"},
			roles: map[string]bool{"Spam": true, "All Mail": true}, want: []string{"INBOX", "Work"}},
		{name: "gone folders dropped", chosen: []string{"INBOX", "Work", "Old"},
			roles: map[string]bool{}, gone: map[string]bool{"Old": true}, want: []string{"INBOX", "Work"}},
		{name: "inbox kept even with a role", chosen: []string{"INBOX"}, roles: map[string]bool{"INBOX": true}, want: []string{"INBOX"}},
		{name: "gone inbox dropped", chosen: []string{"INBOX"}, gone: map[string]bool{"INBOX": true}, want: []string{}},
		{name: "nothing chosen", chosen: []string{}, roles: map[string]bool{}, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := watchedFolders(tt.chosen, tt.roles, tt.gone); !slices.Equal(got, tt.want) {
				t.Fatalf("watchedFolders() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNormalizeFolders(t *testing.T) {
	t.Parallel()
	got := normalizeFolders([]string{"inbox", "Work", "INBOX", "Inbox", "Work", "work"})
	if want := []string{"INBOX", "Work", "work"}; !slices.Equal(got, want) {
		t.Fatalf("normalizeFolders() = %v, want %v", got, want)
	}
}

// progressLog records what the hub's progress hook reports.
type progressLog struct {
	mu  sync.Mutex
	got map[folderKey]FolderPosition
}

func (p *progressLog) record(userID, accountID, folder string, uidValidity, uidNext uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if userID != "user-1" {
		return
	}
	p.got[folderKey{accountID: accountID, folder: folder}] = FolderPosition{UIDValidity: uidValidity, UIDNext: uidNext}
}

func (p *progressLog) at(k folderKey) (FolderPosition, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pos, ok := p.got[k]
	return pos, ok
}

// newResumeEnv is newNotifyEnv with the progress hook recording into log.
func newResumeEnv(t *testing.T, src *choicesSource, log *progressLog) *env {
	t.Helper()
	e := newEnvWith(t, pool.Config{}, []HubOption{WithNotifySource(src.get), WithNotifyProgress(log.record)},
		imaptest.WithFolders(notifyServerFolders()), imaptest.WithLiveStatusUIDNext())
	e.hub.notifyEvery = 30 * time.Millisecond
	e.hub.notifyBurst = testBurst
	return e
}

// collectArrived reads sub for every "arrived" until a few rounds and a
// burst window have passed.
func collectArrived(t *testing.T, e *env, sub *Subscription) []ArrivedData {
	t.Helper()
	statusBefore := e.srv.CountCommand("STATUS")
	var arrived []ArrivedData
	deadline := time.After(5 * time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	var quiet <-chan time.Time
	for {
		select {
		case ev, ok := <-sub.Events:
			if !ok {
				t.Fatal("the stream ended")
			}
			if ev.Type == EventArrived {
				arrived = append(arrived, ev.Data.(ArrivedData))
			}
		case <-poll.C:
			if quiet == nil && e.srv.CountCommand("STATUS") >= statusBefore+3 {
				quiet = time.After(testBurst + 200*time.Millisecond)
			}
		case <-quiet:
			return arrived
		case <-deadline:
			t.Fatalf("gave up waiting for rounds; arrived %+v", arrived)
		}
	}
}

// TestNotifier_Resume: a notifier started with resume points notifies the
// mail that came since them, as one "arrived", and starts fresh where the
// point no longer fits.
func TestNotifier_Resume(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		resume FolderPosition
		limit  uint32 // the hub's resume limit; 0 keeps the default
		// wantUIDs and wantCount describe the one "arrived"; nil wantUIDs
		// means none may come.
		wantUIDs  []uint32
		wantCount int
	}{
		{name: "mail during the gap", resume: FolderPosition{UIDValidity: 7, UIDNext: 3},
			wantUIDs: []uint32{5, 4, 3}, wantCount: 3},
		{name: "renumbered since", resume: FolderPosition{UIDValidity: 99, UIDNext: 3}},
		{name: "nothing since", resume: FolderPosition{UIDValidity: 7, UIDNext: 6}},
		{name: "older than the limit", resume: FolderPosition{UIDValidity: 7, UIDNext: 1}, limit: 2,
			wantUIDs: []uint32{5, 4}, wantCount: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each case runs on its own server and hub.
			t.Parallel()
			src := &choicesSource{}
			log := &progressLog{got: make(map[folderKey]FolderPosition)}
			e := newResumeEnv(t, src, log)
			if tt.limit > 0 {
				e.hub.notifyResumeLimit = tt.limit
			}
			// Mail that came while no notifier ran: UIDs 3 to 5.
			for _, s := range []string{"a", "b", "c"} {
				e.srv.AppendFromOutside("INBOX", bob(s))
			}
			src.set(NotifyChoices{
				On:       true,
				Accounts: []NotifyAccount{{Config: e.cfg, Folders: []string{"inbox"}}},
				Resume:   map[string]map[string]FolderPosition{"acct-1": {"INBOX": tt.resume}},
			})
			sub := e.notifications(t)
			arrived := collectArrived(t, e, sub)

			if tt.wantUIDs == nil {
				if len(arrived) != 0 {
					t.Fatalf("arrived = %+v, want none", arrived)
				}
				return
			}
			if len(arrived) != 1 {
				t.Fatalf("arrived = %+v, want one event", arrived)
			}
			if arrived[0].Count != tt.wantCount {
				t.Errorf("count = %d, want %d", arrived[0].Count, tt.wantCount)
			}
			var uids []uint32
			for _, m := range arrived[0].Messages {
				uids = append(uids, m.UID)
			}
			if !slices.Equal(uids, tt.wantUIDs) {
				t.Errorf("listed UIDs = %v, want %v", uids, tt.wantUIDs)
			}
		})
	}
}

// TestNotifier_ResumeNotOnReload: a reload's resume points are ignored;
// only a starting notifier resumes.
func TestNotifier_ResumeNotOnReload(t *testing.T) {
	t.Parallel()
	src := &choicesSource{}
	log := &progressLog{got: make(map[folderKey]FolderPosition)}
	e := newResumeEnv(t, src, log)
	// acct-1 notifies Work only: mail put in the Inbox before the reload
	// must not reach it through acct-1's own rounds.
	src.set(NotifyChoices{On: true, Accounts: []NotifyAccount{{Config: e.cfg, Folders: []string{"Work"}}}})
	sub := e.notifications(t)
	if ev := next(t, sub); ev.Type != EventCounts {
		t.Fatalf("first event = %+v, want counts", ev)
	}

	// A second account appears on reload, with a resume point behind it.
	e.srv.AppendFromOutside("INBOX", bob("before acct-2"))
	src.set(NotifyChoices{
		On: true,
		Accounts: []NotifyAccount{
			{Config: e.cfg, Folders: []string{}},
			{Config: accountOn(e.srv, "acct-2"), Folders: []string{"INBOX"}},
		},
		Resume: map[string]map[string]FolderPosition{"acct-2": {"INBOX": {UIDValidity: 7, UIDNext: 1}}},
	})
	e.hub.ChoicesChanged("user-1")
	if arrived := collectArrived(t, e, sub); len(arrived) != 0 {
		t.Fatalf("arrived = %+v, want none", arrived)
	}
}

// TestNotifier_Progress: the progress hook reports each folder's position
// after a round, and moves on as mail is handled.
func TestNotifier_Progress(t *testing.T) {
	t.Parallel()
	src := &choicesSource{}
	log := &progressLog{got: make(map[folderKey]FolderPosition)}
	e := newResumeEnv(t, src, log)
	src.set(NotifyChoices{On: true, Accounts: []NotifyAccount{{Config: e.cfg, Folders: []string{"INBOX", "Work", "Spam"}}}})
	sub := e.notifications(t)
	if ev := next(t, sub); ev.Type != EventCounts {
		t.Fatalf("first event = %+v, want counts", ev)
	}

	waitFor := func(k folderKey, want FolderPosition) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			got, ok := log.at(k)
			if ok && got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("progress of %v = %+v (reported %v), want %+v", k, got, ok, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor(folderKey{"acct-1", "INBOX"}, FolderPosition{UIDValidity: 7, UIDNext: 3})
	waitFor(folderKey{"acct-1", "Work"}, FolderPosition{UIDValidity: 10, UIDNext: 1})

	e.srv.AppendFromOutside("INBOX", bob("new"))
	waitFor(folderKey{"acct-1", "INBOX"}, FolderPosition{UIDValidity: 7, UIDNext: 4})
	if _, ok := log.at(folderKey{"acct-1", "Spam"}); ok {
		t.Error("progress reported for Spam, which never notifies")
	}
}
