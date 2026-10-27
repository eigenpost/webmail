package conversation

import (
	"testing"
	"time"
)

// The contract's first vector (specs/022 contracts/conversations.md):
// INBOX A <a@x>; B In-Reply-To <a@x>; Sent C References <a@x> <b@x>
// gives one row of 3, members A, C, B by date, latest B.
func TestRowsFirstContractVector(t *testing.T) {
	base := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	entries := []Entry{
		{Folder: "INBOX", UID: 1, Date: base, MessageID: "a@x", From: []Participant{{Address: "bob@example.org"}}, Flags: []string{`\Seen`}},
		{Folder: "INBOX", UID: 2, Date: base.Add(2 * time.Hour), MessageID: "b@x", InReplyTo: []string{"a@x"}, From: []Participant{{Address: "bob@example.org"}}},
		{Folder: "Sent", UID: 7, Date: base.Add(time.Hour), MessageID: "c@x", References: []string{"<a@x>", "<b@x>"}, From: []Participant{{Address: "alice@example.com"}}},
	}
	rows := Rows(entries, "INBOX", map[string]bool{"alice@example.com": true})
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Count != 3 {
		t.Errorf("count = %d, want 3", row.Count)
	}
	var got []uint32
	for _, m := range row.Members {
		got = append(got, m.UID)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 7 || got[2] != 2 {
		t.Errorf("members = %v, want [1 7 2] (A, C, B)", got)
	}
	if row.Latest.Folder != "INBOX" || row.Latest.UID != 2 {
		t.Errorf("latest = %s/%d, want INBOX/2 (B)", row.Latest.Folder, row.Latest.UID)
	}
	if !row.Unread {
		t.Error("unread = false, want true (B lacks \\Seen)")
	}
	if len(row.Participants) != 2 || row.Participants[1].Address != "alice@example.com" {
		t.Errorf("participants = %v, want bob then own alice last", row.Participants)
	}
}
