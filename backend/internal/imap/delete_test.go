package imap

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestPermanentDelete_UIDExpunge proves Session.PermanentDelete resolves
// Trash internally, flags the target UID \Deleted, and removes exactly that
// message via UID EXPUNGE when the server advertises UIDPLUS -- leaving
// every other message (in Trash or elsewhere) untouched (contracts/
// engine.go.md, research.md §7).
func TestPermanentDelete_UIDExpunge(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "keep-in-inbox", Body: "body"}},
		},
		{
			Name:        "Trash",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 10, Subject: "delete-me", Body: "body"},
				{UID: 11, Subject: "keep-in-trash", Body: "body"},
			},
		},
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

	if err := s.PermanentDelete(ctx, 10, 0); err != nil {
		t.Fatalf("PermanentDelete() error = %v, want nil", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", []uint32{11})
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
}

// noUIDPlusTrashFolders is a Trash with UID 10 to delete and UID 11 that
// another client already flagged \Deleted.
func noUIDPlusTrashFolders() []fakeFolder {
	return []fakeFolder{
		{
			Name:        "Trash",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 10, Subject: "delete-me", Body: "body"},
				{UID: 11, Subject: "flagged-elsewhere", Body: "body", Flags: []string{`\Deleted`}},
			},
		},
	}
}

// TestPermanentDelete_NoUIDPlus_ErrUnsupported: without UIDPLUS a permanent
// delete returns ErrUnsupported and removes nothing; it never sends a plain
// EXPUNGE, which would also remove UID 11 (specs/011 research.md R1).
func TestPermanentDelete_NoUIDPlus_ErrUnsupported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(noUIDPlusTrashFolders()), withCapabilities(capsNoMoveNoUIDPlus))

	err := s.PermanentDelete(ctx, 10, 0)
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("PermanentDelete() error = %v, want ErrUnsupported", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", []uint32{10, 11})
	assertNeverSent(t, srv, "EXPUNGE", "UID EXPUNGE")
}

// TestEmptyTrash_NoUIDPlus_ErrUnsupported: same rule for EmptyTrash.
func TestEmptyTrash_NoUIDPlus_ErrUnsupported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(noUIDPlusTrashFolders()), withCapabilities(capsNoMoveNoUIDPlus))

	err := s.EmptyTrash(ctx)
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("EmptyTrash() error = %v, want ErrUnsupported", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", []uint32{10, 11})
	assertNeverSent(t, srv, "EXPUNGE", "UID EXPUNGE")
}

// TestPermanentDelete_TrashUnresolved_ErrUnsupported proves PermanentDelete
// returns ErrUnsupported (mirroring ResolveSpecialFolder's own contract)
// when no folder resolves to Trash, and never falls back to operating on any
// other, caller-implied folder.
func TestPermanentDelete_TrashUnresolved_ErrUnsupported(t *testing.T) {
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "Random", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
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

	err := s.PermanentDelete(ctx, 1, 0)
	if err == nil {
		t.Fatalf("PermanentDelete() error = nil, want ErrUnsupported")
	}
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Errorf("PermanentDelete() error = %v, want ErrUnsupported", err)
	}
}

// TestEmptyTrash_RemovesEveryMessage proves Session.EmptyTrash permanently
// removes every message currently in Trash, leaving other folders untouched
// (contracts/engine.go.md, research.md §7).
func TestEmptyTrash_RemovesEveryMessage(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "keep-in-inbox", Body: "body"}},
		},
		{
			Name:        "Trash",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 10, Subject: "delete-me", Body: "body"},
				{UID: 11, Subject: "delete-me-too", Body: "body"},
			},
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

	if err := s.EmptyTrash(ctx); err != nil {
		t.Fatalf("EmptyTrash() error = %v, want nil", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", nil)
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
}

// TestEmptyTrash_AlreadyEmpty_NoOp proves EmptyTrash succeeds as a no-op
// (contracts/search-folder-api.md: "including the no-op case where Trash is
// already empty") rather than erroring when Trash has no messages.
func TestEmptyTrash_AlreadyEmpty_NoOp(t *testing.T) {
	folders := []fakeFolder{
		{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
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

	if err := s.EmptyTrash(ctx); err != nil {
		t.Fatalf("EmptyTrash() error = %v, want nil (no-op on empty Trash)", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", nil)
}

// TestEmptyTrash_TrashUnresolved_ErrUnsupported proves EmptyTrash returns
// ErrUnsupported, same as PermanentDelete, when no folder resolves to Trash.
func TestEmptyTrash_TrashUnresolved_ErrUnsupported(t *testing.T) {
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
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

	err := s.EmptyTrash(ctx)
	if err == nil {
		t.Fatalf("EmptyTrash() error = nil, want ErrUnsupported")
	}
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Errorf("EmptyTrash() error = %v, want ErrUnsupported", err)
	}
}
