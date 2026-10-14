package imap

import (
	"context"
	"errors"
	"fmt"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/imapio/imapio/backend/internal/imap/imaptest"
	"strings"
	"testing"
	"time"
)

// TestListMessages_Mapping is a table-driven test for Session.ListMessages
// against the fake IMAP server harness (fake_server_test.go's withFolders
// option, extended by T010 with per-folder fakeFolder.Messages), per
// tasks.md T010.
//
// NOTE (2026-07-24): ListMessages is not implemented yet — it lands in T015
// (backend/internal/imap/messages.go). Per tasks.md's TDD instruction ("Write
// these first; they should fail until the corresponding implementation task
// lands"), this file is written now against the contract
// (contracts/engine.go.md: `ListMessages(ctx context.Context, folder string,
// window FetchWindow) ([]MessageSummary, error)`) even though
// `(*Session).ListMessages` does not exist yet. Because Go compiles a
// package as a whole, this causes the entire internal/imap package to fail
// to build/vet/test (not just this file) until T015 lands — that is
// expected and is the intended "red" state of this test, matching T009's
// folders_test.go before T014 landed.
func TestListMessages_Mapping(t *testing.T) {
	date := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)

	tests := []struct {
		name     string
		messages []fakeMessage
		want     []MessageSummary
	}{
		{
			name: "multiple messages with envelope/flags/size",
			messages: []fakeMessage{
				{
					UID:       1,
					From:      []string{"Alice <alice@example.com>"},
					To:        []string{"Bob <bob@example.com>"},
					Subject:   "First message",
					Date:      date,
					MessageID: "msg1@example.com",
					Flags:     []string{`\Seen`},
					Body:      "Subject: First message\r\n\r\nHello from Alice.\r\n",
				},
				{
					UID:       2,
					From:      []string{"Carol <carol@example.com>"},
					To:        []string{"Bob <bob@example.com>"},
					Subject:   "Second message",
					Date:      date.Add(time.Hour),
					MessageID: "msg2@example.com",
					Flags:     []string{`\Seen`, `\Flagged`},
					Body:      "Subject: Second message\r\n\r\nHi again.\r\n",
				},
			},
			// want is most-recent-first by Envelope.Date: UID 2 (date+1h)
			// sorts ahead of UID 1 (date) even though UID 1 was fetched
			// first (Seq 1) — ListMessages must not conflate FETCH/UID
			// order with date order.
			want: []MessageSummary{
				{
					UID: 2, Seq: 2,
					Envelope: Envelope{From: []Address{{Name: "Carol", Mailbox: "carol", Host: "example.com"}}, To: []Address{{Name: "Bob", Mailbox: "bob", Host: "example.com"}}, Subject: "Second message", Date: date.Add(time.Hour), MessageID: "msg2@example.com"},
					Flags:    []string{`\Seen`, `\Flagged`},
					Size:     uint32(len("Subject: Second message\r\n\r\nHi again.\r\n")),
					Snippet:  "Hi again.",
				},
				{
					UID: 1, Seq: 1,
					Envelope: Envelope{From: []Address{{Name: "Alice", Mailbox: "alice", Host: "example.com"}}, To: []Address{{Name: "Bob", Mailbox: "bob", Host: "example.com"}}, Subject: "First message", Date: date, MessageID: "msg1@example.com"},
					Flags:    []string{`\Seen`},
					Size:     uint32(len("Subject: First message\r\n\r\nHello from Alice.\r\n")),
					Snippet:  "Hello from Alice.",
				},
			},
		},
		{
			name:     "empty folder returns empty, not nil-panicking, slice",
			messages: nil,
			want:     []MessageSummary{},
		},
		{
			// research.md §21 regression test: a single-part quoted-printable
			// HTML message (no MIME multipart structure at all) -- confirmed
			// live against a real message shaped exactly like this. Before
			// the fix, BODY[TEXT] alone gave no way to see this message's
			// Content-Type/Content-Transfer-Encoding (both live only in the
			// top-level headers BODY[TEXT] excludes), so the snippet showed
			// raw, undecoded markup instead of "Hi Alice, ...".
			name: "single-part quoted-printable HTML message snippet is decoded and HTML-stripped",
			messages: []fakeMessage{
				{
					UID:     1,
					From:    []string{"Zoom <no-reply@zoom.example>"},
					To:      []string{"alice@example.org"},
					Subject: "New Zoom Sign-in Detected",
					Date:    date,
					Flags:   []string{`\Seen`},
					Body: "Subject: New Zoom Sign-in Detected\r\n" +
						"Content-Type: text/html; charset=utf-8\r\n" +
						"Content-Transfer-Encoding: quoted-printable\r\n" +
						"\r\n" +
						"<!DOCTYPE html><html><body><p>Hi Alice, we detected a new sign-in " +
						"to your Zoom account from a new device on Caf=C3=A9 wifi.</p></body></html>",
				},
			},
			want: []MessageSummary{
				{
					UID: 1, Seq: 1,
					Envelope: Envelope{From: []Address{{Name: "Zoom", Mailbox: "no-reply", Host: "zoom.example"}}, To: []Address{{Mailbox: "alice", Host: "example.org"}}, Subject: "New Zoom Sign-in Detected", Date: date},
					Flags:    []string{`\Seen`},
					Size: uint32(len("Subject: New Zoom Sign-in Detected\r\n" +
						"Content-Type: text/html; charset=utf-8\r\n" +
						"Content-Transfer-Encoding: quoted-printable\r\n" +
						"\r\n" +
						"<!DOCTYPE html><html><body><p>Hi Alice, we detected a new sign-in " +
						"to your Zoom account from a new device on Caf=C3=A9 wifi.</p></body></html>")),
					Snippet: "Hi Alice, we detected a new sign-in to your Zoom account from a new device on Café wifi.",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      uint32(len(tt.messages)),
					Messages:    tt.messages,
				},
			}))
			defer srv.Close()

			s := &Session{}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v, want nil", err)
			}
			defer s.Close(context.Background())

			got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
			if err != nil {
				t.Fatalf("ListMessages() error = %v, want nil", err)
			}

			if got == nil {
				t.Fatalf("ListMessages() returned nil slice, want non-nil (possibly empty) slice")
			}

			assertMessageSummariesEqual(t, got, tt.want)
		})
	}
}

