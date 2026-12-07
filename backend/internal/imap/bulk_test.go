package imap

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// TestGroupByFolder proves groupByFolder groups targets' UIDs by folder,
// preserving each folder's UIDs in the order they appeared in targets
// -- same-folder batching, mixed-folder grouping, and the
// empty-input case.
func TestGroupByFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		targets []BulkTarget
		want    map[string][]uint32
	}{
		{
			name:    "empty targets",
			targets: nil,
			want:    map[string][]uint32{},
		},
		{
			name: "same-folder batching",
			targets: []BulkTarget{
				{Folder: "INBOX", UID: 101},
				{Folder: "INBOX", UID: 102},
				{Folder: "INBOX", UID: 103},
			},
			want: map[string][]uint32{"INBOX": {101, 102, 103}},
		},
		{
			name: "mixed-folder grouping",
			targets: []BulkTarget{
				{Folder: "INBOX", UID: 101},
				{Folder: "Receipts", UID: 55},
				{Folder: "INBOX", UID: 102},
				{Folder: "Archive", UID: 7},
			},
			want: map[string][]uint32{
				"INBOX":    {101, 102},
				"Receipts": {55},
				"Archive":  {7},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := groupByFolder(tt.targets)
			if len(got) != len(tt.want) {
				t.Fatalf("groupByFolder() = %v, want %v", got, tt.want)
			}
			for folder, wantUIDs := range tt.want {
				gotUIDs, ok := got[folder]
				if !ok {
					t.Fatalf("groupByFolder()[%q] missing, want %v", folder, wantUIDs)
				}
				if !reflect.DeepEqual(gotUIDs, wantUIDs) {
					t.Errorf("groupByFolder()[%q] = %v, want %v", folder, gotUIDs, wantUIDs)
				}
			}
		})
	}
}

// TestGroupIndicesByFolder proves groupIndicesByFolder stays parallel with
// groupByFolder -- indices[folder][i] is always the original targets index
// of groupByFolder(targets)[folder][i] -- which is what lets
// BulkSetFlags/BulkMove/BulkDelete write per-target results back at the
// right original position after processing folder groups in an order
// unrelated to request order.
func TestGroupIndicesByFolder(t *testing.T) {
	t.Parallel()
	targets := []BulkTarget{
		{Folder: "INBOX", UID: 101},    // index 0
		{Folder: "Receipts", UID: 55},  // index 1
		{Folder: "INBOX", UID: 102},    // index 2
		{Folder: "Archive", UID: 7},    // index 3
		{Folder: "Receipts", UID: 999}, // index 4
	}

	uidGroups := groupByFolder(targets)
	idxGroups := groupIndicesByFolder(targets)

	for folder, uids := range uidGroups {
		idxs, ok := idxGroups[folder]
		if !ok {
			t.Fatalf("groupIndicesByFolder()[%q] missing", folder)
		}
		if len(idxs) != len(uids) {
			t.Fatalf("groupIndicesByFolder()[%q] len = %d, want %d (parallel with groupByFolder)", folder, len(idxs), len(uids))
		}
		for i, idx := range idxs {
			if targets[idx].Folder != folder || targets[idx].UID != uids[i] {
				t.Errorf("groupIndicesByFolder()[%q][%d] = %d -> targets[%d] = %+v, want folder=%q uid=%d", folder, i, idx, idx, targets[idx], folder, uids[i])
			}
		}
	}
}

