package imap

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSetFlags_AddRemove proves Session.SetFlags issues a STORE that adds
// and/or removes flags on the target UID (contracts/engine.go.md: "add:
// [\"\\Seen\"] to mark read, remove: [\"\\Seen\"] to mark unread").
func TestSetFlags_AddRemove(t *testing.T) {
	tests := []struct {
		name       string
		initial    []string
		add        []string
		remove     []string
		wantFlags  []string
		wantAbsent []string
	}{
		{
			name:      "mark read (add \\Seen)",
			initial:   nil,
			add:       []string{`\Seen`},
			remove:    nil,
			wantFlags: []string{`\Seen`},
		},
		{
			name:       "mark unread (remove \\Seen)",
			initial:    []string{`\Seen`},
			add:        nil,
			remove:     []string{`\Seen`},
			wantAbsent: []string{`\Seen`},
		},
		{
			name:       "add and remove different flags in one call",
			initial:    []string{`\Flagged`},
			add:        []string{`\Seen`},
			remove:     []string{`\Flagged`},
			wantFlags:  []string{`\Seen`},
			wantAbsent: []string{`\Flagged`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folders := []fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      1,
					Messages: []fakeMessage{
						{UID: 1, Subject: "hi", Body: "body", Flags: append([]string{}, tt.initial...)},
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

			if err := s.SetFlags(ctx, "INBOX", 1, 0, tt.add, tt.remove); err != nil {
				t.Fatalf("SetFlags() error = %v, want nil", err)
			}

			got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
			if err != nil {
				t.Fatalf("ListMessages() error = %v, want nil", err)
			}
			if len(got) != 1 {
				t.Fatalf("ListMessages() returned %d messages, want 1", len(got))
			}

			for _, want := range tt.wantFlags {
				if !containsFold(got[0].Flags, want) {
					t.Errorf("Flags = %v, want to contain %q", got[0].Flags, want)
				}
			}
			for _, notWant := range tt.wantAbsent {
				if containsFold(got[0].Flags, notWant) {
					t.Errorf("Flags = %v, want %q absent", got[0].Flags, notWant)
				}
			}
		})
	}
}

// TestResolveSpecialFolder_SpecialUseAttribute proves ResolveSpecialFolder
// prefers the server-declared SPECIAL-USE attribute over name matching
// (contracts/engine.go.md resolution order (1)).
func TestResolveSpecialFolder_SpecialUseAttribute(t *testing.T) {
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "MyTrashCan", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 1},
		{Name: "MyArchive", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Archive`}, UIDValidity: 1},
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

	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		t.Fatalf("ResolveSpecialFolder(trash) error = %v, want nil", err)
	}
	if trash != "MyTrashCan" {
		t.Errorf("ResolveSpecialFolder(trash) = %q, want %q", trash, "MyTrashCan")
	}

	archive, err := s.ResolveSpecialFolder(ctx, SpecialFolderArchive)
	if err != nil {
		t.Fatalf("ResolveSpecialFolder(archive) error = %v, want nil", err)
	}
	if archive != "MyArchive" {
		t.Errorf("ResolveSpecialFolder(archive) = %q, want %q", archive, "MyArchive")
	}
}

// TestResolveSpecialFolder_NameFallback proves ResolveSpecialFolder falls
// back to case-insensitive name matching when no folder advertises the
// SPECIAL-USE attribute -- the path this project's own dev Greenmail
// instance actually exercises (backend/scripts/seed-dev-folders.py creates
// plain "Trash"/"Archive" via raw IMAP CREATE with no SPECIAL-USE
// attribute).
func TestResolveSpecialFolder_NameFallback(t *testing.T) {
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "ARCHIVE", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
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

	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		t.Fatalf("ResolveSpecialFolder(trash) error = %v, want nil", err)
	}
	if trash != "trash" {
		t.Errorf("ResolveSpecialFolder(trash) = %q, want %q", trash, "trash")
	}

	archive, err := s.ResolveSpecialFolder(ctx, SpecialFolderArchive)
	if err != nil {
		t.Fatalf("ResolveSpecialFolder(archive) error = %v, want nil", err)
	}
	if archive != "ARCHIVE" {
		t.Errorf("ResolveSpecialFolder(archive) = %q, want %q", archive, "ARCHIVE")
	}
}

// TestResolveSpecialFolder_Unresolved proves ResolveSpecialFolder returns
// ErrUnsupported when neither SPECIAL-USE nor name-fallback resolves a
// candidate (contracts/engine.go.md: "Returns ErrUnsupported if neither
// resolves").
func TestResolveSpecialFolder_Unresolved(t *testing.T) {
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

	_, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err == nil {
		t.Fatalf("ResolveSpecialFolder(trash) error = nil, want ErrUnsupported")
	}
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Errorf("ResolveSpecialFolder(trash) error = %v, want ErrUnsupported", err)
	}
}

// TestMove_UIDMove proves Session.Move uses a single UID MOVE round trip
// when the connected server advertises the MOVE capability
// (contracts/engine.go.md).
func TestMove_UIDMove(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "keep-body"},
				{UID: 2, Subject: "move-me", Body: "move-body"},
			},
		},
		{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	// Default fake server capabilities include MOVE.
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
	if !hasCapability(caps, "MOVE") {
		t.Fatalf("Capabilities() = %v, want MOVE present for this test's premise", caps)
	}

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Trash")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	// The fake server's Trash folder starts empty, so its first assigned UID
	// is 1 -- distinct from the source UID (2), proving Move surfaces the
	// *destination* UID rather than echoing the source one back.
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Trash", []uint32{newUID})
}

// TestMove_CopyStoreExpungeFallback proves Session.Move falls back to
// COPY + STORE \Deleted + EXPUNGE when the connected server does not
// advertise MOVE (contracts/engine.go.md).
func TestMove_CopyStoreExpungeFallback(t *testing.T) {
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "keep-body"},
				{UID: 2, Subject: "archive-me", Body: "archive-body"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t,
		withFolders(folders),
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS"}), // no MOVE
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
	if hasCapability(caps, "MOVE") {
		t.Fatalf("Capabilities() = %v, want MOVE absent for this test's premise", caps)
	}

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	// UIDPLUS is present even though MOVE isn't (this test's premise), so the
	// fallback's COPY step still yields a COPYUID-derived destination UID.
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{newUID})
}

// TestMove_DestFolderNotFound proves Move's contract that a nonexistent
// destFolder (the server's NO [TRYCREATE]) returns ErrNotFound for it, which
// the API maps to 404 not_found, and none of the other sentinel types.
func TestMove_DestFolderNotFound(t *testing.T) {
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

	dest, err := s.Move(ctx, "INBOX", 1, 0, "NoSuchFolder")
	ok := dest.Known
	if err == nil {
		t.Fatalf("Move() error = nil, want ErrNotFound")
	}
	if ok {
		t.Errorf("Move() ok = true on error, want false")
	}

	var unavailable *ErrUnavailable
	var reauth *ErrReauthRequired
	var unsupported *ErrUnsupported
	if errors.As(err, &unavailable) || errors.As(err, &reauth) || errors.As(err, &unsupported) {
		t.Errorf("Move() error = %v, want none of the three sentinel types", err)
	}
	var notFound *ErrNotFound
	if !errors.As(err, &notFound) || notFound.Folder != "NoSuchFolder" || notFound.UID != 0 {
		t.Errorf("Move() error = %v, want *ErrNotFound for folder NoSuchFolder", err)
	}
}

// assertFolderMessageUIDs asserts the fake server's current in-memory state
// for folder contains exactly the given set of UIDs (order-independent),
// proving Move actually mutated the server-side folder contents rather than
// just returning success.
func assertFolderMessageUIDs(t *testing.T, srv *fakeIMAPServer, folder string, want []uint32) {
	t.Helper()

	var got []uint32
	for _, m := range srv.MessagesIn(folder) {
		got = append(got, m.UID)
	}

	if len(got) != len(want) {
		t.Fatalf("folder %q messages = %v, want %v", folder, got, want)
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("folder %q messages = %v, want to contain UID %d", folder, got, w)
		}
	}
}

// Capability sets for the move-fallback tests (specs/011 research.md R1).
var (
	capsNoMove          = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS"}
	capsNoMoveNoUIDPlus = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE"}
)

// moveFallbackFolders is INBOX with UID 1 already flagged \Deleted by
// another client and UID 2 to move, plus an empty Archive.
func moveFallbackFolders() []fakeFolder {
	return []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "flagged-elsewhere", Body: "b1", Flags: []string{`\Deleted`}},
				{UID: 2, Subject: "move-me", Body: "b2"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
}

// connectFakeSession starts a fake server with opts and returns a session
// connected to it, closed at test end.
func connectFakeSession(t *testing.T, ctx context.Context, opts ...fakeServerOption) (*fakeIMAPServer, *Session) {
	t.Helper()
	srv := newFakeIMAPServer(t, opts...)
	t.Cleanup(srv.Close)

	s := &Session{}
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return srv, s
}

// assertNotFlaggedDeleted fails if uid in folder carries \Deleted.
func assertNotFlaggedDeleted(t *testing.T, srv *fakeIMAPServer, folder string, uid uint32) {
	t.Helper()
	for _, m := range srv.MessagesIn(folder) {
		if m.UID == uid {
			if containsFold(m.Flags, `\Deleted`) {
				t.Errorf("folder %q uid %d flags = %v, want no \\Deleted", folder, uid, m.Flags)
			}
			return
		}
	}
	t.Errorf("folder %q has no uid %d", folder, uid)
}

// assertNeverSent fails if the fake server received any of verbs.
func assertNeverSent(t *testing.T, srv *fakeIMAPServer, verbs ...string) {
	t.Helper()
	for _, got := range srv.Commands() {
		for _, v := range verbs {
			if got == v {
				t.Errorf("server received %q, want it never sent (commands: %v)", v, srv.Commands())
			}
		}
	}
}

// TestMove_NoMove_CopyRejected_SourceUntouched: without MOVE, a COPY the
// server rejects must leave the source message in place and unflagged, and
// the error must reach the caller (B8: go-imap's Client.Move pipelined
// STORE \Deleted and EXPUNGE behind the failed COPY).
func TestMove_NoMove_CopyRejected_SourceUntouched(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(moveFallbackFolders()), withCapabilities(capsNoMove), withCopyFailure())

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	ok := dest.Known
	if err == nil {
		t.Fatalf("Move() error = nil, want the rejected COPY's error")
	}
	if ok {
		t.Errorf("Move() ok = true on error, want false")
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
	assertNotFlaggedDeleted(t, srv, "INBOX", 2)
	assertFolderMessageUIDs(t, srv, "Archive", nil)
	assertNeverSent(t, srv, "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}

// TestMove_NoMove_UIDPlus_KeepsOtherDeleted: without MOVE but with UIDPLUS
// the message moves via UID COPY + UID STORE + UID EXPUNGE, and a message
// another client already flagged \Deleted in the source folder survives.
func TestMove_NoMove_UIDPlus_KeepsOtherDeleted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(moveFallbackFolders()), withCapabilities(capsNoMove))

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{1})
	assertNeverSent(t, srv, "EXPUNGE", "UID MOVE", "MOVE")
}

// TestMove_NoMoveNoUIDPlus_ErrUnsupported: with neither MOVE nor UIDPLUS the
// move is refused before anything is copied or flagged (a plain EXPUNGE
// would also remove UID 1, which another client flagged \Deleted).
func TestMove_NoMoveNoUIDPlus_ErrUnsupported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(moveFallbackFolders()), withCapabilities(capsNoMoveNoUIDPlus))

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	ok := dest.Known
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("Move() error = %v, want ErrUnsupported", err)
	}
	if ok {
		t.Errorf("Move() ok = true on error, want false")
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
	assertNotFlaggedDeleted(t, srv, "INBOX", 2)
	assertFolderMessageUIDs(t, srv, "Archive", nil)
	assertNeverSent(t, srv, "UID COPY", "COPY", "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}

// TestMove_WithMove_SingleUIDMove: a server with MOVE gets one UID MOVE and
// none of the fallback commands; the other \Deleted message is untouched.
func TestMove_WithMove_SingleUIDMove(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(moveFallbackFolders()))

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{1})
	if got := srv.CountCommand("UID MOVE"); got != 1 {
		t.Errorf("UID MOVE count = %d, want 1", got)
	}
	assertNeverSent(t, srv, "UID COPY", "COPY", "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}
