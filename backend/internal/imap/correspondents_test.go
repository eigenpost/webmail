package imap

import (
	"testing"
)

// TestRecentEnvelopes: the newest limit messages' addresses, newest
// first, names RFC 2047-decoded.
func TestRecentEnvelopes(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true,
		Messages: []fakeMessage{
			{UID: 3, From: []string{"bob@example.org"}, To: []string{"alice@example.com"}, Subject: "one"},
			{UID: 7, From: []string{"=?utf-8?q?J=C3=B6rg?= <jorg@example.net>"}, To: []string{"alice@example.com"}, Subject: "two"},
			{UID: 9, From: []string{"Bob <BOB@example.org>"}, To: []string{"alice@example.com", "carol@example.net"}, Subject: "three"},
		},
	}}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.RecentEnvelopes(ctx, "INBOX", 2)
	if err != nil {
		t.Fatalf("RecentEnvelopes: %v", err)
	}
	if len(got) != 2 || got[0].UID != 9 || got[1].UID != 7 {
		t.Fatalf("UIDs = %+v, want 9 then 7", got)
	}
	if from := got[0].From; len(from) != 1 || from[0].Name != "Bob" || from[0].Email() != "BOB@example.org" {
		t.Errorf("uid 9 From = %+v, want Bob <BOB@example.org> (case kept here)", from)
	}
	if to := got[0].To; len(to) != 2 || to[1].Email() != "carol@example.net" {
		t.Errorf("uid 9 To = %+v, want alice and carol", to)
	}
	if from := got[1].From; len(from) != 1 || from[0].Name != "Jörg" {
		t.Errorf("uid 7 From = %+v, want the decoded name Jörg", from)
	}

	all, err := s.RecentEnvelopes(ctx, "INBOX", 500)
	if err != nil {
		t.Fatalf("RecentEnvelopes(500): %v", err)
	}
	if len(all) != 3 || all[2].UID != 3 {
		t.Fatalf("all = %+v, want 9, 7, 3", all)
	}
}

// TestRecentEnvelopes_EmptyFolder: an empty folder answers an empty list
// without a FETCH.
func TestRecentEnvelopes_EmptyFolder(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true},
	}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.RecentEnvelopes(ctx, "INBOX", 500)
	if err != nil {
		t.Fatalf("RecentEnvelopes: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %+v, want an empty, non-nil list", got)
	}
	if n := srv.CountCommand("FETCH") + srv.CountCommand("UID FETCH"); n != 0 {
		t.Fatalf("FETCH sent %d times, want 0", n)
	}
}
