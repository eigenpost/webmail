package pool

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// Short probe timings for tests (production: 5 s stall, 10 s probe).
const (
	testStallAfter   = 100 * time.Millisecond
	testProbeTimeout = 300 * time.Millisecond
)

func probeConfig(cfg Config) Config {
	if cfg.StallAfter == 0 {
		cfg.StallAfter = testStallAfter
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = testProbeTimeout
	}
	return cfg
}

// listWithin runs l.ListFolders in the background and returns its error
// and duration, failing the test if it is still running after limit.
func listWithin(t *testing.T, ctx context.Context, l *Lease, limit time.Duration) (time.Duration, error) {
	t.Helper()
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, _, err := l.ListFolders(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		return time.Since(start), err
	case <-time.After(limit):
		t.Fatalf("ListFolders() still running after %v", limit)
		return 0, nil
	}
}

func wantSkipped(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrProbeSkipped) {
		t.Fatalf("%s = %v, want ErrProbeSkipped", what, err)
	}
}

// TestEarlyProbe_FailingProbeFailsStalledRequest: a request whose command
// has gone silent gets an early probe; when the probe finds the server
// not answering, the account goes unreachable and the request fails at
// once, long before the 30 s command timeout (vector "request command
// silent 5 s, probe fails" in
// docs/api/live-and-notifications.md#test-vectors-server-state).
func TestEarlyProbe_FailingProbeFailsStalledRequest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		breakServer func(srv *imaptest.Server)
	}{
		// The probe's connect is refused.
		{"connect refused", func(srv *imaptest.Server) {
			srv.SetRefuseConnections(true)
		}},
		// The probe's connect gets no answer within the probe deadline.
		{"no answer", func(srv *imaptest.Server) {
			srv.HangCommand("LOGIN")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(t)
			p := newTestPool(t, probeConfig(Config{}))
			ctx := testCtx(t)
			cfg := sessionConfig(t, srv, "acct-1")
			l := mustLease(t, ctx, p, cfg)
			defer l.Close(ctx)
			srv.HangCommand("LIST")
			tc.breakServer(srv)

			d, err := listWithin(t, ctx, l, 3*time.Second)
			wantNotAnswering(t, "ListFolders() stalled with a failing probe", err)
			if d > 2*time.Second {
				t.Fatalf("ListFolders() failed after %v, want within stall + probe (~%v)", d, testStallAfter+testProbeTimeout)
			}
			if p.Reachable("acct-1") {
				t.Fatal("Reachable() = true after the probe failed")
			}
		})
	}
}

// TestEarlyProbe_AnsweringProbeLetsSlowRequestFinish: a slow but healthy
// server answers the probe, and the slow command carries on to its result.
func TestEarlyProbe_AnsweringProbeLetsSlowRequestFinish(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{}))
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	log := subscribeLog(t, p, "acct-1")
	l := mustLease(t, ctx, p, cfg)
	defer l.Close(ctx)
	srv.SetCommandDelay("LIST", 600*time.Millisecond)

	if _, err := listWithin(t, ctx, l, 3*time.Second); err != nil {
		t.Fatalf("ListFolders() on a slow server = %v, want its result", err)
	}
	if n := srv.CountCommand("NOOP"); n != 1 {
		t.Fatalf("probe NOOPs = %d, want 1 (one early probe)", n)
	}
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false on a slow but answering server")
	}
	if got := log.changes(); len(got) != 0 {
		t.Fatalf("health changes = %v, want none", got)
	}
}

// TestEarlyProbe_StallsShareOneProbe: two stalled requests on one account
// start one probe between them.
func TestEarlyProbe_StallsShareOneProbe(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{ProbeTimeout: 2 * time.Second}))
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	a, b := mustLease(t, ctx, p, cfg), mustLease(t, ctx, p, cfg)
	defer a.Close(ctx)
	defer b.Close(ctx)
	srv.SetCommandDelay("LIST", 800*time.Millisecond)
	srv.SetCommandDelay("NOOP", 400*time.Millisecond)

	var wg sync.WaitGroup
	for _, l := range []*Lease{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := l.ListFolders(ctx); err != nil {
				t.Errorf("ListFolders() = %v", err)
			}
		}()
	}
	wg.Wait()
	if n := srv.CountCommand("NOOP"); n != 1 {
		t.Fatalf("probe NOOPs = %d for two stalls at once, want 1", n)
	}
}

