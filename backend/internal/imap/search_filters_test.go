package imap

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// filterTestMessages covers every filter: each message differs from the
// others in what it is, so every filter matches a different set.
func filterTestMessages() []fakeMessage {
	day := func(d int) time.Time { return time.Date(2026, time.November, d, 10, 0, 0, 0, time.UTC) }
	return []fakeMessage{
		{UID: 1, Flags: []string{`\Seen`}, From: []string{"Alice <alice@example.com>"}, To: []string{"bob@example.com"},
			Subject: "weekly report", Date: day(20), Body: "short", ContentType: "text/plain"},
		{UID: 2, Flags: []string{`\Flagged`}, From: []string{"carol@example.org"}, To: []string{"dave@example.org"},
			Subject: "report with figures", Date: day(25), Body: "big", Size: 6 << 20, ContentType: "multipart/mixed; boundary=x"},
		{UID: 3, Flags: []string{"$HasAttachment"}, From: []string{"Alice <alice@example.com>"}, To: []string{"bob@example.com"},
			Subject: "photos", Date: day(27), Body: "inline", ContentType: "multipart/related; boundary=y"},
		{UID: 4, Flags: []string{`\Seen`, `\Flagged`}, From: []string{"bob@example.com"}, To: []string{"alice@example.com"},
			Subject: "contract", Date: day(28), Body: "signed", ContentType: "multipart/mixed; boundary=z"},
	}
}

func filterTestServer(t *testing.T, opts ...fakeServerOption) *fakeIMAPServer {
	t.Helper()
	msgs := filterTestMessages()
	opts = append([]fakeServerOption{withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: uint32(len(msgs)), Messages: msgs,
	}})}, opts...)
	srv := newFakeIMAPServer(t, opts...)
	t.Cleanup(srv.Close)
	return srv
}

// uidSearchLines returns the UID SEARCH command lines srv received.
func uidSearchLines(srv *fakeIMAPServer) []string {
	var out []string
	for _, l := range srv.Lines() {
		if strings.Contains(l, "UID SEARCH") {
			out = append(out, l)
		}
	}
	return out
}

func resultUIDs(results []SearchResult) []uint32 {
	out := make([]uint32, len(results))
	for i, r := range results {
		out[i] = r.Message.UID
	}
	return out
}

func novDay(d int) time.Time { return time.Date(2026, time.November, d, 0, 0, 0, 0, time.UTC) }

