package imap

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// byUIDFolder is INBOX (UIDVALIDITY 7) with UIDs 3, 5, 8 and 9, dated so
// that date order (5, 3, 9 and 8 tied) and UID order (9, 8, 5, 3) differ.
func byUIDFolder() fakeFolder {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 9, 0, 0, 0, time.UTC) }
	msg := func(uid uint32, date time.Time) fakeMessage {
		return fakeMessage{
			UID: uid, Subject: fmt.Sprintf("message %d", uid), Date: date,
			Body: "Content-Type: text/plain\r\n\r\npreview text\r\n",
		}
	}
	return fakeFolder{
		Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true,
		Messages: []fakeMessage{msg(3, day(2)), msg(5, day(3)), msg(8, day(1)), msg(9, day(1))},
	}
}

func TestFetchMessagesByUID_Order(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		caps []string
		uids []uint32
		want []uint32
	}{
		// Date descending, UID descending on equal dates (9 before 8).
		{"with SORT: date then UID", sortCapableFakeServerCapabilities, []uint32{3, 8, 5, 9}, []uint32{5, 3, 9, 8}},
		{"without SORT: arrival (UID) order", nil, []uint32{3, 8, 5, 9}, []uint32{9, 8, 5, 3}},
		{"missing UIDs omitted", sortCapableFakeServerCapabilities, []uint32{42, 5, 1, 3}, []uint32{5, 3}},
		{"none exist", sortCapableFakeServerCapabilities, []uint32{1, 2}, []uint32{}},
		{"duplicates collapse", nil, []uint32{5, 3, 5}, []uint32{5, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := []fakeServerOption{withFolders([]fakeFolder{byUIDFolder()})}
			if tt.caps != nil {
				opts = append(opts, withCapabilities(tt.caps))
			}
			srv, s := connectFakeSession(t, ctx, opts...)

			got, validity, err := s.FetchMessagesByUID(ctx, "INBOX", tt.uids, false)
			if err != nil {
				t.Fatalf("FetchMessagesByUID() error = %v", err)
			}
			if got == nil {
				t.Fatal("FetchMessagesByUID() = nil, want a non-nil slice")
			}
			if fmt.Sprint(summaryUIDs(got)) != fmt.Sprint(tt.want) {
				t.Errorf("UIDs = %v, want %v", summaryUIDs(got), tt.want)
			}
			if validity != 7 {
				t.Errorf("uidValidity = %d, want 7", validity)
			}
			if n := srv.CountCommand("UID SORT"); n != 0 {
				t.Errorf("UID SORT sent %d times, want 0 (rows are ordered locally)", n)
			}
		})
	}
}

func TestFetchMessagesByUID_DeferPreviews(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{byUIDFolder()}))

	got, _, err := s.FetchMessagesByUID(ctx, "INBOX", []uint32{3, 5}, true)
	if err != nil {
		t.Fatalf("FetchMessagesByUID() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("FetchMessagesByUID() returned %d messages, want 2", len(got))
	}
	for _, m := range got {
		if !m.PreviewPending || m.Snippet != "" {
			t.Errorf("message %d: PreviewPending %v, Snippet %q; want true, empty", m.UID, m.PreviewPending, m.Snippet)
		}
	}
}

func TestFetchMessagesByUID_Limits(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{byUIDFolder()}))

	if _, _, err := s.FetchMessagesByUID(ctx, "INBOX", nil, false); err == nil {
		t.Error("FetchMessagesByUID(no UIDs) error = nil, want an error")
	}
	many := make([]uint32, MaxFetchUIDs+1)
	for i := range many {
		many[i] = uint32(i + 1)
	}
	if _, _, err := s.FetchMessagesByUID(ctx, "INBOX", many, false); err == nil {
		t.Errorf("FetchMessagesByUID(%d UIDs) error = nil, want an error", len(many))
	}
	if n := srv.CountCommand("UID FETCH"); n != 0 {
		t.Errorf("UID FETCH sent %d times for rejected calls, want 0", n)
	}
}

// TestFetchMessagesByUID_UIDValidityWhenAlreadySelected: when the folder
// is already selected, selectFolder issues no SELECT and returns no data;
// the UIDVALIDITY still comes from the selection on record. ListMessages
// reports it the same way.
func TestFetchMessagesByUID_UIDValidityWhenAlreadySelected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{byUIDFolder()}))

	_, first, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	_, second, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() again error = %v", err)
	}
	_, byUID, err := s.FetchMessagesByUID(ctx, "INBOX", []uint32{5}, false)
	if err != nil {
		t.Fatalf("FetchMessagesByUID() error = %v", err)
	}
	if first != 7 || second != 7 || byUID != 7 {
		t.Errorf("uidValidity = %d, %d, %d; want 7 each time", first, second, byUID)
	}
	if n := srv.CountCommand("SELECT"); n != 1 {
		t.Errorf("SELECT sent %d times, want 1 (later calls reuse the selection)", n)
	}
}

func TestListMessages_EmptyFolderReportsUIDValidity(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 11, RealFetch: true,
	}}))

	got, validity, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if len(got) != 0 || validity != 11 {
		t.Errorf("ListMessages() = %d messages, uidValidity %d; want 0, 11", len(got), validity)
	}
}
