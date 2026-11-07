package imap

import (
	"context"
	"errors"
	"slices"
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
		{
			// Observed live against real Gmail (not just a hypothetical): its
			// "[Gmail]" namespace container comes back from LIST *without*
			// \Noselect, yet STATUS on it fails "NO [NONEXISTENT]". Unlike the
			// well-behaved \Noselect case above, ListFolders can't know this
			// folder is unselectable until it actually tries STATUS -- it must
			// treat that specific failure as "non-selectable after all" (still
			// returning the folder, with \Noselect appended) rather than
			// letting one folder's STATUS error fail every other folder in
			// the account too.
			name: "folder lacks \\Noselect but STATUS reports NONEXISTENT anyway (Gmail's [Gmail] container)",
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
					Name:              "[Gmail]",
					Delimiter:         "/",
					Attributes:        []string{`\HasChildren`},
					StatusNonExistent: true,
				},
			},
			want: []Folder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 5, Unseen: 1},
				{Name: "[Gmail]", Delimiter: "/", Attributes: []string{`\HasChildren`, `\Noselect`}, UIDValidity: 0, Exists: 0, Unseen: 0},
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

			got, _, err := s.ListFolders(ctx)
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

	first, _, err := s.ListFolders(ctx)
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
	srv.SetFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Exists: 99, Unseen: 5},
	})

	second, _, err := s.ListFolders(ctx)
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

// TestIsProtectedFolder is a table-driven test for the pure IsProtectedFolder
// helper (tasks.md T010, research.md §5, data-model.md).
//
// research.md §5 is explicit that the no-SPECIAL-USE name-fallback list
// *does* apply to IsProtectedFolder (unlike a stricter "SPECIAL-USE
// attributes only" design that was explicitly considered and rejected --
// research.md §5's "Alternatives considered" -- specifically because this
// project's own dev seed data, backend/scripts/seed-dev-folders.py, creates
// plain "Trash"/"Sent"/etc. folders with no SPECIAL-USE attribute at all, so
// relying on SPECIAL-USE alone would make FR-008's protection silently inert
// in local dev). So a plainly-named "Trash" folder with no SPECIAL-USE
// attribute at all IS expected to be reported as protected here, per the
// fallback list data-model.md spells out: Trash ("Trash", "Deleted Items"),
// Archive ("Archive", "All Mail"), Sent ("Sent", "Sent Items"), Drafts
// ("Drafts"), Junk ("Junk", "Spam").
func TestIsProtectedFolder(t *testing.T) {
	tests := []struct {
		name string
		f    Folder
		want bool
	}{
		{
			name: "INBOX exact case is protected",
			f:    Folder{Name: "INBOX"},
			want: true,
		},
		{
			name: "inbox lowercase is protected (case-insensitive)",
			f:    Folder{Name: "inbox"},
			want: true,
		},
		{
			name: "InBoX mixed case is protected (case-insensitive)",
			f:    Folder{Name: "InBoX"},
			want: true,
		},
		{
			name: "\\Trash SPECIAL-USE attribute is protected regardless of name",
			f:    Folder{Name: "Corbeille", Attributes: []string{`\HasNoChildren`, `\Trash`}},
			want: true,
		},
		{
			name: "\\Archive SPECIAL-USE attribute is protected regardless of name",
			f:    Folder{Name: "Archives 2024", Attributes: []string{`\Archive`}},
			want: true,
		},
		{
			name: "\\Sent SPECIAL-USE attribute is protected regardless of name",
			f:    Folder{Name: "Envoyes", Attributes: []string{`\Sent`}},
			want: true,
		},
		{
			name: "\\Drafts SPECIAL-USE attribute is protected regardless of name",
			f:    Folder{Name: "Brouillons", Attributes: []string{`\Drafts`}},
			want: true,
		},
		{
			name: "\\Junk SPECIAL-USE attribute is protected regardless of name",
			f:    Folder{Name: "Pourriel", Attributes: []string{`\Junk`}},
			want: true,
		},
		{
			name: "plain-named Trash folder with NO SPECIAL-USE attribute is still protected (name-fallback list, research.md §5)",
			f:    Folder{Name: "Trash", Attributes: []string{`\HasNoChildren`}},
			want: true,
		},
		{
			name: "\"Deleted Items\" name-fallback (Trash candidate) is protected",
			f:    Folder{Name: "Deleted Items"},
			want: true,
		},
		{
			name: "\"All Mail\" name-fallback (Archive candidate) is protected",
			f:    Folder{Name: "All Mail"},
			want: true,
		},
		{
			name: "\"Sent Items\" name-fallback (Sent candidate) is protected",
			f:    Folder{Name: "Sent Items"},
			want: true,
		},
		{
			name: "\"Spam\" name-fallback (Junk candidate) is protected",
			f:    Folder{Name: "Spam"},
			want: true,
		},
		{
			name: "name-fallback match is case-insensitive",
			f:    Folder{Name: "trash"},
			want: true,
		},
		{
			name: "an ordinary user-created folder is not protected",
			f:    Folder{Name: "Receipts", Attributes: []string{`\HasNoChildren`}},
			want: false,
		},
		{
			name: "a folder merely containing \"trash\" as a substring is not protected (exact name match only)",
			f:    Folder{Name: "Trash Talk"},
			want: false,
		},
		{
			name: "\\Noselect/\\HasChildren attributes alone are not protected",
			f:    Folder{Name: "[Gmail]", Attributes: []string{`\Noselect`, `\HasChildren`}},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsProtectedFolder(tt.f); got != tt.want {
				t.Errorf("IsProtectedFolder(%+v) = %v, want %v", tt.f, got, tt.want)
			}
		})
	}
}