// TestListMessages_FetchWindowPagination configures several messages sharing
// the same envelope date and confirms FetchWindow{Limit, Before, BeforeDate}
// bounds the returned set to the expected subset, tie-breaking on UID per
// the sort's own tiebreak rule (messages.go).
//
// Approach: the fake server's fakeFolder.Messages are configured in
// descending-UID (most-recent-first) order, matching the Engine contract
// ("most recent first"). The fake server's UID-set matching
// (fake_server_test.go's matchesSet/parseSetMember) is a pragmatic subset of
// real IMAP sequence-set grammar — it supports "N", "N:M", and "N:*"
// (comma-separated) — so this test only requires ListMessages to translate
// FetchWindow into a UID range the fake server can parse (e.g. "1:<Before-1>"
// for a UID FETCH), not to implement full IMAP SEARCH semantics. Given
// messages with UIDs 5,4,3,2,1 (newest=5) all sharing one date, cursoring on
// (date, Before=4) with Limit=2 should yield UIDs {3,2} (strictly older than
// the cursor by the tiebreak, most recent first, bounded to Limit entries).
func TestListMessages_FetchWindowPagination(t *testing.T) {
	sharedDate := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	messages := []fakeMessage{
		{UID: 5, Subject: "five", Date: sharedDate, Body: "five-body"},
		{UID: 4, Subject: "four", Date: sharedDate, Body: "four-body"},
		{UID: 3, Subject: "three", Date: sharedDate, Body: "three-body"},
		{UID: 2, Subject: "two", Date: sharedDate, Body: "two-body"},
		{UID: 1, Subject: "one", Date: sharedDate, Body: "one-body"},
	}

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      uint32(len(messages)),
			Messages:    messages,
		},
	}), withCapabilities(sortCapableFakeServerCapabilities))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 2, Before: 4, BeforeDate: &sharedDate})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}

	wantUIDs := []uint32{3, 2}
	if len(got) != len(wantUIDs) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(wantUIDs), got)
	}
	for i, wantUID := range wantUIDs {
		if got[i].UID != wantUID {
			t.Errorf("message[%d].UID = %d, want %d (got=%+v)", i, got[i].UID, wantUID, got)
		}
	}
}

