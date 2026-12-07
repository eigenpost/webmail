package pool

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// sessionConfig points at srv for accountID.
func sessionConfig(t *testing.T, srv *imaptest.Server, accountID string) imap.SessionConfig {
	t.Helper()
	host, portStr, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	return imap.SessionConfig{
		AccountID: accountID,
		Host:      host,
		Port:      port,
		TLSMode:   imap.TLSModeNone,
		Username:  "user-" + accountID,
		Secret:    "pass",
	}
}

func inbox(msgs ...imaptest.Message) imaptest.Folder {
	return imaptest.Folder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Messages: msgs, RealFetch: true}
}

// newTestPool returns a pool closed at the end of the test.
func newTestPool(t *testing.T, cfg Config) *Pool {
	t.Helper()
	if cfg.PerAccount == 0 {
		cfg.PerAccount = 4
	}
	if cfg.LivenessAfter == 0 {
		cfg.LivenessAfter = time.Hour
	}
	p := New(cfg)
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	return p
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func mustLease(t *testing.T, ctx context.Context, p *Pool, cfg imap.SessionConfig) *Lease {
	t.Helper()
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() error = %v", err)
	}
	return l
}

func TestLease_ReusesSession(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{inbox()}))
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	for i := 0; i < 3; i++ {
		l := mustLease(t, ctx, p, cfg)
		if _, _, err := l.ListFolders(ctx); err != nil {
			t.Fatalf("ListFolders() error = %v", err)
		}
		_ = l.Close(ctx)
	}
	if n := srv.Logins(); n != 1 {
		t.Fatalf("logins = %d, want 1: sequential leases reuse one session", n)
	}
	if idle, inUse, _ := p.Stats("acct-1"); idle != 1 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d; want 1, 0", idle, inUse)
	}
}

func TestLease_ConcurrentLeasesGetDifferentSessions(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	a := mustLease(t, ctx, p, cfg)
	b := mustLease(t, ctx, p, cfg)
	if a.s == b.s {
		t.Fatal("two concurrent leases share one session")
	}
	if n := srv.OpenConnections(); n != 2 {
		t.Fatalf("open connections = %d, want 2", n)
	}
	_ = a.Close(ctx)
	_ = b.Close(ctx)
}

func TestLease_WaitsAtLimitThenSucceeds(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	a := mustLease(t, ctx, p, cfg)
	b := mustLease(t, ctx, p, cfg)

	got := make(chan *Lease, 1)
	go func() {
		l, err := p.Lease(ctx, "user-1", cfg)
		if err != nil {
			t.Errorf("third Lease() error = %v, want it to wait and succeed", err)
		}
		got <- l
	}()

	select {
	case <-got:
		t.Fatal("third lease did not wait for a free session")
	case <-time.After(100 * time.Millisecond):
	}
	_ = a.Close(ctx)
	c := <-got
	if c == nil {
		return
	}
	if c.s != a.s {
		t.Fatal("the waiting lease did not get the returned session")
	}
	_ = b.Close(ctx)
	_ = c.Close(ctx)
	if n := srv.Logins(); n != 2 {
		t.Fatalf("logins = %d, want 2", n)
	}
}

func TestLease_CancelledWaiterTakesNoSlot(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	a := mustLease(t, ctx, p, cfg)
	b := mustLease(t, ctx, p, cfg)

	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := p.Lease(waitCtx, "user-1", cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Lease() with an expiring context = %v, want context.DeadlineExceeded", err)
	}

	_ = a.Close(ctx)
	_ = b.Close(ctx)
	if idle, inUse, _ := p.Stats("acct-1"); idle != 2 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d; want 2, 0 (the cancelled waiter holds nothing)", idle, inUse)
	}
	// Both sessions are still lendable.
	c := mustLease(t, ctx, p, cfg)
	d := mustLease(t, ctx, p, cfg)
	_ = c.Close(ctx)
	_ = d.Close(ctx)
}

func TestLease_AccountsDoNotShareSessions(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)

	a := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
	_ = a.Close(ctx)
	b := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-2"))
	defer b.Close(ctx)
	if a.s == b.s {
		t.Fatal("a session of acct-1 was lent for acct-2")
	}
	if n := srv.Logins(); n != 2 {
		t.Fatalf("logins = %d, want 2", n)
	}
}

func TestLease_ClosedLeaseRejectsCalls(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)

	l := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
	_ = l.Close(ctx)
	_ = l.Close(ctx) // idempotent
	if _, _, err := l.ListFolders(ctx); !errors.Is(err, errLeaseClosed) {
		t.Fatalf("ListFolders() after Close = %v, want errLeaseClosed", err)
	}
	if idle, _, _ := p.Stats("acct-1"); idle != 1 {
		t.Fatalf("idle = %d after a double Close, want 1", idle)
	}
}

