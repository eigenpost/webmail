package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// TestListFolders_Keywords: each folder says whether it keeps keywords,
// as the engine found.
func TestListFolders_Keywords(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		ListFoldersFunc: func() ([]imap.Folder, error) {
			return []imap.Folder{{Name: "INBOX", Delimiter: "/", Keywords: true}, {Name: "Archive", Delimiter: "/"}}, nil
		},
	}
	rec := httptest.NewRecorder()
	NewImapHandlers(fixedImapResolver(engine)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Folders []map[string]any `json:"folders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Folders) != 2 || got.Folders[0]["keywords"] != true || got.Folders[1]["keywords"] != false {
		t.Errorf("folders = %v, want keywords true for INBOX and false (present) for Archive", got.Folders)
	}
}

// TestConversations_Muted: a row is muted when any member, Sent included,
// carries $Muted.
func TestConversations_Muted(t *testing.T) {
	t.Parallel()
	folders := vectorFolders(true)
	folders[1].Messages[0].Flags = append(folders[1].Messages[0].Flags, imap.KeywordMuted)
	srv := imaptest.NewServer(t, imaptest.WithFolders(folders))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	for _, row := range got.Conversations {
		want := row.Latest.UID == 2 // the A-B-C thread, C in Sent muted
		if row.Muted != want {
			t.Errorf("row led by %d: muted %v, want %v", row.Latest.UID, row.Muted, want)
		}
	}
}

// TestConversations_ListMutesUnwatched: a reply to a muted conversation
// that arrived while nothing watched is muted when the list loads, so its
// row is read.
func TestConversations_ListMutesUnwatched(t *testing.T) {
	t.Parallel()
	folders := vectorFolders(true)
	folders[0].Messages[0].Flags = append(folders[0].Messages[0].Flags, imap.KeywordMuted) // A
	srv := imaptest.NewServer(t, imaptest.WithFolders(folders))
	defer srv.Close()
	s := newConvSetupWith(t, map[string]*imaptest.Server{"acct1": srv}, WithMuter(live.NewMuter()))

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if len(got.Conversations) == 0 || got.Conversations[0].Latest.UID != 2 {
		t.Fatalf("rows = %v, want the A-B-C thread first", rowSummary(got.Conversations))
	}
	if thread := got.Conversations[0]; thread.Unread || !thread.Muted {
		t.Errorf("thread row unread %v muted %v, want read and muted", thread.Unread, thread.Muted)
	}
	for _, m := range srv.MessagesIn("INBOX") {
		if m.UID == 2 && (!slices.Contains(m.Flags, `\Seen`) || !slices.Contains(m.Flags, imap.KeywordMuted)) {
			t.Errorf("B's flags = %v, want \\Seen and $Muted", m.Flags)
		}
	}
}