// TestListMessages_FetchWindowPagination_SurvivesUIDDateMismatch is the
// regression test for the bug this cursor design fixes: a UID-only cursor
// (the pre-fix behavior) silently drops or duplicates messages once a
// folder contains a message whose UID doesn't track its date — exactly what
// happens when a message is moved/copied/restored into a folder (real IMAP
// servers assign a fresh UID on arrival, unrelated to the message's own
// Date: header). Here UID 1 (lowest) is deliberately given the *newest*
// date — as if it had just been restored from Trash — while UIDs 5..2 keep
// older, chronologically-ordered dates. A UID-only cursor of Before=<min
// loaded UID> would clamp everything to "UID < 1" (nothing left) the moment
// UID 1 was ever fetched, even though older messages remain. The compound
// (date, uid) cursor must instead keep paginating by date and page through
// all five messages with no gaps or repeats.
func TestListMessages_FetchWindowPagination_SurvivesUIDDateMismatch(t *testing.T) {
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	messages := []fakeMessage{
		{UID: 1, Subject: "restored-newest", Date: base.Add(4 * time.Hour), Body: "b1"},
		{UID: 5, Subject: "five", Date: base.Add(3 * time.Hour), Body: "b5"},
		{UID: 4, Subject: "four", Date: base.Add(2 * time.Hour), Body: "b4"},
		{UID: 3, Subject: "three", Date: base.Add(1 * time.Hour), Body: "b3"},
		{UID: 2, Subject: "two", Date: base, Body: "b2"},
	}

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      uint32(len(messages)),
			Messages:    messages,
		},
	}), withCapabilities(sortCapableFakeServerCapabilities))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// Date order, newest first: UID 1 (restored), 5, 4, 3, 2.
	wantOrder := []uint32{1, 5, 4, 3, 2}

	var got []MessageSummary
	win := FetchWindow{Limit: 2}
	for {
		page, _, err := s.ListMessages(ctx, "INBOX", win)
		if err != nil {
			t.Fatalf("ListMessages() error = %v, want nil", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, page...)
		last := page[len(page)-1]
		lastDate := last.Envelope.Date
		win = FetchWindow{Limit: 2, Before: last.UID, BeforeDate: &lastDate}
	}

	if len(got) != len(wantOrder) {
		t.Fatalf("paginated through %d messages, want %d\n got: %+v", len(got), len(wantOrder), got)
	}
	for i, wantUID := range wantOrder {
		if got[i].UID != wantUID {
			t.Errorf("message[%d].UID = %d, want %d (got=%+v)", i, got[i].UID, wantUID, got)
		}
	}
}

// sortCapableFakeServerCapabilities extends defaultFakeCapabilities with
// SORT (RFC 5256), for tests exercising ListMessages' cheap-enumerate path
// (messages.go's sortedUIDsNewestFirst/windowSortedUIDs, research.md §20).
var sortCapableFakeServerCapabilities = append(append([]string{}, defaultFakeCapabilities...), "SORT")

// TestListMessages_SortPath_Pagination mirrors
// TestListMessages_FetchWindowPagination exactly, but against a server that
// advertises SORT, proving the cheap-enumerate-then-bounded-fetch path
// (research.md §20) produces the identical paginated result the full-scan
// path already did.
func TestListMessages_SortPath_Pagination(t *testing.T) {
	sharedDate := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	messages := []fakeMessage{
		{UID: 5, Subject: "five", Date: sharedDate, Body: "five-body"},
		{UID: 4, Subject: "four", Date: sharedDate, Body: "four-body"},
		{UID: 3, Subject: "three", Date: sharedDate, Body: "three-body"},
		{UID: 2, Subject: "two", Date: sharedDate, Body: "two-body"},
		{UID: 1, Subject: "one", Date: sharedDate, Body: "one-body"},
	}

	srv := newFakeIMAPServer(t,
		withCapabilities(sortCapableFakeServerCapabilities),
		withFolders([]fakeFolder{
			{
				Name:        "INBOX",
				Delimiter:   "/",
				Attributes:  []string{`\HasNoChildren`},
				UIDValidity: 1,
				Exists:      uint32(len(messages)),
				Messages:    messages,
			},
		}),
	)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 2, Before: 4, BeforeDate: &sharedDate})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}

	wantUIDs := []uint32{3, 2}
	if len(got) != len(wantUIDs) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(wantUIDs), got)
	}
	for i, wantUID := range wantUIDs {
		if got[i].UID != wantUID {
			t.Errorf("message[%d].UID = %d, want %d (got=%+v)", i, got[i].UID, wantUID, got)
		}
	}
}

