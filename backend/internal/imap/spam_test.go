package imap

import (
	"context"
	"testing"
	"time"
)

// TestBulkSpam_KeywordsThenMoveToJunk is specs/023 T009's smoke check: a
// spam target gets $Junk, loses $NotJunk, and lands in the junk folder
// with its new UID reported.
func TestBulkSpam_KeywordsThenMoveToJunk(t *testing.T) {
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