// TestDestUIDsFromMoveData proves destUIDsFromMoveData correctly zips a
// multi-UID COPYUID response's source/destination UID sets back into a
// source-UID -> destination-UID map, including when the two sets are
// constructed out of insertion order (imap.UIDSet always normalizes to
// ascending order internally, regardless of insertion order -- this test
// exercises that normalization directly rather than assuming it). This
// path can't be exercised through the fake IMAP server harness, which only
// ever emits a single-UID COPYUID response (fake_server_test.go's
// handleCopyOrMove) -- so this is a direct unit test of the mapping
// function against a synthetic *imapclient.MoveData instead.
func TestDestUIDsFromMoveData(t *testing.T) {
	t.Parallel()
	t.Run("multi-UID zip, out-of-order insertion", func(t *testing.T) {
		var src, dst imap.UIDSet
		// Insert out of ascending order -- imap.UIDSet normalizes internally,
		// so this must still zip correctly by final ascending position.
		src.AddNum(103, 101, 102)
		dst.AddNum(9002, 9000, 9001)

		data := &imapclient.MoveData{SourceUIDs: src, DestUIDs: dst}
		got := destUIDsFromMoveData(data)

		want := map[uint32]uint32{101: 9000, 102: 9001, 103: 9002}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("destUIDsFromMoveData() = %v, want %v", got, want)
		}
	})

	t.Run("nil data", func(t *testing.T) {
		if got := destUIDsFromMoveData(nil); got != nil {
			t.Errorf("destUIDsFromMoveData(nil) = %v, want nil", got)
		}
	})

	t.Run("no COPYUID data (no UIDPLUS)", func(t *testing.T) {
		data := &imapclient.MoveData{}
		if got := destUIDsFromMoveData(data); got != nil {
			t.Errorf("destUIDsFromMoveData() = %v, want nil", got)
		}
	})

	t.Run("mismatched set lengths", func(t *testing.T) {
		var src, dst imap.UIDSet
		src.AddNum(1, 2)
		dst.AddNum(100)

		data := &imapclient.MoveData{SourceUIDs: src, DestUIDs: dst}
		if got := destUIDsFromMoveData(data); got != nil {
			t.Errorf("destUIDsFromMoveData() = %v, want nil (mismatched lengths must not be guessed)", got)
		}
	})
}

// TestBulkSetFlags_SameFolderBatching proves a single BulkSetFlags call
// applies add/remove flags to every target sharing one folder via one
// batched STORE, producing one successful BulkResult per target in request
// order.
func TestBulkSetFlags_SameFolderBatching(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      3,
			Messages: []fakeMessage{
				{UID: 1, Subject: "a", Body: "a-body"},
				{UID: 2, Subject: "b", Body: "b-body"},
				{UID: 3, Subject: "c", Body: "c-body"},
			},
		},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 1},
		{Folder: "INBOX", UID: 3},
	}
	results := s.BulkSetFlags(ctx, targets, []string{`\Seen`}, nil)

	if len(results) != len(targets) {
		t.Fatalf("len(results) = %d, want %d", len(results), len(targets))
	}
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("results[%d].Err = %v, want nil", i, r.Err)
		}
		if r.Folder != targets[i].Folder || r.UID != targets[i].UID {
			t.Errorf("results[%d] = %+v, want folder=%q uid=%d", i, r, targets[i].Folder, targets[i].UID)
		}
	}

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	byUID := map[uint32][]string{}
	for _, m := range got {
		byUID[m.UID] = m.Flags
	}
	if !containsFold(byUID[1], `\Seen`) {
		t.Errorf("uid 1 flags = %v, want to contain \\Seen", byUID[1])
	}
	if !containsFold(byUID[3], `\Seen`) {
		t.Errorf("uid 3 flags = %v, want to contain \\Seen", byUID[3])
	}
	if containsFold(byUID[2], `\Seen`) {
		t.Errorf("uid 2 flags = %v, want \\Seen absent (not a bulk target)", byUID[2])
	}
}