// TestListMessages_SortPath_SurvivesUIDDateMismatch is
// TestListMessages_FetchWindowPagination_SurvivesUIDDateMismatch's exact
// scenario (a restored/moved message whose UID doesn't track its Date)
// against a SORT-capable server -- the whole reason research.md §20 chose
// UID SORT over a cheaper but UID-order-only enumeration: a real server's
// SORT (REVERSE DATE) is defined to order by envelope date regardless of
// UID, so this must keep paginating correctly through all five messages
// with no gaps or repeats, exactly like the full-scan fallback already does.
func TestListMessages_SortPath_SurvivesUIDDateMismatch(t *testing.T) {
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	messages := []fakeMessage{
		{UID: 1, Subject: "restored-newest", Date: base.Add(4 * time.Hour), Body: "b1"},
		{UID: 5, Subject: "five", Date: base.Add(3 * time.Hour), Body: "b5"},
		{UID: 4, Subject: "four", Date: base.Add(2 * time.Hour), Body: "b4"},
		{UID: 3, Subject: "three", Date: base.Add(1 * time.Hour), Body: "b3"},
		{UID: 2, Subject: "two", Date: base, Body: "b2"},
	}

	srv := newFakeIMAPServer(t,
		withCapabilities(sortCapableFakeServerCapabilities),
		withFolders([]fakeFolder{
			{
				Name:        "INBOX",
				Delimiter:   "/",
				Attributes:  []string{`\HasNoChildren`},
				UIDValidity: 1,
				Exists:      uint32(len(messages)),
				Messages:    messages,
			},
		}),
	)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// Date order, newest first: UID 1 (restored), 5, 4, 3, 2 -- identical
	// expectation to the full-scan version of this test.
	wantOrder := []uint32{1, 5, 4, 3, 2}

	var got []MessageSummary
	win := FetchWindow{Limit: 2}
	for {
		page, _, err := s.ListMessages(ctx, "INBOX", win)
		if err != nil {
			t.Fatalf("ListMessages() error = %v, want nil", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, page...)
		last := page[len(page)-1]
		lastDate := last.Envelope.Date
		win = FetchWindow{Limit: 2, Before: last.UID, BeforeDate: &lastDate}
	}

	if len(got) != len(wantOrder) {
		t.Fatalf("paginated through %d messages, want %d\n got: %+v", len(got), len(wantOrder), got)
	}
	for i, wantUID := range wantOrder {
		if got[i].UID != wantUID {
			t.Errorf("message[%d].UID = %d, want %d (got=%+v)", i, got[i].UID, wantUID, got)
		}
	}
}

// TestListMessages_SortPath_FallsBackWhenCursorUIDNotFound exercises
// windowSortedUIDs' ok=false branch (research.md §20): the requested cursor
// (window.Before) no longer corresponds to any UID the server's fresh SORT
// response reports -- as if that message were moved/expunged between two
// page loads. ListMessages must still return the page that follows the
// cursor's (date, UID) position, not error or silently return nothing, and
// without FETCHing the whole folder (specs/011 B9).
func TestListMessages_SortPath_FallsBackWhenCursorUIDNotFound(t *testing.T) {
	sharedDate := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	messages := []fakeMessage{
		{UID: 5, Subject: "five", Date: sharedDate, Body: "five-body"},
		{UID: 4, Subject: "four", Date: sharedDate, Body: "four-body"},
		{UID: 3, Subject: "three", Date: sharedDate, Body: "three-body"},
		{UID: 2, Subject: "two", Date: sharedDate, Body: "two-body"},
		{UID: 1, Subject: "one", Date: sharedDate, Body: "one-body"},
	}

	srv := newFakeIMAPServer(t,
		withCapabilities(sortCapableFakeServerCapabilities),
		withFolders([]fakeFolder{
			{
				Name:        "INBOX",
				Delimiter:   "/",
				Attributes:  []string{`\HasNoChildren`},
				UIDValidity: 1,
				Exists:      uint32(len(messages)),
				Messages:    messages,
			},
		}),
	)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	// UID 999 was never a real message in this folder -- simulates a cursor
	// pointing at a message expunged since the previous page was loaded.
	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 2, Before: 999, BeforeDate: &sharedDate})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	assertNoWholeFolderFetch(t, srv)

	wantUIDs := []uint32{5, 4}
	if len(got) != len(wantUIDs) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(wantUIDs), got)
	}
	for i, wantUID := range wantUIDs {
		if got[i].UID != wantUID {
			t.Errorf("message[%d].UID = %d, want %d (got=%+v)", i, got[i].UID, wantUID, got)
		}
	}
}

// assertNoWholeFolderFetch fails if srv received any FETCH of "1:*" -- a
// page must FETCH only its own messages (specs/011 research.md R4, B9).
func assertNoWholeFolderFetch(t *testing.T, srv *fakeIMAPServer) {
	t.Helper()
	for _, line := range srv.Lines() {
		if strings.Contains(strings.ToUpper(line), "FETCH") && strings.Contains(line, "1:*") {
			t.Errorf("whole-folder FETCH sent: %q", line)
		}
	}
}

