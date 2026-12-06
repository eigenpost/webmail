package schedule

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// storedMessage is a message as compose stores it in Scheduled, Bcc and all.
func storedMessage(subject string) []byte {
	return []byte("From: Alice <alice@example.com>\r\n" +
		"To: bob@example.org\r\n" +
		"Bcc: carol@example.net\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: Mon, 02 Jan 2006 15:04:05 +0000\r\n" +
		"Message-Id: <" + subject + "@example.com>\r\n" +
		"\r\n" +
		"Hello\r\n")
}

// fakeRows is Store in memory, with its locking: a claim changes a row
// under the lock, so a second scheduler never sees it waiting.
type fakeRows struct {
	mu     sync.Mutex
	rows   map[string]*Scheduled
	nextID int
}

func newFakeRows() *fakeRows { return &fakeRows{rows: map[string]*Scheduled{}} }

func (f *fakeRows) add(s Scheduled) Scheduled {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	s.ID = fmt.Sprintf("row-%d", f.nextID)
	if s.State == "" {
		s.State = StateWaiting
	}
	if s.NextAttemptAt.IsZero() {
		s.NextAttemptAt = s.SendAt
	}
	f.rows[s.ID] = &s
	return s
}

func (f *fakeRows) get(id string) (Scheduled, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok {
		return Scheduled{}, false
	}
	return *r, true
}

func (f *fakeRows) ClaimDue(ctx context.Context, now time.Time, limit int) ([]Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var due []*Scheduled
	for _, r := range f.rows {
		if r.State == StateWaiting && !r.NextAttemptAt.After(now) {
			due = append(due, r)
		}
	}
	slices.SortFunc(due, func(a, b *Scheduled) int { return bySendAt(*a, *b) })
	var out []Scheduled
	for _, r := range due[:min(limit, len(due))] {
		r.State, r.ClaimedAt = StateSending, now
		out = append(out, *r)
	}
	return out, nil
}

func (f *fakeRows) ClaimOne(ctx context.Context, accountID string, uid uint32, now time.Time) (Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.AccountID != accountID || r.UID != uid {
			continue
		}
		if r.State != StateWaiting && r.State != StateFailed {
			return Scheduled{}, ErrBusy
		}
		r.State, r.Failure, r.ClaimedAt = StateSending, "", now
		return *r, nil
	}
	return Scheduled{}, ErrNotFound
}

func (f *fakeRows) change(id string, onlySending bool, fn func(r *Scheduled)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok || onlySending && r.State != StateSending {
		return ErrNotFound
	}
	fn(r)
	return nil
}

// edit changes a row directly, as another scheduler or a past one would
// have left it.
func (f *fakeRows) edit(t *testing.T, id string, fn func(r *Scheduled)) {
	t.Helper()
	if err := f.change(id, false, fn); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeRows) MarkSent(ctx context.Context, id string) error {
	return f.change(id, false, func(r *Scheduled) { r.State, r.Failure, r.ClaimedAt = StateSent, "", time.Time{} })
}

func (f *fakeRows) MarkFailed(ctx context.Context, id string, failure Failure) error {
	return f.change(id, true, func(r *Scheduled) { r.State, r.Failure, r.ClaimedAt = StateFailed, failure, time.Time{} })
}

func (f *fakeRows) Retry(ctx context.Context, id string, next time.Time, attempts int) error {
	return f.change(id, true, func(r *Scheduled) {
		r.State, r.ClaimedAt, r.NextAttemptAt, r.Attempts = StateWaiting, time.Time{}, next, attempts
	})
}

func (f *fakeRows) Delete(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, id)
	return nil
}

func (f *fakeRows) RecoverStale(ctx context.Context, claimedBefore time.Time) ([]Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Scheduled
	for _, r := range f.rows {
		if r.State == StateSending && r.ClaimedAt.Before(claimedBefore) {
			r.State, r.Failure, r.ClaimedAt = StateFailed, FailureUncertain, time.Time{}
			out = append(out, *r)
		}
	}
	return out, nil
}

// fakeServer is the mail server of every account: the stored messages by
// folder and UID, and what was done to them.
type fakeServer struct {
	mu          sync.Mutex
	messages    map[uint32][]byte // in Scheduled, UIDVALIDITY 3
	fetchErr    error
	sentCopies  [][]byte
	flagged     []string // "folder/uid/uidValidity flag"
	flags       []string
	deleted     []uint32
	filesItself bool
	mailboxErr  error
	open        int
}