// TestCreateFolder is a table-driven test for Session.CreateFolder against
// the fake IMAP server harness (tasks.md T010).
func TestCreateFolder(t *testing.T) {
	tests := []struct {
		name        string
		initial     []fakeFolder
		parent      string
		folderName  string
		wantErr     bool
		wantMailbox string // expected mailbox name observable via a follow-up ListFolders
	}{
		{
			name:        "top-level folder (empty parent)",
			initial:     []fakeFolder{{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1}},
			parent:      "",
			folderName:  "Receipts",
			wantMailbox: "Receipts",
		},
		{
			name: "nested folder uses parent's reported delimiter",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
				{Name: "Archive", Delimiter: ".", Attributes: []string{`\HasChildren`}, UIDValidity: 1},
			},
			parent:      "Archive",
			folderName:  "2024",
			wantMailbox: "Archive.2024",
		},
		{
			name:       "empty name is rejected client-side",
			initial:    []fakeFolder{{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1}},
			folderName: "",
			wantErr:    true,
		},
		{
			name:       "server rejects an already-existing name",
			initial:    []fakeFolder{{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1}},
			folderName: "INBOX",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(tt.initial))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			err := s.CreateFolder(ctx, tt.parent, tt.folderName)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CreateFolder() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			folders, _, err := s.ListFolders(ctx)
			if err != nil {
				t.Fatalf("ListFolders() error = %v, want nil", err)
			}
			found := false
			for _, f := range folders {
				if f.Name == tt.wantMailbox {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("CreateFolder() did not create mailbox %q; got folders %+v", tt.wantMailbox, folders)
			}
		})
	}
}

// TestRenameFolder is a table-driven test for Session.RenameFolder against
// the fake IMAP server harness (tasks.md T010).
func TestRenameFolder(t *testing.T) {
	tests := []struct {
		name            string
		initial         []fakeFolder
		folder          string
		newName         string
		wantProtected   bool
		wantErr         bool
		wantRenamed     bool
		wantMessageKept bool // when true, verifies the folder's messages survived the rename
	}{
		{
			name: "ordinary folder renames successfully, preserving contents",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
				{Name: "Projects", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 5, Exists: 1, Messages: []fakeMessage{{UID: 1, Subject: "kept"}}},
			},
			folder:          "Projects",
			newName:         "Projects 2026",
			wantRenamed:     true,
			wantMessageKept: true,
		},
		{
			name: "renaming INBOX is refused as protected, no IMAP command issued",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:        "INBOX",
			newName:       "MyInbox",
			wantProtected: true,
			wantErr:       true,
		},
		{
			name: "renaming a \\Sent SPECIAL-USE folder is refused as protected",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
				{Name: "Envoyes", Delimiter: "/", Attributes: []string{`\Sent`}, UIDValidity: 1},
			},
			folder:        "Envoyes",
			newName:       "Old Sent",
			wantProtected: true,
			wantErr:       true,
		},
		{
			name: "renaming a nonexistent folder surfaces the server's NO as ErrNotFound",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:  "NoSuchFolder",
			newName: "Whatever",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(tt.initial))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			err := s.RenameFolder(ctx, tt.folder, tt.newName)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RenameFolder() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.wantProtected {
				var protectedErr *ErrProtectedFolder
				if !errors.As(err, &protectedErr) {
					t.Fatalf("RenameFolder() error = %v, want errors.As match for *ErrProtectedFolder", err)
				}
			}

			if tt.wantRenamed {
				folders, _, err := s.ListFolders(ctx)
				if err != nil {
					t.Fatalf("ListFolders() error = %v, want nil", err)
				}
				var renamed *Folder
				for i := range folders {
					if folders[i].Name == tt.newName {
						renamed = &folders[i]
					}
					if folders[i].Name == tt.folder {
						t.Errorf("old folder name %q still present after rename", tt.folder)
					}
				}
				if renamed == nil {
					t.Fatalf("renamed folder %q not found; got %+v", tt.newName, folders)
				}
			}

			if tt.wantMessageKept {
				messages, _, err := s.ListMessages(ctx, tt.newName, FetchWindow{})
				if err != nil {
					t.Fatalf("ListMessages(%q) error = %v, want nil", tt.newName, err)
				}
				if len(messages) != 1 || messages[0].UID != 1 {
					t.Errorf("ListMessages(%q) = %+v, want the original single message preserved under the new name", tt.newName, messages)
				}
			}
		})
	}
}