// TestSearch_Filters: each filter alone and in combination sends the
// criteria it stands for, ANDed with the words when there are any, and
// matches what it should.
func TestSearch_Filters(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		keyword string
		filters SearchFilters
		// attachmentKeyword makes the folder list $HasAttachment.
		attachmentKeyword bool
		wantWire          []string
		notWire           []string
		wantUIDs          []uint32
	}{
		{name: "unread", filters: SearchFilters{Unread: true}, wantWire: []string{"UNSEEN"}, wantUIDs: []uint32{3, 2}},
		{name: "flagged", filters: SearchFilters{Flagged: true}, wantWire: []string{"FLAGGED"}, wantUIDs: []uint32{4, 2}},
		{
			name: "attachments, keyword not listed", filters: SearchFilters{Attachments: true},
			wantWire: []string{`HEADER "Content-Type" "multipart/mixed"`}, notWire: []string{"KEYWORD", "OR"},
			wantUIDs: []uint32{4, 2},
		},
		{
			name: "attachments, keyword listed", filters: SearchFilters{Attachments: true}, attachmentKeyword: true,
			wantWire: []string{`OR (HEADER "Content-Type" "multipart/mixed") (KEYWORD $HasAttachment)`},
			wantUIDs: []uint32{4, 3, 2},
		},
		{name: "from", filters: SearchFilters{From: "alice"}, wantWire: []string{`FROM "alice"`}, wantUIDs: []uint32{3, 1}},
		{name: "to or cc", filters: SearchFilters{To: "bob"}, wantWire: []string{`OR (TO "bob") (CC "bob")`}, wantUIDs: []uint32{3, 1}},
		{name: "since", filters: SearchFilters{Since: novDay(25)}, wantWire: []string{`SINCE "25-Nov-2026"`}, wantUIDs: []uint32{4, 3, 2}},
		{
			// The until day itself is included: BEFORE the day after.
			name: "until is inclusive", filters: SearchFilters{Until: novDay(27)},
			wantWire: []string{`BEFORE "28-Nov-2026"`}, wantUIDs: []uint32{3, 2, 1},
		},
		{
			name: "until at a month's end", filters: SearchFilters{Until: time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC)},
			wantWire: []string{`BEFORE "1-Dec-2026"`}, wantUIDs: []uint32{4, 3, 2, 1},
		},
		{
			name: "until keeps its calendar day in any zone", filters: SearchFilters{Until: time.Date(2026, time.November, 27, 23, 30, 0, 0, time.FixedZone("east", 14*3600))},
			wantWire: []string{`BEFORE "28-Nov-2026"`}, wantUIDs: []uint32{3, 2, 1},
		},
		{
			name: "one day", filters: SearchFilters{Since: novDay(27), Until: novDay(27)},
			wantWire: []string{`ON "27-Nov-2026"`}, wantUIDs: []uint32{3},
		},
		{name: "larger", filters: SearchFilters{LargerBytes: 5 << 20}, wantWire: []string{"LARGER 5242880"}, wantUIDs: []uint32{2}},
		{
			name: "unread and from", filters: SearchFilters{Unread: true, From: "alice"},
			wantWire: []string{"UNSEEN", `FROM "alice"`}, wantUIDs: []uint32{3},
		},
		{
			name: "flagged and a date range", filters: SearchFilters{Flagged: true, Since: novDay(21), Until: novDay(27)},
			wantWire: []string{"FLAGGED", `SINCE "21-Nov-2026"`, `BEFORE "28-Nov-2026"`}, wantUIDs: []uint32{2},
		},
		{
			name: "words and a filter", keyword: "report", filters: SearchFilters{Unread: true},
			wantWire: []string{`SUBJECT "report"`, "UNSEEN"}, wantUIDs: []uint32{2},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := filterTestServer(t)
			if tt.attachmentKeyword {
				srv.SetPermanentFlags([]string{`\Seen`, `\Flagged`, "$HasAttachment"})
			}
			s, ctx := connectFake(t, srv)

			got, skipped, err := s.Search(ctx, "INBOX", SearchQuery{Keyword: tt.keyword, Filters: tt.filters, Scope: SearchScopeFolder})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if len(skipped) != 0 {
				t.Errorf("skipped = %v, want none", skipped)
			}
			assertUint32SlicesEqual(t, resultUIDs(got), tt.wantUIDs)

			lines := uidSearchLines(srv)
			if len(lines) != 1 {
				t.Fatalf("UID SEARCH lines = %q, want one", lines)
			}
			for _, w := range tt.wantWire {
				if !strings.Contains(lines[0], w) {
					t.Errorf("UID SEARCH = %q, want it to contain %q", lines[0], w)
				}
			}
			for _, n := range tt.notWire {
				if strings.Contains(lines[0], n) {
					t.Errorf("UID SEARCH = %q, want no %q", lines[0], n)
				}
			}
		})
	}
}

// TestSearch_NothingToSearch: no words and no filter is the caller's
// mistake; nothing is sent.
func TestSearch_NothingToSearch(t *testing.T) {
	t.Parallel()
	srv := filterTestServer(t)
	s, ctx := connectFake(t, srv)
	if _, _, err := s.Search(ctx, "INBOX", SearchQuery{Scope: SearchScopeFolder}); err == nil {
		t.Fatal("Search() error = nil, want an error")
	}
	if lines := uidSearchLines(srv); len(lines) != 0 {
		t.Errorf("UID SEARCH lines = %q, want none", lines)
	}
}

// TestSearch_FilterRefused: a server that answers BAD to one filter's
// value (Greenmail's FROM parser) has that filter dropped and reported;
// the others still apply.
func TestSearch_FilterRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		keyword  string
		filters  SearchFilters
		wantUIDs []uint32
		wantSkip []SearchFilter
	}{
		{
			name: "filters only", filters: SearchFilters{Unread: true, From: "Alice Example"},
			wantUIDs: []uint32{3, 2}, wantSkip: []SearchFilter{SearchFilterFrom},
		},
		{
			name: "with words", keyword: "report", filters: SearchFilters{Unread: true, From: "Alice Example"},
			wantUIDs: []uint32{2}, wantSkip: []SearchFilter{SearchFilterFrom},
		},
		{
			// The words' own FROM branch is refused too: they fall back to
			// one field at a time, each with the filters that remain.
			name: "with words the server also refuses", keyword: "with figures", filters: SearchFilters{Flagged: true, From: "Alice Example"},
			wantUIDs: []uint32{2}, wantSkip: []SearchFilter{SearchFilterFrom},
		},
		{
			// Only the words are refused: no filter is dropped.
			name: "words refused, filters fine", keyword: "with figures", filters: SearchFilters{Flagged: true},
			wantUIDs: []uint32{2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := filterTestServer(t, withGreenmailFromSearchQuirk())
			s, ctx := connectFake(t, srv)

			got, skipped, err := s.Search(ctx, "INBOX", SearchQuery{Keyword: tt.keyword, Filters: tt.filters, Scope: SearchScopeFolder})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUint32SlicesEqual(t, resultUIDs(got), tt.wantUIDs)
			if !slices.Equal(skipped, tt.wantSkip) {
				t.Errorf("skipped = %v, want %v", skipped, tt.wantSkip)
			}
		})
	}
}

