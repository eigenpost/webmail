package imap

import (
	"context"
	"errors"
	"testing"
	"time"
)

// actionFolders: INBOX (UIDVALIDITY 8) holds UIDs 1 and 2, Archive (3)
// holds UID 4, Trash (5) holds UID 6. Clients that read INBOX under 7 are
// stale.
func actionFolders() []fakeFolder {
	return []fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 8, RealFetch: true, Messages: []fakeMessage{
			{UID: 1, Subject: "one", Body: "Subject: one\r\n\r\nfirst\r\n"},
			{UID: 2, Subject: "two", Body: "Subject: two\r\n\r\nsecond\r\n"},
		}},
		{Name: "Archive", Delimiter: "/", UIDValidity: 3, RealFetch: true, Messages: []fakeMessage{
			{UID: 4, Subject: "four", Body: "Subject: four\r\n\r\nfourth\r\n"},
		}},
		{Name: "Trash", Delimiter: "/", UIDValidity: 5, RealFetch: true, Messages: []fakeMessage{
			{UID: 6, Subject: "six", Body: "Subject: six\r\n\r\nsixth\r\n"},
		}},
	}
}

// mutatingVerbs are every command that changes a mailbox's messages.
var mutatingVerbs = []string{
	"STORE", "UID STORE", "MOVE", "UID MOVE", "COPY", "UID COPY", "EXPUNGE", "UID EXPUNGE",
}

// assertNoMutation fails if srv received any command in mutatingVerbs.
func assertNoMutation(t *testing.T, srv *fakeIMAPServer) {
	t.Helper()
	for _, verb := range mutatingVerbs {
		if n := srv.CountCommand(verb); n != 0 {
			t.Errorf("%s sent %d time(s), want 0; commands = %v", verb, n, srv.Commands())
		}
	}
}

func assertUIDValidityChanged(t *testing.T, err error, folder string, want, got uint32) {
	t.Helper()
	var changed *ErrUIDValidityChanged
	if !errors.As(err, &changed) {
		t.Fatalf("error = %v, want *ErrUIDValidityChanged", err)
	}
	if changed.Folder != folder || changed.Want != want || changed.Got != got {
		t.Errorf("ErrUIDValidityChanged = %+v, want {Folder: %s, Want: %d, Got: %d}", *changed, folder, want, got)
	}
}

// TestActions_StaleUIDValiditySendsNothing: every action carrying a
// uidValidity that differs from the folder's fails with
// ErrUIDValidityChanged before any STORE/MOVE/COPY/EXPUNGE.
func TestActions_StaleUIDValiditySendsNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		folder string
		want   uint32
		got    uint32
		run    func(ctx context.Context, s *Session) error
	}{
		{"set flags", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			return s.SetFlags(ctx, "INBOX", 1, 7, []string{`\Seen`}, []string{`\Flagged`})
		}},
		{"move", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			_, err := s.Move(ctx, "INBOX", 1, 7, "Archive")
			return err
		}},
		{"copy", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			_, err := s.Copy(ctx, "INBOX", 1, 7, "Archive")
			return err
		}},
		{"permanent delete checks Trash's", "Trash", 8, 5, func(ctx context.Context, s *Session) error {
			// 8 is INBOX's: Trash is the folder being checked.
			return s.PermanentDelete(ctx, 6, 8)
		}},
		{"bulk set flags", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			return firstBulkErr(s.BulkSetFlags(ctx, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 7}, {Folder: "INBOX", UID: 2, UIDValidity: 7}}, []string{`\Seen`}, nil))
		}},
		{"bulk move", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			return firstBulkErr(s.BulkMove(ctx, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 7}}, "Archive"))
		}},
		{"bulk delete", "INBOX", 7, 8, func(ctx context.Context, s *Session) error {
			return firstBulkErr(s.BulkDelete(ctx, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 7}}))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv, s := connectFakeSession(t, ctx, withFolders(actionFolders()))

			assertUIDValidityChanged(t, tt.run(ctx, s), tt.folder, tt.want, tt.got)
			assertNoMutation(t, srv)
		})
	}
}

// firstBulkErr returns the first target's error, after checking every
// target failed the same way.
func firstBulkErr(results []BulkResult) error {
	for _, r := range results[1:] {
		if (r.Err == nil) != (results[0].Err == nil) {
			return errors.New("bulk targets of one folder had different outcomes")
		}
	}
	return results[0].Err
}

// TestActions_MatchingUIDValidityProceeds: the folder's own value, or none
// at all, behaves as before.
func TestActions_MatchingUIDValidityProceeds(t *testing.T) {
	t.Parallel()
	for _, uidValidity := range []uint32{8, 0} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		srv, s := connectFakeSession(t, ctx, withFolders(actionFolders()))

		if err := s.SetFlags(ctx, "INBOX", 1, uidValidity, []string{`\Flagged`}, nil); err != nil {
			t.Fatalf("SetFlags(uidValidity %d) error = %v, want nil", uidValidity, err)
		}
		if n := srv.CountCommand("UID STORE"); n != 1 {
			t.Errorf("uidValidity %d: UID STORE sent %d time(s), want 1", uidValidity, n)
		}
		cancel()
	}
}

