package imap

import (
	"bytes"
	"errors"
	"testing"
)

func scheduledFolder(msgs ...fakeMessage) fakeFolder {
	return fakeFolder{
		Name:        "Scheduled",
		Delimiter:   "/",
		Attributes:  []string{`\HasNoChildren`},
		UIDValidity: 11,
		Messages:    msgs,
		RealFetch:   true,
	}
}

func storedMessage(uid uint32, messageID string, flags ...string) fakeMessage {
	return fakeMessage{
		UID:       uid,
		MessageID: messageID,
		Subject:   "Later",
		Flags:     flags,
		Body:      string(rawTestMessage(messageID, "Later")),
	}
}

func TestFetchRaw(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), scheduledFolder(storedMessage(4, "later@example.com", `\Seen`))}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	raw, err := s.FetchRaw(ctx, "Scheduled", 4, 11)
	if err != nil {
		t.Fatalf("FetchRaw() error = %v", err)
	}
	if want := rawTestMessage("later@example.com", "Later"); !bytes.Equal(raw, want) {
		t.Errorf("FetchRaw() = %q, want %q", raw, want)
	}

	t.Run("missing uid", func(t *testing.T) {
		_, err := s.FetchRaw(ctx, "Scheduled", 99, 11)
		var notFound *ErrNotFound
		if !errors.As(err, &notFound) || notFound.UID != 99 {
			t.Fatalf("FetchRaw() error = %v, want ErrNotFound for uid 99", err)
		}
	})

	t.Run("uidvalidity changed", func(t *testing.T) {
		_, err := s.FetchRaw(ctx, "Scheduled", 4, 10)
		var changed *ErrUIDValidityChanged
		if !errors.As(err, &changed) {
			t.Fatalf("FetchRaw() error = %v, want ErrUIDValidityChanged", err)
		}
	})
}

func TestEnsureFolder(t *testing.T) {
	t.Parallel()
	t.Run("finds an existing folder in another case", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), {Name: "scheduled", Delimiter: "/", UIDValidity: 3}}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		got, err := s.EnsureFolder(ctx, "Scheduled")
		if err != nil || got != "scheduled" {
			t.Fatalf("EnsureFolder() = %q, %v; want \"scheduled\"", got, err)
		}
		if srv.CountCommand("CREATE") != 0 {
			t.Errorf("CREATE sent for an existing folder")
		}
	})

	t.Run("a nested folder of that name doesn't count", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
			inboxFolder(),
			{Name: "Work", Delimiter: "/", Attributes: []string{`\HasChildren`}, UIDValidity: 2},
			{Name: "Work/Scheduled", Delimiter: "/", UIDValidity: 3},
		}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if _, err := s.FindFolder(ctx, "Scheduled"); !errors.As(err, new(*ErrNotFound)) {
			t.Fatalf("FindFolder() error = %v, want ErrNotFound", err)
		}
		got, err := s.EnsureFolder(ctx, "Scheduled")
		if err != nil || got != "Scheduled" {
			t.Fatalf("EnsureFolder() = %q, %v; want \"Scheduled\"", got, err)
		}
		if !srv.HasFolder("Scheduled") {
			t.Errorf("top-level Scheduled not created")
		}
	})
}

func TestAppendTo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		caps []string
	}{
		{name: "appenduid"},
		{name: "message-id search without uidplus", caps: noUIDPlusCaps},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := []fakeServerOption{withFolders([]fakeFolder{inboxFolder(), scheduledFolder(storedMessage(3, "old@example.com"))})}
			if tt.caps != nil {
				opts = append(opts, withCapabilities(tt.caps))
			}
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			raw := rawTestMessage("new@example.com", "Later")
			validity, uid, err := s.AppendTo(ctx, "Scheduled", []string{`\Seen`}, raw)
			if err != nil {
				t.Fatalf("AppendTo() error = %v", err)
			}
			if validity != 11 || uid != 4 {
				t.Errorf("AppendTo() = (%d, %d), want (11, 4)", validity, uid)
			}
			if searched := srv.CountCommand("UID SEARCH") > 0; searched != (tt.caps != nil) {
				t.Errorf("Message-ID search sent = %v, want %v", searched, tt.caps != nil)
			}
			msgs := srv.MessagesIn("Scheduled")
			last := msgs[len(msgs)-1]
			if last.UID != uid || last.Body != string(raw) || !containsFold(last.Flags, `\Seen`) {
				t.Errorf("stored message = %+v, want uid %d with \\Seen and the raw bytes", last, uid)
			}
		})
	}

	t.Run("no uid to be found", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), scheduledFolder()}), withCapabilities(noUIDPlusCaps))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		_, _, err := s.AppendTo(ctx, "Scheduled", nil, []byte("Subject: none\r\n\r\nbody\r\n"))
		if !errors.As(err, new(*ErrUIDUnknown)) {
			t.Fatalf("AppendTo() error = %v, want ErrUIDUnknown", err)
		}
	})
}

