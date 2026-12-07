package live

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// mutedMessage is alice's message <a@example.com>, in a conversation she
// muted.
func mutedMessage(uid uint32) imaptest.Message {
	return imaptest.Message{UID: uid, From: []string{"Bob <bob@example.net>"}, Subject: "plan", MessageID: "a@example.com",
		Flags: []string{`\Seen`, imap.KeywordMuted}, Body: "Message-Id: <a@example.com>\r\nSubject: plan\r\n\r\nx"}
}

// reply is a new unseen message with the given reply headers (raw lines,
// "" for none).
func reply(uid uint32, headers string) imaptest.Message {
	return imaptest.Message{UID: uid, From: []string{"Bob <bob@example.net>"}, Subject: "Re: plan", MessageID: "new@example.com",
		Body: "Message-Id: <new@example.com>\r\n" + headers + "Subject: Re: plan\r\n\r\nx"}
}

// connectSession opens a session to srv, closed with the test.
func connectSession(t *testing.T, ctx context.Context, srv *imaptest.Server) *imap.Session {
	t.Helper()
	s := &imap.Session{}
	if err := s.Connect(ctx, accountOn(srv, "acct-1")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return s
}

// flagsOf returns the flags of uid in folder on srv.
func flagsOf(t *testing.T, srv *imaptest.Server, folder string, uid uint32) []string {
	t.Helper()
	for _, m := range srv.MessagesIn(folder) {
		if m.UID == uid {
			return m.Flags
		}
	}
	t.Fatalf("no message %d in %s", uid, folder)
	return nil
}

// TestMuter_ContractVectors runs the "muted on arrival" vectors: a new
// message is muted exactly when its In-Reply-To or References names a
// message carrying $Muted.
func TestMuter_ContractVectors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		headers string
		want    bool
	}{
		{"in-reply-to names the muted message", "In-Reply-To: <a@example.com>\r\n", true},
		{"references name it, not last", "References: <x@example.com> <a@example.com>\r\n", true},
		{"in-reply-to names another message", "In-Reply-To: <b@example.com>\r\n", false},
		{"no reply headers", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
				folder("INBOX", 1, mutedMessage(1), reply(2, tt.headers)),
			}))
			t.Cleanup(srv.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s := connectSession(t, ctx, srv)

			muted, err := NewMuter().Check(ctx, s, "acct-1", "INBOX", 0, 0)
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			if got := slices.Equal(muted, []uint32{2}); got != tt.want {
				t.Errorf("muted = %v, want muted %v", muted, tt.want)
			}
			flags := flagsOf(t, srv, "INBOX", 2)
			stored := slices.Contains(flags, `\Seen`) && slices.Contains(flags, imap.KeywordMuted)
			if stored != tt.want {
				t.Errorf("flags = %v, want \\Seen and $Muted stored: %v", flags, tt.want)
			}
		})
	}
}

// TestMuter_ParentInSent: a reply whose muted parent is in Sent (alice
// wrote it) is muted too.
func TestMuter_ParentInSent(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		folder("INBOX", 1, reply(1, "In-Reply-To: <a@example.com>\r\n")),
		{Name: "Sent", Delimiter: "/", Attributes: []string{`\Sent`}, UIDValidity: 2, RealFetch: true, Messages: []imaptest.Message{mutedMessage(5)}},
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := connectSession(t, ctx, srv)

	muted, err := NewMuter().Check(ctx, s, "acct-1", "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if !slices.Equal(muted, []uint32{1}) {
		t.Errorf("muted = %v, want [1]", muted)
	}
}