// TestListMessages_SortPath_MissingCursorResumes: the cursor message is
// deleted between two page loads (B9). The next page continues where that
// message stood -- no gap, no repeat -- and nothing FETCHes "1:*".
func TestListMessages_SortPath_MissingCursorResumes(t *testing.T) {
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	// Date order, newest first: 1 (restored, high date), 7, 6, 5, 4, 3, 2.
	distinct := []fakeMessage{
		{UID: 1, Date: base.Add(6 * time.Hour), Body: "b"},
		{UID: 2, Date: base, Body: "b"},
		{UID: 3, Date: base.Add(1 * time.Hour), Body: "b"},
		{UID: 4, Date: base.Add(2 * time.Hour), Body: "b"},
		{UID: 5, Date: base.Add(3 * time.Hour), Body: "b"},
		{UID: 6, Date: base.Add(4 * time.Hour), Body: "b"},
		{UID: 7, Date: base.Add(5 * time.Hour), Body: "b"},
	}
	// All one date: the fake's SORT keeps folder order for ties, which here
	// is ascending UID like a real server's sequence-number tiebreak.
	var tied []fakeMessage
	for uid := uint32(1); uid <= 6; uid++ {
		tied = append(tied, fakeMessage{UID: uid, Date: base, Body: "b"})
	}

	tests := []struct {
		name        string
		messages    []fakeMessage
		withDate    bool // send beforeDate with the cursor, as the frontend does
		wantFirst   []uint32
		wantSecond  []uint32
		deleteAfter int // index into the first page of the row deleted before page 2
	}{
		{name: "distinct dates, UID-date mismatch", messages: distinct, withDate: true, wantFirst: []uint32{1, 7, 6}, wantSecond: []uint32{5, 4, 3}, deleteAfter: 2},
		{name: "tied dates, ascending tie order", messages: tied, withDate: true, wantFirst: []uint32{1, 2, 3}, wantSecond: []uint32{4, 5, 6}, deleteAfter: 2},
		{name: "tied dates, cursor mid-run", messages: tied, withDate: true, wantFirst: []uint32{1, 2}, wantSecond: []uint32{3, 4}, deleteAfter: 1},
		{name: "no beforeDate: next lower UID", messages: distinct, withDate: false, wantFirst: []uint32{1, 7, 6}, wantSecond: []uint32{5, 4, 3}, deleteAfter: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t,
				withCapabilities(sortCapableFakeServerCapabilities),
				withFolders([]fakeFolder{{
					Name: "INBOX", Delimiter: "/", UIDValidity: 1,
					Exists: uint32(len(tt.messages)), Messages: append([]fakeMessage(nil), tt.messages...),
				}}),
			)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			limit := len(tt.wantFirst)
			first, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: limit})
			if err != nil {
				t.Fatalf("first page: ListMessages() error = %v", err)
			}
			if got := summaryUIDs(first); fmt.Sprint(got) != fmt.Sprint(tt.wantFirst) {
				t.Fatalf("first page UIDs = %v, want %v", got, tt.wantFirst)
			}

			cursor := first[tt.deleteAfter]
			if !srv.RemoveFromOutside("INBOX", cursor.UID) {
				t.Fatalf("RemoveFromOutside(%d) = false", cursor.UID)
			}
			win := FetchWindow{Limit: len(tt.wantSecond), Before: cursor.UID}
			if tt.withDate {
				d := cursor.Envelope.Date
				win.BeforeDate = &d
			}
			second, _, err := s.ListMessages(ctx, "INBOX", win)
			if err != nil {
				t.Fatalf("second page: ListMessages() error = %v", err)
			}
			if got := summaryUIDs(second); fmt.Sprint(got) != fmt.Sprint(tt.wantSecond) {
				t.Errorf("second page UIDs = %v, want %v", got, tt.wantSecond)
			}
			assertNoWholeFolderFetch(t, srv)
		})
	}
}

// TestListMessages_WithoutUsableSORTIsBounded: with no SORT, or a SORT the
// server advertises but fails, a page FETCHes only window.Limit messages,
// never "1:*" (B9).
func TestListMessages_WithoutUsableSORTIsBounded(t *testing.T) {
	var messages []fakeMessage
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	for uid := uint32(1); uid <= 20; uid++ {
		messages = append(messages, fakeMessage{UID: uid, Date: base.Add(time.Duration(uid) * time.Minute), Body: "b"})
	}
	tests := []struct {
		name string
		opts []fakeServerOption
	}{
		{name: "no SORT capability"},
		{name: "SORT advertised but failing", opts: []fakeServerOption{
			withCapabilities(sortCapableFakeServerCapabilities),
			imaptest.WithFailCommand("UID SORT"),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]fakeServerOption{withFolders([]fakeFolder{{
				Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: uint32(len(messages)), Messages: messages,
			}})}, tt.opts...)
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			page, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 3})
			if err != nil {
				t.Fatalf("ListMessages() error = %v", err)
			}
			if got, want := summaryUIDs(page), []uint32{20, 19, 18}; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("page UIDs = %v, want %v", got, want)
			}
			if fetched := srv.FetchedUIDs(); len(fetched) != 3 {
				t.Errorf("FETCHed %d message(s), want 3: %v", len(fetched), fetched)
			}
			assertNoWholeFolderFetch(t, srv)
		})
	}
}