func TestMoveToDrafts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		caps []string
	}{
		{name: "copyuid"},
		{name: "message-id search without uidplus", caps: noUIDPlusCaps},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := []fakeServerOption{withFolders([]fakeFolder{
				inboxFolder(),
				draftsFolder(storedMessage(8, "other@example.com", `\Draft`)),
				scheduledFolder(storedMessage(5, "later@example.com", `\Seen`)),
			})}
			if tt.caps != nil {
				opts = append(opts, withCapabilities(tt.caps))
			}
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			draftUID, err := s.MoveToDrafts(ctx, "Scheduled", 5, 11)
			if err != nil {
				t.Fatalf("MoveToDrafts() error = %v", err)
			}
			if len(srv.MessagesIn("Scheduled")) != 0 {
				t.Errorf("Scheduled still holds %v", srv.MessagesIn("Scheduled"))
			}
			var moved *fakeMessage
			for _, m := range srv.MessagesIn("Drafts") {
				if m.MessageID == "later@example.com" {
					moved = &m
				}
			}
			if moved == nil {
				t.Fatalf("message not in Drafts: %v", srv.MessagesIn("Drafts"))
			}
			if searched := srv.CountCommand("UID SEARCH") > 0; searched != (tt.caps != nil) {
				t.Errorf("Message-ID search sent = %v, want %v", searched, tt.caps != nil)
			}
			if moved.UID != draftUID {
				t.Errorf("MoveToDrafts() = %d, want the Drafts uid %d", draftUID, moved.UID)
			}
			if !containsFold(moved.Flags, `\Draft`) {
				t.Errorf("moved flags = %v, want \\Draft", moved.Flags)
			}
		})
	}

	t.Run("creates Drafts", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), scheduledFolder(storedMessage(5, "later@example.com"))}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if _, err := s.MoveToDrafts(ctx, "Scheduled", 5, 11); err != nil {
			t.Fatalf("MoveToDrafts() error = %v", err)
		}
		if len(srv.MessagesIn("Drafts")) != 1 {
			t.Errorf("Drafts = %v, want the moved message", srv.MessagesIn("Drafts"))
		}
	})

	t.Run("refuses a missing uid or changed folder", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), draftsFolder(), scheduledFolder(storedMessage(5, "later@example.com"))}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if _, err := s.MoveToDrafts(ctx, "Scheduled", 6, 11); !errors.As(err, new(*ErrNotFound)) {
			t.Errorf("missing uid: error = %v, want ErrNotFound", err)
		}
		if _, err := s.MoveToDrafts(ctx, "Scheduled", 5, 12); !errors.As(err, new(*ErrUIDValidityChanged)) {
			t.Errorf("changed folder: error = %v, want ErrUIDValidityChanged", err)
		}
		if len(srv.MessagesIn("Scheduled")) != 1 || len(srv.MessagesIn("Drafts")) != 0 {
			t.Errorf("a refused move changed the folders")
		}
	})
}

func TestDeleteUID(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), scheduledFolder(
		storedMessage(5, "later@example.com", `\Seen`, `\Flagged`),
		storedMessage(6, "keep@example.com", `\Seen`, `\Deleted`),
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if err := s.DeleteUID(ctx, "Scheduled", 5, 11); err != nil {
		t.Fatalf("DeleteUID() error = %v", err)
	}
	msgs := srv.MessagesIn("Scheduled")
	if len(msgs) != 1 || msgs[0].UID != 6 {
		t.Errorf("Scheduled = %v, want only uid 6 (no folder-wide EXPUNGE)", msgs)
	}
	for _, cmd := range srv.Commands() {
		if cmd == "EXPUNGE" {
			t.Errorf("plain EXPUNGE sent")
		}
	}

	if err := s.DeleteUID(ctx, "Scheduled", 5, 11); !errors.As(err, new(*ErrNotFound)) {
		t.Errorf("second DeleteUID() error = %v, want ErrNotFound", err)
	}
	if err := s.DeleteUID(ctx, "Scheduled", 6, 12); !errors.As(err, new(*ErrUIDValidityChanged)) {
		t.Errorf("DeleteUID() with stale uidvalidity error = %v, want ErrUIDValidityChanged", err)
	}
}