// TestLease_Burst: 30 concurrent requests for one account all
// succeed on at most PerAccount connections.
func TestLease_Burst(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{inbox(imaptest.Message{UID: 1, Subject: "s", Body: "b"})}))
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 4})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	var (
		wg       sync.WaitGroup
		failures atomic.Int32
		maxSeen  atomic.Int32
	)
	stopSampling := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		for {
			select {
			case <-stopSampling:
				return
			default:
			}
			if n := int32(srv.OpenConnections()); n > maxSeen.Load() {
				maxSeen.Store(n)
			}
			time.Sleep(time.Millisecond)
		}
	}()

	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := p.Lease(ctx, "user-1", cfg)
			if err != nil {
				failures.Add(1)
				return
			}
			defer l.Close(ctx)
			if _, _, err := l.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 10}); err != nil {
				failures.Add(1)
			}
		}()
	}
	wg.Wait()
	close(stopSampling)
	<-samplerDone

	if n := failures.Load(); n != 0 {
		t.Fatalf("%d of 30 requests failed", n)
	}
	if n := srv.MaxOpenConnections(); n > 4 {
		t.Fatalf("max open connections = %d, want at most 4", n)
	}
	if n := maxSeen.Load(); n > 4 {
		t.Fatalf("sampled open connections reached %d, want at most 4", n)
	}
}

func TestLease_GlobalCapEvictsLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 2, MaxTotal: 3})
	ctx := testCtx(t)
	cfg1 := sessionConfig(t, srv, "acct-1")
	cfg2 := sessionConfig(t, srv, "acct-2")

	a := mustLease(t, ctx, p, cfg1)
	b := mustLease(t, ctx, p, cfg1)
	_ = a.Close(ctx) // oldest idle
	time.Sleep(2 * time.Millisecond)
	_ = b.Close(ctx)
	c := mustLease(t, ctx, p, cfg2)
	_ = c.Close(ctx)

	// d reuses acct-2's idle session; e needs a fourth session, so the
	// least recently used idle one (a's) is closed first.
	d := mustLease(t, ctx, p, cfg2)
	defer d.Close(ctx)
	e, err := p.Lease(ctx, "user-1", cfg2)
	if err != nil {
		t.Fatalf("Lease() at the global cap = %v, want an eviction", err)
	}
	defer e.Close(ctx)

	if n := p.Total(); n != 3 {
		t.Fatalf("Total() = %d, want 3", n)
	}
	if idle, _, _ := p.Stats("acct-1"); idle != 1 {
		t.Fatalf("acct-1 idle = %d, want 1", idle)
	}
	if a.s.Usable() || !b.s.Usable() {
		t.Fatalf("evicted the wrong session: a usable %v, b usable %v; want a closed, b kept", a.s.Usable(), b.s.Usable())
	}
	if !waitFor(func() bool { return srv.OpenConnections() == 3 }) {
		t.Fatalf("open connections = %d, want 3", srv.OpenConnections())
	}
}

func TestLease_GlobalCapWaitsWhenNothingIsIdle(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 2, MaxTotal: 2})
	ctx := testCtx(t)

	a := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))
	b := mustLease(t, ctx, p, sessionConfig(t, srv, "acct-1"))

	got := make(chan error, 1)
	go func() {
		l, err := p.Lease(ctx, "user-1", sessionConfig(t, srv, "acct-2"))
		if err == nil {
			defer l.Close(ctx)
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("Lease() at a full global cap returned %v without waiting", err)
	case <-time.After(100 * time.Millisecond):
	}
	_ = a.Close(ctx) // now idle, so it can be evicted
	if err := <-got; err != nil {
		t.Fatalf("Lease() after room appeared = %v", err)
	}
	_ = b.Close(ctx)
}

func TestLease_ConnectBackoff(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	var logins []error
	var mu sync.Mutex
	p.cfg.StartLogin = func(string, imap.SessionConfig) (func(error), error) {
		return func(err error) {
			mu.Lock()
			defer mu.Unlock()
			logins = append(logins, err)
		}, nil
	}

	srv.SetRefuseConnections(true)
	if _, err := p.Lease(ctx, "user-1", cfg); err == nil {
		t.Fatal("Lease() against a refusing server = nil, want an error")
	}
	// Within the backoff, the error comes back without another attempt.
	if _, err := p.Lease(ctx, "user-1", cfg); err == nil {
		t.Fatal("second Lease() = nil, want the backoff error")
	}
	mu.Lock()
	attempts := len(logins)
	mu.Unlock()
	if attempts != 1 {
		t.Fatalf("connect attempts = %d, want 1 (the second lease is answered from the backoff)", attempts)
	}

	srv.SetRefuseConnections(false)
	clock.Add(int64(1100 * time.Millisecond)) // past the first, 1 s backoff
	// The refused connect also marked the account unreachable,
	// so leases keep failing at once past the backoff...
	if _, err := p.Lease(ctx, "user-1", cfg); !errors.Is(err, ErrNotAnswering) {
		t.Fatalf("Lease() past the backoff while unreachable = %v, want ErrNotAnswering", err)
	}
	// ...until a recheck (or a watch or probe) finds the server again.
	clock.Add(int64(p.cfg.UnreachableRecheck))
	l, err := p.Lease(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() at the recheck = %v", err)
	}
	_ = l.Close(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(logins) != 2 || logins[1] != nil {
		t.Fatalf("login results = %v, want a failure then a success", logins)
	}
}

func TestLease_ReauthFailureReportsAndClosesAccount(t *testing.T) {
	t.Parallel()
	good := imaptest.NewServer(t)
	defer good.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)

	var loginErrs []error
	p.cfg.StartLogin = func(string, imap.SessionConfig) (func(error), error) {
		return func(err error) { loginErrs = append(loginErrs, err) }, nil
	}

	l := mustLease(t, ctx, p, sessionConfig(t, good, "acct-1"))
	_ = l.Close(ctx)

	// Same account, now on a server rejecting its credentials (as after a
	// password change elsewhere).
	bad := imaptest.NewServer(t, imaptest.WithRejectLogin())
	defer bad.Close()
	_, err := p.Lease(ctx, "user-1", sessionConfig(t, bad, "acct-1"))
	var reauth *imap.ErrReauthRequired
	if !errors.As(err, &reauth) {
		t.Fatalf("Lease() with rejected credentials = %v, want ErrReauthRequired", err)
	}
	if idle, inUse, _ := p.Stats("acct-1"); idle != 0 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d after a reauth failure; want 0, 0", idle, inUse)
	}
	if len(loginErrs) != 2 || loginErrs[0] != nil || !errors.As(loginErrs[1], &reauth) {
		t.Fatalf("login results = %v, want a success then ErrReauthRequired", loginErrs)
	}
}

