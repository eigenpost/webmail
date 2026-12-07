package pool

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

func newServer(t *testing.T, opts ...imaptest.Option) *imaptest.Server {
	t.Helper()
	srv := imaptest.NewServer(t, append([]imaptest.Option{imaptest.WithFolders([]imaptest.Folder{inbox(imaptest.Message{UID: 1, Subject: "s", Body: "b"})})}, opts...)...)
	t.Cleanup(srv.Close)
	return srv
}

func TestLease_DroppedIdleSessionIsReplaced(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	p.cfg.LivenessAfter = 0 // check every lease
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	_ = l.Close(ctx)
	srv.DropConnections()

	l = mustLease(t, ctx, p, cfg)
	defer l.Close(ctx)
	if _, _, err := l.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 10}); err != nil {
		t.Fatalf("ListMessages() after the idle connection dropped = %v, want a transparent reconnect", err)
	}
	if n := srv.Logins(); n != 2 {
		t.Fatalf("logins = %d, want 2", n)
	}
}

func TestLease_HalfOpenIdleSessionFailsPingAndIsReplaced(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	p.cfg.LivenessAfter = 0
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	_ = l.Close(ctx)
	// The connection stays open but never answers (a dead NAT entry): the
	// liveness NOOP times out and the session is replaced.
	srv.HangCommand("NOOP")

	leaseCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	l2, err := p.Lease(leaseCtx, "user-1", cfg)
	if err == nil {
		_ = l2.Close(ctx)
		if l2.s == l.s {
			t.Fatal("a session that failed its liveness check was lent")
		}
	}
	if _, inUse, _ := p.Stats("acct-1"); inUse != 0 {
		t.Fatalf("inUse = %d, want 0", inUse)
	}
}

func TestLease_CancelledRequestDiscardsSession(t *testing.T) {
	t.Parallel()
	srv := newServer(t, imaptest.WithHangCommand("LIST"))
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, _, err := l.ListFolders(reqCtx); err == nil {
		t.Fatal("ListFolders() on a hung server = nil, want a deadline error")
	}
	_ = l.Close(ctx)

	if i, inUse, _ := p.Stats("acct-1"); i != 0 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d after a cancelled request; want 0, 0", i, inUse)
	}
}

func TestReaper_ClosesSessionsIdleTooLong(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{IdleTimeout: time.Minute})
	ctx := testCtx(t)
	cfg1 := sessionConfig(t, srv, "acct-1")
	cfg2 := sessionConfig(t, srv, "acct-2")

	now := time.Now()
	p.now = func() time.Time { return now }
	a := mustLease(t, ctx, p, cfg1)
	_ = a.Close(ctx)

	now = now.Add(50 * time.Second)
	b := mustLease(t, ctx, p, cfg2)
	_ = b.Close(ctx)

	now = now.Add(20 * time.Second) // a idle 70 s, b idle 20 s
	p.reapOnce()

	if i, _, _ := p.Stats("acct-1"); i != 0 {
		t.Fatalf("acct-1 idle = %d after 70 s, want 0", i)
	}
	if i, _, _ := p.Stats("acct-2"); i != 1 {
		t.Fatalf("acct-2 idle = %d after 20 s, want 1", i)
	}
	if a.s.Usable() {
		t.Fatal("the reaped session is still open")
	}
	if n := p.Total(); n != 1 {
		t.Fatalf("Total() = %d, want 1", n)
	}
}

func TestClose_ShutsDownAndRejectsLeases(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := New(Config{LivenessAfter: time.Hour})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	leased := mustLease(t, ctx, p, cfg)
	idle := mustLease(t, ctx, p, cfg)
	_ = idle.Close(ctx)

	if err := p.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if idle.s.Usable() {
		t.Fatal("idle session still open after Close")
	}
	if _, err := p.Lease(ctx, "user-1", cfg); err != ErrClosed {
		t.Fatalf("Lease() after Close = %v, want ErrClosed", err)
	}
	_ = leased.Close(ctx)
	if leased.s.Usable() {
		t.Fatal("a session returned after Close was kept open")
	}
	if !waitFor(func() bool { return srv.OpenConnections() == 0 }) {
		t.Fatalf("open connections = %d after shutdown, want 0", srv.OpenConnections())
	}
}

// countDials wraps p.connect and returns how many connects were attempted.
func countDials(p *Pool) *atomic.Int32 {
	var n atomic.Int32
	orig := p.connect
	p.connect = func(ctx context.Context, cfg imap.SessionConfig, watching bool) (*imap.Session, error) {
		n.Add(1)
		return orig(ctx, cfg, watching)
	}
	return &n
}

