package imap

import (
	"errors"
	"slices"
	"testing"
)

func inboxFolder() fakeFolder {
	return fakeFolder{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1}
}

// TestResolveSpecialFolder_DraftsAndSent covers the Drafts/Sent kinds added
// for specs/009 (research.md §10): SPECIAL-USE first, then names.
func TestResolveSpecialFolder_DraftsAndSent(t *testing.T) {
	tests := []struct {
		name    string
		folders []fakeFolder
		kind    SpecialFolder
		want    string
	}{
		{
			name: "drafts attribute wins over name",
			folders: []fakeFolder{
				{Name: "Drafts", Delimiter: "/"},
				{Name: "Entwürfe", Delimiter: "/", Attributes: []string{`\Drafts`}},
			},
			kind: SpecialFolderDrafts,
			want: "Entwürfe",
		},
		{
			name:    "drafts name fallback is case-insensitive",
			folders: []fakeFolder{{Name: "drafts", Delimiter: "/"}},
			kind:    SpecialFolderDrafts,
			want:    "drafts",
		},
		{
			name: "gmail sent mail via special-use",
			folders: []fakeFolder{
				{Name: "[Gmail]", Delimiter: "/", Attributes: []string{`\Noselect`, `\HasChildren`}},
				{Name: "[Gmail]/Sent Mail", Delimiter: "/", Attributes: []string{`\Sent`}},
				{Name: "[Gmail]/Drafts", Delimiter: "/", Attributes: []string{`\Drafts`}},
			},
			kind: SpecialFolderSent,
			want: "[Gmail]/Sent Mail",
		},
		{
			name:    "sent items name fallback",
			folders: []fakeFolder{{Name: "Sent Items", Delimiter: "/"}},
			kind:    SpecialFolderSent,
			want:    "Sent Items",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(tt.folders))
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			got, err := s.ResolveSpecialFolder(ctx, tt.kind)
			if err != nil {
				t.Fatalf("ResolveSpecialFolder() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("ResolveSpecialFolder() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEnsureSpecialFolder(t *testing.T) {
	t.Run("creates missing drafts and sent", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder()}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		for kind, want := range map[SpecialFolder]string{SpecialFolderDrafts: "Drafts", SpecialFolderSent: "Sent"} {
			got, err := s.EnsureSpecialFolder(ctx, kind)
			if err != nil {
				t.Fatalf("EnsureSpecialFolder(%s) error = %v", kind, err)
			}
			if got != want {
				t.Fatalf("EnsureSpecialFolder(%s) = %q, want %q", kind, got, want)
			}
			if srv.messagesIn(want) == nil && !folderExists(srv, want) {
				t.Fatalf("folder %q was not created", want)
			}
		}
	})

	t.Run("never creates trash", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder()}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		var unsupported *ErrUnsupported
		if _, err := s.EnsureSpecialFolder(ctx, SpecialFolderTrash); !errors.As(err, &unsupported) {
			t.Fatalf("EnsureSpecialFolder(trash) error = %v, want ErrUnsupported", err)
		}
		if folderExists(srv, "Trash") {
			t.Fatal("Trash was created, want it left alone")
		}
	})
}

func folderExists(srv *fakeIMAPServer, name string) bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.findFolderIndexLocked(name) >= 0
}

func TestSaveDraft(t *testing.T) {
	t.Run("stores flagged draft in resolved drafts", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), draftsFolder()}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		folder, uid, err := s.SaveDraft(ctx, rawTestMessage("d1@x", "hello"), "d1@x")
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		if folder != "Drafts" || uid != 1 {
			t.Fatalf("SaveDraft() = (%q, %d), want (Drafts, 1)", folder, uid)
		}
		msgs := srv.messagesIn("Drafts")
		if len(msgs) != 1 || !containsFold(msgs[0].Flags, `\Draft`) || !containsFold(msgs[0].Flags, `\Seen`) {
			t.Fatalf("Drafts = %+v, want one message flagged \\Draft \\Seen", msgs)
		}
	})

	t.Run("creates drafts when missing", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder()}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		folder, _, err := s.SaveDraft(ctx, rawTestMessage("d1@x", "hello"), "d1@x")
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		if folder != "Drafts" || len(srv.messagesIn("Drafts")) != 1 {
			t.Fatalf("draft not saved into a newly created Drafts folder")
		}
	})

	t.Run("append failure propagates", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder()}), withAppendFailure())
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if _, _, err := s.SaveDraft(ctx, rawTestMessage("d1@x", "hello"), "d1@x"); err == nil {
			t.Fatal("SaveDraft() error = nil, want APPEND failure")
		}
	})
}

