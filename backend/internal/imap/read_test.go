package imap

import (
	"testing"
)

func TestRunReadCommand_RetriesListAfterDroppedConnection(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 1, Subject: "one", Body: "x"},
		fakeMessage{UID: 2, Subject: "two", Body: "y"},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	// The fake has no SORT, so a list is SELECT, UID SEARCH, UID FETCH; the
	// connection drops at the UID SEARCH, after the SELECT succeeded.
	srv.DropNextCommand("UID SEARCH")

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want the read retried after reconnecting", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListMessages() returned %d messages, want 2", len(got))
	}
	if n := srv.Logins(); n != 2 {
		t.Fatalf("logins = %d, want 2 (the original connect plus one reconnect)", n)
	}
	if n := srv.CountCommand("SELECT"); n != 2 {
		t.Fatalf("SELECT count = %d, want 2 (the folder re-selected after reconnecting)", n)
	}
	if !s.Usable() {
		t.Fatal("Usable() = false after a successful retry, want true")
	}
}

func TestRunReadCommand_RetriesOnlyOnce(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Subject: "one", Body: "x"})}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	srv.DropNextCommand("LIST")
	if _, _, err := s.ListFolders(ctx); err != nil {
		t.Fatalf("ListFolders() after one drop = %v, want nil", err)
	}

	// Drop the retry too: the error surfaces instead of a third attempt.
	srv.DropNextCommand("LIST")
	s.mu.Lock()
	s.broken = false
	s.mu.Unlock()
	srv.DropConnections()
	if _, _, err := s.ListFolders(ctx); err == nil {
		t.Fatal("ListFolders() = nil when both the attempt and its retry failed, want an error")
	}
}

func TestAppend_DroppedConnectionIsNotRetried(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(), draftsFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	srv.DropNextCommand("APPEND")
	if _, _, err := s.SaveDraft(ctx, rawTestMessage("draft@x", "draft"), "draft@x"); err == nil {
		t.Fatal("SaveDraft() on a dropped connection = nil, want an error")
	}
	if n := srv.CountCommand("APPEND"); n != 1 {
		t.Fatalf("APPEND count = %d, want exactly 1: a write is never retried automatically", n)
	}
	if s.Usable() {
		t.Fatal("Usable() = true after the connection dropped, want false")
	}
}

func TestFetchBodyPart_RetriesAfterDroppedConnection(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 7, Subject: "s", Body: "Subject: s\r\n\r\nhello\r\n"})}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	srv.DropNextCommand("SELECT")
	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v, want the read retried", err)
	}
	defer rc.Close()
	buf := make([]byte, 64)
	n, _ := rc.Read(buf)
	if n == 0 {
		t.Fatal("FetchBodyPart() stream is empty after the retry")
	}
}
