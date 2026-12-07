package imap

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// connectWatching connects a session set up for IDLE notifications.
func connectWatching(t *testing.T, srv *fakeIMAPServer) (*Session, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	s := &Session{}
	s.EnableUnilateralNotifications()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s, ctx
}

func waitIdling(t *testing.T, srv *fakeIMAPServer) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for srv.IdlingConnections() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the session never started idling")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestWaitForChange_ReturnsOnExists(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Body: "x"})}))
	defer srv.Close()
	s, ctx := connectWatching(t, srv)
	if !s.SupportsIdle() {
		t.Fatal("SupportsIdle() = false on a server advertising IDLE")
	}
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}

	got := make(chan error, 1)
	var changed bool
	go func() {
		var err error
		changed, err = s.WaitForChange(ctx, time.Minute)
		got <- err
	}()
	waitIdling(t, srv)
	srv.PushUnilateral("* 2 EXISTS")

	if err := <-got; err != nil {
		t.Fatalf("WaitForChange() error = %v", err)
	}
	if !changed {
		t.Fatal("WaitForChange() = false after EXISTS, want true")
	}
	if n := srv.CountCommand("IDLE"); n != 1 {
		t.Fatalf("IDLE count = %d, want 1", n)
	}
	// The session is still usable after DONE.
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() after idling = %v", err)
	}
}

func TestWaitForChange_ReissuesAfterRefresh(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t)
	defer srv.Close()
	s, ctx := connectWatching(t, srv)
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		changed, err := s.WaitForChange(ctx, 30*time.Millisecond)
		if err != nil || changed {
			t.Fatalf("WaitForChange() = %v, %v; want false, nil after the refresh interval", changed, err)
		}
	}
	if n := srv.CountCommand("IDLE"); n != 2 {
		t.Fatalf("IDLE count = %d, want 2 (re-issued after each refresh)", n)
	}
}

func TestWaitForChange_ContextCancel(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t)
	defer srv.Close()
	s, ctx := connectWatching(t, srv)
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := s.WaitForChange(waitCtx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitForChange() = %v, want context.DeadlineExceeded", err)
	}
}

func TestSupportsIdle_FalseWithoutCapability(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "UIDPLUS"}))
	defer srv.Close()
	s, _ := connectWatching(t, srv)
	if s.SupportsIdle() {
		t.Fatal("SupportsIdle() = true without IDLE: the caller must poll")
	}
}

func TestFolderDelta_NewAndRemoved(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 1, Body: "a"}, fakeMessage{UID: 2, Body: "b"},
	)}))
	defer srv.Close()
	s, ctx := connectWatching(t, srv)

	state, delta, err := s.FolderDelta(ctx, "INBOX", nil)
	if err != nil || !delta.Empty() {
		t.Fatalf("first FolderDelta() = %+v, %v; want an empty delta", delta, err)
	}
	if !reflect.DeepEqual(state.UIDs, []uint32{1, 2}) {
		t.Fatalf("state.UIDs = %v", state.UIDs)
	}

	srv.AppendFromOutside("INBOX", fakeMessage{Body: "c"})
	srv.RemoveFromOutside("INBOX", 1)

	next, delta, err := s.FolderDelta(ctx, "INBOX", &state)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(delta.New, []uint32{3}) || !reflect.DeepEqual(delta.Removed, []uint32{1}) {
		t.Fatalf("delta = %+v, want new [3], removed [1]", delta)
	}
	if !delta.FlagsUnknown {
		t.Fatal("FlagsUnknown = false on a server without CONDSTORE")
	}
	if !reflect.DeepEqual(next.UIDs, []uint32{2, 3}) {
		t.Fatalf("next.UIDs = %v", next.UIDs)
	}
}

func TestFolderDelta_CondstoreFlags(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t,
		withCapabilities(append(append([]string{}, defaultFakeCapabilities...), "CONDSTORE")),
		withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Body: "a"}, fakeMessage{UID: 2, Body: "b"})}),
	)
	defer srv.Close()
	s, ctx := connectWatching(t, srv)

	state, _, err := s.FolderDelta(ctx, "INBOX", nil)
	if err != nil {
		t.Fatal(err)
	}
	if state.ModSeq == 0 {
		t.Fatal("state.ModSeq = 0 on a CONDSTORE server")
	}

	srv.SetFlagsFromOutside("INBOX", 2, []string{`\Seen`, `\Flagged`})
	uid := srv.AppendFromOutside("INBOX", fakeMessage{Body: "c"})

	_, delta, err := s.FolderDelta(ctx, "INBOX", &state)
	if err != nil {
		t.Fatal(err)
	}
	if delta.FlagsUnknown {
		t.Fatal("FlagsUnknown = true on a CONDSTORE server")
	}
	want := []FlagChange{{UID: 2, Flags: []string{`\Seen`, `\Flagged`}}}
	if !reflect.DeepEqual(delta.Flags, want) {
		t.Fatalf("delta.Flags = %+v, want %+v (the new message is reported as new, not as a flag change)", delta.Flags, want)
	}
	if !reflect.DeepEqual(delta.New, []uint32{uid}) {
		t.Fatalf("delta.New = %v, want [%d]", delta.New, uid)
	}
}

func TestFolderDelta_FolderGone(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(), {Name: "Work", Delimiter: "/", UIDValidity: 3, RealFetch: true}}))
	defer srv.Close()
	s, ctx := connectWatching(t, srv)

	state, _, err := s.FolderDelta(ctx, "Work", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.RemoveFolderFromOutside("Work")
	if _, _, err := s.FolderDelta(ctx, "Work", &state); !errors.Is(err, ErrFolderGone) {
		t.Fatalf("FolderDelta() on a deleted folder = %v, want ErrFolderGone", err)
	}
}

func TestDiffUIDs(t *testing.T) {
	t.Parallel()
	added, removed := diffUIDs([]uint32{1, 3, 5, 7}, []uint32{3, 4, 7, 9})
	if !reflect.DeepEqual(added, []uint32{4, 9}) || !reflect.DeepEqual(removed, []uint32{1, 5}) {
		t.Fatalf("diffUIDs = %v, %v", added, removed)
	}
}

func TestFolderStatus(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 1, Body: "a", Flags: []string{`\Seen`}}, fakeMessage{UID: 2, Body: "b"},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)
	messages, unseen, err := s.FolderStatus(ctx, "INBOX")
	if err != nil || messages != 2 || unseen != 1 {
		t.Fatalf("FolderStatus() = %d, %d, %v; want 2, 1, nil", messages, unseen, err)
	}
}