// TestBulkSetFlags_MixedFolderGrouping proves a single BulkSetFlags call
// spanning two folders (e.g. an all-folders search result selection)
// applies the flag change correctly in both folders, with
// per-target results in original request order.
func TestBulkSetFlags_MixedFolderGrouping(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "a", Body: "a-body"},
			},
		},
		{
			Name:        "Receipts",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 5, Subject: "b", Body: "b-body"},
			},
		},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "Receipts", UID: 5},
		{Folder: "INBOX", UID: 1},
	}
	results := s.BulkSetFlags(ctx, targets, []string{`\Flagged`}, nil)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	// Results must be in request order (Receipts first, INBOX second) even
	// though folder-group processing order is alphabetical (Archive < INBOX
	// < Receipts internally), proving group processing order doesn't leak
	// into result order.
	if results[0].Folder != "Receipts" || results[0].UID != 5 || results[0].Err != nil {
		t.Errorf("results[0] = %+v, want folder=Receipts uid=5 err=nil", results[0])
	}
	if results[1].Folder != "INBOX" || results[1].UID != 1 || results[1].Err != nil {
		t.Errorf("results[1] = %+v, want folder=INBOX uid=1 err=nil", results[1])
	}

	inbox, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages(INBOX) error = %v, want nil", err)
	}
	if len(inbox) != 1 {
		t.Fatalf("ListMessages(INBOX) returned %d messages, want 1", len(inbox))
	}
	if !containsFold(inbox[0].Flags, `\Flagged`) {
		t.Errorf("INBOX uid 1 flags = %v, want to contain \\Flagged", inbox[0].Flags)
	}

	receipts, _, err := s.ListMessages(ctx, "Receipts", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages(Receipts) error = %v, want nil", err)
	}
	if len(receipts) != 1 {
		t.Fatalf("ListMessages(Receipts) returned %d messages, want 1", len(receipts))
	}
	if !containsFold(receipts[0].Flags, `\Flagged`) {
		t.Errorf("Receipts uid 5 flags = %v, want to contain \\Flagged", receipts[0].Flags)
	}
}

// TestBulkSetFlags_PartialFailure proves a folder group's own SELECT
// failure is recorded on that group's targets without preventing a
// different, already-processed folder group's targets from getting real
// (successful) per-target results: a target's own SELECT/STORE
// failure does not abort processing of the remaining targets. The fake
// IMAP server harness's SELECT handler always succeeds (falls back to a
// default folder rather than rejecting an unknown mailbox name), so this
// test induces a SELECT failure directly: INBOX is pre-selected (a real,
// successful round trip) before the server is reconfigured -- via its
// already-package-private withHangCommand-style hangCmds map, no
// fake_server_test.go changes -- to hang every subsequent SELECT, so the
// second folder group's SELECT deterministically times out against ctx
// while INBOX's group needs no further SELECT round trip at all (Session.
// selectFolder's "already selected" short-circuit) and its STORE succeeds
// normally.
func TestBulkSetFlags_PartialFailure(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "a", Body: "a-body"},
			},
		},
		{
			Name:        "Receipts",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 5, Subject: "b", Body: "b-body"},
			},
		},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelConnect()

	if err := s.Connect(connectCtx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// Pre-select INBOX with a real, successful round trip -- BulkSetFlags'
	// own eventual SELECT("INBOX") will then be a no-op cache hit
	// (Session.selectFolder), never touching the (about to be hung) wire.
	if _, err := s.selectFolder(connectCtx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v, want nil", err)
	}

	// Now make every subsequent SELECT hang -- only "Receipts" (processed
	// second, since sortedFolderKeys orders "INBOX" < "Receipts") will ever
	// need one.
	srv.HangCommand("SELECT")

	bulkCtx, cancelBulk := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancelBulk()

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 1},
		{Folder: "Receipts", UID: 5},
	}
	results := s.BulkSetFlags(bulkCtx, targets, []string{`\Seen`}, nil)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	if results[0].Folder != "INBOX" || results[0].UID != 1 || results[0].Err != nil {
		t.Errorf("results[0] (INBOX, already selected) = %+v, want err=nil (must still succeed despite Receipts' SELECT hanging)", results[0])
	}
	if results[1].Folder != "Receipts" || results[1].UID != 5 || results[1].Err == nil {
		t.Errorf("results[1] (Receipts) = %+v, want a non-nil Err (SELECT timed out)", results[1])
	}

	// The successful target's flag change must have actually landed
	// server-side -- "real per-target results, not aborted" means the
	// successful group wasn't just marked nil by accident.
	var inboxFlags []string
	for _, m := range srv.MessagesIn("INBOX") {
		if m.UID == 1 {
			inboxFlags = m.Flags
		}
	}
	if !containsFold(inboxFlags, `\Seen`) {
		t.Errorf("INBOX uid 1 flags = %v, want to contain \\Seen (bulk set flags on the successful group)", inboxFlags)
	}
}

