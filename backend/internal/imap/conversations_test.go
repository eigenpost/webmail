package imap

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// replyFolder holds the contract's first vector's INBOX: A, and B replying
// to A (In-Reply-To in the ENVELOPE, References in the header), plus an
// attachment-bearing message with no reply headers.
func replyFolder() fakeFolder {
	date := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	return fakeFolder{Name: "INBOX", Delimiter: "/", UIDValidity: 5, RealFetch: true, Messages: []fakeMessage{
		{UID: 1, From: []string{"Bob <bob@example.org>"}, Subject: "Plan", Date: date, MessageID: "a@example.org", Flags: []string{`\Seen`},
			Body: "Message-ID: <a@example.org>\r\nSubject: Plan\r\nContent-Type: text/plain\r\n\r\nhi\r\n"},
		{UID: 2, From: []string{"Bob <bob@example.org>"}, Subject: "Re: Plan", Date: date.Add(time.Hour), MessageID: "b@example.org", InReplyTo: "<a@example.org>",
			Body: "Message-ID: <b@example.org>\r\nSubject: Re: Plan\r\nIn-Reply-To: <a@example.org>\r\nReferences: <a@example.org>\r\n <z@example.org>\r\nContent-Type: text/plain\r\n\r\nok\r\n"},
		{UID: 3, From: []string{"carol@example.net"}, Subject: "Report", Date: date.Add(2 * time.Hour), MessageID: "r@example.org",
			Body: "Message-ID: <r@example.org>\r\nSubject: Report\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n--XX\r\nContent-Type: text/plain\r\n\r\nsee attached\r\n--XX\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=r.pdf\r\n\r\nPDF\r\n--XX--\r\n"},
	}}
}

// entryFetchLines are the index's FETCH command lines (those reading a
// header section with the envelope).
func entryFetchLines(srv *fakeIMAPServer) []string {
	var out []string
	for _, l := range srv.Lines() {
		if strings.Contains(l, "FETCH") && strings.Contains(l, "ENVELOPE") && strings.Contains(l, "HEADER") {
			out = append(out, l)
		}
	}
	return out
}

func checkReplyEntries(t *testing.T, got []conversationEntryView) {
	t.Helper()
	want := []conversationEntryView{
		{UID: 1, MessageID: "a@example.org", From: "bob@example.org", Seen: true},
		{UID: 2, MessageID: "b@example.org", InReplyTo: []string{"a@example.org"}, References: []string{"a@example.org", "z@example.org"}, From: "bob@example.org"},
		{UID: 3, MessageID: "r@example.org", From: "carol@example.net", Attachment: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries =\n%+v\nwant\n%+v", got, want)
	}
}

// TestConversationEntries_HeaderFields: on a server that answers
// HEADER.FIELDS, In-Reply-To comes from the ENVELOPE and References from
// the header section; the whole header is never asked for, nor a body.
// The first message is fetched alone, as the probe.
func TestConversationEntries_HeaderFields(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{replyFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.ConversationEntries(ctx, "INBOX", 5, []uint32{1, 2, 3})
	if err != nil {
		t.Fatalf("ConversationEntries: %v", err)
	}
	checkReplyEntries(t, viewEntries(got))
	if got[0].Folder != "INBOX" || got[0].UIDValidity != 5 || !got[1].Date.Equal(time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("entry 2 = %+v, want folder INBOX, uidValidity 5, envelope date", got[1])
	}
	lines := entryFetchLines(srv)
	if len(lines) != 2 || !strings.Contains(lines[0], "HEADER.FIELDS") || !strings.Contains(lines[1], "HEADER.FIELDS") {
		t.Fatalf("entry fetches = %q, want two HEADER.FIELDS fetches (probe, then the rest)", lines)
	}
	for _, l := range srv.Lines() {
		if strings.Contains(l, "BODY.PEEK[HEADER]") || strings.Contains(l, "BODY[]") || strings.Contains(l, "BODY.PEEK[]") {
			t.Errorf("command %q reads more than the reply headers", l)
		}
	}
}

// TestConversationEntries_GreenmailFallback: a server answering
// HEADER.FIELDS with nothing and leaving In-Reply-To out of the ENVELOPE
// still yields the reply ids, read from the whole header; only the probe's
// one message is asked for twice, and the session remembers and asks for
// the whole header straight away next time.
func TestConversationEntries_GreenmailFallback(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{replyFolder()}), imaptest.WithGreenmailHeaderQuirk())
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.ConversationEntries(ctx, "INBOX", 5, []uint32{1, 2, 3})
	if err != nil {
		t.Fatalf("ConversationEntries: %v", err)
	}
	checkReplyEntries(t, viewEntries(got))
	lines := entryFetchLines(srv)
	if len(lines) != 3 || !strings.Contains(lines[0], "HEADER.FIELDS") || !strings.Contains(lines[1], "BODY.PEEK[HEADER]") || !strings.Contains(lines[2], "BODY.PEEK[HEADER]") {
		t.Fatalf("entry fetches = %q, want the probe's HEADER.FIELDS, then BODY.PEEK[HEADER] twice", lines)
	}

	again, err := s.ConversationEntries(ctx, "INBOX", 5, []uint32{2})
	if err != nil {
		t.Fatalf("ConversationEntries again: %v", err)
	}
	if v := viewEntries(again); len(v) != 1 || !reflect.DeepEqual(v[0].InReplyTo, []string{"a@example.org"}) {
		t.Errorf("again = %+v, want B with In-Reply-To a@example.org", v)
	}
	lines = entryFetchLines(srv)
	if len(lines) != 4 || strings.Contains(lines[3], "HEADER.FIELDS") {
		t.Errorf("second call fetches = %q, want one BODY.PEEK[HEADER] fetch only", lines[3:])
	}
}

