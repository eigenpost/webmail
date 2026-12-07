package pool

import (
	"testing"
)

func TestWatch_CountsAgainstLimitAndIsNeverLent(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	w, release, err := p.Watch(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	if _, _, watching := p.Stats("acct-1"); watching != 1 {
		t.Fatalf("watching = %d, want 1", watching)
	}
	l := mustLease(t, ctx, p, cfg)
	if l.s == w {
		t.Fatal("the watch session was lent to a request")
	}
	_ = l.Close(ctx)

	release()
	release() // idempotent
	if i, inUse, watching := p.Stats("acct-1"); watching != 0 || inUse != 0 || i != 1 {
		t.Fatalf("Stats() after release = %d, %d, %d; want 1 idle, 0, 0", i, inUse, watching)
	}
	if w.Usable() {
		t.Fatal("a released watch session is still open")
	}
}

func TestWatch_ClosesAnIdleSessionForRoom(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{PerAccount: 2})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	a := mustLease(t, ctx, p, cfg)
	b := mustLease(t, ctx, p, cfg)
	_ = a.Close(ctx)
	_ = b.Close(ctx) // the account is at its limit, both idle

	_, release, err := p.Watch(ctx, "user-1", cfg)
	if err != nil {
		t.Fatalf("Watch() at the limit with idle sessions = %v", err)
	}
	defer release()
	if i, _, watching := p.Stats("acct-1"); i != 1 || watching != 1 {
		t.Fatalf("Stats() = idle %d, watching %d; want 1, 1", i, watching)
	}
}

func TestWatch_AbortedByCloseAccount(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	w, release, err := p.Watch(ctx, "user-1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.CloseAccount(ctx, "acct-1")
	if !waitFor(func() bool { return !w.Usable() }) {
		t.Fatal("CloseAccount left the watch session open")
	}
	release()
	if _, _, watching := p.Stats("acct-1"); watching != 0 {
		t.Fatalf("watching = %d after release, want 0", watching)
	}
}