// TestProbe_OneAtATimePerAccount: a probe asked for while one is running
// for the same account is skipped; another account is not affected.
func TestProbe_OneAtATimePerAccount(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{ProbeTimeout: 2 * time.Second}))
	ctx := testCtx(t)
	srv.SetCommandDelay("NOOP", 300*time.Millisecond)

	first := make(chan error, 1)
	go func() { first <- p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-1")) }()
	if !waitFor(func() bool { return srv.CountCommand("NOOP") == 1 }) {
		t.Fatal("the first probe never sent its NOOP")
	}
	wantSkipped(t, "Probe() while another runs", p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-1")))
	if err := p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-2")); err != nil {
		t.Fatalf("Probe() for another account = %v", err)
	}
	if err := <-first; err != nil {
		t.Fatalf("first Probe() = %v", err)
	}
	// Done: the next one runs.
	if err := p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-1")); err != nil {
		t.Fatalf("Probe() after the first finished = %v", err)
	}
}

// TestProbe_RunsWithEverySlotLeased: a busy account is still checked, on
// one connection beyond PerAccount, which is closed afterwards.
func TestProbe_RunsWithEverySlotLeased(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{PerAccount: 2}))
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	a, b := mustLease(t, ctx, p, cfg), mustLease(t, ctx, p, cfg)
	defer a.Close(ctx)
	defer b.Close(ctx)
	dials := countDials(p)

	if err := p.Probe(ctx, "user-1", cfg); err != nil {
		t.Fatalf("Probe() with every slot leased = %v", err)
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("dials = %d, want 1 extra connection", n)
	}
	if idle, inUse, _ := p.Stats("acct-1"); idle != 0 || inUse != 2 {
		t.Fatalf("Stats() = idle %d, inUse %d; want 0, 2 (the extra connection closed)", idle, inUse)
	}
	if n := p.Total(); n != 2 {
		t.Fatalf("Total() = %d, want 2", n)
	}
	if !waitFor(func() bool { return srv.OpenConnections() == 2 }) {
		t.Fatalf("open connections = %d, want 2", srv.OpenConnections())
	}
}

// TestProbe_IdleSessionOrFreshConnection: a probe uses an idle session
// when there is one, and otherwise keeps its fresh connection as an idle
// session while the account is under its limit.
func TestProbe_IdleSessionOrFreshConnection(t *testing.T) {
	t.Parallel()
	t.Run("idle", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{}))
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		_ = mustLease(t, ctx, p, cfg).Close(ctx)
		dials := countDials(p)
		if err := p.Probe(ctx, "user-1", cfg); err != nil {
			t.Fatalf("Probe() = %v", err)
		}
		if n := dials.Load(); n != 0 {
			t.Fatalf("dials = %d, want the idle session used", n)
		}
		if n := srv.CountCommand("NOOP"); n != 1 {
			t.Fatalf("NOOPs = %d, want 1", n)
		}
		if idle, inUse, _ := p.Stats("acct-1"); idle != 1 || inUse != 0 {
			t.Fatalf("Stats() = idle %d, inUse %d; want 1, 0", idle, inUse)
		}
	})
	t.Run("fresh", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{}))
		ctx := testCtx(t)
		if err := p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-1")); err != nil {
			t.Fatalf("Probe() = %v", err)
		}
		if n := srv.CountCommand("NOOP"); n != 1 {
			t.Fatalf("NOOPs = %d, want 1", n)
		}
		if idle, inUse, _ := p.Stats("acct-1"); idle != 1 || inUse != 0 {
			t.Fatalf("Stats() = idle %d, inUse %d; want the probe's connection kept idle", idle, inUse)
		}
		if n := p.Total(); n != 1 {
			t.Fatalf("Total() = %d, want 1", n)
		}
	})
}

