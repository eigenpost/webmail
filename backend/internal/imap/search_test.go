package imap

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSearch_FolderScope is a table-driven test for Session.Search against
// the fake IMAP server harness (fake_server_test.go's SEARCH/UID SEARCH
// support). Covers subject/sender/body matching and the
// empty-results case, all scoped to a single folder (SearchScopeFolder).
func TestSearch_FolderScope(t *testing.T) {
	t.Parallel()
	messages := []fakeMessage{
		{UID: 3, From: []string{"Carol <carol@example.com>"}, To: []string{"Bob <bob@example.com>"}, Subject: "Quarterly invoice", Body: "please find attached"},
		{UID: 2, From: []string{"Alice <alice@example.com>"}, To: []string{"Bob <bob@example.com>"}, Subject: "Lunch plans", Body: "let's grab tacos tomorrow"},
		{UID: 1, From: []string{"Dana <dana@example.com>"}, To: []string{"Bob <bob@example.com>"}, Subject: "Re: status", Body: "the invoice is in the mail"},
	}

	tests := []struct {
		name     string
		keyword  string
		wantUIDs []uint32
	}{
		{
			name:     "subject match",
			keyword:  "invoice",
			wantUIDs: []uint32{3, 1}, // UID 3's subject, UID 1's body -- both match "invoice"
		},
		{
			name:     "sender match",
			keyword:  "alice",
			wantUIDs: []uint32{2},
		},
		{
			name:     "body match",
			keyword:  "tacos",
			wantUIDs: []uint32{2},
		},
		{
			name:     "case-insensitive match",
			keyword:  "INVOICE",
			wantUIDs: []uint32{3, 1},
		},
		{
			name:     "no matches returns empty, not an error",
			keyword:  "nonexistent-keyword-xyz",
			wantUIDs: []uint32{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      uint32(len(messages)),
					Messages:    messages,
				},
			}))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			got, _, err := s.Search(ctx, "INBOX", SearchQuery{Keyword: tt.keyword, Scope: SearchScopeFolder})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
			if got == nil {
				t.Fatalf("Search() returned nil slice, want non-nil (possibly empty) slice")
			}

			gotUIDs := make([]uint32, len(got))
			for i, r := range got {
				gotUIDs[i] = r.Message.UID
				if r.Folder != "INBOX" {
					t.Errorf("result[%d].Folder = %q, want %q", i, r.Folder, "INBOX")
				}
			}

			assertUint32SlicesEqual(t, gotUIDs, tt.wantUIDs)
		})
	}
}

// TestSearch_AllFoldersScope confirms SearchScopeAllFolders enumerates every
// selectable folder from ListFolders (tagging each result with the folder it
// was found in) and skips \Noselect folders entirely.
func TestSearch_AllFoldersScope(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "project update", Body: "see attached"},
			},
		},
		{
			Name:        "Archive",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 5, Subject: "old project notes", Body: "archived"},
			},
		},
		{
			// \Noselect folders must never be searched -- this message would
			// match the keyword if it were, proving the skip actually
			// happened rather than the folder simply having no matches.
			Name:        "NoSelectFolder",
			Delimiter:   "/",
			Attributes:  []string{`\Noselect`, `\HasChildren`},
			UIDValidity: 1,
			Exists:      0,
			Messages: []fakeMessage{
				{UID: 9, Subject: "project decoy", Body: "should never be returned"},
			},
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, _, err := s.Search(ctx, "", SearchQuery{Keyword: "project", Scope: SearchScopeAllFolders})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}

	if len(got) != 2 {
		t.Fatalf("Search() returned %d results, want 2\n got: %+v", len(got), got)
	}

	byFolder := make(map[string]uint32, len(got))
	for _, r := range got {
		byFolder[r.Folder] = r.Message.UID
	}
	if byFolder["INBOX"] != 1 {
		t.Errorf("INBOX result UID = %d, want 1 (byFolder=%+v)", byFolder["INBOX"], byFolder)
	}
	if byFolder["Archive"] != 5 {
		t.Errorf("Archive result UID = %d, want 5 (byFolder=%+v)", byFolder["Archive"], byFolder)
	}
	if _, ok := byFolder["NoSelectFolder"]; ok {
		t.Errorf("Search() included a result from a \\Noselect folder, want it skipped entirely: %+v", got)
	}
}

