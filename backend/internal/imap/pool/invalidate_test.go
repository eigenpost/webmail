package pool

import (
	"testing"
)

func TestCloseAccount_IdleNowLeasedOnReturn(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	leased := mustLease(t, ctx, p, cfg)
	idle := mustLease(t, ctx, p, cfg)
	_ = idle.Close(ctx)

	if err := p.CloseAccount(ctx, "acct-1"); err != nil {
		t.Fatalf("CloseAccount() error = %v", err)
	}
	if i, inUse, _ := p.Stats("acct-1"); i != 0 || inUse != 1 {
		t.Fatalf("Stats() after CloseAccount = idle %d, inUse %d; want 0, 1 (the leased one is still out)", i, inUse)
	}
	if idle.s.Usable() {
		t.Fatal("the idle session is still open after CloseAccount returned")
	}

	_ = leased.Close(ctx)
	if i, inUse, _ := p.Stats("acct-1"); i != 0 || inUse != 0 {
		t.Fatalf("Stats() after the leased session came back = idle %d, inUse %d; want 0, 0", i, inUse)
	}
	if leased.s.Usable() {
		t.Fatal("the session leased during CloseAccount was returned to the pool, want it closed")
	}

	before := srv.Logins()
	l := mustLease(t, ctx, p, cfg)
	defer l.Close(ctx)
	if srv.Logins() != before+1 {
		t.Fatal("the next lease after CloseAccount did not open a new connection")
	}
}

func TestCloseUser_OnlyThatUsersAccounts(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)

	for _, a := range []struct{ user, account string }{{"user-1", "acct-1"}, {"user-1", "acct-2"}, {"user-2", "acct-3"}} {
		l, err := p.Lease(ctx, a.user, sessionConfig(t, srv, a.account))
		if err != nil {
			t.Fatal(err)
		}
		_ = l.Close(ctx)
	}

	if err := p.CloseUser(ctx, "user-1"); err != nil {
		t.Fatalf("CloseUser() error = %v", err)
	}
	for _, acct := range []string{"acct-1", "acct-2"} {
		if i, _, _ := p.Stats(acct); i != 0 {
			t.Fatalf("%s idle = %d after CloseUser(user-1), want 0", acct, i)
		}
	}
	if i, _, _ := p.Stats("acct-3"); i != 1 {
		t.Fatalf("acct-3 (user-2) idle = %d after CloseUser(user-1), want 1", i)
	}
}

func TestLease_ChangedCredentialsNeverReuseOldSession(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)

	oldCfg := sessionConfig(t, srv, "acct-1")
	old := mustLease(t, ctx, p, oldCfg)
	_ = old.Close(ctx)

	newCfg := oldCfg
	newCfg.Secret = "new-password"
	l := mustLease(t, ctx, p, newCfg)
	defer l.Close(ctx)
	if l.s == old.s {
		t.Fatal("a session logged in with the old credentials was lent for the new ones")
	}
}

func TestCloseAccount_WakesWaiters(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	a := mustLease(t, ctx, p, cfg)
	b := mustLease(t, ctx, p, cfg)
	got := make(chan error, 1)
	go func() {
		l, err := p.Lease(ctx, "user-1", cfg)
		if err == nil {
			defer l.Close(ctx)
		}
		got <- err
	}()
	waitFor(func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		for sl := range p.slots {
			if len(sl.waiters) > 0 {
				return true
			}
		}
		return false
	})

	// The waiter moves to a fresh slot, which has room.
	_ = p.CloseAccount(ctx, "acct-1")
	if err := <-got; err != nil {
		t.Fatalf("waiting Lease() after CloseAccount = %v, want a new session", err)
	}
	_ = a.Close(ctx)
	_ = b.Close(ctx)
}