// A message without reply headers on a working server must not be taken
// for the Greenmail quirk: its Subject line comes back.
func TestConversationEntries_NoReplyHeadersIsNotQuirk(t *testing.T) {
	t.Parallel()
	f := replyFolder()
	f.Messages = f.Messages[:1]
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{f}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if _, err := s.ConversationEntries(ctx, "INBOX", 5, []uint32{1}); err != nil {
		t.Fatalf("ConversationEntries: %v", err)
	}
	if lines := entryFetchLines(srv); len(lines) != 1 {
		t.Errorf("entry fetches = %q, want one (no fallback)", lines)
	}
}

// Missing UIDs are left out; none asked means no FETCH; a stale
// UIDVALIDITY is refused.
func TestConversationEntries_MissingEmptyStale(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{replyFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.ConversationEntries(ctx, "INBOX", 5, []uint32{2, 40})
	if err != nil || len(got) != 1 || got[0].UID != 2 {
		t.Fatalf("ConversationEntries(2, 40) = %+v, %v; want only 2", got, err)
	}
	before := len(entryFetchLines(srv))
	if got, err := s.ConversationEntries(ctx, "INBOX", 5, nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("ConversationEntries(nil) = %v, %v; want empty", got, err)
	}
	if len(entryFetchLines(srv)) != before {
		t.Error("an empty UID list sent a FETCH")
	}
	var stale *ErrUIDValidityChanged
	if _, err := s.ConversationEntries(ctx, "INBOX", 4, []uint32{1}); !errors.As(err, &stale) {
		t.Errorf("stale ConversationEntries error = %v, want ErrUIDValidityChanged", err)
	}
	if _, err := s.FolderUIDs(ctx, "INBOX", 4); !errors.As(err, &stale) {
		t.Errorf("stale FolderUIDs error = %v, want ErrUIDValidityChanged", err)
	}
}

// MailboxState, FolderUIDs, MessageFlags and SpecialFolders.
func TestConversationIndexReads(t *testing.T) {
	t.Parallel()
	sent := fakeFolder{Name: "Sent Items", Delimiter: "/", UIDValidity: 9, RealFetch: true, Attributes: []string{`\Sent`}}
	trash := fakeFolder{Name: "Trash", Delimiter: "/", UIDValidity: 10, RealFetch: true, Attributes: []string{`\Trash`}}
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{replyFolder(), sent, trash}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	st, err := s.MailboxState(ctx, "INBOX")
	if err != nil || st != (MailboxState{UIDValidity: 5, UIDNext: 4, Messages: 3}) {
		t.Errorf("MailboxState = %+v, %v; want {5 4 3}", st, err)
	}
	uids, err := s.FolderUIDs(ctx, "INBOX", 5)
	if err != nil || !reflect.DeepEqual(uids, []uint32{1, 2, 3}) {
		t.Errorf("FolderUIDs = %v, %v; want [1 2 3]", uids, err)
	}
	flags, err := s.MessageFlags(ctx, "INBOX", 5, []uint32{1, 3, 77})
	if err != nil || !reflect.DeepEqual(flags, map[uint32][]string{1: {`\Seen`}, 3: {}}) {
		t.Errorf("MessageFlags = %v, %v; want 1 seen, 3 none, 77 absent", flags, err)
	}
	roles, err := s.SpecialFolders(ctx)
	if err != nil || roles[SpecialFolderSent] != "Sent Items" || roles[SpecialFolderTrash] != "Trash" {
		t.Errorf("SpecialFolders = %v, %v; want Sent Items and Trash", roles, err)
	}
	if _, ok := roles[SpecialFolderDrafts]; ok {
		t.Errorf("SpecialFolders has Drafts %q; the account has none", roles[SpecialFolderDrafts])
	}
}

// conversationEntryView is the part of an entry these tests compare.
type conversationEntryView struct {
	UID        uint32
	MessageID  string
	InReplyTo  []string
	References []string
	From       string
	Seen       bool
	Attachment bool
}

func viewEntries(entries []conversation.Entry) []conversationEntryView {
	out := make([]conversationEntryView, 0, len(entries))
	for _, e := range entries {
		v := conversationEntryView{UID: e.UID, MessageID: e.MessageID, InReplyTo: e.InReplyTo, References: e.References, Seen: containsFold(e.Flags, `\Seen`), Attachment: e.HasAttachments}
		if len(e.From) > 0 {
			v.From = e.From[0].Address
		}
		out = append(out, v)
	}
	return out
}
