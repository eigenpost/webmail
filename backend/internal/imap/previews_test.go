package imap

import (
	"strings"
	"testing"
)

func previewFolder() fakeFolder {
	return inboxWithMessages(
		fakeMessage{UID: 3, Subject: "three", Body: "Subject: three\r\nContent-Type: text/plain\r\n\r\nthird message text\r\n"},
		fakeMessage{UID: 5, Subject: "five", Body: "Subject: five\r\nContent-Type: text/plain\r\n\r\nfifth message text\r\n"},
	)
}

func TestListMessages_DeferPreviewsFetchesNoText(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{previewFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10, DeferPreviews: true})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListMessages() returned %d messages, want 2", len(got))
	}
	for _, m := range got {
		if m.Snippet != "" || !m.PreviewPending {
			t.Fatalf("message %d: Snippet %q, PreviewPending %v; want empty, true", m.UID, m.Snippet, m.PreviewPending)
		}
		if m.Envelope.Subject == "" {
			t.Fatalf("message %d has no envelope", m.UID)
		}
	}
	for _, line := range srv.Lines() {
		upper := strings.ToUpper(line)
		if strings.Contains(upper, "FETCH") && strings.Contains(upper, "BODY.PEEK[TEXT]") {
			t.Fatalf("deferred list fetched preview text: %s", line)
		}
	}
}

func TestListMessages_InlinePreviewsByDefault(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{previewFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	for _, m := range got {
		if m.PreviewPending || m.Snippet == "" {
			t.Fatalf("message %d: Snippet %q, PreviewPending %v; want a snippet, false", m.UID, m.Snippet, m.PreviewPending)
		}
	}
}

func TestFetchPreviews(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{previewFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.FetchPreviews(ctx, "INBOX", []uint32{3, 4, 5})
	if err != nil {
		t.Fatalf("FetchPreviews() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("FetchPreviews() = %v, want UIDs 3 and 5 only (4 does not exist)", got)
	}
	if !strings.Contains(got[3], "third message text") || !strings.Contains(got[5], "fifth message text") {
		t.Fatalf("FetchPreviews() = %v", got)
	}

	// Same text as an inline list would have shown.
	list, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if got[m.UID] != m.Snippet {
			t.Fatalf("uid %d: FetchPreviews %q, inline snippet %q", m.UID, got[m.UID], m.Snippet)
		}
	}
}

func TestFetchPreviews_Limits(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{previewFolder()}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if got, err := s.FetchPreviews(ctx, "INBOX", nil); err != nil || len(got) != 0 {
		t.Fatalf("FetchPreviews(nil) = %v, %v; want empty, nil", got, err)
	}
	many := make([]uint32, MaxPreviewUIDs+1)
	for i := range many {
		many[i] = uint32(i + 1)
	}
	if _, err := s.FetchPreviews(ctx, "INBOX", many); err == nil {
		t.Fatalf("FetchPreviews(%d uids) = nil error, want one", len(many))
	}
}
