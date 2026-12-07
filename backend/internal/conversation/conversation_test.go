package conversation

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// The vectors are the conversation contract's "Test vectors",
// with example.org ids for the contract's <a@x> and the like.

var base = time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)

var own = map[string]bool{"alice@example.com": true}

func from(addr string) []Participant { return []Participant{{Address: addr}} }

// threadEntries: INBOX A <a@example.org> (seen); B In-Reply-To A, two hours
// later; Sent C References <A> <B>, one hour after A.
func threadEntries() []Entry {
	return []Entry{
		{Folder: "INBOX", UID: 1, Date: base, MessageID: "a@example.org", From: from("bob@example.org"), Flags: []string{`\Seen`}},
		{Folder: "INBOX", UID: 2, Date: base.Add(2 * time.Hour), MessageID: "b@example.org", InReplyTo: []string{"a@example.org"}, From: from("bob@example.org")},
		{Folder: "Sent", UID: 7, Date: base.Add(time.Hour), MessageID: "c@example.org", References: []string{"<a@example.org>", "<b@example.org>"}, From: from("alice@example.com")},
	}
}

// keys renders entries as "folder/uid" for comparison.
func keys(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Folder+"/"+itoa(e.UID))
	}
	return out
}

func itoa(n uint32) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Vector 1: one row of 3, members A, C, B by date, latest B (the newest in
// INBOX).
func TestRows_ThreadAcrossInboxAndSent(t *testing.T) {
	rows := Rows(threadEntries(), "INBOX", own)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Count != 3 {
		t.Errorf("count = %d, want 3", row.Count)
	}
	if got, want := keys(row.Members), []string{"INBOX/1", "Sent/7", "INBOX/2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("members = %v, want %v (A, C, B)", got, want)
	}
	if row.Latest.Folder != "INBOX" || row.Latest.UID != 2 {
		t.Errorf("latest = %s/%d, want INBOX/2 (B)", row.Latest.Folder, row.Latest.UID)
	}
	if !row.Unread {
		t.Error("unread = false, want true (B lacks \\Seen)")
	}
	want := []Participant{{Address: "bob@example.org"}, {Address: "alice@example.com"}}
	if !reflect.DeepEqual(row.Participants, want) {
		t.Errorf("participants = %+v, want %+v (bob, own last)", row.Participants, want)
	}
}

// latest is never a Sent copy, even when the Sent member is the newest.
func TestRows_LatestIsNewestInFolderRead(t *testing.T) {
	entries := threadEntries()
	entries[2].Date = base.Add(5 * time.Hour) // C now newer than B
	rows := Rows(entries, "INBOX", own)
	if len(rows) != 1 || rows[0].Latest.Folder != "INBOX" || rows[0].Latest.UID != 2 {
		t.Fatalf("rows = %+v, want one row led by INBOX/2", rows)
	}
	if got, want := keys(rows[0].Members), []string{"INBOX/1", "INBOX/2", "Sent/7"}; !reflect.DeepEqual(got, want) {
		t.Errorf("members = %v, want %v (oldest first)", got, want)
	}
}

// Vector 2: D and E, both "Invoice", no reply headers: two rows. Subjects
// never link (Entry carries none), and an entry naming no id at all stands
// alone too.
func TestRows_SameSubjectUnrelated(t *testing.T) {
	entries := []Entry{
		{Folder: "INBOX", UID: 4, Date: base, MessageID: "d@example.org", From: from("bob@example.org")},
		{Folder: "INBOX", UID: 5, Date: base.Add(time.Minute), MessageID: "e@example.org", From: from("bob@example.org")},
		{Folder: "INBOX", UID: 6, Date: base.Add(2 * time.Minute), From: from("bob@example.org")},
		{Folder: "INBOX", UID: 9, Date: base.Add(3 * time.Minute), From: from("bob@example.org")},
	}
	rows := Rows(entries, "INBOX", own)
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4 (no two linked)", len(rows))
	}
	for _, r := range rows {
		if r.Count != 1 {
			t.Errorf("row %d count = %d, want 1", r.Latest.UID, r.Count)
		}
	}
}