// TestProbe_DialsDuringConnectBackoffAndRecovers: the connect backoff
// that holds leases and watches back does not hold a probe back; its
// success marks the account reachable, subscribers hear it, and leases go
// through again at once.
func TestProbe_DialsDuringConnectBackoffAndRecovers(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{}))
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	log := subscribeLog(t, p, "acct-1")

	makeUnreachable(t, ctx, p, srv, cfg) // also starts the 1 s backoff
	srv.SetRefuseConnections(false)
	dials := countDials(p)
	if err := p.Probe(ctx, "user-1", cfg); err != nil {
		t.Fatalf("Probe() during the connect backoff = %v", err)
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("dials = %d, want the probe to connect", n)
	}
	if !p.Reachable("acct-1") {
		t.Fatal("Reachable() = false after a successful probe")
	}
	if !waitFor(func() bool { return slices.Equal(log.changes(), []bool{false, true}) }) {
		t.Fatalf("changes = %v, want [false true]", log.changes())
	}
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() after the probe recovered the account = %v", err)
	}
	_ = l.Close(ctx)
}

// TestProbe_ServerFailuresMarkUnreachable: a probe that is refused, or
// gets no answer within its deadline (on its own connect or on an idle
// session's NOOP), marks the account unreachable.
func TestProbe_ServerFailuresMarkUnreachable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(t *testing.T, ctx context.Context, p *Pool, cfg imap.SessionConfig, srv *imaptest.Server)
	}{
		{"refused", func(t *testing.T, ctx context.Context, p *Pool, cfg imap.SessionConfig, srv *imaptest.Server) {
			srv.SetRefuseConnections(true)
		}},
		{"connect silent", func(t *testing.T, ctx context.Context, p *Pool, cfg imap.SessionConfig, srv *imaptest.Server) {
			srv.HangCommand("LOGIN")
		}},
		{"idle session silent", func(t *testing.T, ctx context.Context, p *Pool, cfg imap.SessionConfig, srv *imaptest.Server) {
			_ = mustLease(t, ctx, p, cfg).Close(ctx)
			srv.HangCommand("NOOP")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(t)
			p := newTestPool(t, probeConfig(Config{}))
			ctx := testCtx(t)
			cfg := sessionConfig(t, srv, "acct-1")
			tc.setup(t, ctx, p, cfg, srv)

			start := time.Now()
			err := p.Probe(ctx, "user-1", cfg)
			var unavailable *imap.ErrUnavailable
			if !errors.As(err, &unavailable) {
				t.Fatalf("Probe() = %v, want *imap.ErrUnavailable", err)
			}
			if d := time.Since(start); d > testProbeTimeout+time.Second {
				t.Fatalf("Probe() took %v, want within its %v deadline", d, testProbeTimeout)
			}
			if p.Reachable("acct-1") {
				t.Fatal("Reachable() = true after a failed probe")
			}
			if n := p.Total(); n != 0 {
				t.Fatalf("Total() = %d after a failed probe, want 0", n)
			}
		})
	}
}