// waitFor polls cond for up to 2 s.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func TestWarm_OpensIdleSessionsInBackground(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t)
	defer srv.Close()
	p := newTestPool(t, Config{PerAccount: 4})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	p.Warm("acct-1", 3) // unknown account yet: nothing
	if p.Total() != 0 {
		t.Fatalf("Total() = %d after warming an unknown account, want 0", p.Total())
	}

	l := mustLease(t, ctx, p, cfg)
	_ = l.Close(ctx)
	p.Warm("acct-1", 3)
	if !waitFor(func() bool { i, _, _ := p.Stats("acct-1"); return i == 3 }) {
		i, _, _ := p.Stats("acct-1")
		t.Fatalf("idle = %d after Warm(3), want 3", i)
	}
	p.Warm("acct-1", 10) // capped at the per-account limit
	if !waitFor(func() bool { i, _, _ := p.Stats("acct-1"); return i == 4 }) {
		t.Fatal("Warm did not stop at the per-account limit")
	}
	time.Sleep(50 * time.Millisecond)
	if i, _, _ := p.Stats("acct-1"); i != 4 {
		t.Fatalf("idle = %d, want 4", i)
	}
}

// TestWatch_CapLeavesRoomForLeases: four folders opened in quick succession
// (each watch still inside the hub's grace period, so none is released)
// hold at most MaxWatches watching sessions, the oldest replaced first, and
// a request still gets a session at once.
func TestWatch_CapLeavesRoomForLeases(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{PerAccount: 4})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	if n := p.MaxWatches(); n != 2 {
		t.Fatalf("MaxWatches() = %d with PerAccount 4, want 2", n)
	}

	var sessions []*imap.Session
	var releases []func()
	for i := 0; i < 4; i++ {
		s, release, err := p.Watch(ctx, "user-1", cfg)
		if err != nil {
			t.Fatalf("Watch() #%d error = %v", i+1, err)
		}
		sessions = append(sessions, s)
		releases = append(releases, release)
	}
	if _, _, watching := p.Stats("acct-1"); watching != 2 {
		t.Fatalf("watching = %d after four watches, want 2", watching)
	}
	for i, s := range sessions[:2] {
		if !waitFor(func() bool { return !s.Usable() }) {
			t.Fatalf("replaced watch #%d is still open", i+1)
		}
	}
	for i, s := range sessions[2:] {
		if !s.Usable() {
			t.Fatalf("watch #%d, one of the two newest, was closed", i+3)
		}
	}

	leaseCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	l, err := p.Lease(leaseCtx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Lease() with four recent watches = %v, want a session at once", err)
	}
	if err := l.Close(ctx); err != nil {
		t.Fatalf("Lease.Close() = %v", err)
	}

	// Releasing a replaced watch frees nothing twice.
	for _, release := range releases[:2] {
		release()
	}
	if idle, inUse, watching := p.Stats("acct-1"); idle != 1 || inUse != 0 || watching != 2 {
		t.Fatalf("Stats() = %d, %d, %d after releasing the replaced watches; want 1 idle, 0, 2 watching", idle, inUse, watching)
	}
	if n := p.Total(); n != 3 {
		t.Fatalf("Total() = %d, want 3", n)
	}
	for _, release := range releases[2:] {
		release()
	}
	if _, _, watching := p.Stats("acct-1"); watching != 0 {
		t.Fatalf("watching = %d after the last release, want 0", watching)
	}
}

func TestPool_MaxWatches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ perAccount, want int }{{2, 1}, {3, 1}, {4, 2}, {6, 4}} {
		p := newTestPool(t, Config{PerAccount: tc.perAccount})
		if got := p.MaxWatches(); got != tc.want {
			t.Errorf("MaxWatches() with PerAccount %d = %d, want %d", tc.perAccount, got, tc.want)
		}
	}
}