// Vector 3: F and G both reference <gone@example.org>, which is nowhere:
// one row of 2.
func TestRows_CommonMissingParent(t *testing.T) {
	entries := []Entry{
		{Folder: "INBOX", UID: 10, Date: base, MessageID: "f@example.org", References: []string{"<gone@example.org>"}},
		{Folder: "INBOX", UID: 11, Date: base.Add(time.Hour), MessageID: "g@example.org", References: []string{"<gone@example.org>"}},
	}
	rows := Rows(entries, "INBOX", own)
	if len(rows) != 1 || rows[0].Count != 2 {
		t.Fatalf("rows = %+v, want one row of 2", rows)
	}
	if got, want := keys(rows[0].Members), []string{"INBOX/10", "INBOX/11"}; !reflect.DeepEqual(got, want) {
		t.Errorf("members = %v, want %v", got, want)
	}
}

// Vector 4: H replies to itself: one row of 1.
func TestRows_SelfReference(t *testing.T) {
	entries := []Entry{
		{Folder: "INBOX", UID: 12, Date: base, MessageID: "h@example.org", InReplyTo: []string{"h@example.org"}},
		{Folder: "INBOX", UID: 13, Date: base.Add(time.Hour), MessageID: "i@example.org"},
	}
	rows := Rows(entries, "INBOX", own)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Count != 1 {
			t.Errorf("row %d count = %d, want 1", r.Latest.UID, r.Count)
		}
	}
}

// Vector 5: a conversation only in Sent has no row in INBOX.
func TestRows_SentOnlyHasNoRow(t *testing.T) {
	entries := []Entry{threadEntries()[2]}
	if rows := Rows(entries, "INBOX", own); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
	if _, ok := NewRow(entries, "INBOX", own); ok {
		t.Fatal("NewRow ok = true for a conversation with no INBOX member")
	}
}

// Vector 6: members INBOX 790 (seen) and 812 (unseen): unread. unread
// counts only the folder read; flagged and attachments count Sent too.
func TestRows_UnreadFlaggedAttachments(t *testing.T) {
	seen := Entry{Folder: "INBOX", UID: 790, Date: base, MessageID: "m1@example.org", Flags: []string{`\Seen`}}
	unseen := Entry{Folder: "INBOX", UID: 812, Date: base.Add(time.Hour), InReplyTo: []string{"m1@example.org"}}
	row, ok := NewRow([]Entry{seen, unseen}, "INBOX", own)
	if !ok || !row.Unread {
		t.Fatalf("row = %+v ok %v, want unread", row, ok)
	}

	unseen.Flags = []string{`\seen`} // flags compare case-insensitively
	sent := Entry{Folder: "Sent", UID: 3, Date: base.Add(2 * time.Hour), Flags: []string{`\Flagged`}, HasAttachments: true}
	row, _ = NewRow([]Entry{seen, unseen, sent}, "INBOX", own)
	if row.Unread {
		t.Error("unread = true, want false: every INBOX member is seen and Sent's lack of \\Seen doesn't count")
	}
	if !row.Flagged || !row.HasAttachments {
		t.Errorf("flagged %v attachments %v, want both true from the Sent member", row.Flagged, row.HasAttachments)
	}

	row, _ = NewRow([]Entry{seen, unseen}, "INBOX", own)
	if row.Flagged || row.HasAttachments || row.Muted {
		t.Errorf("flagged %v attachments %v muted %v, want all false", row.Flagged, row.HasAttachments, row.Muted)
	}

	// muted, like flagged, counts any member, Sent included.
	sent.Flags = []string{MutedKeyword}
	if row, _ = NewRow([]Entry{seen, unseen, sent}, "INBOX", own); !row.Muted {
		t.Error("muted = false, want true from the Sent member's $Muted")
	}
}