const scheduledValidity = 3

func newFakeServer() *fakeServer { return &fakeServer{messages: map[uint32][]byte{}} }

type fakeMailbox struct{ s *fakeServer }

func (m fakeMailbox) FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if m.s.fetchErr != nil {
		return nil, m.s.fetchErr
	}
	if uidValidity != scheduledValidity {
		return nil, &imap.ErrUIDValidityChanged{Folder: folder, Want: uidValidity, Got: scheduledValidity}
	}
	raw, ok := m.s.messages[uid]
	if !ok {
		return nil, &imap.ErrNotFound{Folder: folder, UID: uid}
	}
	return raw, nil
}

func (m fakeMailbox) ServerFilesSentMail(ctx context.Context) (bool, error) {
	return m.s.filesItself, nil
}

func (m fakeMailbox) SaveSentCopy(ctx context.Context, raw []byte) error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	m.s.sentCopies = append(m.s.sentCopies, raw)
	return nil
}

func (m fakeMailbox) DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	delete(m.s.messages, uid)
	m.s.deleted = append(m.s.deleted, uid)
	return nil
}

func (m fakeMailbox) PermanentFlags(ctx context.Context, folder string) ([]string, error) {
	return []string{`\*`}, nil
}

func (m fakeMailbox) SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, f := range add {
		m.s.flagged = append(m.s.flagged, fmt.Sprintf("%s/%d/%d %s", folder, uid, uidValidity, f))
		m.s.flags = append(m.s.flags, f)
	}
	return nil
}

func (m fakeMailbox) FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	return []imap.MessageSummary{{UID: uids[0], Flags: slices.Clone(m.s.flags)}}, 7, nil
}

func (m fakeMailbox) Close(ctx context.Context) error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	m.s.open--
	return nil
}

type fakeAccounts struct {
	server   *fakeServer
	smtpErr  error
	outgoing smtp.SMTPConfig
}

func (a *fakeAccounts) Mailbox(ctx context.Context, userID, accountID string) (Mailbox, error) {
	a.server.mu.Lock()
	defer a.server.mu.Unlock()
	if a.server.mailboxErr != nil {
		return nil, a.server.mailboxErr
	}
	a.server.open++
	return fakeMailbox{a.server}, nil
}

func (a *fakeAccounts) Outgoing(ctx context.Context, userID, accountID string) (smtp.SMTPConfig, error) {
	if a.smtpErr != nil {
		return smtp.SMTPConfig{}, a.smtpErr
	}
	return smtp.SMTPConfig{AccountID: accountID, Host: "smtp.example.com"}, nil
}

type relayed struct {
	from  string
	rcpts []string
	raw   []byte
}

type fakeRelay struct {
	mu    sync.Mutex
	sent  []relayed
	err   error
	block chan struct{} // when set, a send waits for it or ctx
}

func (r *fakeRelay) SendRaw(ctx context.Context, cfg smtp.SMTPConfig, from string, rcpts []string, raw []byte) error {
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.sent = append(r.sent, relayed{from: from, rcpts: rcpts, raw: raw})
	return nil
}

func (r *fakeRelay) all() []relayed {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]relayed(nil), r.sent...)
}

type fakeNotifier struct {
	mu      sync.Mutex
	notices []push.Notice
}

func (n *fakeNotifier) Notice(userID string, notice push.Notice) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notices = append(n.notices, notice)
}

func (n *fakeNotifier) all() []push.Notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]push.Notice(nil), n.notices...)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

var t0 = time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)

type harness struct {
	rows     *fakeRows
	server   *fakeServer
	accounts *fakeAccounts
	relay    *fakeRelay
	notifier *fakeNotifier
	clock    *clock
}

func newHarness() *harness {
	server := newFakeServer()
	return &harness{
		rows:     newFakeRows(),
		server:   server,
		accounts: &fakeAccounts{server: server},
		relay:    &fakeRelay{},
		notifier: &fakeNotifier{},
		clock:    &clock{t: t0},
	}
}