// healthLog subscribes to accountID's health and records every change.
type healthLog struct {
	mu  sync.Mutex
	got []bool
}

func subscribeLog(t *testing.T, p *Pool, accountID string) *healthLog {
	t.Helper()
	h := &healthLog{}
	unsubscribe := p.SubscribeHealth(accountID, func(reachable bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.got = append(h.got, reachable)
	})
	t.Cleanup(unsubscribe)
	return h
}

func (h *healthLog) changes() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.got)
}

// wantNotAnswering fails unless err is the gate's fail-fast error: an
// *imap.ErrUnavailable (502 imap_unavailable) wrapping ErrNotAnswering.
func wantNotAnswering(t *testing.T, what string, err error) {
	t.Helper()
	var unavailable *imap.ErrUnavailable
	if !errors.As(err, &unavailable) || !errors.Is(err, ErrNotAnswering) {
		t.Fatalf("%s = %v, want *imap.ErrUnavailable wrapping ErrNotAnswering", what, err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("%s = %v, reads as a client cancellation", what, err)
	}
}

// makeUnreachable fails a connect against a refusing server, which marks
// the account unreachable.
func makeUnreachable(t *testing.T, ctx context.Context, p *Pool, srv *imaptest.Server, cfg imap.SessionConfig) {
	t.Helper()
	srv.SetRefuseConnections(true)
	if l, err := p.Lease(ctx, "user-1", cfg); err == nil {
		_ = l.Close(ctx)
		t.Fatal("Lease() against a refusing server = nil, want an error")
	}
	if p.Reachable(cfg.AccountID) {
		t.Fatal("Reachable() = true after a refused connect")
	}
}

func TestHealth_RequestsWhileUnreachableFailFastWithoutDialing(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false before anything happened, want the default true")
	}
	makeUnreachable(t, ctx, p, srv, cfg)
	dials := countDials(p)
	// Past the connect backoff, which alone would dial again.
	clock.Add(int64(5 * time.Second))

	for i := 0; i < 3; i++ {
		start := time.Now()
		l, err := p.Lease(ctx, "user-1", cfg)
		if err == nil {
			_ = l.Close(ctx)
		}
		wantNotAnswering(t, "Lease() while unreachable", err)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("Lease() while unreachable took %v, want < 2 s", d)
		}
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("dials while unreachable = %d, want 0", n)
	}
	if p.Reachable("acct-2") != true {
		t.Fatal("another account is unreachable too; health is per account")
	}
}

func TestHealth_DroppedConnectionOnLeaseMarksUnreachable(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	defer l.Close(ctx)
	srv.SetRefuseConnections(true)
	srv.DropConnections()
	if _, _, err := l.ListFolders(ctx); err == nil {
		t.Fatal("ListFolders() on a dropped connection with no reconnect = nil, want an error")
	}
	if p.Reachable("acct-1") {
		t.Fatal("Reachable() = true after a command lost its connection and the server refused a new one")
	}
}

func TestHealth_RejectionsAndAnswersLeaveReachable(t *testing.T) {
	t.Parallel()
	t.Run("NO", func(t *testing.T) {
		srv := newServer(t, imaptest.WithFailCommand("CREATE"))
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		l := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
		defer l.Close(ctx)
		if err := l.CreateFolder(ctx, "", "x"); err == nil {
			t.Fatal("CreateFolder() answered NO = nil, want an error")
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after a NO answer")
		}
	})
	t.Run("reauth", func(t *testing.T) {
		srv := newServer(t, imaptest.WithRejectLogin())
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		_, err := p.Lease(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
		var reauth *imap.ErrReauthRequired
		if !errors.As(err, &reauth) {
			t.Fatalf("Lease() with rejected credentials = %v, want ErrReauthRequired", err)
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after a rejected login")
		}
	})
}

func TestHealth_RecoveryAndSubscribersSeeEachChangeOnce(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }
	log := subscribeLog(t, p, "acct-1")
	other := subscribeLog(t, p, "acct-2")

	makeUnreachable(t, ctx, p, srv, cfg)
	// More failures while unreachable are not changes.
	if _, err := p.Lease(ctx, "user-1", cfg); err == nil {
		t.Fatal("Lease() while unreachable = nil")
	}
	if !waitFor(func() bool { return len(log.changes()) == 1 }) {
		t.Fatalf("changes = %v, want [false]", log.changes())
	}

	// A watch is not gated (only the connect backoff holds it back); its
	// successful connect is the recovery signal.
	srv.SetRefuseConnections(false)
	clock.Add(int64(2 * time.Second))
	_, release, err := p.Watch(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Watch() while unreachable = %v, want it to try the server", err)
	}
	defer release()
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after a successful connect")
	}
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() after recovery = %v", err)
	}
	if _, _, err := l.ListFolders(ctx); err != nil {
		t.Fatalf("ListFolders() after recovery = %v", err)
	}
	_ = l.Close(ctx)

	time.Sleep(50 * time.Millisecond)
	if got := log.changes(); !slices.Equal(got, []bool{false, true}) {
		t.Fatalf("changes = %v, want [false true]", got)
	}
	if got := other.changes(); len(got) != 0 {
		t.Fatalf("another account's subscriber saw %v, want nothing", got)
	}
}