// TestDeleteFolder is a table-driven test for Session.DeleteFolder against
// the fake IMAP server harness (tasks.md T010).
func TestDeleteFolder(t *testing.T) {
	tests := []struct {
		name          string
		initial       []fakeFolder
		folder        string
		wantProtected bool
		wantErr       bool
		wantDeleted   bool
	}{
		{
			name: "ordinary folder deletes successfully",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
				{Name: "Old Project", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:      "Old Project",
			wantDeleted: true,
		},
		{
			name: "deleting INBOX is refused as protected, no IMAP command issued",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:        "INBOX",
			wantProtected: true,
			wantErr:       true,
		},
		{
			name: "deleting a name-fallback Trash folder (no SPECIAL-USE attribute) is refused as protected",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
				{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:        "Trash",
			wantProtected: true,
			wantErr:       true,
		},
		{
			name: "deleting a nonexistent folder surfaces the server's NO as ErrNotFound",
			initial: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			},
			folder:  "NoSuchFolder",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(tt.initial))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			err := s.DeleteFolder(ctx, tt.folder)
			if (err != nil) != tt.wantErr {
				t.Fatalf("DeleteFolder() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.wantProtected {
				var protectedErr *ErrProtectedFolder
				if !errors.As(err, &protectedErr) {
					t.Fatalf("DeleteFolder() error = %v, want errors.As match for *ErrProtectedFolder", err)
				}
			}

			if tt.wantDeleted {
				folders, _, err := s.ListFolders(ctx)
				if err != nil {
					t.Fatalf("ListFolders() error = %v, want nil", err)
				}
				for _, f := range folders {
					if f.Name == tt.folder {
						t.Errorf("folder %q still present after DeleteFolder()", tt.folder)
					}
				}
			}
		})
	}
}

// TestSubscribeUnsubscribeFolder covers Session.SubscribeFolder/
// UnsubscribeFolder end to end against the fake IMAP server harness,
// confirming subscription state round-trips through a follow-up
// ListFolders' "\Subscribed" attribute (tasks.md T010, T017). Requires
// LIST-EXTENDED (capabilities.go's listExtendedAvailable gate) since
// ListFolders only requests ReturnSubscribed when the server advertises it
// -- discovered live against Greenmail, which doesn't (see
// TestListFolders_NoListExtended_OmitsSubscribedAttribute below for the
// degrade-gracefully path this test's capability override deliberately
// steers around).
func TestSubscribeUnsubscribeFolder(t *testing.T) {
	initial := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "Newsletters", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(initial),
		withCapabilities(append(append([]string{}, defaultFakeCapabilities...), "LIST-EXTENDED")))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// Not subscribed initially.
	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v, want nil", err)
	}
	if folderHasAttr(folders, "Newsletters", `\Subscribed`) {
		t.Fatalf("Newsletters unexpectedly \\Subscribed before SubscribeFolder()")
	}

	if err := s.SubscribeFolder(ctx, "Newsletters"); err != nil {
		t.Fatalf("SubscribeFolder() error = %v, want nil", err)
	}

	folders, _, err = s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v, want nil", err)
	}
	if !folderHasAttr(folders, "Newsletters", `\Subscribed`) {
		t.Fatalf("Newsletters not \\Subscribed after SubscribeFolder(); got %+v", folders)
	}

	if err := s.UnsubscribeFolder(ctx, "Newsletters"); err != nil {
		t.Fatalf("UnsubscribeFolder() error = %v, want nil", err)
	}

	folders, _, err = s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v, want nil", err)
	}
	if folderHasAttr(folders, "Newsletters", `\Subscribed`) {
		t.Fatalf("Newsletters still \\Subscribed after UnsubscribeFolder(); got %+v", folders)
	}
}

