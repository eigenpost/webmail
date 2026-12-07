package imap

import (
	"context"
	"testing"
	"time"
)

// connectedSession connects a session sharing quirks to srv, closed with
// the test.
func connectedSession(t *testing.T, ctx context.Context, addr string, quirks *ServerQuirks) *Session {
	t.Helper()
	s := &Session{Quirks: quirks}
	if err := s.Connect(ctx, testSessionConfig(addr)); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return s
}

// keywordsByFolder lists the folders on s with whether each keeps
// keywords.
func keywordsByFolder(t *testing.T, ctx context.Context, s *Session) map[string]bool {
	t.Helper()
	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v", err)
	}
	out := make(map[string]bool, len(folders))
	for _, f := range folders {
		out[f.Name] = f.Keywords
	}
	return out
}

// TestListFolders_Keywords: a folder keeps keywords when its SELECT lists
// `\*` in PERMANENTFLAGS; a \Noselect folder keeps none. The answer is kept
// for every session to the server, so a folder another session already
// selected costs no SELECT, and the next list none at all.
func TestListFolders_Keywords(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1},
		{Name: "Work", Delimiter: "/", UIDValidity: 2},
		{Name: "Shared", Delimiter: "/", Attributes: []string{`\Noselect`}},
	}

	t.Run("keywords kept", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders(folders))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		quirks := &ServerQuirks{}
		other := connectedSession(t, ctx, srv.Addr(), quirks)
		if _, err := other.MailboxState(ctx, "INBOX"); err != nil {
			t.Fatalf("MailboxState() error = %v", err)
		}

		s := connectedSession(t, ctx, srv.Addr(), quirks)

		selects := srv.CountCommand("SELECT")
		got := keywordsByFolder(t, ctx, s)
		if !got["INBOX"] || !got["Work"] || got["Shared"] {
			t.Errorf("keywords = %v, want INBOX and Work true, Shared false", got)
		}
		if n := srv.CountCommand("SELECT") - selects; n != 1 {
			t.Errorf("first list sent %d SELECTs, want 1 (Work; INBOX was known)", n)
		}

		selects = srv.CountCommand("SELECT")
		keywordsByFolder(t, ctx, s)
		if n := srv.CountCommand("SELECT") - selects; n != 0 {
			t.Errorf("second list sent %d SELECTs, want none", n)
		}
	})

	t.Run("no keywords", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders(folders))
		defer srv.Close()
		srv.SetPermanentFlags([]string{`\Seen`, `\Answered`, `\Flagged`, `\Deleted`, `\Draft`})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s := connectedSession(t, ctx, srv.Addr(), nil)

		got := keywordsByFolder(t, ctx, s)
		if got["INBOX"] || got["Work"] || got["Shared"] {
			t.Errorf("keywords = %v, want all false", got)
		}
	})
}
