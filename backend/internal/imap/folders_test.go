package imap

import (
	"context"
	"testing"
	"time"
)

// TestListFolders_Mapping is a table-driven test for Session.ListFolders
// against the fake IMAP server harness (fake_server_test.go's withFolders
// option), per tasks.md T009.
//
// NOTE (2026-07-24): ListFolders is not implemented yet — it lands in T014
// (backend/internal/imap/folders.go). Per tasks.md's TDD instruction ("Write
// these first; they should fail until the corresponding implementation task
// lands"), this file is written now against the contract
// (contracts/engine.go.md: `ListFolders(ctx context.Context) ([]Folder,
// error)`) even though `(*Session).ListFolders` does not exist yet. Because
// Go compiles a package as a whole, this causes the entire internal/imap
// package to fail to build/vet/test (not just this file) until T014 lands —
// that is expected and is the intended "red" state of this test.
func TestListFolders_Mapping(t *testing.T) {
	tests := []struct {
		name    string
		folders []fakeFolder
		want    []Folder
	}{
		{
			name: "multiple folders with varying name/delimiter/attributes/counts",
			folders: []fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 100,
					Exists:      42,
					Unseen:      7,
				},
				{
					Name:        "Sent",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`, `\Sent`},
					UIDValidity: 200,
					Exists:      10,
					Unseen:      0,
				},
				{
					Name:        "Archive.2024",
					Delimiter:   ".",
					Attributes:  []string{`\HasChildren`},
					UIDValidity: 300,
					Exists:      1234,
					Unseen:      3,
				},
			},
			want: []Folder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 100, Exists: 42, Unseen: 7},
				{Name: "Sent", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Sent`}, UIDValidity: 200, Exists: 10, Unseen: 0},
				{Name: "Archive.2024", Delimiter: ".", Attributes: []string{`\HasChildren`}, UIDValidity: 300, Exists: 1234, Unseen: 3},
			},
		},
		{
			name: "empty mailbox reports zero EXISTS/UNSEEN",
			folders: []fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      0,
					Unseen:      0,
				},
			},
			want: []Folder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 0, Unseen: 0},
			},
		},
		{
			name: "Noselect folder is still listed with its attribute present",
			folders: []fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      5,
					Unseen:      1,
				},
				{
					// A \Noselect folder is a pure hierarchy node (e.g. an
					// IMAP server exposing "[Gmail]" as unselectable). LIST
					// itself does not require select-ability, so this must
					// still appear in the returned slice with \Noselect
					// present in Attributes; ListFolders must not error out
					// or omit it just because STATUS/SELECT would fail
					// against it.
					Name:        "[Gmail]",
					Delimiter:   "/",
					Attributes:  []string{`\Noselect`, `\HasChildren`},
					UIDValidity: 0,
					Exists:      0,
					Unseen:      0,
				},
			},
			want: []Folder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 5, Unseen: 1},
				{Name: "[Gmail]", Delimiter: "/", Attributes: []string{`\Noselect`, `\HasChildren`}, UIDValidity: 0, Exists: 0, Unseen: 0},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(tt.folders))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			got, err := s.ListFolders(ctx)
			if err != nil {
				t.Fatalf("ListFolders() error = %v, want nil", err)
			}

			assertFoldersEqual(t, got, tt.want)
		})
	}
}

// TestListFolders_LiveRoundTripEveryCall proves ListFolders performs a live
// IMAP round trip on every call rather than caching results across calls
// (contracts/engine.go.md: "ListFolders and ListMessages MUST issue a live
// IMAP round-trip every call; this package MUST NOT cache results across
// calls in a way that could serve stale data as current").
//
// It does this by reconfiguring the fake server's folder topology between
// two ListFolders calls on the same Session and asserting the second call
// observes the change.
func TestListFolders_LiveRoundTripEveryCall(t *testing.T) {
	initial := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 1, Unseen: 0},
	}
	srv := newFakeIMAPServer(t, withFolders(initial))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	first, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() [1] error = %v, want nil", err)
	}
	if len(first) != 1 || first[0].Exists != 1 {
		t.Fatalf("ListFolders() [1] = %+v, want single INBOX with Exists=1", first)
	}

	// Reconfigure the server's folder state directly (simulating an
	// external change on the IMAP server between calls) and confirm the
	// second call reflects it rather than returning a cached copy of the
	// first call's result.
	srv.mu.Lock()
	srv.folders = []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 99, Unseen: 5},
	}
	srv.mu.Unlock()

	second, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() [2] error = %v, want nil", err)
	}
	if len(second) != 1 || second[0].Exists != 99 || second[0].Unseen != 5 {
		t.Fatalf("ListFolders() [2] = %+v, want single INBOX with Exists=99 Unseen=5 (fresh round trip, not cached)", second)
	}
}

// assertFoldersEqual compares got against want by Name (order-independent
// on Name lookup, but the underlying LIST handler emits folders in
// configured order so we assert order too, since ListFolders' contract
// doesn't promise reordering).
func assertFoldersEqual(t *testing.T, got, want []Folder) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ListFolders() returned %d folders, want %d\n got:  %+v\n want: %+v", len(got), len(want), got, want)
	}

	for i := range want {
		g, w := got[i], want[i]
		if g.Name != w.Name {
			t.Errorf("folder[%d].Name = %q, want %q", i, g.Name, w.Name)
		}
		if g.Delimiter != w.Delimiter {
			t.Errorf("folder[%d].Delimiter = %q, want %q", i, g.Delimiter, w.Delimiter)
		}
		if !stringSlicesEqual(g.Attributes, w.Attributes) {
			t.Errorf("folder[%d].Attributes = %v, want %v", i, g.Attributes, w.Attributes)
		}
		if g.UIDValidity != w.UIDValidity {
			t.Errorf("folder[%d].UIDValidity = %d, want %d", i, g.UIDValidity, w.UIDValidity)
		}
		if g.Exists != w.Exists {
			t.Errorf("folder[%d].Exists = %d, want %d", i, g.Exists, w.Exists)
		}
		if g.Unseen != w.Unseen {
			t.Errorf("folder[%d].Unseen = %d, want %d", i, g.Unseen, w.Unseen)
		}
	}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
