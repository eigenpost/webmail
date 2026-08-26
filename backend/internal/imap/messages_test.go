package imap

import (
	"context"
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

			got, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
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

// TestListMessages_FetchWindowPagination configures several messages with
// distinct UIDs and confirms FetchWindow{Limit, Before} bounds the returned
// set to the expected UID-bounded subset.
//
// Approach: the fake server's fakeFolder.Messages are configured in
// descending-UID (most-recent-first) order, matching the Engine contract
// ("most recent first"). The fake server's UID-set matching
// (fake_server_test.go's matchesSet/parseSetMember) is a pragmatic subset of
// real IMAP sequence-set grammar — it supports "N", "N:M", and "N:*"
// (comma-separated) — so this test only requires ListMessages to translate
// FetchWindow into a UID range the fake server can parse (e.g. "1:<Before-1>"
// for a UID FETCH), not to implement full IMAP SEARCH semantics. Given
// messages with UIDs 5,4,3,2,1 (newest=5), Before=4 with Limit=2 should
// yield UIDs {3,2} (strictly older than the cursor, most recent first,
// bounded to Limit entries).
func TestListMessages_FetchWindowPagination(t *testing.T) {
	messages := []fakeMessage{
		{UID: 5, Subject: "five", Body: "five-body"},
		{UID: 4, Subject: "four", Body: "four-body"},
		{UID: 3, Subject: "three", Body: "three-body"},
		{UID: 2, Subject: "two", Body: "two-body"},
		{UID: 1, Subject: "one", Body: "one-body"},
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
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	got, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 2, Before: 4})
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

	first, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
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
	srv.mu.Lock()
	srv.folders = []fakeFolder{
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
	}
	srv.mu.Unlock()

	second, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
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