// TestSearch_EveryFilterRefused: with no words and every filter refused
// there is nothing left to search by, which is an error rather than the
// whole folder.
func TestSearch_EveryFilterRefused(t *testing.T) {
	t.Parallel()
	srv := filterTestServer(t, withGreenmailFromSearchQuirk())
	s, ctx := connectFake(t, srv)
	_, _, err := s.Search(ctx, "INBOX", SearchQuery{Filters: SearchFilters{From: "Alice Example"}, Scope: SearchScopeFolder})
	var unavailable *ErrUnavailable
	if !errors.As(err, &unavailable) {
		t.Fatalf("Search() error = %v, want ErrUnavailable", err)
	}
}

// TestSearch_AllFolders_FiltersPage: filters apply in every folder, and
// paging with the folder:uid cursor visits each match once, in order.
func TestSearch_AllFolders_FiltersPage(t *testing.T) {
	t.Parallel()
	mk := func(name string) fakeFolder {
		var msgs []fakeMessage
		for uid := uint32(1); uid <= 4; uid++ {
			m := fakeMessage{UID: uid, Subject: name, Body: "x"}
			if uid%2 == 0 {
				m.Flags = []string{`\Flagged`}
			}
			msgs = append(msgs, m)
		}
		return fakeFolder{Name: name, Delimiter: "/", UIDValidity: 1, Exists: 4, Messages: msgs}
	}
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{mk("Work"), mk("INBOX"), mk("Archive")}))
	t.Cleanup(srv.Close)
	s, ctx := connectFake(t, srv)

	want := []string{"INBOX:4", "INBOX:2", "Archive:4", "Archive:2", "Work:4", "Work:2"}
	var all []string
	var after *SearchCursor
	for page := 0; page < 10; page++ {
		got, skipped, err := s.Search(ctx, "", SearchQuery{Filters: SearchFilters{Flagged: true}, Scope: SearchScopeAllFolders, Window: FetchWindow{Limit: 4}, After: after})
		if err != nil {
			t.Fatalf("page %d: Search() error = %v", page, err)
		}
		if len(skipped) != 0 {
			t.Fatalf("page %d: skipped = %v, want none", page, skipped)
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
}

// TestSearch_AllFolders_RefusedFilterAskedOnce: a filter refused in the
// first folder is reported once and left out of the later folders.
func TestSearch_AllFolders_RefusedFilterAskedOnce(t *testing.T) {
	t.Parallel()
	msgs := filterTestMessages()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: uint32(len(msgs)), Messages: msgs},
		{Name: "Archive", Delimiter: "/", UIDValidity: 1, Exists: uint32(len(msgs)), Messages: msgs},
	}), withGreenmailFromSearchQuirk())
	t.Cleanup(srv.Close)
	s, ctx := connectFake(t, srv)

	got, skipped, err := s.Search(ctx, "", SearchQuery{Filters: SearchFilters{Unread: true, From: "Alice Example"}, Scope: SearchScopeAllFolders})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if want := []string{"INBOX:3", "INBOX:2", "Archive:3", "Archive:2"}; !slices.Equal(searchPositions(got), want) {
		t.Fatalf("Search() = %v, want %v", searchPositions(got), want)
	}
	if want := []SearchFilter{SearchFilterFrom}; !slices.Equal(skipped, want) {
		t.Errorf("skipped = %v, want %v", skipped, want)
	}
	// INBOX: the refused query, two probes, the narrowed query; Archive: one.
	if lines := uidSearchLines(srv); len(lines) != 5 {
		t.Errorf("UID SEARCH lines = %d (%q), want 5", len(lines), lines)
	}
}