// Participants: distinct From addresses (lower-cased), oldest first, at
// most 4; the own address once, last, and kept when the others are cut.
func TestNewRow_Participants(t *testing.T) {
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	mk := func(i int, addr, name string) Entry {
		return Entry{Folder: "INBOX", UID: uint32(i + 1), Date: at(i), From: []Participant{{Name: name, Address: addr}}}
	}
	tests := []struct {
		name    string
		members []Entry
		own     map[string]bool
		want    []Participant
	}{
		{
			name: "own kept last when others are cut to 3",
			members: []Entry{
				mk(0, "alice@example.com", "Alice"),
				mk(1, "bob@example.org", "Bob"),
				mk(2, "carol@example.net", ""),
				mk(3, "BOB@example.org", "Bob again"),
				mk(4, "dave@example.org", ""),
				mk(5, "erin@example.org", ""),
			},
			own: own,
			want: []Participant{
				{Name: "Bob", Address: "bob@example.org"},
				{Address: "carol@example.net"},
				{Address: "dave@example.org"},
				{Name: "Alice", Address: "alice@example.com"},
			},
		},
		{
			name: "four others without own",
			members: []Entry{
				mk(0, "bob@example.org", ""),
				mk(1, "carol@example.net", ""),
				mk(2, "dave@example.org", ""),
				mk(3, "erin@example.org", ""),
				mk(4, "frank@example.org", ""),
			},
			own:  own,
			want: []Participant{{Address: "bob@example.org"}, {Address: "carol@example.net"}, {Address: "dave@example.org"}, {Address: "erin@example.org"}},
		},
		{
			name: "two own addresses appear once",
			members: []Entry{
				mk(0, "alice@example.com", ""),
				mk(1, "alice@example.net", ""),
				mk(2, "bob@example.org", ""),
			},
			own:  map[string]bool{"alice@example.com": true, "alice@example.net": true},
			want: []Participant{{Address: "bob@example.org"}, {Address: "alice@example.com"}},
		},
		{
			name:    "no From at all",
			members: []Entry{{Folder: "INBOX", UID: 1, Date: base}},
			own:     own,
			want:    []Participant{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row, ok := NewRow(tt.members, "INBOX", tt.own)
			if !ok {
				t.Fatal("NewRow ok = false")
			}
			if !reflect.DeepEqual(row.Participants, tt.want) {
				t.Errorf("participants = %+v, want %+v", row.Participants, tt.want)
			}
		})
	}
}

// Vector 7: GET .../messages/790/conversation for A gives A, C, B.
func TestOf_MembersOldestFirst(t *testing.T) {
	entries := append(threadEntries(), Entry{Folder: "INBOX", UID: 20, Date: base, MessageID: "other@example.org"})
	if got, want := keys(Of(entries, "INBOX", 1)), []string{"INBOX/1", "Sent/7", "INBOX/2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Of(INBOX/1) = %v, want %v", got, want)
	}
	if got, want := keys(Of(entries, "Sent", 7)), []string{"INBOX/1", "Sent/7", "INBOX/2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Of(Sent/7) = %v, want %v", got, want)
	}
	if got := Of(entries, "INBOX", 99); got != nil {
		t.Errorf("Of(INBOX/99) = %v, want nil", got)
	}
	if got := Of(entries, "Sent", 2); got != nil {
		t.Errorf("Of(Sent/2) = %v, want nil: a UID is only a message with its folder", got)
	}
}

// Vector 9: reading Sent reads Sent alone, so C replying to A (in INBOX)
// is a row of its own and A is not a member.
func TestRows_ReadingSent(t *testing.T) {
	sent := []Entry{threadEntries()[2]}
	rows := Rows(sent, "Sent", own)
	if len(rows) != 1 || rows[0].Count != 1 {
		t.Fatalf("rows = %+v, want one row of 1", rows)
	}
	if got, want := keys(rows[0].Members), []string{"Sent/7"}; !reflect.DeepEqual(got, want) {
		t.Errorf("members = %v, want %v", got, want)
	}
}

