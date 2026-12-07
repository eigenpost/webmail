package imap

import (
	"strings"
	"testing"
)

// unstarLines returns the command lines that remove \Flagged.
func unstarLines(srv *fakeIMAPServer) []string {
	var out []string
	for _, l := range srv.Lines() {
		if strings.Contains(l, "-FLAGS") && strings.Contains(l, `\Flagged`) {
			out = append(out, l)
		}
	}
	return out
}

func TestDeleteDraft_UnstarsStarredDraftFirst(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(), draftsFolder(
		fakeMessage{UID: 7, Flags: []string{`\Draft`, `\Seen`, `\Flagged`}, Body: "Subject: s\r\n\r\nx\r\n"},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if err := s.DeleteDraft(ctx, 7); err != nil {
		t.Fatalf("DeleteDraft() error = %v", err)
	}
	if len(unstarLines(srv)) != 1 {
		t.Fatalf("command lines %v, want one removing \\Flagged before the delete (Gmail keeps starred drafts)", srv.Lines())
	}
	if n := len(srv.MessagesIn("Drafts")); n != 0 {
		t.Fatalf("Drafts holds %d messages, want 0", n)
	}
}

func TestReplaceDraft_UnstarsOnlyStarredDrafts(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		flags   []string
		unstars int
	}{
		{"starred", []string{`\Draft`, `\Seen`, `\Flagged`}, 1},
		{"not starred", []string{`\Draft`, `\Seen`}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(), draftsFolder(
				fakeMessage{UID: 7, Flags: tt.flags, Body: "Subject: s\r\n\r\nx\r\n"},
			)}))
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			_, _, removed, err := s.ReplaceDraft(ctx, 7, rawTestMessage("new@x", "new"), "new@x")
			if err != nil || !removed {
				t.Fatalf("ReplaceDraft() = removed %v, err %v", removed, err)
			}
			if got := len(unstarLines(srv)); got != tt.unstars {
				t.Fatalf("unstar commands = %d, want %d", got, tt.unstars)
			}
		})
	}
}