func TestReplaceDraft(t *testing.T) {
	existing := fakeMessage{UID: 3, MessageID: "v1@x", Flags: []string{`\Draft`, `\Seen`}, Body: string(rawTestMessage("v1@x", "v1"))}

	t.Run("replaces and removes the old copy", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(existing)}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		folder, newUID, removed, err := s.ReplaceDraft(ctx, 3, rawTestMessage("v2@x", "v2"), "v2@x")
		if err != nil {
			t.Fatalf("ReplaceDraft() error = %v", err)
		}
		if folder != "Drafts" || newUID != 4 || !removed {
			t.Fatalf("ReplaceDraft() = (%q, %d, %v), want (Drafts, 4, true)", folder, newUID, removed)
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{4})
	})

	t.Run("missing uid is ErrDraftGone and appends nothing", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(existing)}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		var gone *ErrDraftGone
		if _, _, _, err := s.ReplaceDraft(ctx, 99, rawTestMessage("v2@x", "v2"), "v2@x"); !errors.As(err, &gone) {
			t.Fatalf("ReplaceDraft() error = %v, want ErrDraftGone", err)
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{3})
	})

	t.Run("uid without \\Draft is ErrDraftGone", func(t *testing.T) {
		notDraft := existing
		notDraft.Flags = []string{`\Seen`}
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(notDraft)}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		var gone *ErrDraftGone
		if _, _, _, err := s.ReplaceDraft(ctx, 3, rawTestMessage("v2@x", "v2"), "v2@x"); !errors.As(err, &gone) {
			t.Fatalf("ReplaceDraft() error = %v, want ErrDraftGone", err)
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{3})
	})

	t.Run("append failure leaves the old draft untouched", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(existing)}), withAppendFailure())
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if _, _, _, err := s.ReplaceDraft(ctx, 3, rawTestMessage("v2@x", "v2"), "v2@x"); err == nil {
			t.Fatal("ReplaceDraft() error = nil, want APPEND failure")
		}
		msgs := srv.messagesIn("Drafts")
		if len(msgs) != 1 || msgs[0].UID != 3 || containsFold(msgs[0].Flags, `\Deleted`) {
			t.Fatalf("Drafts = %+v, want the original draft untouched", msgs)
		}
	})

	t.Run("no UIDPLUS saves the new copy, reports old not removed, never plain EXPUNGE", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(existing)}), withCapabilities(noUIDPlusCaps))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		_, newUID, removed, err := s.ReplaceDraft(ctx, 3, rawTestMessage("v2@x", "v2"), "v2@x")
		if err != nil {
			t.Fatalf("ReplaceDraft() error = %v, want nil", err)
		}
		if newUID != 4 || removed {
			t.Fatalf("ReplaceDraft() = (%d, %v), want (4, false)", newUID, removed)
		}
		if slices.Contains(srv.commands(), "EXPUNGE") {
			t.Fatalf("commands = %v, want no plain EXPUNGE", srv.commands())
		}
		for _, m := range srv.messagesIn("Drafts") {
			if m.UID == 3 && !containsFold(m.Flags, `\Deleted`) {
				t.Fatal("old draft not flagged \\Deleted")
			}
		}
	})
}

func TestDeleteDraft(t *testing.T) {
	draft := fakeMessage{UID: 3, MessageID: "v1@x", Flags: []string{`\Draft`}}
	other := fakeMessage{UID: 4, MessageID: "v2@x", Flags: []string{`\Draft`}}
	trash := fakeFolder{Name: "Trash", Delimiter: "/", UIDValidity: 1, RealFetch: true}

	t.Run("removes only that draft and never touches trash", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(draft, other), trash}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if err := s.DeleteDraft(ctx, 3); err != nil {
			t.Fatalf("DeleteDraft() error = %v", err)
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{4})
		if n := len(srv.messagesIn("Trash")); n != 0 {
			t.Fatalf("Trash holds %d messages, want 0", n)
		}
	})

	t.Run("missing uid is an error", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(draft)}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if err := s.DeleteDraft(ctx, 99); err == nil {
			t.Fatal("DeleteDraft() error = nil, want not found")
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{3})
	})

	t.Run("no UIDPLUS is ErrUnsupported without plain EXPUNGE", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder(draft, other)}), withCapabilities(noUIDPlusCaps))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		var unsupported *ErrUnsupported
		if err := s.DeleteDraft(ctx, 3); !errors.As(err, &unsupported) || unsupported.Capability != "UIDPLUS" {
			t.Fatalf("DeleteDraft() error = %v, want ErrUnsupported{UIDPLUS}", err)
		}
		if slices.Contains(srv.commands(), "EXPUNGE") {
			t.Fatalf("commands = %v, want no plain EXPUNGE", srv.commands())
		}
		assertFolderMessageUIDs(t, srv, "Drafts", []uint32{3, 4})
	})
}

// TestResolveSpecialFolder_GmailRequiresReturnSpecialUse reproduces Gmail:
// with LIST-EXTENDED + SPECIAL-USE advertised, role attributes appear only
// when RETURN (SPECIAL-USE) is requested. Without it, Drafts didn't resolve
// and EnsureSpecialFolder created a stray top-level "Drafts" label.
func TestResolveSpecialFolder_GmailRequiresReturnSpecialUse(t *testing.T) {
	folders := []fakeFolder{
		inboxFolder(),
		{Name: "[Gmail]", Delimiter: "/", Attributes: []string{`\Noselect`, `\HasChildren`}},
		{Name: "[Gmail]/Drafts", Delimiter: "/", SpecialUseOnRequest: []string{`\Drafts`}},
		{Name: "[Gmail]/Sent Mail", Delimiter: "/", SpecialUseOnRequest: []string{`\Sent`}},
		{Name: "[Gmail]/Trash", Delimiter: "/", SpecialUseOnRequest: []string{`\Trash`}},
	}
	srv := newFakeIMAPServer(t, withFolders(folders),
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "UIDPLUS", "LIST-EXTENDED", "SPECIAL-USE"}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	for kind, want := range map[SpecialFolder]string{
		SpecialFolderDrafts: "[Gmail]/Drafts",
		SpecialFolderSent:   "[Gmail]/Sent Mail",
		SpecialFolderTrash:  "[Gmail]/Trash",
	} {
		got, err := s.EnsureSpecialFolder(ctx, kind)
		if err != nil || got != want {
			t.Errorf("EnsureSpecialFolder(%s) = %q, %v; want %q", kind, got, err, want)
		}
	}
	if folderExists(srv, "Drafts") {
		t.Fatal("a top-level Drafts folder was created")
	}
}
