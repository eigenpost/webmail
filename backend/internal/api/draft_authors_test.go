package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// fakeDraftAuthors has one assistant draft and counts its reads.
type fakeDraftAuthors struct {
	rows  []auth.AssistantDraft
	reads int
}

func (f *fakeDraftAuthors) Drafts(_ context.Context, userID, accountID string) ([]auth.AssistantDraft, error) {
	f.reads++
	if userID != "user1" || accountID != "acct1" {
		return nil, nil
	}
	return f.rows, nil
}

func draftRaw(subject, messageID string) string {
	return "From: alice@example.com\r\nTo: bob@example.org\r\nSubject: " + subject + "\r\nMessage-ID: <" + messageID +
		">\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHi"
}

func TestMadeBy_OnTheAssistantsDraftOnly(t *testing.T) {
	t.Parallel()
	date := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			{UID: 1, Subject: "Hi", From: []string{"bob@example.org"}, Date: date, MessageID: "in@example.org", Body: draftRaw("Hi", "in@example.org")},
		}},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 9, RealFetch: true, Attributes: []string{`\Drafts`}, Messages: []imaptest.Message{
			{UID: 4, Subject: "By the assistant", Date: date, MessageID: "a@example.com", Flags: []string{`\Draft`, `\Seen`}, Body: draftRaw("By the assistant", "a@example.com")},
			{UID: 5, Subject: "By the app", Date: date, MessageID: "b@example.com", Flags: []string{`\Draft`, `\Seen`}, Body: draftRaw("By the app", "b@example.com")},
		}},
	}))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	authors := &fakeDraftAuthors{rows: []auth.AssistantDraft{{
		ConnectionID: "conn-2", ConnectionName: "Claude", AccountID: "acct1", Folder: "Drafts", UIDValidity: 9, UID: 4, MessageID: "a@example.com",
	}}}
	h := NewImapHandlers(resolve, WithDraftAuthors(authors))
	get := func(path string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: "user1"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		UID    uint32          `json:"uid"`
		MadeBy *madeByResponse `json:"madeBy"`
	}

	var list struct {
		Messages []row `json:"messages"`
	}
	get("/api/v1/accounts/acct1/folders/Drafts/messages", &list)
	made := map[uint32]*madeByResponse{}
	for _, m := range list.Messages {
		made[m.UID] = m.MadeBy
	}
	if len(made) != 2 || made[4] == nil || *made[4] != (madeByResponse{ConnectionID: "conn-2", Name: "Claude"}) || made[5] != nil {
		t.Fatalf("list madeBy = %+v", made)
	}
	if authors.reads != 1 {
		t.Errorf("draft rows read %d times for one list, want 1", authors.reads)
	}

	// A folder without drafts doesn't read the rows at all.
	authors.reads = 0
	get("/api/v1/accounts/acct1/folders/INBOX/messages", &list)
	if authors.reads != 0 || list.Messages[0].MadeBy != nil {
		t.Errorf("INBOX: reads %d, madeBy %+v", authors.reads, list.Messages[0].MadeBy)
	}

	for _, tt := range []struct {
		path string
		want bool
	}{
		{"/api/v1/accounts/acct1/folders/Drafts/messages/4/structure", true},
		{"/api/v1/accounts/acct1/folders/Drafts/messages/4/structure?uidValidity=9", true},
		{"/api/v1/accounts/acct1/folders/Drafts/messages/5/structure", false},
	} {
		var st struct {
			MadeBy *madeByResponse `json:"madeBy"`
		}
		get(tt.path, &st)
		if (st.MadeBy != nil) != tt.want || (tt.want && st.MadeBy.Name != "Claude") {
			t.Errorf("%s: madeBy %+v, want present %v", tt.path, st.MadeBy, tt.want)
		}
	}

	var search struct {
		Results []struct {
			Message row `json:"message"`
		} `json:"results"`
	}
	get("/api/v1/accounts/acct1/search?folder=Drafts&q=assistant", &search)
	if len(search.Results) == 0 {
		t.Fatal("search found nothing")
	}
	for _, r := range search.Results {
		if (r.Message.MadeBy != nil) != (r.Message.UID == 4) {
			t.Errorf("search row %d madeBy %+v", r.Message.UID, r.Message.MadeBy)
		}
	}
}

func TestMadeByMessage_NeedsTheMessageIDWithoutUIDValidity(t *testing.T) {
	t.Parallel()
	marks := draftMarks{{"Drafts", 9, 4}: {ConnectionID: "c", ConnectionName: "Claude", MessageID: "a@example.com"}}
	if marks.madeByMessage("Drafts", 0, 4, "<a@example.com>") == nil {
		t.Error("same Message-ID: not marked")
	}
	if marks.madeByMessage("Drafts", 0, 4, "<other@example.com>") != nil {
		t.Error("another Message-ID: marked")
	}
	if marks.madeByMessage("Drafts", 10, 4, "<a@example.com>") != nil {
		t.Error("another UIDVALIDITY: marked")
	}
	var none draftMarks
	if none.madeBy("Drafts", 9, 4) != nil {
		t.Error("no marks: marked")
	}
}