// TestBulkMove_SameFolderBatching proves a single BulkMove call moves every
// target sharing one source folder into destFolder via one batched Move,
// producing one successful BulkResult per target in request order and
// leaving the destination-only targets out of the source folder afterward.
func TestBulkMove_SameFolderBatching(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "keep-body"},
				{UID: 2, Subject: "move-me-1", Body: "b1"},
				{UID: 3, Subject: "move-me-2", Body: "b2"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 2},
		{Folder: "INBOX", UID: 3},
	}
	results := s.BulkMove(ctx, targets, "Archive")

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("results[%d].Err = %v, want nil", i, r.Err)
		}
		if r.Folder != "INBOX" || r.UID != targets[i].UID {
			t.Errorf("results[%d] = %+v, want folder=INBOX uid=%d", i, r, targets[i].UID)
		}
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	if got := folderMessageCount(t, srv, "Archive"); got != 2 {
		t.Errorf("Archive message count = %d, want 2", got)
	}
}

// TestBulkMove_MixedFolderGrouping_NewUIDMapping proves a single BulkMove
// call spanning two distinct source folders moves every target into the
// shared destFolder, and -- since each source folder in this test
// contributes exactly one target, the one shape the fake server harness's
// COPYUID emission supports (fake_server_test.go's handleCopyOrMove) --
// that each successful result's NewUID/NewUIDKnown is correctly matched
// back to its own original target, not swapped between the two groups.
func TestBulkMove_MixedFolderGrouping_NewUIDMapping(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 101, Subject: "from-inbox", Body: "b1"},
			},
		},
		{
			Name:        "Receipts",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 55, Subject: "from-receipts", Body: "b2"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "Receipts", UID: 55},
		{Folder: "INBOX", UID: 101},
	}
	results := s.BulkMove(ctx, targets, "Archive")

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	receiptsResult, inboxResult := results[0], results[1]
	if receiptsResult.Folder != "Receipts" || receiptsResult.UID != 55 {
		t.Fatalf("results[0] = %+v, want folder=Receipts uid=55", receiptsResult)
	}
	if inboxResult.Folder != "INBOX" || inboxResult.UID != 101 {
		t.Fatalf("results[1] = %+v, want folder=INBOX uid=101", inboxResult)
	}
	if receiptsResult.Err != nil || inboxResult.Err != nil {
		t.Fatalf("results = %+v / %+v, want both err=nil", receiptsResult, inboxResult)
	}
	if !receiptsResult.NewUIDKnown || !inboxResult.NewUIDKnown {
		t.Fatalf("results = %+v / %+v, want both NewUIDKnown=true (UIDPLUS, single-UID-per-group)", receiptsResult, inboxResult)
	}
	if receiptsResult.NewUID == inboxResult.NewUID {
		t.Errorf("both targets got the same NewUID (%d) -- destination UIDs from different groups must not be swapped/collapsed", receiptsResult.NewUID)
	}

	assertFolderMessageUIDs(t, srv, "INBOX", nil)
	assertFolderMessageUIDs(t, srv, "Receipts", nil)
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{receiptsResult.NewUID, inboxResult.NewUID})
}