// TestProbe_EigenpostSideLimitsChangeNothing: a probe skipped for MaxTotal,
// a closed pool or the caller's own cancellation is not a result: health
// stays as it was, whichever it was.
func TestProbe_EigenpostSideLimitsChangeNothing(t *testing.T) {
	t.Parallel()
	t.Run("max total while reachable", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{PerAccount: 2, MaxTotal: 2}))
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		a, b := mustLease(t, ctx, p, cfg), mustLease(t, ctx, p, cfg)
		defer a.Close(ctx)
		defer b.Close(ctx)
		srv.SetRefuseConnections(true) // a dial would fail and mark it
		dials := countDials(p)
		wantSkipped(t, "Probe() at MaxTotal", p.Probe(ctx, "user-1", cfg))
		if n := dials.Load(); n != 0 {
			t.Fatalf("dials = %d at MaxTotal, want 0", n)
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after a skipped probe")
		}
	})
	t.Run("max total while unreachable", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{PerAccount: 2, MaxTotal: 2}))
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		makeUnreachable(t, ctx, p, srv, cfg)
		srv.SetRefuseConnections(false)
		other := sessionConfig(t, srv, "acct-2")
		a, b := mustLease(t, ctx, p, other), mustLease(t, ctx, p, other)
		defer a.Close(ctx)
		defer b.Close(ctx)
		wantSkipped(t, "Probe() at MaxTotal", p.Probe(ctx, "user-1", cfg))
		if p.Reachable("acct-1") {
			t.Fatal("Reachable() = true after a skipped probe")
		}
	})
	t.Run("pool closed", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{}))
		ctx := testCtx(t)
		if err := p.Close(ctx); err != nil {
			t.Fatal(err)
		}
		err := p.Probe(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
		wantSkipped(t, "Probe() after Close", err)
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Probe() after Close = %v, want it to wrap ErrClosed", err)
		}
	})
	t.Run("caller cancels", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{ProbeTimeout: 2 * time.Second}))
		ctx := testCtx(t)
		srv.HangCommand("LOGIN")
		callCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if err := p.Probe(callCtx, "user-1", sessionConfig(t, srv, "acct-1")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Probe() with the caller's deadline = %v, want context.DeadlineExceeded", err)
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after the caller gave up")
		}
	})
}

// TestEarlyProbe_NotForWatches: IDLE's wait on a watch session is not a
// stalled command and starts no probe.
func TestEarlyProbe_NotForWatches(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, probeConfig(Config{StallAfter: 50 * time.Millisecond}))
	ctx := testCtx(t)
	s, release, err := p.Watch(ctx, "user-1", sessionConfig(t, srv, "acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WaitForChange(ctx, 300*time.Millisecond); err != nil {
		t.Fatalf("WaitForChange() = %v", err)
	}
	if n := srv.CountCommand("NOOP"); n != 0 {
		t.Fatalf("NOOPs = %d while a watch idled, want no probe", n)
	}
	if n := srv.Logins(); n != 1 {
		t.Fatalf("logins = %d, want only the watch's", n)
	}
}

// TestProbe_OnlyAnAnswerMarksReachable: while the account is unreachable,
// a probe marks it reachable only when the server answered it: OK, or a NO
// or BAD. A probe that failed without any answer (here a connect error
// that is neither the server going away nor rejecting the login) changes
// nothing.
func TestProbe_OnlyAnAnswerMarksReachable(t *testing.T) {
	t.Parallel()
	t.Run("no answer", func(t *testing.T) {
		srv := newServer(t)
		p := newTestPool(t, probeConfig(Config{}))
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		log := subscribeLog(t, p, "acct-1")
		makeUnreachable(t, ctx, p, srv, cfg)
		srv.SetRefuseConnections(false)
		p.connect = func(context.Context, imap.SessionConfig, bool) (*imap.Session, error) {
			return nil, errors.New("imap: connect: no answer, no transport error")
		}
		if err := p.Probe(ctx, "user-1", cfg); err == nil {
			t.Fatal("Probe() = nil, want the connect error")
		}
		if p.Reachable("acct-1") {
			t.Fatal("Reachable() = true after a probe that got no answer")
		}
		if got := log.changes(); !slices.Equal(got, []bool{false}) {
			t.Fatalf("changes = %v, want [false]", got)
		}
	})
	t.Run("NO", func(t *testing.T) {
		srv := newServer(t, imaptest.WithFailCommand("NOOP"))
		p := newTestPool(t, probeConfig(Config{}))
		ctx := testCtx(t)
		cfg := sessionConfig(t, srv, "acct-1")
		makeUnreachable(t, ctx, p, srv, cfg)
		srv.SetRefuseConnections(false)
		if err := p.Probe(ctx, "user-1", cfg); err == nil {
			t.Fatal("Probe() = nil, want the NO")
		}
		if !p.Reachable("acct-1") {
			t.Fatal("Reachable() = false after the server answered NO")
		}
	})
}