// TestSearch_WindowAppliedBeforeFetch confirms q.Window's cursor/limit is
// applied to the cheap UID-search result before the expensive envelope
// FETCH: FETCH must only be issued for the windowed subset
// of matches, not the full match set, even though every message here
// matches the search keyword.
func TestSearch_WindowAppliedBeforeFetch(t *testing.T) {
	t.Parallel()
	var messages []fakeMessage
	for uid := uint32(10); uid >= 1; uid-- {
		messages = append(messages, fakeMessage{
			UID:     uid,
			Subject: "shared-keyword",
			Body:    "shared-keyword body",
		})
	}

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      uint32(len(messages)),
			Messages:    messages,
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, _, err := s.Search(ctx, "INBOX", SearchQuery{
		Keyword: "shared-keyword",
		Scope:   SearchScopeFolder,
		Window:  FetchWindow{Limit: 2},
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}

	wantUIDs := []uint32{10, 9} // newest first, limited to 2 of the 10 matches
	gotUIDs := make([]uint32, len(got))
	for i, r := range got {
		gotUIDs[i] = r.Message.UID
	}
	assertUint32SlicesEqual(t, gotUIDs, wantUIDs)

	// Each result is fetched twice: summary, then its preview part.
	fetched := distinctUIDs(srv.FetchedUIDs())
	if len(fetched) != 2 {
		t.Fatalf("server FETCHed %d messages (%v), want exactly 2 -- FETCH must only be issued for the windowed subset, not all 10 matches", len(fetched), fetched)
	}
	assertUint32SlicesEqual(t, fetched, wantUIDs)
}

// TestSearch_WindowBeforeCursor confirms the Before UID cursor excludes
// matches at or above it, mirroring ListMessages' own Before semantics.
func TestSearch_WindowBeforeCursor(t *testing.T) {
	t.Parallel()
	var messages []fakeMessage
	for uid := uint32(5); uid >= 1; uid-- {
		messages = append(messages, fakeMessage{UID: uid, Subject: "shared", Body: "shared body"})
	}

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      uint32(len(messages)),
			Messages:    messages,
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, _, err := s.Search(ctx, "INBOX", SearchQuery{
		Keyword: "shared",
		Scope:   SearchScopeFolder,
		Window:  FetchWindow{Limit: 2, Before: 4},
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}

	wantUIDs := []uint32{3, 2}
	gotUIDs := make([]uint32, len(got))
	for i, r := range got {
		gotUIDs[i] = r.Message.UID
	}
	assertUint32SlicesEqual(t, gotUIDs, wantUIDs)
}

// assertUint32SlicesEqual compares got against want element-by-element,
// failing with both slices printed on any mismatch (including length).
func assertUint32SlicesEqual(t *testing.T, got, want []uint32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d elements, want %d\n got:  %v\n want: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %d, want %d (got=%v, want=%v)", i, got[i], want[i], got, want)
		}
	}
}

// TestSearch_FallsBackToPerFieldOnBAD: when the server rejects the combined
// OR query with BAD because of one field (Greenmail's FROM parser and any
// keyword containing a space), each field is searched separately and the
// results merged, skipping only the rejected field.
func TestSearch_FallsBackToPerFieldOnBAD(t *testing.T) {
	t.Parallel()
	messages := []fakeMessage{
		{UID: 1, Subject: "invoice march", From: []string{"a@example.com"}, Body: "x"},
		{UID: 2, Subject: "other", From: []string{"b@example.com"}, Body: "see the invoice march totals"},
		{UID: 3, Subject: "unrelated", From: []string{"c@example.com"}, Body: "nothing"},
	}
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 3, Messages: messages,
	}}), withGreenmailFromSearchQuirk())
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	results, _, err := s.Search(ctx, "INBOX", SearchQuery{Keyword: "invoice march", Scope: SearchScopeFolder, Window: FetchWindow{Limit: 10}})
	if err != nil {
		t.Fatalf("Search() error = %v, want results from the subject/body fields", err)
	}
	var got []uint32
	for _, r := range results {
		got = append(got, r.Message.UID)
	}
	if fmt.Sprint(got) != fmt.Sprint([]uint32{2, 1}) {
		t.Fatalf("Search() UIDs = %v, want [2 1]", got)
	}
}

// TestSearch_SingleWordUnaffectedByFallback: keywords the server accepts
// still use the single combined query.
func TestSearch_SingleWordUnaffectedByFallback(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 1,
		Messages: []fakeMessage{{UID: 1, Subject: "invoice", Body: "x"}},
	}}), withGreenmailFromSearchQuirk())
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if _, _, err := s.Search(ctx, "INBOX", SearchQuery{Keyword: "invoice", Scope: SearchScopeFolder, Window: FetchWindow{Limit: 10}}); err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	searches := 0
	for _, c := range srv.Commands() {
		if c == "UID SEARCH" {
			searches++
		}
	}
	if searches != 1 {
		t.Fatalf("issued %d UID SEARCH commands, want 1", searches)
	}
}