func TestHealth_UnsubscribeStopsCalls(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	calls := 0
	unsubscribe := p.SubscribeHealth("acct-1", func(bool) { calls++ })
	unsubscribe()
	makeUnreachable(t, ctx, p, srv, sessionConfig(t, srv, "acct-1"))
	if calls != 0 {
		t.Fatalf("calls after unsubscribe = %d, want 0", calls)
	}
}

func TestHealth_InFlightLeaseFailsAtOnceOnTransition(t *testing.T) {
	t.Parallel()
	srv := newServer(t, imaptest.WithHangCommand("LIST"))
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	hung := mustLease(t, ctx, p, cfg)
	defer hung.Close(ctx)
	other := mustLease(t, ctx, p, cfg)
	defer other.Close(ctx)

	result := make(chan error, 1)
	go func() {
		_, _, err := hung.ListFolders(ctx)
		result <- err
	}()
	if !waitFor(func() bool { return srv.CountCommand("LIST") == 1 }) {
		t.Fatal("LIST never reached the server")
	}

	// The other lease loses its connection and can't get a new one.
	srv.SetRefuseConnections(true)
	srv.DropNextCommand("STATUS")
	if _, _, err := other.FolderStatus(ctx, "INBOX"); err == nil {
		t.Fatal("FolderStatus() on a dropped connection = nil")
	}

	select {
	case err := <-result:
		wantNotAnswering(t, "ListFolders() in flight on the transition", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the in-flight ListFolders() was not cancelled when the account went unreachable")
	}
	// Later calls on the lease fail at once too.
	_, _, err := hung.ListFolders(ctx)
	wantNotAnswering(t, "ListFolders() on a lease after the transition", err)
}

// waitingLeases is how many leases of accountID wait for a free session.
func waitingLeases(p *Pool, accountID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for sl := range p.slots {
		if sl.accountID == accountID {
			n += len(sl.waiters)
		}
	}
	return n
}

// TestHealth_WaitingLeaseFailsOnTransition: a lease waiting for a free
// slot fails at once when the account goes unreachable, instead of waiting
// for a session to come back.
func TestHealth_WaitingLeaseFailsOnTransition(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	a, b := mustLease(t, ctx, p, cfg), mustLease(t, ctx, p, cfg)
	defer a.Close(ctx)
	defer b.Close(ctx)

	result := make(chan error, 1)
	go func() {
		l, err := p.Lease(ctx, "user-1", cfg)
		if err == nil {
			_ = l.Close(ctx)
		}
		result <- err
	}()
	if !waitFor(func() bool { return waitingLeases(p, "acct-1") == 1 }) {
		t.Fatal("the third Lease() never queued")
	}

	srv.SetRefuseConnections(true)
	srv.DropNextCommand("STATUS")
	if _, _, err := a.FolderStatus(ctx, "INBOX"); err == nil {
		t.Fatal("FolderStatus() on a dropped connection = nil")
	}
	select {
	case err := <-result:
		wantNotAnswering(t, "waiting Lease() on the transition", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting Lease() was not woken when the account went unreachable")
	}
}

func TestHealth_EigenpostSideFailuresLeaveReachable(t *testing.T) {
	t.Parallel()
	t.Run("caller cancels", func(t *testing.T) {
		srv := newServer(t, imaptest.WithHangCommand("LIST"))
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		l := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
		defer l.Close(ctx)
		reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if _, _, err := l.ListFolders(reqCtx); err == nil {
			t.Fatal("ListFolders() on a hung server = nil")
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after the caller's own deadline")
		}
	})
	t.Run("no free slot", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{PerAccount: 2})
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		a, b := mustLease(t, ctx, p, cfg), mustLease(t, ctx, p, cfg)
		defer a.Close(ctx)
		defer b.Close(ctx)
		waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if _, err := p.Lease(waitCtx, "user-1", cfg); err == nil {
			t.Fatal("Lease() at the account limit = nil")
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after waiting for a slot")
		}
	})
	t.Run("max total", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{PerAccount: 2, MaxTotal: 2})
		ctx := testCtx(t)
		a := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
		b := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
		defer a.Close(ctx)
		defer b.Close(ctx)
		waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if _, err := p.Lease(waitCtx, "user-1", sessionConfig(t, srv, "acct-2")); err == nil {
			t.Fatal("Lease() at MaxTotal = nil")
		}
		if !p.Reachable("acct-2") {
			t.Fatal("Reachable() = false after waiting for MaxTotal")
		}
	})
	t.Run("pool closed", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		l := mustLease(t, ctx, p, cfg)
		if err := p.Close(ctx); err != nil {
			t.Fatal(err)
		}
		_ = l.Close(ctx)
		if _, err := p.Lease(ctx, "user-1", cfg); !errors.Is(err, ErrClosed) {
			t.Fatalf("Lease() after Close = %v, want ErrClosed", err)
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after shutdown")
		}
	})
}