// scheduler returns a scheduler that runs only the ticks the test calls.
func (h *harness) scheduler(t *testing.T) *Scheduler {
	t.Helper()
	s := New(h.rows, h.accounts, h.relay, h.notifier, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.now = h.clock.now
	s.mu.Lock()
	s.started = true
	s.stopLoop = func() {}
	s.sendCtx, s.stopSends = context.WithCancel(context.Background())
	close(s.loopDone)
	s.mu.Unlock()
	t.Cleanup(func() { s.Stop(context.Background()) })
	return s
}

// schedule stores a message in Scheduled and its row, due at sendAt.
func (h *harness) schedule(uid uint32, sendAt time.Time, origin *Origin) Scheduled {
	h.server.mu.Lock()
	h.server.messages[uid] = storedMessage(fmt.Sprintf("m%d", uid))
	h.server.mu.Unlock()
	return h.rows.add(Scheduled{
		UserID: "alice", AccountID: "acct-1", Folder: "Scheduled",
		UIDValidity: scheduledValidity, UID: uid, SendAt: sendAt, Origin: origin,
	})
}

// run is one tick, waited out.
func run(s *Scheduler) {
	s.tick(context.Background())
	s.sendsGroup.Wait()
}

func TestScheduler_DueMessagesSentOnce(t *testing.T) {
	h := newHarness()
	s := h.scheduler(t)
	a := h.schedule(1, t0.Add(-time.Minute), nil)
	b := h.schedule(2, t0, nil)
	later := h.schedule(3, t0.Add(time.Hour), nil)

	run(s)
	run(s)

	sent := h.relay.all()
	if len(sent) != 2 {
		t.Fatalf("%d sends, want the 2 due ones once each", len(sent))
	}
	for _, m := range sent {
		if m.from != "alice@example.com" || !slices.Equal(m.rcpts, []string{"bob@example.org", "carol@example.net"}) {
			t.Errorf("envelope from %q to %v", m.from, m.rcpts)
		}
		if bytes.Contains(bytes.ToLower(m.raw), []byte("bcc")) || bytes.Contains(m.raw, []byte("carol@example.net")) {
			t.Errorf("the sent bytes show the blind recipient:\n%s", m.raw)
		}
		if !bytes.Contains(m.raw, []byte("Date: "+t0.Format(dateLayout))) {
			t.Errorf("Date not set to the send time:\n%s", m.raw)
		}
	}
	for _, row := range []Scheduled{a, b} {
		if _, ok := h.rows.get(row.ID); ok {
			t.Errorf("row %s kept after sending", row.ID)
		}
	}
	if r, ok := h.rows.get(later.ID); !ok || r.State != StateWaiting {
		t.Errorf("the later row = %+v, want still waiting", r)
	}
	h.server.mu.Lock()
	defer h.server.mu.Unlock()
	if !slices.Equal(sortedUIDs(h.server.deleted), []uint32{1, 2}) {
		t.Errorf("deleted from Scheduled %v, want [1 2]", h.server.deleted)
	}
	if len(h.server.sentCopies) != 2 || !bytes.Contains(h.server.sentCopies[0], []byte("Bcc: carol@example.net")) {
		t.Errorf("Sent copies %d, want 2 keeping Bcc", len(h.server.sentCopies))
	}
	if h.server.open != 0 {
		t.Errorf("%d mail sessions left open", h.server.open)
	}
	if n := len(h.notifier.all()); n != 0 {
		t.Errorf("%d notices for sends that worked", n)
	}
}

func sortedUIDs(uids []uint32) []uint32 {
	out := slices.Clone(uids)
	slices.Sort(out)
	return out
}

func TestScheduler_ServerFilingSentGetsNoCopy(t *testing.T) {
	h := newHarness()
	h.server.filesItself = true
	s := h.scheduler(t)
	h.schedule(1, t0, nil)
	run(s)
	if len(h.relay.all()) != 1 || len(h.server.sentCopies) != 0 {
		t.Errorf("sends %d, Sent copies %d; want 1 and none", len(h.relay.all()), len(h.server.sentCopies))
	}
}

func TestScheduler_TwoSchedulersNeverDoubleSend(t *testing.T) {
	h := newHarness()
	first, second := h.scheduler(t), h.scheduler(t)
	const n = 25
	for uid := uint32(1); uid <= n; uid++ {
		h.schedule(uid, t0, nil)
	}

	var wg sync.WaitGroup
	for _, s := range []*Scheduler{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each tick claims at most ten, the sends one scheduler has in
			// flight at once.
			for range 3 {
				run(s)
			}
		}()
	}
	wg.Wait()

	counts := map[string]int{}
	for _, m := range h.relay.all() {
		counts[string(m.raw[bytes.Index(m.raw, []byte("Message-Id:")):])]++
	}
	if len(counts) != n {
		t.Fatalf("%d messages sent, want %d", len(counts), n)
	}
	for id, c := range counts {
		if c != 1 {
			t.Errorf("sent %d times: %.30q", c, id)
		}
	}
}