// TestBulkMove_PartialFailure mirrors TestBulkSetFlags_PartialFailure for
// BulkMove: one folder group's SELECT failure must not prevent a different,
// already-processed folder group's targets from getting real per-target
// success results.
func TestBulkMove_PartialFailure(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "move-me", Body: "b1"},
			},
		},
		{
			Name:        "Receipts",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 5, Subject: "also-move-me", Body: "b2"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelConnect()

	if err := s.Connect(connectCtx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	if _, err := s.selectFolder(connectCtx, "INBOX"); err != nil {
		t.Fatalf("selectFolder(INBOX) error = %v, want nil", err)
	}

	srv.HangCommand("SELECT")

	bulkCtx, cancelBulk := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancelBulk()

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 1},
		{Folder: "Receipts", UID: 5},
	}
	results := s.BulkMove(bulkCtx, targets, "Archive")

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	if results[0].Folder != "INBOX" || results[0].UID != 1 || results[0].Err != nil {
		t.Errorf("results[0] (INBOX, already selected) = %+v, want err=nil", results[0])
	}
	if results[1].Folder != "Receipts" || results[1].UID != 5 || results[1].Err == nil {
		t.Errorf("results[1] (Receipts) = %+v, want a non-nil Err (SELECT timed out)", results[1])
	}

	// INBOX's message must have actually moved server-side.
	if got := folderMessageCount(t, srv, "Archive"); got != 1 {
		t.Errorf("Archive message count = %d, want 1 (INBOX's target moved despite Receipts' group failing)", got)
	}
}

// TestBulkDelete_MovesToTrash proves BulkDelete moves every target into the
// account's resolved Trash folder -- the existing move-to-Trash delete
// semantics, not PermanentDelete's hard delete.
func TestBulkDelete_MovesToTrash(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "keep", Body: "b0"},
				{UID: 2, Subject: "delete-me-1", Body: "b1"},
				{UID: 3, Subject: "delete-me-2", Body: "b2"},
			},
		},
		{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 2},
		{Folder: "INBOX", UID: 3},
	}
	results := s.BulkDelete(ctx, targets)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("results[%d].Err = %v, want nil", i, r.Err)
		}
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	if got := folderMessageCount(t, srv, "Trash"); got != 2 {
		t.Errorf("Trash message count = %d, want 2", got)
	}
}

// TestBulkDelete_TrashUnresolvable_AllTargetsCarryError proves that when
// Trash cannot be resolved for the account, every target's BulkResult
// carries that error rather than BulkDelete returning a bare nil/empty
// slice or panicking.
func TestBulkDelete_TrashUnresolvable_AllTargetsCarryError(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "a", Body: "a-body"},
			},
		},
		// No Trash-named/attributed folder present.
		{Name: "Random", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	targets := []BulkTarget{
		{Folder: "INBOX", UID: 1},
	}
	results := s.BulkDelete(ctx, targets)

	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1 (never a bare nil/empty slice)", len(results))
	}
	if results[0].Err == nil {
		t.Fatalf("results[0].Err = nil, want a non-nil error (Trash unresolvable)")
	}
	var unsupported *ErrUnsupported
	if !errors.As(results[0].Err, &unsupported) {
		t.Errorf("results[0].Err = %v, want to wrap ErrUnsupported (mirrors ResolveSpecialFolder's own contract)", results[0].Err)
	}
}

// TestBulkSetFlags_EmptyTargets and TestBulkMove_EmptyTargets prove the
// empty-input case returns an empty (non-panicking) result slice without
// requiring a connected Session at all -- no IMAP round trip is attempted.

func TestBulkSetFlags_EmptyTargets(t *testing.T) {
	t.Parallel()
	s := &Session{}
	results := s.BulkSetFlags(context.Background(), nil, []string{`\Seen`}, nil)
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}
}

func TestBulkMove_EmptyTargets(t *testing.T) {
	t.Parallel()
	s := &Session{}
	results := s.BulkMove(context.Background(), nil, "Archive")
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}
}

func TestBulkDelete_EmptyTargets(t *testing.T) {
	t.Parallel()
	s := &Session{}
	results := s.BulkDelete(context.Background(), nil)
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}
}