// summaryUIDs returns the UIDs of summaries, in order.
func summaryUIDs(summaries []MessageSummary) []uint32 {
	out := make([]uint32, 0, len(summaries))
	for _, m := range summaries {
		out = append(out, m.UID)
	}
	return out
}

// TestWindowSortedUIDs is a table-driven unit test for windowSortedUIDs in
// isolation -- no IMAP server needed, since it's a pure function over an
// already-ordered UID list (research.md §20).
func TestWindowSortedUIDs(t *testing.T) {
	tests := []struct {
		name        string
		orderedUIDs []uint32
		window      FetchWindow
		wantWindow  []uint32
		wantOK      bool
	}{
		{
			name:        "first page, limited",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{Limit: 2},
			wantWindow:  []uint32{5, 4},
			wantOK:      true,
		},
		{
			name:        "first page, unlimited (Limit=0 returns everything)",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{},
			wantWindow:  []uint32{5, 4, 3, 2, 1},
			wantOK:      true,
		},
		{
			name:        "subsequent page: starts right after the cursor UID's position",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{Limit: 2, Before: 4},
			wantWindow:  []uint32{3, 2},
			wantOK:      true,
		},
		{
			name:        "final page shorter than Limit",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{Limit: 2, Before: 2},
			wantWindow:  []uint32{1},
			wantOK:      true,
		},
		{
			name:        "cursor is the last element: next page is empty, not an error",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{Limit: 2, Before: 1},
			wantWindow:  []uint32{},
			wantOK:      true,
		},
		{
			name:        "cursor UID not present in orderedUIDs",
			orderedUIDs: []uint32{5, 4, 3, 2, 1},
			window:      FetchWindow{Limit: 2, Before: 999},
			wantWindow:  nil,
			wantOK:      false,
		},
		{
			name:        "empty mailbox",
			orderedUIDs: []uint32{},
			window:      FetchWindow{Limit: 2},
			wantWindow:  []uint32{},
			wantOK:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotWindow, gotOK := windowSortedUIDs(tt.orderedUIDs, tt.window)
			if gotOK != tt.wantOK {
				t.Fatalf("windowSortedUIDs() ok = %v, want %v", gotOK, tt.wantOK)
			}
			if !gotOK {
				return
			}
			if len(gotWindow) != len(tt.wantWindow) {
				t.Fatalf("windowSortedUIDs() = %v, want %v", gotWindow, tt.wantWindow)
			}
			for i := range gotWindow {
				if gotWindow[i] != tt.wantWindow[i] {
					t.Errorf("windowSortedUIDs()[%d] = %d, want %d (got=%v, want=%v)", i, gotWindow[i], tt.wantWindow[i], gotWindow, tt.wantWindow)
				}
			}
		})
	}
}

// TestListMessages_LiveRoundTripEveryCall proves ListMessages performs a
// live IMAP round trip on every call rather than caching results across
// calls (contracts/engine.go.md: "ListFolders and ListMessages MUST issue a
// live IMAP round-trip every call; this package MUST NOT cache results
// across calls in a way that could serve stale data as current"). Mirrors
// T009's TestListFolders_LiveRoundTripEveryCall.
func TestListMessages_LiveRoundTripEveryCall(t *testing.T) {
	initial := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "initial", Body: "initial-body"},
			},
		},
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

	first, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() [1] error = %v, want nil", err)
	}
	if len(first) != 1 || first[0].UID != 1 || first[0].Envelope.Subject != "initial" {
		t.Fatalf("ListMessages() [1] = %+v, want single message UID=1 Subject=initial", first)
	}

	// Reconfigure the server's message state directly (simulating an
	// external change on the IMAP server between calls) and confirm the
	// second call reflects it rather than returning a cached copy of the
	// first call's result.
	srv.SetFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      2,
			Messages: []fakeMessage{
				{UID: 2, Subject: "updated-newest", Body: "updated-body-2"},
				{UID: 1, Subject: "initial", Body: "initial-body"},
			},
		},
	})

	second, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() [2] error = %v, want nil", err)
	}
	if len(second) != 2 {
		t.Fatalf("ListMessages() [2] = %+v, want 2 messages (fresh round trip, not cached)", second)
	}
	found := false
	for _, m := range second {
		if m.UID == 2 && m.Envelope.Subject == "updated-newest" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListMessages() [2] = %+v, want new UID=2 message reflecting server-side change", second)
	}
}

