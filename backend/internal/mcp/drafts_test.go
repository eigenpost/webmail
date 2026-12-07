package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

const originalRaw = "From: Bob <bob@example.org>\r\nTo: alice@example.com, dave@example.net\r\nCc: carol@example.net\r\n" +
	"Subject: Lunch\r\nDate: Mon, 2 Nov 2026 10:00:00 +0100\r\nMessage-ID: <orig@example.org>\r\nReferences: <root@example.org>\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n\r\nLunch?\r\n\r\nAt 12\r\n"

func draftFolders() []imaptest.Folder {
	folders := inbox(imaptest.Message{
		UID: 3, Subject: "Lunch", From: []string{"Bob <bob@example.org>"}, To: []string{"alice@example.com"},
		Date: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), MessageID: "orig@example.org", Body: originalRaw,
	})
	return folders
}

// stored is a draft as the mail server keeps it.
type stored struct {
	header mail.Header
	text   string
	flags  []string
}

func (f *fixture) draft(uid uint32) stored {
	f.t.Helper()
	for _, m := range f.srv.MessagesIn("Drafts") {
		if m.UID != uid {
			continue
		}
		r, err := mail.CreateReader(bytes.NewReader([]byte(m.Body)))
		if err != nil {
			f.t.Fatal(err)
		}
		out := stored{header: r.Header, flags: m.Flags}
		for {
			p, err := r.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				f.t.Fatal(err)
			}
			if _, ok := p.Header.(*mail.InlineHeader); ok {
				b, err := io.ReadAll(p.Body)
				if err != nil {
					f.t.Fatal(err)
				}
				out.text = strings.ReplaceAll(string(b), "\r\n", "\n")
			}
		}
		return out
	}
	f.t.Fatalf("no draft %d in Drafts", uid)
	return stored{}
}

func (f *fixture) hasDraft(uid uint32) bool {
	return slices.ContainsFunc(f.srv.MessagesIn("Drafts"), func(m imaptest.Message) bool { return m.UID == uid })
}

func TestToolsList_DraftConnectionHasTheDraftTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := f.client(draftSecret).ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "create_draft") || !slices.Contains(names, "update_draft") || len(names) != 7 {
		t.Fatalf("tools = %v", names)
	}
}

func TestDraftTools_RefusedForARead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, draftFolders())
	s := f.client(readSecret)
	wantRefused(t, call(t, s, "create_draft", map[string]any{"account": accountA, "kind": "new", "text": "Hi"}, nil), reasonPermission)
	wantRefused(t, call(t, s, "update_draft", map[string]any{"account": accountA, "uid": 1}, nil), reasonPermission)
	if len(f.srv.MessagesIn("Drafts")) != 0 {
		t.Fatal("a read connection wrote a draft")
	}
}

func TestCreateDraft_New(t *testing.T) {
	t.Parallel()
	f := newFixture(t, draftFolders())
	sig := "sig-1"
	f.people.accounts[0].NewSignatureID = &sig
	f.signatures.signatures = []auth.Signature{{ID: sig, HTML: "<p><strong>Alice</strong></p>"}}
	var out draftOut
	call(t, f.client(draftSecret), "create_draft", map[string]any{
		"account": accountA, "kind": "new", "to": []string{"Bob <bob@example.org>"}, "subject": "Plan", "text": "Hi",
	}, &out)
	if out.Folder != "Drafts" || out.UID == 0 || !strings.HasPrefix(out.MessageID, "<") {
		t.Fatalf("result = %+v", out)
	}
	d := f.draft(out.UID)
	if got := d.header.Get("Subject"); got != "Plan" {
		t.Errorf("subject = %q", got)
	}
	if got := d.header.Get("To"); !strings.Contains(got, "bob@example.org") {
		t.Errorf("to = %q", got)
	}
	if got := d.header.Get("From"); !strings.Contains(got, "alice@example.com") {
		t.Errorf("from = %q", got)
	}
	if d.text != "Hi\n\n-- \nAlice" {
		t.Errorf("text = %q", d.text)
	}
	if !slices.Contains(d.flags, `\Draft`) {
		t.Errorf("flags = %v", d.flags)
	}
	rows := f.assistants.draftRows()
	if len(rows) != 1 || rows[0].ConnectionID != "conn-2" || rows[0].UID != out.UID || rows[0].UIDValidity != 9 || rows[0].Folder != "Drafts" || "<"+rows[0].MessageID+">" != out.MessageID {
		t.Fatalf("rows = %+v", rows)
	}
	entries := f.assistants.activity()
	if len(entries) != 1 || entries[0].Tool != "create_draft" || entries[0].DraftUID == nil || *entries[0].DraftUID != out.UID || entries[0].Folder != "Drafts" || entries[0].Outcome != auth.AssistantOK {
		t.Fatalf("activity = %+v", entries)
	}
}