func TestScheduler_StaleSendingBecomesUncertain(t *testing.T) {
	h := newHarness()
	s := h.scheduler(t)
	stale := h.schedule(1, t0.Add(-time.Hour), nil)
	fresh := h.schedule(2, t0.Add(-time.Hour), nil)
	h.rows.edit(t, stale.ID, func(r *Scheduled) { r.State, r.ClaimedAt = StateSending, t0.Add(-11*time.Minute) })
	h.rows.edit(t, fresh.ID, func(r *Scheduled) { r.State, r.ClaimedAt = StateSending, t0.Add(-time.Minute) })

	run(s)

	if r, _ := h.rows.get(stale.ID); r.State != StateFailed || r.Failure != FailureUncertain {
		t.Errorf("stale row = %s/%s, want failed/uncertain", r.State, r.Failure)
	}
	if r, _ := h.rows.get(fresh.ID); r.State != StateSending {
		t.Errorf("a send still within its time was taken: %s", r.State)
	}
	if n := len(h.relay.all()); n != 0 {
		t.Errorf("%d sends; an interrupted send is never retried by itself", n)
	}
	notices := h.notifier.all()
	if len(notices) != 1 || notices[0].UID != 1 || notices[0].Subject != "m1" || notices[0].Folder != "Scheduled" {
		t.Errorf("notices = %+v, want one for uid 1 with its subject", notices)
	}
}

func TestScheduler_UnreachableRetriesThenGivesUp(t *testing.T) {
	h := newHarness()
	h.relay.err = fmt.Errorf("smtp: connect: dial: %w", &smtp.ErrUnavailable{Err: errors.New("connection refused")})
	s := h.scheduler(t)
	row := h.schedule(1, t0, nil)

	now := t0
	for i, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		run(s)
		r, _ := h.rows.get(row.ID)
		if r.State != StateWaiting || r.Attempts != i+1 || !r.NextAttemptAt.Equal(now.Add(wait)) {
			t.Fatalf("after try %d: %s attempts %d next %s, want waiting %d at +%s", i+1, r.State, r.Attempts, r.NextAttemptAt.Sub(now), i+1, wait)
		}
		now = r.NextAttemptAt
		h.clock.set(now)
	}

	// The last try before the deadline is at the deadline, not past it.
	h.clock.set(t0.Add(giveUpAfter - 30*time.Minute))
	h.rows.edit(t, row.ID, func(r *Scheduled) { r.NextAttemptAt = t0.Add(giveUpAfter - 30*time.Minute) })
	run(s)
	if r, _ := h.rows.get(row.ID); r.State != StateWaiting || !r.NextAttemptAt.Equal(t0.Add(giveUpAfter)) {
		t.Fatalf("near the deadline: %s next %s, want waiting at the deadline", r.State, r.NextAttemptAt)
	}
	if n := len(h.notifier.all()); n != 0 {
		t.Fatalf("%d notices while still retrying", n)
	}

	h.clock.set(t0.Add(giveUpAfter))
	run(s)
	if r, _ := h.rows.get(row.ID); r.State != StateFailed || r.Failure != FailureUnreachable {
		t.Fatalf("after 24 h: %s/%s, want failed/unreachable", r.State, r.Failure)
	}
	if notices := h.notifier.all(); len(notices) != 1 || notices[0].Subject != "m1" {
		t.Errorf("notices = %+v, want one", notices)
	}
}

func TestScheduler_Failures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *harness)
		want  Failure
	}{
		{"SMTP refused the password", func(h *harness) {
			h.relay.err = &smtp.ErrReauthRequired{Err: errors.New("535 authentication failed")}
		}, FailureAuth},
		{"IMAP password refused", func(h *harness) {
			h.server.mailboxErr = &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}
		}, FailureAuth},
		{"every recipient refused", func(h *harness) {
			h.relay.err = &smtp.SendRejected{Rejected: map[string]string{"bob@example.org": "550 no such user"}}
		}, FailureRejected},
		{"cut off mid-SMTP", func(h *harness) {
			h.relay.err = context.DeadlineExceeded
		}, FailureUncertain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			tt.setup(h)
			s := h.scheduler(t)
			row := h.schedule(1, t0, nil)
			run(s)
			r, _ := h.rows.get(row.ID)
			if r.State != StateFailed || r.Failure != tt.want {
				t.Fatalf("row = %s/%s, want failed/%s", r.State, r.Failure, tt.want)
			}
			if n := len(h.notifier.all()); n != 1 {
				t.Errorf("%d notices, want 1", n)
			}
			h.server.mu.Lock()
			defer h.server.mu.Unlock()
			if _, kept := h.server.messages[1]; !kept {
				t.Error("a message that wasn't sent was removed from Scheduled")
			}
		})
	}
}

