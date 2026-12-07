package pool

import (
	"context"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

func listUIDs(t *testing.T, ctx context.Context, l *Lease, folder string) map[uint32][]string {
	t.Helper()
	msgs, _, err := l.ListMessages(ctx, folder, imap.FetchWindow{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages(%s) error = %v", folder, err)
	}
	out := make(map[uint32][]string, len(msgs))
	for _, m := range msgs {
		out[m.UID] = m.Flags
	}
	return out
}

// TestFreshness_ReusedSessionSeesOutsideChanges is a bug once seen on
// Stalwart: a kept-open session must see what another client changed between
// two requests.
func TestFreshness_ReusedSessionSeesOutsideChanges(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithSnapshotViews(), imaptest.WithFolders([]imaptest.Folder{inbox(
		imaptest.Message{UID: 1, Subject: "one", Body: "a"},
		imaptest.Message{UID: 2, Subject: "two", Body: "b"},
	)}))
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	lease := func() *Lease { return mustLease(t, ctx, p, cfg) }

	l := lease()
	if got := listUIDs(t, ctx, l, "INBOX"); len(got) != 2 {
		t.Fatalf("first list = %v, want 2 messages", got)
	}
	_ = l.Close(ctx)

	t.Run("appended", func(t *testing.T) {
		uid := srv.AppendFromOutside("INBOX", imaptest.Message{Subject: "new", Body: "c"})
		l := lease()
		defer l.Close(ctx)
		if _, ok := listUIDs(t, ctx, l, "INBOX")[uid]; !ok {
			t.Fatalf("message %d appended from outside is missing from the next list", uid)
		}
	})

	t.Run("removed", func(t *testing.T) {
		srv.RemoveFromOutside("INBOX", 1)
		l := lease()
		defer l.Close(ctx)
		if _, ok := listUIDs(t, ctx, l, "INBOX")[1]; ok {
			t.Fatal("message 1 removed from outside is still listed")
		}
	})

	t.Run("flagged", func(t *testing.T) {
		srv.SetFlagsFromOutside("INBOX", 2, []string{`\Flagged`})
		l := lease()
		defer l.Close(ctx)
		flags := listUIDs(t, ctx, l, "INBOX")[2]
		found := false
		for _, f := range flags {
			if f == `\Flagged` {
				found = true
			}
		}
		if !found {
			t.Fatalf("message 2 flags = %v, want \\Flagged set from outside", flags)
		}
	})

	if n := srv.Logins(); n != 1 {
		t.Fatalf("logins = %d, want 1: every list above reused the same session", n)
	}
}

// TestFreshness_ConcurrentMoveAndList: one lease moves a message out of
// INBOX while another lists INBOX over and over. Neither errors, and once
// the move is done no later list contains the moved UID.
func TestFreshness_ConcurrentMoveAndList(t *testing.T) {
	t.Parallel()
	msgs := make([]imaptest.Message, 0, 20)
	for i := uint32(1); i <= 20; i++ {
		msgs = append(msgs, imaptest.Message{UID: i, Subject: "m", Body: "b"})
	}
	srv := imaptest.NewServer(t, imaptest.WithSnapshotViews(), imaptest.WithFolders([]imaptest.Folder{
		inbox(msgs...),
		{Name: "Archive", Delimiter: "/", UIDValidity: 2, RealFetch: true},
	}))
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	moved := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer close(moved)
		l, err := p.Lease(ctx, "user-1", cfg)
		if err != nil {
			t.Errorf("mover Lease() error = %v", err)
			return
		}
		defer l.Close(ctx)
		if _, err := l.Move(ctx, "INBOX", 7, 0, "Archive"); err != nil {
			t.Errorf("Move() error = %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		done := false
		for i := 0; i < 50; i++ {
			select {
			case <-moved:
				done = true
			default:
			}
			l, err := p.Lease(ctx, "user-1", cfg)
			if err != nil {
				t.Errorf("lister Lease() error = %v", err)
				return
			}
			got, _, err := l.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 50})
			_ = l.Close(ctx)
			if err != nil {
				t.Errorf("ListMessages() error = %v", err)
				return
			}
			if done {
				for _, m := range got {
					if m.UID == 7 {
						t.Errorf("list started after the move completed still contains UID 7")
						return
					}
				}
			}
		}
	}()
	wg.Wait()
}
