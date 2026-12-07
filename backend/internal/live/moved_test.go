package live

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// TestNotifier_MovedInIsNoNews: a message the person put back in the Inbox
// from here (an Undo) comes under a new UID like new mail, but isn't
// announced; real mail arriving with it still is.
func TestNotifier_MovedInIsNoNews(t *testing.T) {
	t.Parallel()
	src := &choicesSource{}
	log := &progressLog{got: make(map[folderKey]FolderPosition)}
	e := newResumeEnv(t, src, log)
	// UID 3 is the message moved back, UID 4 real mail.
	e.srv.AppendFromOutside("INBOX", bob("put back"))
	e.srv.AppendFromOutside("INBOX", bob("new"))
	e.hub.MovedIn("acct-1", "INBOX", 7, []uint32{3})
	src.set(NotifyChoices{
		On:       true,
		Accounts: []NotifyAccount{{Config: e.cfg, Folders: []string{"inbox"}}},
		Resume:   map[string]map[string]FolderPosition{"acct-1": {"INBOX": {UIDValidity: 7, UIDNext: 3}}},
	})
	arrived := collectArrived(t, e, e.notifications(t))

	if len(arrived) != 1 || arrived[0].Count != 1 {
		t.Fatalf("arrived = %+v, want one event counting one message", arrived)
	}
	if got := arrived[0].Messages; len(got) != 1 || got[0].UID != 4 {
		t.Errorf("listed = %+v, want only UID 4", got)
	}
}

func TestMovedIn_Expires(t *testing.T) {
	t.Parallel()
	h := &Hub{}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	h.MovedIn("acct-1", "INBOX", 7, []uint32{3})

	if !h.wasMovedIn("acct-1", "INBOX", 7, 3) {
		t.Fatal("just moved: not remembered")
	}
	for _, other := range []struct {
		account, folder string
		validity, uid   uint32
	}{{"acct-2", "INBOX", 7, 3}, {"acct-1", "Work", 7, 3}, {"acct-1", "INBOX", 8, 3}, {"acct-1", "INBOX", 7, 4}} {
		if h.wasMovedIn(other.account, other.folder, other.validity, other.uid) {
			t.Errorf("%+v remembered, want only the one moved", other)
		}
	}
	now = now.Add(movedFor)
	if h.wasMovedIn("acct-1", "INBOX", 7, 3) {
		t.Error("remembered after movedFor")
	}
}

// fakeMover answers moves with fixed new UIDs; every other method panics.
type fakeMover struct {
	imap.Engine
	results []imap.BulkResult
}

func (f fakeMover) Move(context.Context, string, uint32, uint32, string) (imap.DestUID, error) {
	return imap.DestUID{UID: 30, UIDValidity: 7, Known: true}, nil
}

func (f fakeMover) BulkMove(context.Context, []imap.BulkTarget, string) []imap.BulkResult {
	return f.results
}

func (f fakeMover) BulkSpam(context.Context, []imap.BulkTarget, bool, string) []imap.BulkResult {
	return f.results
}

func TestRecordMoves(t *testing.T) {
	t.Parallel()
	h := &Hub{now: time.Now}
	engine := RecordMoves(fakeMover{results: []imap.BulkResult{
		{NewUID: 31, NewUIDKnown: true, NewUIDValidity: 7},
		{NewUID: 32, NewUIDKnown: false},
		{NewUID: 33, NewUIDKnown: true, NewUIDValidity: 7, Err: context.Canceled},
	}}, h, "acct-1")
	ctx := context.Background()

	if _, err := engine.Move(ctx, "Archive", 5, 9, "INBOX"); err != nil {
		t.Fatal(err)
	}
	engine.BulkMove(ctx, nil, "INBOX")
	engine.BulkSpam(ctx, nil, false, "Work")

	var inbox []uint32
	for _, uid := range []uint32{30, 31, 32, 33} {
		if h.wasMovedIn("acct-1", "INBOX", 7, uid) {
			inbox = append(inbox, uid)
		}
	}
	if !slices.Equal(inbox, []uint32{30, 31}) {
		t.Errorf("remembered in INBOX = %v, want [30 31]: a failed move or an unknown UID is not", inbox)
	}
	if !h.wasMovedIn("acct-1", "Work", 7, 31) {
		t.Error("Not spam's move into Work not remembered")
	}
	if _, wrapped := RecordMoves(fakeMover{}, nil, "acct-1").(*recordingEngine); wrapped {
		t.Error("no hub: the engine should come back as it is")
	}
}