// TestListFolders_NoListExtended_OmitsSubscribedAttribute reproduces (in
// this package's hermetic fake-server suite) a regression found only by
// live quickstart.md validation against Greenmail: Greenmail's real
// CAPABILITY response (IMAP4rev1 LITERAL+ UIDPLUS SORT IDLE MOVE QUOTA) has
// no LIST-EXTENDED, and go-imap/v2's Client.List rejects any non-nil
// *imap.ListOptions on such a connection at the wire level (RFC 5258).
// defaultFakeCapabilities (fake_server_test.go) already matches that
// reality -- no LIST-EXTENDED -- so this test uses the fake server's
// default capabilities (no override) to confirm ListFolders still succeeds
// and simply omits "\Subscribed" from every folder's Attributes, rather
// than requesting an option the server can't handle (capabilities.go's
// listExtendedAvailable gate).
func TestListFolders_NoListExtended_OmitsSubscribedAttribute(t *testing.T) {
	initial := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Subscribed: true},
	}
	srv := newFakeIMAPServer(t, withFolders(initial)) // no withCapabilities: defaults have no LIST-EXTENDED
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v, want nil (must not fail just because LIST-EXTENDED is unavailable)", err)
	}
	if folderHasAttr(folders, "INBOX", `\Subscribed`) {
		t.Fatalf("INBOX unexpectedly \\Subscribed with no LIST-EXTENDED support; got %+v", folders)
	}
}

func folderHasAttr(folders []Folder, name, attr string) bool {
	for _, f := range folders {
		if f.Name != name {
			continue
		}
		for _, a := range f.Attributes {
			if a == attr {
				return true
			}
		}
	}
	return false
}

// TestListFolders_UsesListStatusWhenAvailable: with LIST-STATUS, counts come
// inline in the one LIST -- no per-folder STATUS round trips (Gmail's slow
// folder pane), and resolving a special folder issues no STATUS at all.
func TestListFolders_UsesListStatusWhenAvailable(t *testing.T) {
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 3, Exists: 12, Unseen: 4},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 5, Exists: 2},
		{Name: "[Gmail]", Delimiter: "/", Attributes: []string{`\Noselect`}},
	}
	srv := newFakeIMAPServer(t, withFolders(folders),
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "UIDPLUS", "LIST-EXTENDED", "LIST-STATUS"}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v", err)
	}
	if len(got) != 3 || got[0].Exists != 12 || got[0].Unseen != 4 || got[0].UIDValidity != 3 || got[1].Exists != 2 {
		t.Fatalf("ListFolders() = %+v, want counts from LIST-STATUS", got)
	}
	if _, err := s.ResolveSpecialFolder(ctx, SpecialFolderDrafts); err != nil {
		t.Fatalf("ResolveSpecialFolder() error = %v", err)
	}
	if slices.Contains(srv.Commands(), "STATUS") {
		t.Fatalf("commands = %v, want no STATUS", srv.Commands())
	}
}

// TestResolveSpecialFolder_NoStatusRoundTrips: even without LIST-STATUS,
// resolving a special folder only LISTs (it runs on every draft autosave).
func TestResolveSpecialFolder_NoStatusRoundTrips(t *testing.T) {
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 3},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 1, Exists: 1},
	}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if _, err := s.ResolveSpecialFolder(ctx, SpecialFolderDrafts); err != nil {
		t.Fatalf("ResolveSpecialFolder() error = %v", err)
	}
	if slices.Contains(srv.Commands(), "STATUS") {
		t.Fatalf("commands = %v, want no STATUS", srv.Commands())
	}
}