// Links are transitive and ids compare without brackets or space.
func TestGroup_TransitiveAndNormalized(t *testing.T) {
	entries := []Entry{
		{Folder: "INBOX", UID: 1, Date: base, MessageID: "<a@example.org>"},
		{Folder: "INBOX", UID: 2, Date: base.Add(time.Minute), MessageID: "b@example.org", InReplyTo: []string{" <a@example.org> "}},
		{Folder: "INBOX", UID: 3, Date: base.Add(2 * time.Minute), MessageID: "c@example.org", References: []string{"<b@example.org>"}},
		{Folder: "INBOX", UID: 4, Date: base.Add(3 * time.Minute), MessageID: "z@example.org", References: []string{"<>", ""}},
	}
	groups := Group(entries)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	for _, g := range groups {
		switch len(g) {
		case 3:
			if got, want := keys(g), []string{"INBOX/1", "INBOX/2", "INBOX/3"}; !reflect.DeepEqual(got, want) {
				t.Errorf("chain = %v, want %v", got, want)
			}
		case 1:
			if g[0].UID != 4 {
				t.Errorf("single = %v, want INBOX/4", keys(g))
			}
		default:
			t.Errorf("unexpected group %v", keys(g))
		}
	}
}

// Rows come newest first by their latest member; a date tie goes to the
// higher UID.
func TestRows_Ordering(t *testing.T) {
	entries := []Entry{
		{Folder: "INBOX", UID: 1, Date: base, MessageID: "p@example.org"},
		{Folder: "INBOX", UID: 2, Date: base.Add(time.Hour), MessageID: "q@example.org"},
		{Folder: "INBOX", UID: 3, Date: base.Add(time.Hour), MessageID: "r@example.org"},
		{Folder: "INBOX", UID: 4, Date: base.Add(3 * time.Hour), InReplyTo: []string{"p@example.org"}},
	}
	rows := Rows(entries, "INBOX", own)
	var got []uint32
	for _, r := range rows {
		got = append(got, r.Latest.UID)
	}
	if want := []uint32{4, 3, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("row order = %v, want %v", got, want)
	}
}

func TestCursor_RoundTrip(t *testing.T) {
	c := Cursor{Date: time.Date(2026, 10, 20, 10, 0, 0, 0, time.FixedZone("CEST", 2*3600)), UID: 790, UIDValidity: 12345}
	s := c.String()
	if s != "2026-10-20T08:00:00Z|790|12345" {
		t.Errorf("String() = %q, want UTC date|uid|uidValidity", s)
	}
	got, err := ParseCursor(s)
	if err != nil {
		t.Fatalf("ParseCursor(%q): %v", s, err)
	}
	if !got.Date.Equal(c.Date) || got.UID != 790 || got.UIDValidity != 12345 {
		t.Errorf("ParseCursor(%q) = %+v, want %+v", s, got, c)
	}

	// The contract example's two-part form: no UIDVALIDITY, never stale.
	got, err = ParseCursor("2026-10-20T08:00:00Z|790")
	if err != nil || got.UID != 790 || got.UIDValidity != 0 {
		t.Errorf("two-part cursor = %+v, %v; want uid 790, uidValidity 0", got, err)
	}

	for _, bad := range []string{"", "x", "2026-10-20T08:00:00Z", "2026-10-20|790", "2026-10-20T08:00:00Z|-1", "2026-10-20T08:00:00Z|abc", "2026-10-20T08:00:00Z|1|x", "2026-10-20T08:00:00Z|1|2|3", "2026-10-20T08:00:00Z|4294967296"} {
		if _, err := ParseCursor(bad); !errors.Is(err, ErrBadCursor) {
			t.Errorf("ParseCursor(%q) error = %v, want ErrBadCursor", bad, err)
		}
	}
}