func TestCreateDraft_RepliesAndForward(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		kind, to, cc, subject, text string
	}{
		{"reply", "bob@example.org", "", "Re: Lunch",
			"Sure.\n\nOn Mon, 2 Nov 2026 10:00:00 +0100, Bob wrote:\n> Lunch?\n>\n> At 12"},
		{"reply_all", "bob@example.org", "dave@example.net, carol@example.net", "Re: Lunch",
			"Sure.\n\nOn Mon, 2 Nov 2026 10:00:00 +0100, Bob wrote:\n> Lunch?\n>\n> At 12"},
		{"forward", "", "", "Fwd: Lunch",
			"Sure.\n\n---------- Forwarded message ----------\nFrom: Bob <bob@example.org>\nDate: Mon, 2 Nov 2026 10:00:00 +0100\nSubject: Lunch\nTo: alice@example.com, dave@example.net\nCc: carol@example.net\n\nLunch?\n\nAt 12"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			f := newFixture(t, draftFolders())
			var out draftOut
			call(t, f.client(draftSecret), "create_draft", map[string]any{
				"account": accountA, "kind": tt.kind, "folder": "INBOX", "uid": 3, "text": "Sure.",
			}, &out)
			d := f.draft(out.UID)
			addresses := func(field string) string {
				list, err := d.header.AddressList(field)
				if err != nil {
					t.Fatalf("%s: %v", field, err)
				}
				var s []string
				for _, a := range list {
					s = append(s, a.Address)
				}
				return strings.Join(s, ", ")
			}
			if got := addresses("To"); got != tt.to {
				t.Errorf("to = %q, want %q", got, tt.to)
			}
			if got := addresses("Cc"); got != tt.cc {
				t.Errorf("cc = %q, want %q", got, tt.cc)
			}
			if got := d.header.Get("Subject"); got != tt.subject {
				t.Errorf("subject = %q, want %q", got, tt.subject)
			}
			if got := d.header.Get("In-Reply-To"); got != "<orig@example.org>" {
				t.Errorf("In-Reply-To = %q", got)
			}
			if got := strings.Join(strings.Fields(d.header.Get("References")), " "); got != "<root@example.org> <orig@example.org>" {
				t.Errorf("References = %q", got)
			}
			if d.text != tt.text {
				t.Errorf("text = %q, want %q", d.text, tt.text)
			}
		})
	}
}

// Recipients the assistant gives replace the computed ones.
func TestCreateDraft_ReplyWithGivenRecipients(t *testing.T) {
	t.Parallel()
	f := newFixture(t, draftFolders())
	var out draftOut
	call(t, f.client(draftSecret), "create_draft", map[string]any{
		"account": accountA, "kind": "reply_all", "folder": "INBOX", "uid": 3, "text": "Sure.",
		"to": []string{"erin@example.com"}, "cc": []string{}, "subject": "Lunch on Friday",
	}, &out)
	d := f.draft(out.UID)
	if got := d.header.Get("To"); !strings.Contains(got, "erin@example.com") || strings.Contains(got, "bob@") {
		t.Errorf("to = %q", got)
	}
	if got := d.header.Get("Cc"); got != "" {
		t.Errorf("cc = %q, want none", got)
	}
	if got := d.header.Get("Subject"); got != "Lunch on Friday" {
		t.Errorf("subject = %q", got)
	}
}

func TestCreateDraft_Refusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t, draftFolders())
	s := f.client(draftSecret)
	wantRefused(t, call(t, s, "create_draft", map[string]any{"account": accountA, "kind": "reply", "folder": "INBOX", "uid": 99}, nil), reasonNotFound)
	for _, args := range []map[string]any{
		{"account": accountA, "kind": "draft"},
		{"account": accountA, "kind": "reply"},
		{"account": accountA, "kind": "new", "to": []string{"not an address"}},
	} {
		if r := wantRefused(t, call(t, s, "create_draft", args, nil), ""); r.Message == "" {
			t.Errorf("%v: no message", args)
		}
	}
	if len(f.srv.MessagesIn("Drafts")) != 0 {
		t.Fatal("a refused call wrote a draft")
	}
}

func TestUpdateDraft_OwnDraftChangesInPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, draftFolders())
	s := f.client(draftSecret)
	var created, updated draftOut
	call(t, s, "create_draft", map[string]any{"account": accountA, "kind": "reply", "folder": "INBOX", "uid": 3, "text": "Sure."}, &created)
	call(t, s, "update_draft", map[string]any{"account": accountA, "uid": created.UID, "text": "Yes, at 12.", "bcc": []string{"bob@example.com"}}, &updated)
	if updated.UID == created.UID || updated.Folder != "Drafts" || updated.MessageID == created.MessageID {
		t.Fatalf("created %+v, updated %+v", created, updated)
	}
	if f.hasDraft(created.UID) {
		t.Error("the old version is still there")
	}
	d := f.draft(updated.UID)
	if d.text != "Yes, at 12." || d.header.Get("Subject") != "Re: Lunch" || d.header.Get("In-Reply-To") != "<orig@example.org>" {
		t.Errorf("updated draft: text %q, subject %q, In-Reply-To %q", d.text, d.header.Get("Subject"), d.header.Get("In-Reply-To"))
	}
	if !strings.Contains(d.header.Get("To"), "bob@example.org") || !strings.Contains(d.header.Get("Bcc"), "bob@example.com") {
		t.Errorf("to %q, bcc %q", d.header.Get("To"), d.header.Get("Bcc"))
	}
	rows := f.assistants.draftRows()
	if len(rows) != 1 || rows[0].UID != updated.UID || "<"+rows[0].MessageID+">" != updated.MessageID {
		t.Fatalf("rows = %+v", rows)
	}
	entries := f.assistants.activity()
	last := entries[len(entries)-1]
	if last.Tool != "update_draft" || last.DraftUID == nil || *last.DraftUID != updated.UID || last.Outcome != auth.AssistantOK {
		t.Fatalf("activity = %+v", last)
	}

	// Without text the body stays, and it can be updated again.
	var again draftOut
	call(t, s, "update_draft", map[string]any{"account": accountA, "uid": updated.UID, "subject": "Lunch Friday"}, &again)
	if d := f.draft(again.UID); d.text != "Yes, at 12." || d.header.Get("Subject") != "Lunch Friday" {
		t.Errorf("second update: text %q, subject %q", d.text, d.header.Get("Subject"))
	}
}

