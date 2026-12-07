package imap

import (
	"context"
	"testing"
	"time"
)

func inboxWithMessages(msgs ...fakeMessage) fakeFolder {
	return fakeFolder{
		Name:        "INBOX",
		Delimiter:   "/",
		UIDValidity: 1,
		Messages:    msgs,
		RealFetch:   true,
	}
}

func TestSession_UsableAfterNoOrBad(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if !s.Usable() {
		t.Fatal("Usable() = false right after Connect, want true")
	}
	// APPEND to a missing folder answers NO [TRYCREATE].
	if _, err := s.appendMessage(ctx, "Missing", rawTestMessage("m@x", "s"), nil, ""); err == nil {
		t.Fatal("APPEND to a missing folder succeeded, want a NO")
	}
	if !s.Usable() {
		t.Fatal("Usable() = false after a NO response, want true")
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() after a NO = %v, want nil", err)
	}
}

func TestSession_BrokenAfterDroppedConnection(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	srv.DropConnections()

	// Usable notices the closed socket on its own once go-imap's reader
	// does; a Ping fails and marks the session broken either way.
	if err := s.Ping(ctx); err == nil {
		t.Fatal("Ping() after the server dropped the connection = nil, want an error")
	}
	if s.Usable() {
		t.Fatal("Usable() = true after a transport failure, want false")
	}
}

func TestSession_UnusableAfterCancellation(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withHangCommand("NOOP"))
	defer srv.Close()
	s, _ := connectFake(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := s.Ping(ctx); err == nil {
		t.Fatal("Ping() on a hung server = nil, want a deadline error")
	}
	if s.Usable() {
		t.Fatal("Usable() = true after a cancelled command, want false")
	}
}

func TestSession_ResetSelectionForcesSelect(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Subject: "one", Body: "x"})}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	for i := 0; i < 2; i++ {
		if _, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10}); err != nil {
			t.Fatalf("ListMessages() error = %v", err)
		}
	}
	if got := srv.CountCommand("SELECT"); got != 1 {
		t.Fatalf("SELECT count after two lists = %d, want 1 (the folder stays selected)", got)
	}

	s.ResetSelection()
	if _, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10}); err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if got := srv.CountCommand("SELECT"); got != 2 {
		t.Fatalf("SELECT count after ResetSelection = %d, want 2", got)
	}
}

func TestSession_LastUsedAdvances(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t)
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	before := s.LastUsed()
	if before.IsZero() {
		t.Fatal("LastUsed() is zero after Connect")
	}
	time.Sleep(5 * time.Millisecond)
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if !s.LastUsed().After(before) {
		t.Fatalf("LastUsed() = %v, want after %v", s.LastUsed(), before)
	}
}