// searchTestFolders returns three selectable folders, each holding four
// messages that all match "shared" (UIDs 1-4).
func searchTestFolders() []fakeFolder {
	mk := func(name string) fakeFolder {
		var msgs []fakeMessage
		for uid := uint32(4); uid >= 1; uid-- {
			msgs = append(msgs, fakeMessage{UID: uid, Subject: "shared " + name, Body: "shared body"})
		}
		return fakeFolder{Name: name, Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 4, Messages: msgs}
	}
	// Listed out of order on purpose: the search orders folders itself.
	return []fakeFolder{mk("Work"), mk("INBOX"), mk("Archive")}
}

// searchPositions renders results as "folder:uid" for comparison.
func searchPositions(results []SearchResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = fmt.Sprintf("%s:%d", r.Folder, r.Message.UID)
	}
	return out
}

// TestSearch_AllFolders_LimitAppliesToTotal: with scope=all_folders the
// limit caps the whole result, not each folder. Folders
// are searched INBOX first, then by name; each newest UID first.
func TestSearch_AllFolders_LimitAppliesToTotal(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders(searchTestFolders()))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, _, err := s.Search(ctx, "", SearchQuery{Keyword: "shared", Scope: SearchScopeAllFolders, Window: FetchWindow{Limit: 5}})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	want := []string{"INBOX:4", "INBOX:3", "INBOX:2", "INBOX:1", "Archive:4"}
	if !slices.Equal(searchPositions(got), want) {
		t.Fatalf("Search() = %v, want %v", searchPositions(got), want)
	}
	// Work is never reached once the limit is met.
	if slices.ContainsFunc(srv.Lines(), func(l string) bool { return strings.Contains(l, "SELECT") && strings.Contains(l, "Work") }) {
		t.Errorf("commands = %v, want Work never selected", srv.Lines())
	}
}

// TestSearch_AllFolders_SkipsUnselectableFolder: a listed folder that
// refuses SELECT is skipped; the other folders still return results.
func TestSearch_AllFolders_SkipsUnselectableFolder(t *testing.T) {
	t.Parallel()
	folders := searchTestFolders()
	folders[2].SelectFails = true // Archive
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, _, err := s.Search(ctx, "", SearchQuery{Keyword: "shared", Scope: SearchScopeAllFolders, Window: FetchWindow{Limit: 6}})
	if err != nil {
		t.Fatalf("Search() error = %v, want the unselectable folder skipped", err)
	}
	want := []string{"INBOX:4", "INBOX:3", "INBOX:2", "INBOX:1", "Work:4", "Work:3"}
	if !slices.Equal(searchPositions(got), want) {
		t.Fatalf("Search() = %v, want %v", searchPositions(got), want)
	}
}

// TestSearch_AllFolders_CursorPages: paging with the last result as the
// folder:uid cursor visits every match exactly once, in order, including
// across folder boundaries.
func TestSearch_AllFolders_CursorPages(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders(searchTestFolders()))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	want := []string{
		"INBOX:4", "INBOX:3", "INBOX:2", "INBOX:1",
		"Archive:4", "Archive:3", "Archive:2", "Archive:1",
		"Work:4", "Work:3", "Work:2", "Work:1",
	}
	var all []string
	var after *SearchCursor
	for page := 0; page < 10; page++ {
		got, _, err := s.Search(ctx, "", SearchQuery{Keyword: "shared", Scope: SearchScopeAllFolders, Window: FetchWindow{Limit: 5}, After: after})
		if err != nil {
			t.Fatalf("page %d: Search() error = %v", page, err)
		}
		if len(got) > 5 {
			t.Fatalf("page %d: %d results, want at most 5", page, len(got))
		}
		if len(got) == 0 {
			break
		}
		all = append(all, searchPositions(got)...)
		last := got[len(got)-1]
		after = &SearchCursor{Folder: last.Folder, UID: last.Message.UID}
	}
	if !slices.Equal(all, want) {
		t.Fatalf("paged results = %v, want %v", all, want)
	}

	// A cursor in a folder that no longer exists resumes at the next name.
	got, _, err := s.Search(ctx, "", SearchQuery{Keyword: "shared", Scope: SearchScopeAllFolders, Window: FetchWindow{Limit: 2}, After: &SearchCursor{Folder: "Gone", UID: 7}})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if w := []string{"Work:4", "Work:3"}; !slices.Equal(searchPositions(got), w) {
		t.Fatalf("after a deleted folder = %v, want %v", searchPositions(got), w)
	}
}