// TestActions_StaleSelectionIsRechecked: a session that already has the
// folder selected must not trust the UIDVALIDITY it recorded then; the
// folder may have been deleted and recreated since. An action carrying
// uidValidity reselects first.
func TestActions_StaleSelectionIsRechecked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(actionFolders()))

	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v", err)
	}
	// Recreated elsewhere: a new UIDVALIDITY this session hasn't seen.
	if !srv.SetUIDValidity("INBOX", 9) {
		t.Fatal("SetUIDValidity(INBOX) = false")
	}

	err := s.SetFlags(ctx, "INBOX", 1, 8, []string{`\Seen`}, nil)
	assertUIDValidityChanged(t, err, "INBOX", 8, 9)
	assertNoMutation(t, srv)

	// Without a uidValidity the existing selection is reused as before.
	selects := srv.CountCommand("SELECT")
	if err := s.SetFlags(ctx, "INBOX", 1, 0, []string{`\Seen`}, nil); err != nil {
		t.Fatalf("SetFlags(no uidValidity) error = %v", err)
	}
	if n := srv.CountCommand("SELECT"); n != selects {
		t.Errorf("SELECTs after an unchecked action = %d, want %d (no reselect)", n, selects)
	}
}

// TestBulk_StaleGroupFailsAlone: a stale folder group fails all its targets
// and sends nothing for them; other groups proceed.
func TestBulk_StaleGroupFailsAlone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(actionFolders()))

	results := s.BulkSetFlags(ctx, []BulkTarget{
		{Folder: "INBOX", UID: 1, UIDValidity: 8},
		{Folder: "Archive", UID: 4, UIDValidity: 2}, // stale: Archive is 3
		{Folder: "INBOX", UID: 2},
	}, []string{`\Flagged`}, nil)

	if results[0].Err != nil || results[2].Err != nil {
		t.Errorf("INBOX results = %v, %v; want nil, nil", results[0].Err, results[2].Err)
	}
	assertUIDValidityChanged(t, results[1].Err, "Archive", 2, 3)
	if n := srv.CountCommand("UID STORE"); n != 1 {
		t.Errorf("UID STORE sent %d time(s), want 1 (INBOX only)", n)
	}
	for _, m := range srv.MessagesIn("Archive") {
		if containsFold(m.Flags, `\Flagged`) {
			t.Errorf("Archive uid %d flags = %v, want no \\Flagged", m.UID, m.Flags)
		}
	}
}

// TestMoveCopy_ReturnDestUIDValidity: Move, Copy and BulkMove report the
// destination's UIDVALIDITY from COPYUID next to the new UID.
func TestMoveCopy_ReturnDestUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders(actionFolders()))

	dest, err := s.Copy(ctx, "INBOX", 1, 8, "Archive")
	if err != nil {
		t.Fatalf("Copy() error = %v", err)
	}
	if !dest.Known || dest.UIDValidity != 3 {
		t.Errorf("Copy() = %+v, want Known with UIDValidity 3", dest)
	}

	dest, err = s.Move(ctx, "INBOX", 1, 8, "Trash")
	if err != nil {
		t.Fatalf("Move() error = %v", err)
	}
	if !dest.Known || dest.UIDValidity != 5 {
		t.Errorf("Move() = %+v, want Known with UIDValidity 5", dest)
	}

	results := s.BulkMove(ctx, []BulkTarget{{Folder: "INBOX", UID: 2, UIDValidity: 8}}, "Archive")
	if r := results[0]; r.Err != nil || !r.NewUIDKnown || r.NewUIDValidity != 3 {
		t.Errorf("BulkMove() = %+v, want no error, NewUIDKnown, NewUIDValidity 3", r)
	}
}

// TestSearch_ResultsCarryUIDValidity: each result carries its folder's
// UIDVALIDITY, in both scopes.
func TestSearch_ResultsCarryUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	folders := actionFolders()
	folders[0].Messages[0].Subject = "match"
	folders[1].Messages[0].Subject = "match"
	_, s := connectFakeSession(t, ctx, withFolders(folders))

	want := map[string]uint32{"INBOX": 8, "Archive": 3}

	all, _, err := s.Search(ctx, "", SearchQuery{Keyword: "match", Scope: SearchScopeAllFolders})
	if err != nil {
		t.Fatalf("Search(all folders) error = %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("Search(all folders) = %d results, want 2", len(all))
	}
	for _, r := range all {
		if r.UIDValidity != want[r.Folder] {
			t.Errorf("all folders: %s result uidValidity = %d, want %d", r.Folder, r.UIDValidity, want[r.Folder])
		}
	}

	// The second search finds Archive already selected: the recorded value
	// must still be reported.
	for i := 0; i < 2; i++ {
		one, _, err := s.Search(ctx, "Archive", SearchQuery{Keyword: "match", Scope: SearchScopeFolder})
		if err != nil {
			t.Fatalf("Search(Archive) #%d error = %v", i+1, err)
		}
		if len(one) != 1 || one[0].UIDValidity != 3 {
			t.Errorf("Search(Archive) #%d = %+v, want one result with uidValidity 3", i+1, one)
		}
	}
}