// Paging with each page's cursor visits every row once, in order, and the
// last page reports no more.
func TestPage_CursorWalk(t *testing.T) {
	var entries []Entry
	for i := 0; i < 7; i++ {
		// Rows 3 and 4 share a date: the UID breaks the tie.
		d := base.Add(time.Duration(i) * time.Hour)
		if i == 4 {
			d = base.Add(3 * time.Hour)
		}
		entries = append(entries, Entry{Folder: "INBOX", UID: uint32(i + 1), Date: d, MessageID: "p" + itoa(uint32(i)) + "@example.org"})
	}
	rows := Rows(entries, "INBOX", own)

	var walked []uint32
	var before *Cursor
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not end")
		}
		page, more := Page(rows, before, 2)
		for _, r := range page {
			walked = append(walked, r.Latest.UID)
		}
		if !more {
			break
		}
		c, err := ParseCursor(CursorAfter(page[len(page)-1], 9).String())
		if err != nil {
			t.Fatalf("cursor: %v", err)
		}
		if c.UIDValidity != 9 {
			t.Fatalf("cursor uidValidity = %d, want 9", c.UIDValidity)
		}
		before = &c
	}
	if want := []uint32{7, 6, 5, 4, 3, 2, 1}; !reflect.DeepEqual(walked, want) {
		t.Errorf("walked = %v, want %v", walked, want)
	}

	// A cursor past the end gives an empty last page.
	end := Cursor{Date: base.Add(-time.Hour), UID: 1}
	if page, more := Page(rows, &end, 2); len(page) != 0 || more {
		t.Errorf("past the end: %d rows, more %v; want none", len(page), more)
	}
	// A cursor whose row is gone continues from its date and UID.
	gone := Cursor{Date: base.Add(5*time.Hour + 30*time.Minute), UID: 100}
	page, _ := Page(rows, &gone, 2)
	if len(page) != 2 || page[0].Latest.UID != 6 {
		t.Errorf("after a gone row: first %v, want 6", page)
	}
}

// Mail to oneself is in the folder and in Sent with one Message-ID: one member.
func TestRows_SelfSentCopyCountsOnce(t *testing.T) {
	at := time.Date(2026, 10, 27, 20, 0, 0, 0, time.UTC)
	entries := []Entry{
		{Folder: "INBOX", UID: 1, Date: at, MessageID: "a@x"},
		{Folder: "Sent", UID: 9, Date: at, MessageID: "a@x"},
		{Folder: "INBOX", UID: 2, Date: at.Add(time.Minute), MessageID: "b@x", InReplyTo: []string{"a@x"}},
		{Folder: "Sent", UID: 10, Date: at.Add(time.Minute), MessageID: "b@x", InReplyTo: []string{"a@x"}},
		// Two copies in one folder stay two messages.
		{Folder: "INBOX", UID: 3, Date: at.Add(2 * time.Minute), MessageID: "c@x", InReplyTo: []string{"b@x"}},
		{Folder: "INBOX", UID: 4, Date: at.Add(2 * time.Minute), MessageID: "c@x", InReplyTo: []string{"b@x"}},
	}
	rows := Rows(entries, "INBOX", nil)
	if len(rows) != 1 || len(rows[0].Members) != 4 {
		t.Fatalf("rows = %+v, want one row of 4 INBOX members", rows)
	}
	for _, m := range rows[0].Members {
		if m.Folder != "INBOX" {
			t.Errorf("member %s:%d kept; the Sent copy should go", m.Folder, m.UID)
		}
	}
	if got := Of(entries, "INBOX", 1); len(got) != 4 {
		t.Errorf("Of = %d members, want 4", len(got))
	}
	// From Sent, the INBOX copies are the ones that go.
	if got := Of(entries, "Sent", 9); len(got) != 4 {
		t.Errorf("Of(Sent) = %d members, want 4", len(got))
	}
}