func TestHealth_Watch(t *testing.T) {
	t.Parallel()
	t.Run("lost connection marks unreachable", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		s, release, err := p.Watch(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
		if err != nil {
			t.Fatal(err)
		}
		srv.SetRefuseConnections(true)
		srv.DropConnections()
		if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err == nil {
			t.Fatal("FolderDelta() on a dropped connection = nil")
		}
		release()
		if p.Reachable("acct-1") {
			t.Fatal("Reachable() = true after the watch lost its connection")
		}
	})
	t.Run("watcher stopping leaves reachable", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		s, release, err := p.Watch(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
			t.Fatal(err)
		}
		watchCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if _, err := s.WaitForChange(watchCtx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitForChange() = %v, want the watcher's deadline", err)
		}
		release()
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after the watcher stopped its own watch")
		}
	})
	t.Run("aborted by CloseAccount leaves reachable", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, Config{})
		ctx := testCtx(t)
		s, release, err := p.Watch(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
			t.Fatal(err)
		}
		_ = p.CloseAccount(ctx, "acct-1")
		if _, err := s.WaitForChange(ctx, time.Minute); err == nil {
			t.Fatal("WaitForChange() on an aborted session = nil")
		}
		release()
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after Eigenpost closed the watch itself")
		}
	})
}

// TestHealth_UnwatchedAccountRetriesAfterRecheck: with no prober (nobody has
// the mailbox open), a lease is let through once UnreachableRecheck after
// the last failure, so the account recovers on its own.
func TestHealth_UnwatchedAccountRetriesAfterRecheck(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{UnreachableRecheck: time.Minute})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	makeUnreachable(t, ctx, p, srv, cfg)
	srv.SetRefuseConnections(false)
	clock.Add(int64(59 * time.Second))
	_, err := p.Lease(ctx, "user-1", cfg)
	wantNotAnswering(t, "Lease() before the recheck", err)

	clock.Add(int64(2 * time.Second))
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() after the recheck = %v, want a fresh try", err)
	}
	_ = l.Close(ctx)
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after the recheck connected")
	}
}

