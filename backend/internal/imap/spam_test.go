package imap

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// TestBulkSpam_KeywordsThenMoveToJunk is the spam action's smoke check: a
// spam target gets $Junk, loses $NotJunk, and lands in the junk folder
// with its new UID reported.
func TestBulkSpam_KeywordsThenMoveToJunk(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "offer", Body: "body", Flags: []string{"$NotJunk"}}},
		},
		{Name: "Junk", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 7},
	}))

	results := s.BulkSpam(ctx, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}}, true, "Junk")
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("BulkSpam() = %+v, want one success", results)
	}
	if !results[0].NewUIDKnown || results[0].NewUIDValidity != 7 {
		t.Fatalf("BulkSpam() result = %+v, want the new UID in Junk (uidValidity 7)", results[0])
	}

	assertFolderMessageUIDs(t, srv, "INBOX", nil)
	junk := srv.MessagesIn("Junk")
	if len(junk) != 1 || !containsFold(junk[0].Flags, "$Junk") || containsFold(junk[0].Flags, "$NotJunk") {
		t.Fatalf("Junk = %+v, want one message with $Junk and without $NotJunk", junk)
	}
}

// spamFolders is an account with INBOX, a Junk folder and Work, holding the
// given messages.
func spamFolders(inbox, junk, work []fakeMessage) []fakeFolder {
	return []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1, Messages: inbox},
		{Name: "Junk", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Junk`}, UIDValidity: 7, Messages: junk},
		{Name: "Work", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 3, Messages: work},
	}
}

// TestBulkSpam covers the spam action: the keywords
// where PERMANENTFLAGS allow them, then the move, with per-target results.
func TestBulkSpam(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32, flags ...string) fakeMessage {
		return fakeMessage{UID: uid, Subject: "s", Body: "body", Flags: flags}
	}
	tests := []struct {
		name      string
		folders   []fakeFolder
		permanent []string // nil: the default list with \*
		targets   []BulkTarget
		spam      bool
		dest      string

		wantErrs     []string // per target; "" is success, else a type name below
		wantInbox    []uint32
		wantJunk     []uint32
		wantWork     []uint32
		checkFolder  string   // where the moved message's flags are read
		wantFlags    []string // flags the moved message must have
		wantNotFlags []string // flags it must not have
		wantNoStore  bool
		wantNoMove   bool
	}{
		{
			name:        "spam: +$Junk -$NotJunk, then to the junk folder",
			folders:     spamFolders([]fakeMessage{msg(1, "$NotJunk")}, nil, nil),
			targets:     []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}},
			spam:        true,
			dest:        "Junk",
			wantErrs:    []string{""},
			wantJunk:    []uint32{1},
			checkFolder: "Junk", wantFlags: []string{"$Junk"}, wantNotFlags: []string{"$NotJunk"},
		},
		{
			name:        "not spam: +$NotJunk -$Junk, then to INBOX",
			folders:     spamFolders(nil, []fakeMessage{msg(4, "$Junk")}, nil),
			targets:     []BulkTarget{{Folder: "Junk", UID: 4, UIDValidity: 7}},
			spam:        false,
			dest:        "INBOX",
			wantErrs:    []string{""},
			wantInbox:   []uint32{1},
			checkFolder: "INBOX", wantFlags: []string{"$NotJunk"}, wantNotFlags: []string{"$Junk"},
		},
		{
			name:        "PERMANENTFLAGS without keywords: moved, no STORE",
			folders:     spamFolders([]fakeMessage{msg(1)}, nil, nil),
			permanent:   []string{`\Seen`, `\Deleted`},
			targets:     []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}},
			spam:        true,
			dest:        "Junk",
			wantErrs:    []string{""},
			wantJunk:    []uint32{1},
			checkFolder: "Junk", wantNotFlags: []string{"$Junk"},
			wantNoStore: true,
		},
		{
			name:        "PERMANENTFLAGS naming only $Junk: only that one stored",
			folders:     spamFolders([]fakeMessage{msg(1, "$NotJunk")}, nil, nil),
			permanent:   []string{`\Seen`, "$Junk"},
			targets:     []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}},
			spam:        true,
			dest:        "Junk",
			wantErrs:    []string{""},
			wantJunk:    []uint32{1},
			checkFolder: "Junk", wantFlags: []string{"$Junk", "$NotJunk"},
		},
		{
			name:        "target already in the destination: nothing sent for it",
			folders:     spamFolders(nil, []fakeMessage{msg(4)}, nil),
			targets:     []BulkTarget{{Folder: "Junk", UID: 4, UIDValidity: 7}},
			spam:        true,
			dest:        "Junk",
			wantErrs:    []string{"already_there"},
			wantJunk:    []uint32{4},
			checkFolder: "Junk", wantNotFlags: []string{"$Junk"},
			wantNoStore: true, wantNoMove: true,
		},
		{
			name:        "INBOX compares without case",
			folders:     spamFolders([]fakeMessage{msg(1)}, nil, nil),
			targets:     []BulkTarget{{Folder: "inbox", UID: 1, UIDValidity: 1}},
			spam:        false,
			dest:        "INBOX",
			wantErrs:    []string{"already_there"},
			wantInbox:   []uint32{1},
			wantNoStore: true, wantNoMove: true,
		},
		{
			name:    "one already there, one moved",
			folders: spamFolders([]fakeMessage{msg(1)}, []fakeMessage{msg(4)}, nil),
			targets: []BulkTarget{
				{Folder: "Junk", UID: 4, UIDValidity: 7},
				{Folder: "INBOX", UID: 1, UIDValidity: 1},
			},
			spam:     true,
			dest:     "Junk",
			wantErrs: []string{"already_there", ""},
			wantJunk: []uint32{4, 5},
		},
		{
			name:    "stale uidValidity fails that folder's targets only",
			folders: spamFolders([]fakeMessage{msg(1), msg(2)}, nil, []fakeMessage{msg(3)}),
			targets: []BulkTarget{
				{Folder: "INBOX", UID: 1, UIDValidity: 99},
				{Folder: "Work", UID: 3, UIDValidity: 3},
				{Folder: "INBOX", UID: 2, UIDValidity: 1},
			},
			spam:      true,
			dest:      "Junk",
			wantErrs:  []string{"uid_validity_changed", "", "uid_validity_changed"},
			wantInbox: []uint32{1, 2},
			wantJunk:  []uint32{1},
		},
		{
			name:      "destination gone",
			folders:   spamFolders([]fakeMessage{msg(1)}, nil, nil),
			targets:   []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}},
			spam:      true,
			dest:      "NoSuchFolder",
			wantErrs:  []string{"not_found"},
			wantInbox: []uint32{1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv, s := connectFakeSession(t, ctx, withFolders(tt.folders))
			if tt.permanent != nil {
				srv.SetPermanentFlags(tt.permanent)
			}

			results := s.BulkSpam(ctx, tt.targets, tt.spam, tt.dest)
			if len(results) != len(tt.targets) {
				t.Fatalf("got %d results, want %d", len(results), len(tt.targets))
			}
			for i, want := range tt.wantErrs {
				if got := spamErrorKind(results[i].Err); got != want {
					t.Errorf("target %d error = %v (%q), want %q", i, results[i].Err, got, want)
				}
				if results[i].Folder != tt.targets[i].Folder || results[i].UID != tt.targets[i].UID {
					t.Errorf("result %d = %+v, want target %+v", i, results[i], tt.targets[i])
				}
			}

			wantUIDs := map[string][]uint32{"INBOX": tt.wantInbox, "Junk": tt.wantJunk, "Work": tt.wantWork}
			for folder, want := range wantUIDs {
				assertFolderMessageUIDs(t, srv, folder, want)
			}
			if tt.checkFolder != "" {
				got := srv.MessagesIn(tt.checkFolder)
				if len(got) != 1 {
					t.Fatalf("%s holds %+v, want one message", tt.checkFolder, got)
				}
				for _, f := range tt.wantFlags {
					if !containsFold(got[0].Flags, f) {
						t.Errorf("flags = %v, want %s", got[0].Flags, f)
					}
				}
				for _, f := range tt.wantNotFlags {
					if containsFold(got[0].Flags, f) {
						t.Errorf("flags = %v, want no %s", got[0].Flags, f)
					}
				}
			}
			if stores := srv.CountCommand("UID STORE"); tt.wantNoStore && stores != 0 {
				t.Errorf("%d UID STOREs, want none", stores)
			}
			if moves := srv.CountCommand("UID MOVE"); tt.wantNoMove && moves != 0 {
				t.Errorf("%d UID MOVEs, want none", moves)
			}
		})
	}
}

// spamErrorKind names the error kinds TestBulkSpam expects.
func spamErrorKind(err error) string {
	var there *ErrAlreadyThere
	var stale *ErrUIDValidityChanged
	var missing *ErrNotFound
	switch {
	case err == nil:
		return ""
	case errors.As(err, &there):
		return "already_there"
	case errors.As(err, &stale):
		return "uid_validity_changed"
	case errors.As(err, &missing):
		return "not_found"
	default:
		return "other: " + err.Error()
	}
}

// The keywords reach the server before the move, while the message is still
// in the folder being read.
func TestBulkSpam_KeywordsBeforeMove(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(spamFolders(
		[]fakeMessage{{UID: 1, Subject: "s", Body: "body"}}, nil, nil)))

	results := s.BulkSpam(ctx, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}}, true, "Junk")
	if results[0].Err != nil {
		t.Fatalf("BulkSpam() error = %v", results[0].Err)
	}
	commands := srv.Commands()
	store, move := slices.Index(commands, "UID STORE"), slices.Index(commands, "UID MOVE")
	if store < 0 || move < 0 || store > move {
		t.Fatalf("commands = %v, want UID STORE before UID MOVE", commands)
	}
}

// A cancelled request fails every target and sends nothing.
func TestBulkSpam_Cancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(spamFolders(
		[]fakeMessage{{UID: 1, Subject: "s", Body: "body"}}, nil, nil)))

	done, stop := context.WithCancel(ctx)
	stop()
	results := s.BulkSpam(done, []BulkTarget{{Folder: "INBOX", UID: 1, UIDValidity: 1}}, true, "Junk")
	if !errors.Is(results[0].Err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", results[0].Err)
	}
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
}