// TestMuter_FolderWithoutKeywords: where the server keeps no keywords,
// nothing is looked up or stored.
func TestMuter_FolderWithoutKeywords(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		folder("INBOX", 1, mutedMessage(1), reply(2, "In-Reply-To: <a@example.com>\r\n")),
	}))
	t.Cleanup(srv.Close)
	srv.SetPermanentFlags([]string{`\Seen`, `\Flagged`, `\Deleted`})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := connectSession(t, ctx, srv)

	muted, err := NewMuter().Check(ctx, s, "acct-1", "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if len(muted) != 0 {
		t.Errorf("muted = %v, want none", muted)
	}
	if n := srv.CountCommand("SEARCH"); n != 0 {
		t.Errorf("%d SEARCH commands, want none", n)
	}
	if flags := flagsOf(t, srv, "INBOX", 2); slices.Contains(flags, `\Seen`) {
		t.Errorf("flags = %v, want unchanged", flags)
	}
}

// TestMuter_ChecksOnce: a second check of the same folder reads no
// headers again; mail that arrives after it is checked.
func TestMuter_ChecksOnce(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		folder("INBOX", 1, mutedMessage(1), reply(2, "In-Reply-To: <b@example.com>\r\n")),
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := connectSession(t, ctx, srv)
	m := NewMuter()

	headerFetches := func() int {
		n := 0
		for _, line := range srv.Lines() {
			if strings.Contains(strings.ToUpper(line), "FETCH") && strings.Contains(strings.ToUpper(line), "HEADER") {
				n++
			}
		}
		return n
	}
	if _, err := m.Check(ctx, s, "acct-1", "INBOX", 0, 0); err != nil {
		t.Fatalf("first Check() error = %v", err)
	}
	first := headerFetches()
	if first == 0 {
		t.Fatal("the first check read no headers")
	}
	if _, err := m.Check(ctx, s, "acct-1", "INBOX", 0, 0); err != nil {
		t.Fatalf("second Check() error = %v", err)
	}
	if got := headerFetches(); got != first {
		t.Errorf("header fetches after the second check = %d, want still %d", got, first)
	}

	uid := srv.AppendFromOutside("INBOX", reply(0, "References: <a@example.com>\r\n"))
	muted, err := m.Check(ctx, s, "acct-1", "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("third Check() error = %v", err)
	}
	if !slices.Equal(muted, []uint32{uid}) {
		t.Errorf("muted = %v, want [%d]", muted, uid)
	}
}

// TestMuteLookups: each message's parent comes before anyone's older
// ancestors, without repeats, at most maxMuteIDs.
func TestMuteLookups(t *testing.T) {
	t.Parallel()
	replies := map[uint32][]string{
		1: {"p1@example.com", "g1@example.com"},
		2: {"p2@example.com", "p1@example.com"},
	}
	got := muteLookups([]uint32{1, 2}, replies)
	want := []string{"p1@example.com", "p2@example.com", "g1@example.com"}
	if !slices.Equal(got, want) {
		t.Errorf("muteLookups = %v, want %v", got, want)
	}

	long := make([]string, 2*maxMuteIDs)
	for i := range long {
		long[i] = strings.Repeat("x", i+1) + "@example.com"
	}
	if got := muteLookups([]uint32{1}, map[uint32][]string{1: long}); len(got) != maxMuteIDs {
		t.Errorf("len(muteLookups) = %d, want %d", len(got), maxMuteIDs)
	}
}

// TestWatch_MutesBeforeNew: the folder watch marks a muted reply read
// before it sends "new", so the screen shows it already read.
func TestWatch_MutesBeforeNew(t *testing.T) {
	t.Parallel()
	e := newEnv(t, imaptest.WithFolders([]imaptest.Folder{folder("INBOX", 1, mutedMessage(1))}))
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)

	uid := e.srv.AppendFromOutside("INBOX", reply(0, "In-Reply-To: <a@example.com>\r\n"))
	e.srv.PushUnilateral("* 2 EXISTS")
	ev := next(t, sub, EventInbox, EventFlags, EventFlagsMayHaveChanged)
	if ev.Type != EventNew {
		t.Fatalf("event = %+v, want new", ev)
	}
	if flags := flagsOf(t, e.srv, "INBOX", uid); !slices.Contains(flags, `\Seen`) || !slices.Contains(flags, imap.KeywordMuted) {
		t.Errorf("flags when new was sent = %v, want \\Seen and $Muted", flags)
	}
}
