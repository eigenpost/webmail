package imap

import (
	"bytes"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// unreadableTo is an ENVELOPE To list go-imap cannot decode: the mailbox's
// quotes are not escaped, so the parser meets "<" where it expects a
// space, as with one server's rendering of a display name in quotes.
const unreadableTo = `((NIL NIL ""<ci" "builds.example.com"))`

// lockedBuffer is a bytes.Buffer safe for a logger and a test to share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// inboxWithUnreadable is an INBOX of n messages, UIDs 1..n, the UIDs in
// bad carrying an unreadable To.
func inboxWithUnreadable(n int, bad ...uint32) fakeFolder {
	base := time.Date(2024, 3, 15, 9, 30, 0, 0, time.UTC)
	var messages []fakeMessage
	for uid := uint32(1); uid <= uint32(n); uid++ {
		m := fakeMessage{
			UID:     uid,
			From:    []string{"Alice <alice@example.com>"},
			To:      []string{"bob@example.org"},
			Subject: fmt.Sprintf("m%d", uid),
			Date:    base.Add(time.Duration(uid) * time.Hour),
			Body:    "Subject: m\r\n\r\nhello\r\n",
		}
		if slices.Contains(bad, uid) {
			m.RawTo = unreadableTo
		}
		messages = append(messages, m)
	}
	return fakeFolder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: uint32(n), Messages: messages}
}

// A response go-imap cannot decode is ErrMalformedResponse, and not a
// failed connection: the server answered. The connection is unusable.
func TestUnreadableResponseIsMalformedNotUnavailable(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithUnreadable(3, 2)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	_, err := s.RecentEnvelopes(ctx, "INBOX", 10)
	if !IsMalformedResponse(err) {
		t.Fatalf("RecentEnvelopes() error = %v, want ErrMalformedResponse", err)
	}
	if s.ConnectionFailed() {
		t.Fatal("ConnectionFailed() = true after an unreadable answer, want false")
	}
	if s.Usable() {
		t.Fatal("Usable() = true after the client lost its place in the response stream")
	}
	if n := srv.CountCommand("UID FETCH"); n != 1 {
		t.Fatalf("UID FETCH sent %d times, want 1 (an unreadable answer is not retried)", n)
	}
}

// Listing a folder with unreadable messages returns every other message,
// logs each one skipped with its folder, and leaves the session usable.
func TestListMessages_SkipsUnreadableMessages(t *testing.T) {
	t.Parallel()
	for _, sorted := range []bool{false, true} {
		t.Run(fmt.Sprintf("sort=%v", sorted), func(t *testing.T) {
			opts := []fakeServerOption{withFolders([]fakeFolder{inboxWithUnreadable(20, 4, 13)})}
			if sorted {
				opts = append(opts, withCapabilities(append(slices.Clone(defaultFakeCapabilities), "SORT")))
			}
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)
			var logs lockedBuffer
			s.Logger = slog.New(slog.NewTextHandler(&logs, nil))

			page, uidValidity, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 50})
			if err != nil {
				t.Fatalf("ListMessages() error = %v", err)
			}
			if uidValidity != 1 {
				t.Fatalf("uidValidity = %d, want 1", uidValidity)
			}
			var got []uint32
			for _, m := range page {
				got = append(got, m.UID)
			}
			want := []uint32{20, 19, 18, 17, 16, 15, 14, 12, 11, 10, 9, 8, 7, 6, 5, 3, 2, 1}
			if !slices.Equal(got, want) {
				t.Fatalf("listed UIDs = %v, want %v", got, want)
			}
			for _, uid := range []string{"uid=4", "uid=13"} {
				if !strings.Contains(logs.String(), "level=WARN msg=\"imap: skipping a message") || !strings.Contains(logs.String(), uid+"\n") {
					t.Fatalf("no Warn naming %s; logs:\n%s", uid, logs.String())
				}
			}
			if !strings.Contains(logs.String(), "folder=INBOX uid=4") {
				t.Fatalf("skipped UID logged without its folder; logs:\n%s", logs.String())
			}
			// One FETCH for the page, a bounded number to isolate, one for
			// the previews.
			if n := srv.CountCommand("UID FETCH"); n > 1+maxIsolationFetches+1 {
				t.Fatalf("UID FETCH sent %d times, want at most %d", n, 2+maxIsolationFetches)
			}
			if !s.Usable() || s.ConnectionFailed() {
				t.Fatalf("Usable() = %v, ConnectionFailed() = %v after skipping, want true, false", s.Usable(), s.ConnectionFailed())
			}
			// The session goes on serving the folder.
			if _, _, err := s.FetchMessagesByUID(ctx, "INBOX", []uint32{1, 2}, false); err != nil {
				t.Fatalf("FetchMessagesByUID() after skipping error = %v", err)
			}
		})
	}
}

// Too many unreadable messages to isolate within the bound fail the batch
// as malformed, still not as a failed connection.
func TestListMessages_UnreadableBeyondBoundFails(t *testing.T) {
	t.Parallel()
	var bad []uint32
	for uid := uint32(1); uid <= 40; uid += 2 {
		bad = append(bad, uid)
	}
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithUnreadable(40, bad...)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	_, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 50})
	if !IsMalformedResponse(err) {
		t.Fatalf("ListMessages() error = %v, want ErrMalformedResponse", err)
	}
	if n := srv.CountCommand("UID FETCH"); n != 1+maxIsolationFetches {
		t.Fatalf("UID FETCH sent %d times, want %d", n, 1+maxIsolationFetches)
	}
	if s.ConnectionFailed() {
		t.Fatal("ConnectionFailed() = true, want false")
	}
}

// The conversation index skips an unreadable message the same way.
func TestConversationEntries_SkipsUnreadableMessage(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithUnreadable(6, 5)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	entries, err := s.ConversationEntries(ctx, "INBOX", 1, []uint32{1, 2, 3, 4, 5, 6})
	if err != nil {
		t.Fatalf("ConversationEntries() error = %v", err)
	}
	var got []uint32
	for _, e := range entries {
		got = append(got, e.UID)
	}
	slices.Sort(got)
	if want := []uint32{1, 2, 3, 4, 6}; !slices.Equal(got, want) {
		t.Fatalf("entry UIDs = %v, want %v", got, want)
	}
}