func TestScheduler_MissingMessageEndsSchedule(t *testing.T) {
	for name, uidValidity := range map[string]uint32{"deleted": scheduledValidity, "folder recreated": scheduledValidity + 1} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			s := h.scheduler(t)
			row := h.rows.add(Scheduled{UserID: "alice", AccountID: "acct-1", Folder: "Scheduled", UIDValidity: uidValidity, UID: 9, SendAt: t0})
			run(s)
			if _, ok := h.rows.get(row.ID); ok {
				t.Error("the schedule of a missing message was kept")
			}
			if len(h.relay.all()) != 0 || len(h.notifier.all()) != 0 {
				t.Errorf("sends %d notices %d, want neither", len(h.relay.all()), len(h.notifier.all()))
			}
		})
	}
}

func TestScheduler_ReplyMarksOriginal(t *testing.T) {
	h := newHarness()
	s := h.scheduler(t)
	h.schedule(1, t0, &Origin{Folder: "INBOX", UID: 42, UIDValidity: 7, Kind: OriginReply})
	run(s)
	h.server.mu.Lock()
	defer h.server.mu.Unlock()
	if !slices.Equal(h.server.flagged, []string{`INBOX/42/7 \Answered`}) {
		t.Errorf("flags set %v, want \\Answered on INBOX 42", h.server.flagged)
	}
}

func TestScheduler_SendNow(t *testing.T) {
	h := newHarness()
	s := h.scheduler(t)
	row := h.schedule(5, t0.Add(48*time.Hour), nil)

	if err := s.SendNow(context.Background(), "acct-1", 6); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown uid: %v, want ErrNotFound", err)
	}
	h.relay.block = make(chan struct{})
	if err := s.SendNow(context.Background(), "acct-1", 5); err != nil {
		t.Fatal(err)
	}
	if err := s.SendNow(context.Background(), "acct-1", 5); !errors.Is(err, ErrBusy) {
		t.Errorf("while sending: %v, want ErrBusy", err)
	}
	close(h.relay.block)
	s.sendsGroup.Wait()
	if len(h.relay.all()) != 1 {
		t.Fatalf("%d sends, want 1", len(h.relay.all()))
	}
	if _, ok := h.rows.get(row.ID); ok {
		t.Error("row kept after send now")
	}
}

func TestScheduler_StopLetsSendsFinishThenCuts(t *testing.T) {
	h := newHarness()
	h.relay.block = make(chan struct{})
	s := h.scheduler(t)
	row := h.schedule(1, t0, nil)
	s.tick(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.Stop(ctx)

	if r, _ := h.rows.get(row.ID); r.State != StateFailed || r.Failure != FailureUncertain {
		t.Errorf("a send cut off mid-SMTP = %s/%s, want failed/uncertain", r.State, r.Failure)
	}
	if err := s.SendNow(context.Background(), "acct-1", 1); !errors.Is(err, ErrStopped) {
		t.Errorf("send now after Stop: %v, want ErrStopped", err)
	}
}

func TestScheduler_StopBeforeSMTPPutsBack(t *testing.T) {
	h := newHarness()
	s := h.scheduler(t)
	row := h.schedule(1, t0, nil)
	claimed, err := h.rows.ClaimDue(context.Background(), t0, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.server.fetchErr = ctx.Err()
	s.send(ctx, claimed[0])
	if r, _ := h.rows.get(row.ID); r.State != StateWaiting || r.Attempts != 0 {
		t.Errorf("row = %s attempts %d, want waiting again with no try counted", r.State, r.Attempts)
	}
}

func TestRetryDelay(t *testing.T) {
	want := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour, time.Hour}
	for i, w := range want {
		if got := retryDelay(i + 1); got != w {
			t.Errorf("retryDelay(%d) = %s, want %s", i+1, got, w)
		}
	}
}