// bulkMoveFallbackFolders is INBOX with UID 1 already flagged \Deleted by
// another client and UIDs 2 and 3 to move, plus an empty Archive.
func bulkMoveFallbackFolders() []fakeFolder {
	return []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "flagged-elsewhere", Body: "b1", Flags: []string{`\Deleted`}},
				{UID: 2, Subject: "move-me-1", Body: "b2"},
				{UID: 3, Subject: "move-me-2", Body: "b3"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
}

var bulkMoveFallbackTargets = []BulkTarget{{Folder: "INBOX", UID: 2}, {Folder: "INBOX", UID: 3}}

// TestBulkMove_NoMove_CopyRejected_SourceUntouched: without MOVE, a rejected
// COPY leaves every source message in place and unflagged, and each target
// carries the error.
func TestBulkMove_NoMove_CopyRejected_SourceUntouched(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(bulkMoveFallbackFolders()), withCapabilities(capsNoMove), withCopyFailure())

	results := s.BulkMove(ctx, bulkMoveFallbackTargets, "Archive")
	for i, r := range results {
		if r.Err == nil {
			t.Errorf("results[%d].Err = nil, want the rejected COPY's error", i)
		}
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2, 3})
	assertNotFlaggedDeleted(t, srv, "INBOX", 2)
	assertNotFlaggedDeleted(t, srv, "INBOX", 3)
	assertFolderMessageUIDs(t, srv, "Archive", nil)
	assertNeverSent(t, srv, "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}

// TestBulkMove_NoMove_UIDPlus_KeepsOtherDeleted: without MOVE but with
// UIDPLUS both targets move and the message another client flagged
// \Deleted survives (UID EXPUNGE of exactly the moved UIDs).
func TestBulkMove_NoMove_UIDPlus_KeepsOtherDeleted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(bulkMoveFallbackFolders()), withCapabilities(capsNoMove))

	results := s.BulkMove(ctx, bulkMoveFallbackTargets, "Archive")
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("results[%d].Err = %v, want nil", i, r.Err)
		}
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	if got := folderMessageCount(t, srv, "Archive"); got != 2 {
		t.Errorf("Archive message count = %d, want 2", got)
	}
	assertNeverSent(t, srv, "EXPUNGE", "UID MOVE", "MOVE")
}

// TestBulkMove_NoMoveNoUIDPlus_ErrUnsupported: with neither MOVE nor UIDPLUS
// every target gets ErrUnsupported and nothing is copied or flagged.
func TestBulkMove_NoMoveNoUIDPlus_ErrUnsupported(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(bulkMoveFallbackFolders()), withCapabilities(capsNoMoveNoUIDPlus))

	results := s.BulkMove(ctx, bulkMoveFallbackTargets, "Archive")
	for i, r := range results {
		var unsupported *ErrUnsupported
		if !errors.As(r.Err, &unsupported) {
			t.Errorf("results[%d].Err = %v, want ErrUnsupported", i, r.Err)
		}
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2, 3})
	assertNotFlaggedDeleted(t, srv, "INBOX", 2)
	assertNotFlaggedDeleted(t, srv, "INBOX", 3)
	assertFolderMessageUIDs(t, srv, "Archive", nil)
	assertNeverSent(t, srv, "UID COPY", "COPY", "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}

// TestBulkMove_WithMove_OneUIDMove: a server with MOVE gets one batched
// UID MOVE and none of the fallback commands.
func TestBulkMove_WithMove_OneUIDMove(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(bulkMoveFallbackFolders()))

	results := s.BulkMove(ctx, bulkMoveFallbackTargets, "Archive")
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("results[%d].Err = %v, want nil", i, r.Err)
		}
	}
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	if got := folderMessageCount(t, srv, "Archive"); got != 2 {
		t.Errorf("Archive message count = %d, want 2", got)
	}
	if got := srv.CountCommand("UID MOVE"); got != 1 {
		t.Errorf("UID MOVE count = %d, want 1", got)
	}
	assertNeverSent(t, srv, "UID COPY", "COPY", "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}
