package imap

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func seenIn(srv *fakeIMAPServer, folder string) map[uint32]bool {
	seen := map[uint32]bool{}
	for _, m := range srv.MessagesIn(folder) {
		seen[m.UID] = slices.Contains(m.Flags, `\Seen`)
	}
	return seen
}

func TestMarkAllRead(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32, flags ...string) fakeMessage {
		return fakeMessage{UID: uid, Subject: "s", Body: "body", Flags: flags}
	}
	inbox := func() []fakeFolder {
		return []fakeFolder{{
			Name:        "INBOX",
			Delimiter:   "/",
			UIDValidity: 5,
			Messages:    []fakeMessage{msg(1, `\Seen`), msg(2), msg(3), msg(4, `\Seen`), msg(5), msg(6)},
		}}
	}

	t.Run("marks the unread below uidNext and names them for Undo", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders(inbox()))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		// UID 6 arrived after the person chose Mark all as read.
		got, err := s.MarkAllRead(ctx, "INBOX", 5, 6)
		if err != nil {
			t.Fatalf("MarkAllRead() error = %v", err)
		}
		want := MarkAllReadResult{Count: 3, UIDs: []UIDRange{{First: 2, Last: 3}, {First: 5, Last: 5}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("MarkAllRead() = %+v, want %+v", got, want)
		}
		wantSeen := map[uint32]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: false}
		if seen := seenIn(srv, "INBOX"); !reflect.DeepEqual(seen, wantSeen) {
			t.Fatalf("seen = %v, want %v", seen, wantSeen)
		}
	})

	t.Run("nothing unread: count 0, no UIDs", func(t *testing.T) {
		folders := []fakeFolder{{Name: "INBOX", Delimiter: "/", UIDValidity: 5, Messages: []fakeMessage{msg(1, `\Seen`)}}}
		srv := newFakeIMAPServer(t, withFolders(folders))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		got, err := s.MarkAllRead(ctx, "INBOX", 5, 2)
		if err != nil {
			t.Fatalf("MarkAllRead() error = %v", err)
		}
		if got.Count != 0 || got.UIDs != nil {
			t.Fatalf("MarkAllRead() = %+v, want nothing marked", got)
		}
	})

	t.Run("a changed folder numbering touches nothing", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders(inbox()))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		var stale *ErrUIDValidityChanged
		if _, err := s.MarkAllRead(ctx, "INBOX", 4, 6); !errors.As(err, &stale) {
			t.Fatalf("MarkAllRead() error = %v, want ErrUIDValidityChanged", err)
		}
		if seenIn(srv, "INBOX")[2] {
			t.Fatal("UID 2 was marked read")
		}
	})
}

func TestSetFlagsUIDs(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{{
		Name:        "INBOX",
		Delimiter:   "/",
		UIDValidity: 5,
		Messages: []fakeMessage{
			{UID: 1, Subject: "s", Body: "b", Flags: []string{`\Seen`}},
			{UID: 2, Subject: "s", Body: "b", Flags: []string{`\Seen`}},
			{UID: 3, Subject: "s", Body: "b", Flags: []string{`\Seen`}},
			{UID: 4, Subject: "s", Body: "b", Flags: []string{`\Seen`}},
		},
	}}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	// Mark all as read's Undo: exactly the ranges it marked go unread again.
	if err := s.SetFlagsUIDs(ctx, "INBOX", 5, []UIDRange{{First: 2, Last: 3}}, nil, []string{`\Seen`}); err != nil {
		t.Fatalf("SetFlagsUIDs() error = %v", err)
	}
	want := map[uint32]bool{1: true, 2: false, 3: false, 4: true}
	if seen := seenIn(srv, "INBOX"); !reflect.DeepEqual(seen, want) {
		t.Fatalf("seen = %v, want %v", seen, want)
	}
}

func TestUIDRanges(t *testing.T) {
	t.Parallel()
	got := uidRanges([]imap.UID{7, 1, 3, 2, 5, 7})
	want := []UIDRange{{First: 1, Last: 3}, {First: 5, Last: 5}, {First: 7, Last: 7}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uidRanges() = %v, want %v", got, want)
	}
	if got := uidRanges(nil); got != nil {
		t.Fatalf("uidRanges(nil) = %v, want nil", got)
	}
}

func TestBulkPermanentDelete(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32) fakeMessage { return fakeMessage{UID: uid, Subject: "s", Body: "b"} }

	t.Run("removes Trash targets; one elsewhere is not_in_trash", func(t *testing.T) {
		folders := []fakeFolder{
			{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Messages: []fakeMessage{msg(9)}},
			{Name: "Trash", Delimiter: "/", Attributes: []string{`\Trash`}, UIDValidity: 7, Messages: []fakeMessage{msg(1), msg(2), msg(3)}},
		}
		srv := newFakeIMAPServer(t, withFolders(folders))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		results := s.BulkPermanentDelete(ctx, []BulkTarget{
			{Folder: "Trash", UID: 1, UIDValidity: 7},
			{Folder: "Trash", UID: 2, UIDValidity: 7},
			{Folder: "INBOX", UID: 9, UIDValidity: 1},
		})
		if results[0].Err != nil || results[1].Err != nil {
			t.Fatalf("Trash targets failed: %v, %v", results[0].Err, results[1].Err)
		}
		var notInTrash *ErrNotInTrash
		if !errors.As(results[2].Err, &notInTrash) {
			t.Fatalf("INBOX target error = %v, want ErrNotInTrash", results[2].Err)
		}
		assertFolderMessageUIDs(t, srv, "Trash", []uint32{3})
		assertFolderMessageUIDs(t, srv, "INBOX", []uint32{9})
	})

	t.Run("no Trash at all: every target is not_in_trash", func(t *testing.T) {
		folders := []fakeFolder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Messages: []fakeMessage{msg(9)}}}
		srv := newFakeIMAPServer(t, withFolders(folders))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		results := s.BulkPermanentDelete(ctx, []BulkTarget{{Folder: "INBOX", UID: 9}})
		var notInTrash *ErrNotInTrash
		if !errors.As(results[0].Err, &notInTrash) {
			t.Fatalf("error = %v, want ErrNotInTrash", results[0].Err)
		}
		assertFolderMessageUIDs(t, srv, "INBOX", []uint32{9})
	})
}