// assertMessageSummariesEqual compares got against want field-by-field.
func assertMessageSummariesEqual(t *testing.T, got, want []MessageSummary) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got:  %+v\n want: %+v", len(got), len(want), got, want)
	}

	for i := range want {
		g, w := got[i], want[i]
		if g.UID != w.UID {
			t.Errorf("message[%d].UID = %d, want %d", i, g.UID, w.UID)
		}
		if g.Seq != w.Seq {
			t.Errorf("message[%d].Seq = %d, want %d", i, g.Seq, w.Seq)
		}
		if !addressSlicesEqual(g.Envelope.From, w.Envelope.From) {
			t.Errorf("message[%d].Envelope.From = %+v, want %+v", i, g.Envelope.From, w.Envelope.From)
		}
		if !addressSlicesEqual(g.Envelope.To, w.Envelope.To) {
			t.Errorf("message[%d].Envelope.To = %+v, want %+v", i, g.Envelope.To, w.Envelope.To)
		}
		if g.Envelope.Subject != w.Envelope.Subject {
			t.Errorf("message[%d].Envelope.Subject = %q, want %q", i, g.Envelope.Subject, w.Envelope.Subject)
		}
		if !g.Envelope.Date.Equal(w.Envelope.Date) {
			t.Errorf("message[%d].Envelope.Date = %v, want %v", i, g.Envelope.Date, w.Envelope.Date)
		}
		if g.Envelope.MessageID != w.Envelope.MessageID {
			t.Errorf("message[%d].Envelope.MessageID = %q, want %q", i, g.Envelope.MessageID, w.Envelope.MessageID)
		}
		if !stringSlicesEqual(g.Flags, w.Flags) {
			t.Errorf("message[%d].Flags = %v, want %v", i, g.Flags, w.Flags)
		}
		if g.Size != w.Size {
			t.Errorf("message[%d].Size = %d, want %d", i, g.Size, w.Size)
		}
		if g.Snippet != w.Snippet {
			t.Errorf("message[%d].Snippet = %q, want %q", i, g.Snippet, w.Snippet)
		}
	}
}

func addressSlicesEqual(a, b []Address) bool {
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

// TestListMessages_ArrivalOrderWithoutSORT covers servers without SORT
// (Gmail): messages come newest-arrival first (UID descending), the cursor
// is the UID alone, and each page FETCHes only its own messages -- never
// the whole folder, which never finished on a ~12,000-message Gmail INBOX.
func TestListMessages_ArrivalOrderWithoutSORT(t *testing.T) {
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	var messages []fakeMessage
	for uid := uint32(1); uid <= 7; uid++ {
		messages = append(messages, fakeMessage{UID: uid, Subject: fmt.Sprintf("m%d", uid), Date: base.Add(time.Duration(uid) * time.Hour), Body: "b"})
	}
	// A message restored late (highest UID) but with an old Date still
	// lists first: arrival order, as in Gmail's own UI.
	messages = append(messages, fakeMessage{UID: 8, Subject: "restored", Date: base.Add(-24 * time.Hour), Body: "b"})

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: uint32(len(messages)), Messages: messages,
	}})) // default capabilities: no SORT
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	var got []uint32
	win := FetchWindow{Limit: 3}
	for {
		page, _, err := s.ListMessages(ctx, "INBOX", win)
		if err != nil {
			t.Fatalf("ListMessages() error = %v", err)
		}
		if len(page) == 0 {
			break
		}
		if len(page) > 3 {
			t.Fatalf("page of %d messages, want at most 3", len(page))
		}
		for _, m := range page {
			got = append(got, m.UID)
		}
		last := page[len(page)-1]
		d := last.Envelope.Date
		win = FetchWindow{Limit: 3, Before: last.UID, BeforeDate: &d}
	}

	if want := []uint32{8, 7, 6, 5, 4, 3, 2, 1}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("paged UIDs = %v, want %v", got, want)
	}
	// 8 messages in pages of 3: every message fetched exactly once.
	if fetched := srv.FetchedUIDs(); len(fetched) != 8 {
		t.Fatalf("FETCHed %d message(s) across all pages, want 8: %v", len(fetched), fetched)
	}
}

// TestListMessages_ArrivalOrderCursorSurvivesDeletion: the UID cursor stays
// exact even after the cursor message itself is gone.
func TestListMessages_ArrivalOrderCursorSurvivesDeletion(t *testing.T) {
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 3,
		Messages: []fakeMessage{{UID: 2, Body: "b"}, {UID: 5, Body: "b"}, {UID: 9, Body: "b"}},
	}}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	// Cursor UID 7 never existed (or was deleted): continue below it.
	page, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10, Before: 7})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if len(page) != 2 || page[0].UID != 5 || page[1].UID != 2 {
		t.Fatalf("page = %+v, want UIDs 5, 2", page)
	}
}