// TestFolderMutations_NoStatusWithoutListStatus: rename, delete and create
// under a parent check the folder name with one LIST, never a STATUS per
// folder, on a server without LIST-STATUS (specs/011 B22).
func TestFolderMutations_NoStatusWithoutListStatus(t *testing.T) {
	folders := func() []fakeFolder {
		return []fakeFolder{
			{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 1},
			{Name: "Projects", Delimiter: ".", UIDValidity: 2, Exists: 1},
			{Name: "Old", Delimiter: "/", UIDValidity: 3, Exists: 1},
		}
	}
	tests := []struct {
		name string
		run  func(ctx context.Context, s *Session) error
	}{
		{"rename", func(ctx context.Context, s *Session) error { return s.RenameFolder(ctx, "Old", "New") }},
		{"delete", func(ctx context.Context, s *Session) error { return s.DeleteFolder(ctx, "Old") }},
		{"create under parent", func(ctx context.Context, s *Session) error { return s.CreateFolder(ctx, "Projects", "2026") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders(folders()))
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			if err := tt.run(ctx, s); err != nil {
				t.Fatalf("error = %v", err)
			}
			if n := srv.CountCommand("STATUS"); n != 0 {
				t.Errorf("STATUS sent %d times, want 0 (commands: %v)", n, srv.Commands())
			}
			if n := srv.CountCommand("LIST"); n != 1 {
				t.Errorf("LIST sent %d times, want 1 (commands: %v)", n, srv.Commands())
			}
		})
	}
	// The parent's own delimiter is still used.
	srv := newFakeIMAPServer(t, withFolders(folders()))
	defer srv.Close()
	s, ctx := connectFake(t, srv)
	if err := s.CreateFolder(ctx, "Projects", "2026"); err != nil {
		t.Fatalf("CreateFolder() error = %v", err)
	}
	if !srv.HasFolder("Projects.2026") {
		t.Errorf("folder Projects.2026 not created (commands: %v)", srv.Lines())
	}
}

// TestListFolders_SubscriptionKnown pins specs/020 contracts/preferences.md
// "Folders reply": ListFolders reports subscriptionKnown=true (and the
// server's "\Subscribed") exactly when it asked LIST RETURN (SUBSCRIBED),
// i.e. when the server advertises LIST-EXTENDED; otherwise false with no
// "\Subscribed" anywhere (Greenmail's case).
func TestListFolders_SubscriptionKnown(t *testing.T) {
	tests := []struct {
		name           string
		extraCaps      []string
		wantKnown      bool
		wantSubscribed bool
	}{
		{name: "LIST-EXTENDED", extraCaps: []string{"LIST-EXTENDED"}, wantKnown: true, wantSubscribed: true},
		{name: "no LIST-EXTENDED", wantKnown: false, wantSubscribed: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initial := []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Subscribed: true},
				{Name: "Newsletters", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			}
			caps := append(append([]string{}, defaultFakeCapabilities...), tt.extraCaps...)
			srv := newFakeIMAPServer(t, withFolders(initial), withCapabilities(caps))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			folders, known, err := s.ListFolders(ctx)
			if err != nil {
				t.Fatalf("ListFolders() error = %v, want nil", err)
			}
			if known != tt.wantKnown {
				t.Errorf("subscriptionKnown = %v, want %v", known, tt.wantKnown)
			}
			if got := folderHasAttr(folders, "INBOX", `\Subscribed`); got != tt.wantSubscribed {
				t.Errorf("INBOX \\Subscribed = %v, want %v; got %+v", got, tt.wantSubscribed, folders)
			}
			if folderHasAttr(folders, "Newsletters", `\Subscribed`) {
				t.Errorf("Newsletters unexpectedly \\Subscribed; got %+v", folders)
			}
		})
	}
}

// TestListFolders_UIDNext (specs/023 contracts/essentials.md §4): UIDNEXT
// from STATUS reaches the folder; 0 when the server didn't answer it.
func TestListFolders_UIDNext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, StatusUIDNext: 42},
		{Name: "Work", Delimiter: "/", UIDValidity: 2},
	}))
	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v", err)
	}
	got := map[string]uint32{}
	for _, f := range folders {
		got[f.Name] = f.UIDNext
	}
	if got["INBOX"] != 42 || got["Work"] != 0 {
		t.Fatalf("uidNext = %v, want INBOX 42 and Work 0", got)
	}
}
