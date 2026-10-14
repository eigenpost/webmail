package pool

import (
	"context"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/imaptest"
)

func newServer(t *testing.T, opts ...imaptest.Option) *imaptest.Server {
	t.Helper()
	srv := imaptest.NewServer(t, append([]imaptest.Option{imaptest.WithFolders([]imaptest.Folder{inbox(imaptest.Message{UID: 1, Subject: "s", Body: "b"})})}, opts...)...)
	t.Cleanup(srv.Close)
	return srv
}

func TestLease_DroppedIdleSessionIsReplaced(t *testing.T) {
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
	srv := newServer(t, imaptest.WithHangCommand("LIST"))
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := l.ListFolders(reqCtx); err == nil {
		t.Fatal("ListFolders() on a hung server = nil, want a deadline error")
	}
	_ = l.Close(ctx)

	if i, inUse, _ := p.Stats("acct-1"); i != 0 || inUse != 0 {
		t.Fatalf("Stats() = idle %d, inUse %d after a cancelled request; want 0, 0 (FR-006)", i, inUse)
	}
}

func TestReaper_ClosesSessionsIdleTooLong(t *testing.T) {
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