// TestMapFetchMessageBuffer_SinglePartPreviewFromBodyStructure: when the
// server returns an empty HEADER.FIELDS section (Greenmail, for the quoted
// field names go-imap sends), a single-part quoted-printable message's
// preview is still decoded, using BODYSTRUCTURE's type and encoding.
func TestMapFetchMessageBuffer_SinglePartPreviewFromBodyStructure(t *testing.T) {
	qp := "Bonjour !\r\n\r\nQuick recap from today's caf=C3=A9 meeting.\r\n"
	tests := []struct {
		name    string
		headers string
		bs      imap.BodyStructure
		want    string
	}{
		{
			name: "empty header section, single-part QP structure",
			bs:   &imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"charset": "utf-8"}, Encoding: "QUOTED-PRINTABLE"},
			want: "café",
		},
		{
			name:    "header section present wins",
			headers: "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
			bs:      &imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Encoding: "7BIT"},
			want:    "café",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &imapclient.FetchMessageBuffer{
				UID:           1,
				BodyStructure: tt.bs,
				BodySection: []imapclient.FetchBodySectionBuffer{
					{Section: &imap.FetchItemBodySection{Specifier: imap.PartSpecifierText}, Bytes: []byte(qp)},
					{Section: &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader}, Bytes: []byte(tt.headers)},
				},
			}
			got := mapFetchMessageBuffer(b).Snippet
			if !strings.Contains(got, tt.want) || strings.Contains(got, "=C3=A9") {
				t.Fatalf("Snippet = %q, want it to contain %q, decoded", got, tt.want)
			}
		})
	}
}

func TestContentHeadersFromBodyStructure(t *testing.T) {
	if got := contentHeadersFromBodyStructure(&imap.BodyStructureMultiPart{Subtype: "alternative"}); got != nil {
		t.Fatalf("multipart = %q, want nil", got)
	}
	if got := contentHeadersFromBodyStructure(nil); got != nil {
		t.Fatalf("nil = %q, want nil", got)
	}
	got := string(contentHeadersFromBodyStructure(&imap.BodyStructureSinglePart{
		Type: "TEXT", Subtype: "HTML", Params: map[string]string{"charset": "ISO-8859-1"}, Encoding: "BASE64",
	}))
	want := "Content-Type: text/html; charset=ISO-8859-1\r\nContent-Transfer-Encoding: base64\r\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestUnknownFolderIsNotFound is B16: a folder the server answers NO
// [NONEXISTENT] for, and a UID with no message, are ErrNotFound (404 at the
// API), never ErrUnavailable (502), on every path that selects or targets
// one.
func TestUnknownFolderIsNotFound(t *testing.T) {
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1,
		Messages: []fakeMessage{{UID: 1, Subject: "hi", Body: "body"}},
	}}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	fetchBody := func(folder string, uid uint32) error {
		rc, _, err := s.FetchBodyPart(ctx, folder, uid, "")
		if err == nil {
			return rc.Close()
		}
		return err
	}
	tests := []struct {
		name    string
		run     func() error
		wantUID uint32
		folder  string
	}{
		{"list messages", func() error { _, _, err := s.ListMessages(ctx, "Nope", FetchWindow{Limit: 10}); return err }, 0, "Nope"},
		{"set flags", func() error { return s.SetFlags(ctx, "Nope", 1, 0, []string{`\Seen`}, nil) }, 0, "Nope"},
		{"body of a missing folder", func() error { return fetchBody("Nope", 1) }, 0, "Nope"},
		{"body of a missing uid", func() error { return fetchBody("INBOX", 99) }, 99, "INBOX"},
		{"rename", func() error { return s.RenameFolder(ctx, "Nope", "Other") }, 0, "Nope"},
		{"delete", func() error { return s.DeleteFolder(ctx, "Nope") }, 0, "Nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			var notFound *ErrNotFound
			if !errors.As(err, &notFound) {
				t.Fatalf("error = %v, want *ErrNotFound", err)
			}
			if notFound.Folder != tt.folder || notFound.UID != tt.wantUID {
				t.Errorf("ErrNotFound = %+v, want folder %q uid %d", notFound, tt.folder, tt.wantUID)
			}
			var unavailable *ErrUnavailable
			if errors.As(err, &unavailable) {
				t.Errorf("error = %v is also ErrUnavailable", err)
			}
		})
	}
	// The session is still usable: a NO is an answer, not a dead connection.
	if _, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10}); err != nil {
		t.Fatalf("ListMessages(INBOX) after the failures: %v", err)
	}
}
