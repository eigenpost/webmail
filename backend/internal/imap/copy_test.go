package imap

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestCopy_UIDPLUS proves Session.Copy surfaces the destination UID from the
// server's COPYUID response code when the connected server advertises
// UIDPLUS (contracts/engine.go.md, research.md §6), and that the original
// message is left in place in the source folder (FR-010).
func TestCopy_UIDPLUS(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "keep-body"},
				{UID: 2, Subject: "copy-me", Body: "copy-body"},
			},
		},
		{Name: "Receipts", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	// Default fake server capabilities include UIDPLUS.
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if !hasCapability(caps, "UIDPLUS") {
		t.Fatalf("Capabilities() = %v, want UIDPLUS present for this test's premise", caps)
	}

	dest, err := s.Copy(ctx, "INBOX", 2, 0, "Receipts")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Copy() error = %v, want nil", err)
	}
	// Receipts starts empty, so its first assigned UID is 1 -- distinct from
	// the source UID (2), proving Copy surfaces the *destination* UID rather
	// than echoing the source one back.
	if !ok || newUID != 1 {
		t.Errorf("Copy() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}

	// The original must remain in the source folder (unlike Move).
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
	assertFolderMessageUIDs(t, srv, "Receipts", []uint32{newUID})
}

// TestCopy_NoUIDPLUS proves Session.Copy still succeeds, but with ok == false
// (newUID not guessed), when the connected server does not advertise UIDPLUS
// (contracts/engine.go.md, research.md §6).
func TestCopy_NoUIDPLUS(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "keep-body"},
				{UID: 2, Subject: "copy-me", Body: "copy-body"},
			},
		},
		{Name: "Receipts", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t,
		withFolders(folders),
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "IDLE"}), // no UIDPLUS, no MOVE
	)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if hasCapability(caps, "UIDPLUS") {
		t.Fatalf("Capabilities() = %v, want UIDPLUS absent for this test's premise", caps)
	}

	dest, err := s.Copy(ctx, "INBOX", 2, 0, "Receipts")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Copy() error = %v, want nil", err)
	}
	if ok {
		t.Errorf("Copy() ok = true without UIDPLUS, want false (newUID=%d must not be guessed)", newUID)
	}

	// The copy itself must still have happened server-side, even though this
	// package can't learn its new UID.
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
	if got := folderMessageCount(t, srv, "Receipts"); got != 1 {
		t.Errorf("Receipts message count = %d, want 1", got)
	}
}

// TestCopy_DestFolderNotFound proves Copy's contract that a nonexistent
// destFolder returns ErrNotFound for it (404 at the API), matching Move's
// equivalent contract.
func TestCopy_DestFolderNotFound(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "hi", Body: "body"}},
		},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	dest, err := s.Copy(ctx, "INBOX", 1, 0, "NoSuchFolder")
	ok := dest.Known
	if err == nil {
		t.Fatalf("Copy() error = nil, want ErrNotFound")
	}
	if ok {
		t.Errorf("Copy() ok = true on error, want false")
	}

	var unavailable *ErrUnavailable
	var reauth *ErrReauthRequired
	var unsupported *ErrUnsupported
	if errors.As(err, &unavailable) || errors.As(err, &reauth) || errors.As(err, &unsupported) {
		t.Errorf("Copy() error = %v, want none of the three sentinel types", err)
	}
	var notFound *ErrNotFound
	if !errors.As(err, &notFound) || notFound.Folder != "NoSuchFolder" {
		t.Errorf("Copy() error = %v, want *ErrNotFound for folder NoSuchFolder", err)
	}
}

// folderMessageCount returns the number of messages currently in the fake
// server's in-memory state for folder.
func folderMessageCount(t *testing.T, srv *fakeIMAPServer, folder string) int {
	t.Helper()

	return len(srv.MessagesIn(folder))
}