// TestHealth_ProbedAccountGetsNoTrial: an account probed within
// ProbedRecently has a prober, which is its way back, so its requests keep
// failing fast without dialing even past UnreachableRecheck.
// That holds for a probe that failed and for one that succeeded
// just before a request found the server gone.
func TestHealth_ProbedAccountGetsNoTrial(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		probe func(t *testing.T, ctx context.Context, p *Pool, srv *imaptest.Server, cfg imap.SessionConfig, clock *atomic.Int64)
	}{
		{"failed probe", func(t *testing.T, ctx context.Context, p *Pool, srv *imaptest.Server, cfg imap.SessionConfig, _ *atomic.Int64) {
			makeUnreachable(t, ctx, p, srv, cfg)
			if err := p.Probe(ctx, "user-1", cfg); err == nil {
				t.Fatal("Probe() against a refusing server = nil")
			}
		}},
		{"answered probe, then a failed request", func(t *testing.T, ctx context.Context, p *Pool, srv *imaptest.Server, cfg imap.SessionConfig, clock *atomic.Int64) {
			if err := p.Probe(ctx, "user-1", cfg); err != nil {
				t.Fatalf("Probe() = %v", err)
			}
			clock.Add(int64(5 * time.Second))
			// A request then finds the server gone (as makeUnreachable's
			// would, were the probe's idle session not there to lend).
			srv.SetRefuseConnections(true)
			p.markUnreachable(cfg.AccountID)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(t)
			p := newTestPool(t, Config{})
			ctx := testCtx(t)
			cfg := sessionConfig(t, srv, "acct-1")
			var clock atomic.Int64
			clock.Store(time.Now().UnixNano())
			p.now = func() time.Time { return time.Unix(0, clock.Load()) }

			tc.probe(t, ctx, p, srv, cfg, &clock)
			dials := countDials(p)
			clock.Add(int64(p.cfg.UnreachableRecheck + time.Second))
			for i := 0; i < 3; i++ {
				start := time.Now()
				l, err := p.Lease(ctx, "user-1", cfg)
				if err == nil {
					_ = l.Close(ctx)
				}
				wantNotAnswering(t, "Lease() past the recheck of a probed account", err)
				if d := time.Since(start); d > 2*time.Second {
					t.Fatalf("Lease() took %v, want < 2 s", d)
				}
			}
			if n := dials.Load(); n != 0 {
				t.Fatalf("dials for a probed account = %d, want 0 (no trial)", n)
			}
		})
	}
}

// TestHealth_NeverProbedAccountGetsTrialAfterDefaultRecheck: with the
// default config an account nobody probes gets a trial lease 15 s after the
// last failure.
func TestHealth_NeverProbedAccountGetsTrialAfterDefaultRecheck(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	makeUnreachable(t, ctx, p, srv, cfg)
	srv.SetRefuseConnections(false)
	clock.Add(int64(14 * time.Second))
	_, err := p.Lease(ctx, "user-1", cfg)
	wantNotAnswering(t, "Lease() 14 s after the failure", err)

	clock.Add(int64(2 * time.Second))
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() 16 s after the failure = %v, want a trial", err)
	}
	_ = l.Close(ctx)
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after the trial connected")
	}
}

// TestHealth_StaleProbeAllowsTrialsAgain: once the last probe is older than
// ProbedRecently (the prober stopped: the mailbox was closed) the account
// gets trial leases again.
func TestHealth_StaleProbeAllowsTrialsAgain(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	makeUnreachable(t, ctx, p, srv, cfg)
	if err := p.Probe(ctx, "user-1", cfg); err == nil {
		t.Fatal("Probe() against a refusing server = nil")
	}
	srv.SetRefuseConnections(false)
	clock.Add(int64(p.cfg.ProbedRecently - time.Second))
	_, err := p.Lease(ctx, "user-1", cfg)
	wantNotAnswering(t, "Lease() within ProbedRecently of the probe", err)

	clock.Add(int64(2 * time.Second))
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() past ProbedRecently = %v, want a trial", err)
	}
	_ = l.Close(ctx)
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after the trial connected")
	}
}

// TestHealth_AnswerFromBeforeTheOutageKeepsItUnreachable: a connect the
// server answered before the account was found not answering, but that
// returns only afterwards, is old news and does not mark it reachable;
// only an attempt started since can.
func TestHealth_AnswerFromBeforeTheOutageKeepsItUnreachable(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	log := subscribeLog(t, p, "acct-1")

	// A watch connects (the server answers it), then is held back before
	// connectFor sees the result.
	answered, proceed := make(chan struct{}), make(chan struct{})
	orig := p.connect
	p.connect = func(ctx context.Context, cfg imap.SessionConfig, watching bool) (*imap.Session, error) {
		s, err := orig(ctx, cfg, watching)
		if watching {
			close(answered)
			<-proceed
		}
		return s, err
	}
	type result struct {
		release func()
		err     error
	}
	watched := make(chan result, 1)
	go func() {
		_, release, err := p.Watch(ctx, "user-1", cfg)
		watched <- result{release, err}
	}()
	<-answered

	makeUnreachable(t, ctx, p, srv, cfg)
	close(proceed)
	r := <-watched
	if r.err != nil {
		t.Fatalf("Watch() = %v", r.err)
	}
	defer r.release()

	if p.Reachable("acct-1") {
		t.Fatal("Reachable() = true from a connect answered before the outage")
	}
	if got := log.changes(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("changes = %v, want [false]", got)
	}

	// A probe started now, and answered, recovers it.
	srv.SetRefuseConnections(false)
	if err := p.Probe(ctx, "user-1", cfg); err != nil {
		t.Fatalf("Probe() = %v", err)
	}
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after an answered probe")
	}
}