// drafts is the app's drafts endpoints on the fixture's mail server.
func (f *fixture) drafts() http.Handler {
	return api.NewDraftHandlers(func(ctx context.Context, accountID string) (imap.Engine, error) {
		s, err := connect(ctx, f.t, f.srv, accountID)
		if err != nil {
			return nil, err
		}
		return s, nil
	}, f.locks)
}

func (f *fixture) rest(method, path, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.drafts().ServeHTTP(rec, req)
	return rec
}

func TestUpdateDraft_NotOwn(t *testing.T) {
	t.Parallel()
	t.Run("edited in the app since", func(t *testing.T) {
		f := newFixture(t, draftFolders())
		s := f.client(draftSecret)
		var created draftOut
		call(t, s, "create_draft", map[string]any{"account": accountA, "kind": "new", "to": []string{"bob@example.org"}, "text": "Hi"}, &created)

		rec := f.rest(http.MethodPut, "/api/v1/accounts/"+accountA+"/drafts/"+strconv.Itoa(int(created.UID)), `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"Hi, edited"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("REST replace: %d %s", rec.Code, rec.Body.String())
		}
		var replaced struct {
			UID uint32 `json:"uid"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &replaced); err != nil {
			t.Fatal(err)
		}

		// The person's version is theirs; the assistant's is gone.
		wantRefused(t, call(t, s, "update_draft", map[string]any{"account": accountA, "uid": replaced.UID, "text": "Hi again"}, nil), reasonNotOwn)
		wantRefused(t, call(t, s, "update_draft", map[string]any{"account": accountA, "uid": created.UID, "text": "Hi again"}, nil), reasonNotFound)
		if d := f.draft(replaced.UID); d.text != "Hi, edited" {
			t.Errorf("the person's draft changed: %q", d.text)
		}
		if rows := f.assistants.draftRows(); len(rows) != 0 {
			t.Errorf("rows = %+v, want the gone draft's row dropped", rows)
		}
	})
	t.Run("saved by the app", func(t *testing.T) {
		f := newFixture(t, draftFolders())
		rec := f.rest(http.MethodPost, "/api/v1/accounts/"+accountA+"/drafts", `{"from":"alice@example.com","textBody":"Mine"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("REST save: %d %s", rec.Code, rec.Body.String())
		}
		var saved struct {
			UID uint32 `json:"uid"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, call(t, f.client(draftSecret), "update_draft", map[string]any{"account": accountA, "uid": saved.UID, "text": "Theirs"}, nil), reasonNotOwn)
		if d := f.draft(saved.UID); d.text != "Mine" {
			t.Errorf("the app's draft changed: %q", d.text)
		}
	})
	t.Run("another connection's", func(t *testing.T) {
		f := newFixture(t, draftFolders())
		s := f.client(draftSecret)
		var created draftOut
		call(t, s, "create_draft", map[string]any{"account": accountA, "kind": "new", "text": "Hi"}, &created)
		f.assistants.mu.Lock()
		f.assistants.drafts[0].ConnectionID = "conn-other"
		f.assistants.mu.Unlock()
		wantRefused(t, call(t, s, "update_draft", map[string]any{"account": accountA, "uid": created.UID, "text": "x"}, nil), reasonNotOwn)
	})
}

func TestSearchMessages_SkippedIsAlwaysThere(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox(msg(1, "Hi", "bob@example.org", false, plainBody("Hi", "hello"))))
	var out struct {
		Skipped []string `json:"skipped"`
	}
	res := call(t, f.client(readSecret), "search_messages", map[string]any{"account": accountA, "folder": "INBOX", "filters": map[string]any{"unread": true}}, &out)
	if out.Skipped == nil || len(out.Skipped) != 0 {
		t.Fatalf("skipped = %#v in %+v", out.Skipped, res.StructuredContent)
	}
	if got := skippedNames([]imap.SearchFilter{imap.SearchFilterSince, imap.SearchFilterLarger, imap.SearchFilterFrom}); !slices.Equal(got, []string{"after", "largerThan", "from"}) {
		t.Fatalf("skippedNames = %v", got)
	}
}
