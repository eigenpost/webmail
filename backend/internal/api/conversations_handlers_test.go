package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// Handler tests for the conversation routes over imaptest.
// Ids use example.org in place of the contract's <a@x> and the like.

var convBase = time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)

// convMsg is one fixture message: its headers carry Message-ID,
// In-Reply-To and References as a real message's would; the ENVELOPE
// carries In-Reply-To too (dropped under WithGreenmailHeaderQuirk).
func convMsg(uid uint32, minutes int, from, subject, id, inReplyTo, refs string, flags ...string) imaptest.Message {
	var h strings.Builder
	fmt.Fprintf(&h, "From: %s\r\nSubject: %s\r\n", from, subject)
	if id != "" {
		fmt.Fprintf(&h, "Message-ID: <%s>\r\n", id)
	}
	envInReplyTo := ""
	if inReplyTo != "" {
		envInReplyTo = "<" + inReplyTo + ">"
		fmt.Fprintf(&h, "In-Reply-To: %s\r\n", envInReplyTo)
	}
	if refs != "" {
		fmt.Fprintf(&h, "References: %s\r\n", refs)
	}
	h.WriteString("Content-Type: text/plain\r\n\r\nbody of " + subject + "\r\n")
	return imaptest.Message{
		UID: uid, From: []string{from}, To: []string{"alice@example.com"}, Subject: subject,
		Date: convBase.Add(time.Duration(minutes) * time.Minute), MessageID: id, InReplyTo: envInReplyTo,
		Flags: append([]string{}, flags...), Body: h.String(),
	}
}

// vectorFolders is docs/api/conversations.md#test-vectors-conversations in one mailbox:
// INBOX: A <a> (seen); B In-Reply-To <a> (2 h later); D and E "Invoice";
// F and G References <gone>; H In-Reply-To itself.
// Sent: C References <a> <b> (1 h after A); K, a Sent-only message.
// Drafts, Trash and Junk each hold a reply to A.
func vectorFolders(withSent bool) []imaptest.Folder {
	inbox := imaptest.Folder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true, Messages: []imaptest.Message{
		convMsg(1, 0, "Bob <bob@example.org>", "Plan", "a@example.org", "", "", `\Seen`),
		convMsg(2, 120, "Bob <bob@example.org>", "Re: Plan", "b@example.org", "a@example.org", "<a@example.org>"),
		convMsg(3, 10, "bob@example.org", "Invoice", "d@example.org", "", "", `\Seen`),
		convMsg(4, 11, "bob@example.org", "Invoice", "e@example.org", "", "", `\Seen`),
		convMsg(5, 20, "carol@example.net", "Lost", "f@example.org", "", "<gone@example.org>", `\Seen`),
		convMsg(6, 21, "dave@example.org", "Re: Lost", "g@example.org", "", "<gone@example.org>", `\Seen`, `\Flagged`),
		convMsg(7, 30, "erin@example.org", "Self", "h@example.org", "h@example.org", "", `\Seen`),
	}}
	folders := []imaptest.Folder{inbox}
	if withSent {
		folders = append(folders, imaptest.Folder{Name: "Sent", Delimiter: "/", UIDValidity: 3, RealFetch: true, Attributes: []string{`\Sent`}, Messages: []imaptest.Message{
			convMsg(1, 60, "Alice <alice@example.com>", "Re: Plan", "c@example.org", "", "<a@example.org> <b@example.org>", `\Seen`),
			convMsg(2, 200, "alice@example.com", "Only sent", "k@example.org", "", "", `\Seen`),
		}})
	}
	for i, name := range []string{"Drafts", "Trash", "Junk"} {
		folders = append(folders, imaptest.Folder{Name: name, Delimiter: "/", UIDValidity: uint32(7 + i), RealFetch: true, Attributes: []string{`\` + name}, Messages: []imaptest.Message{
			convMsg(1, 300, "alice@example.com", "Re: Plan", name+"@example.org", "a@example.org", "<a@example.org>"),
		}})
	}
	return folders
}

type convSetup struct {
	h       http.Handler
	indexes *ConversationIndexes
	clock   *testClock
}

// newConvSetup mounts the handlers over servers, one per account ID, with
// the indexes on a settable clock. Users and accounts are ownedAccounts'.
func newConvSetup(t *testing.T, servers map[string]*imaptest.Server) *convSetup {
	t.Helper()
	return newConvSetupWith(t, servers)
}

// newConvSetupWith is newConvSetup with handler options.
func newConvSetupWith(t *testing.T, servers map[string]*imaptest.Server, opts ...ImapHandlersOption) *convSetup {
	t.Helper()
	p := pool.New(pool.Config{LivenessAfter: time.Hour})
	t.Cleanup(func() {
		if err := p.Close(context.Background()); err != nil {
			t.Errorf("pool close: %v", err)
		}
	})
	resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
		srv, ok := servers[accountID]
		if !ok {
			return nil, fmt.Errorf("no server for %s", accountID)
		}
		host, portStr, err := net.SplitHostPort(srv.Addr())
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, err
		}
		return p.Lease(ctx, "user", imap.SessionConfig{AccountID: accountID, Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: "user", Secret: "pass"})
	}
	clock := &testClock{now: time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)}
	indexes := NewConversationIndexes()
	indexes.now = clock.Now
	svc := &fakeAuthService{ListAccountsFunc: ownedAccounts}
	return &convSetup{h: NewConversationHandlers(svc, resolve, indexes, opts...), indexes: indexes, clock: clock}
}

// get requests path as userID ("" for no user); user-1 signs in as
// alice@example.com, user-2 as bob@example.org.
func (s *convSetup) get(t *testing.T, userID, path string) *httptest.ResponseRecorder {
	t.Helper()
	h := s.h
	if userID != "" {
		signIn := map[string]string{"user-1": "alice@example.com", "user-2": "bob@example.org"}[userID]
		h = withUser(auth.User{ID: userID, SignInAddress: &signIn}, h)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func listPath(account, folder, query string) string {
	p := "/api/v1/accounts/" + account + "/folders/" + url.PathEscape(folder) + "/conversations"
	if query != "" {
		p += "?" + query
	}
	return p
}

func convPath(account, folder string, uid uint32, query string) string {
	p := "/api/v1/accounts/" + account + "/folders/" + url.PathEscape(folder) + "/messages/" + strconv.FormatUint(uint64(uid), 10) + "/conversation"
	if query != "" {
		p += "?" + query
	}
	return p
}

type convRowJSON struct {
	Latest struct {
		UID      uint32 `json:"uid"`
		Envelope struct {
			Subject string `json:"subject"`
		} `json:"envelope"`
	} `json:"latest"`
	Count          int                        `json:"count"`
	Participants   []conversation.Participant `json:"participants"`
	Unread         bool                       `json:"unread"`
	Flagged        bool                       `json:"flagged"`
	Muted          bool                       `json:"muted"`
	HasAttachments bool                       `json:"hasAttachments"`
	Members        []memberRef                `json:"members"`
}

type convListJSON struct {
	UIDValidity   uint32        `json:"uidValidity"`
	Conversations []convRowJSON `json:"conversations"`
	NextBefore    *string       `json:"nextBefore"`
}

type convMemberJSON struct {
	Folder      string   `json:"folder"`
	UID         uint32   `json:"uid"`
	UIDValidity uint32   `json:"uidValidity"`
	Flags       []string `json:"flags"`
	InReplyTo   string   `json:"inReplyTo"`
	MessageID   string   `json:"messageId"`
	Envelope    struct {
		Subject string `json:"subject"`
	} `json:"envelope"`
}

type convJSON struct {
	Members   []convMemberJSON `json:"members"`
	Truncated bool             `json:"truncated"`
}

func decodeOK[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s, want 200", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

// refs renders members as "folder/uid".
func refs(members []memberRef) []string {
	out := make([]string, 0, len(members))
	for _, m := range members {
		out = append(out, fmt.Sprintf("%s/%d", m.Folder, m.UID))
	}
	return out
}

func rowSummary(rows []convRowJSON) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%d:%s", r.Latest.UID, strings.Join(refs(r.Members), ",")))
	}
	return out
}

// entryFetches returns the UIDs the index fetched entries for (FETCHes
// with ENVELOPE and a header section), per folder selected at the time,
// ascending, a UID fetched twice listed twice.
func entryFetches(t *testing.T, srv *imaptest.Server) map[string][]uint32 {
	t.Helper()
	out := map[string][]uint32{}
	selected := ""
	for _, line := range srv.Lines() {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		verb := strings.ToUpper(fields[1])
		if verb == "SELECT" || verb == "EXAMINE" {
			selected = strings.Trim(fields[2], `"`)
			continue
		}
		if verb != "UID" || len(fields) < 4 || !strings.EqualFold(fields[2], "FETCH") || !strings.Contains(line, "ENVELOPE") || !strings.Contains(line, "HEADER") {
			continue
		}
		out[selected] = append(out[selected], parseUIDSet(t, fields[3])...)
	}
	for _, uids := range out {
		slices.Sort(uids)
	}
	return out
}

func parseUIDSet(t *testing.T, set string) []uint32 {
	t.Helper()
	var out []uint32
	for _, part := range strings.Split(set, ",") {
		lo, hi, isRange := strings.Cut(part, ":")
		a, err := strconv.ParseUint(lo, 10, 32)
		if err != nil {
			t.Fatalf("uid set %q: %v", set, err)
		}
		b := a
		if isRange {
			if b, err = strconv.ParseUint(hi, 10, 32); err != nil {
				t.Fatalf("uid set %q: %v", set, err)
			}
		}
		for u := min(a, b); u <= max(a, b); u++ {
			out = append(out, uint32(u))
		}
	}
	slices.Sort(out)
	return out
}

func seq(from, to uint32) []uint32 {
	var out []uint32
	for u := from; u <= to; u++ {
		out = append(out, u)
	}
	return out
}

// TestConversations_ContractVectors: the list holds the vectors' rows
// newest first (the A-B-C thread led by B, the two Invoices apart, F and
// G together, H alone, Sent-only K absent), and A's conversation is A, C,
// B.
func TestConversations_ContractVectors(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if got.UIDValidity != 1 || got.NextBefore != nil {
		t.Errorf("uidValidity %d nextBefore %v, want 1 and none", got.UIDValidity, got.NextBefore)
	}
	want := []string{
		"2:INBOX/1,Sent/1,INBOX/2",
		"7:INBOX/7",
		"6:INBOX/5,INBOX/6",
		"4:INBOX/4",
		"3:INBOX/3",
	}
	if rs := rowSummary(got.Conversations); !reflect.DeepEqual(rs, want) {
		t.Fatalf("rows = %v, want %v", rs, want)
	}
	thread := got.Conversations[0]
	if thread.Count != 3 || !thread.Unread || thread.Flagged || thread.Latest.Envelope.Subject != "Re: Plan" {
		t.Errorf("thread row = %+v, want count 3, unread, not flagged, latest B", thread)
	}
	if thread.Members[1].UIDValidity != 3 || thread.Members[0].UIDValidity != 1 {
		t.Errorf("members %+v, want each with its folder's uidValidity", thread.Members)
	}
	wantP := []conversation.Participant{{Name: "Bob", Address: "bob@example.org"}, {Name: "Alice", Address: "alice@example.com"}}
	if !reflect.DeepEqual(thread.Participants, wantP) {
		t.Errorf("participants = %+v, want %+v", thread.Participants, wantP)
	}
	if lost := got.Conversations[2]; lost.Count != 2 || lost.Unread || !lost.Flagged {
		t.Errorf("F/G row = %+v, want count 2, read, flagged", lost)
	}

	conv := decodeOK[convJSON](t, s.get(t, "user-1", convPath("acct1", "INBOX", 1, "v=1")))
	var keys []string
	for _, m := range conv.Members {
		keys = append(keys, fmt.Sprintf("%s/%d", m.Folder, m.UID))
	}
	if !reflect.DeepEqual(keys, []string{"INBOX/1", "Sent/1", "INBOX/2"}) || conv.Truncated {
		t.Fatalf("conversation of A = %v truncated %v, want A, C, B", keys, conv.Truncated)
	}
	if a, b := conv.Members[0], conv.Members[2]; a.MessageID != "<a@example.org>" || a.InReplyTo != "" || b.InReplyTo != "<a@example.org>" || b.Envelope.Subject != "Re: Plan" {
		t.Errorf("A = %+v, B = %+v; want ids in brackets and B replying to A", a, b)
	}
	if !strings.Contains(s.get(t, "user-1", convPath("acct1", "INBOX", 1, "")).Body.String(), `"members"`) {
		t.Error("without ?v= the conversation is not served")
	}
}

// TestConversations_GreenmailQuirk: the same vectors link on a server that
// answers HEADER.FIELDS with nothing and leaves In-Reply-To out of the
// ENVELOPE.
func TestConversations_GreenmailQuirk(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)), imaptest.WithGreenmailHeaderQuirk())
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	want := []string{"2:INBOX/1,Sent/1,INBOX/2", "7:INBOX/7", "6:INBOX/5,INBOX/6", "4:INBOX/4", "3:INBOX/3"}
	if rs := rowSummary(got.Conversations); !reflect.DeepEqual(rs, want) {
		t.Fatalf("rows = %v, want %v", rs, want)
	}
	conv := decodeOK[convJSON](t, s.get(t, "user-1", convPath("acct1", "INBOX", 2, "")))
	if len(conv.Members) != 3 || conv.Members[2].InReplyTo != "<a@example.org>" {
		t.Errorf("conversation of B = %+v, want 3 members with B's In-Reply-To from its header", conv.Members)
	}
}

// TestConversations_ReadingSent: Sent is read alone, so C is a row of one
// and A is not a member; K has its row.
func TestConversations_ReadingSent(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "Sent", "")))
	if rs, want := rowSummary(got.Conversations), []string{"2:Sent/2", "1:Sent/1"}; !reflect.DeepEqual(rs, want) {
		t.Fatalf("Sent rows = %v, want %v", rs, want)
	}
	if got.UIDValidity != 3 {
		t.Errorf("uidValidity = %d, want Sent's 3", got.UIDValidity)
	}
	if f := entryFetches(t, srv); len(f["INBOX"]) != 0 {
		t.Errorf("reading Sent fetched INBOX entries %v", f["INBOX"])
	}
	conv := decodeOK[convJSON](t, s.get(t, "user-1", convPath("acct1", "Sent", 1, "v=3")))
	if len(conv.Members) != 1 || conv.Members[0].Folder != "Sent" {
		t.Errorf("C's conversation in Sent = %+v, want C alone", conv.Members)
	}
}

// TestConversations_NoSentFolder: without Sent, members come from the
// folder only and nothing is created.
func TestConversations_NoSentFolder(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(false)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if rs := rowSummary(got.Conversations); len(rs) != 5 || rs[0] != "2:INBOX/1,INBOX/2" {
		t.Fatalf("rows = %v, want the A-B thread first without Sent", rs)
	}
	if srv.HasFolder("Sent") || srv.CountCommand("CREATE") != 0 {
		t.Error("a Sent folder was created")
	}
}

// TestConversations_FlagsFresh: flags are read with every page, so a
// message read elsewhere shows read without its entry being fetched again.
func TestConversations_FlagsFresh(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	fetched := entryFetches(t, srv)
	srv.SetFlagsFromOutside("INBOX", 2, []string{`\Seen`})
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if got.Conversations[0].Unread {
		t.Error("thread still unread after B was read elsewhere")
	}
	if after := entryFetches(t, srv); !reflect.DeepEqual(after, fetched) {
		t.Errorf("a flag change refetched entries: %v, was %v", after, fetched)
	}
}

// TestConversations_Incremental: an unchanged folder is not searched or
// fetched again; a new message is fetched alone and joins its thread.
func TestConversations_Incremental(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	first := entryFetches(t, srv)
	if !reflect.DeepEqual(first["INBOX"], seq(1, 7)) || !reflect.DeepEqual(first["Sent"], seq(1, 2)) {
		t.Fatalf("initial build fetched %v, want INBOX 1-7 and Sent 1-2", first)
	}
	searches := srv.CountCommand("UID SEARCH")

	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if n := srv.CountCommand("UID SEARCH"); n != searches {
		t.Errorf("unchanged folders searched again (%d searches, was %d)", n, searches)
	}
	if again := entryFetches(t, srv); !reflect.DeepEqual(again, first) {
		t.Errorf("unchanged folders refetched: %v", again)
	}

	srv.AppendFromOutside("INBOX", convMsg(8, 240, "Bob <bob@example.org>", "Re: Plan", "n@example.org", "c@example.org", "<a@example.org> <b@example.org> <c@example.org>"))
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if rs := rowSummary(got.Conversations); rs[0] != "8:INBOX/1,Sent/1,INBOX/2,INBOX/8" || got.Conversations[0].Count != 4 {
		t.Errorf("rows = %v, want the new reply leading a thread of 4", rs)
	}
	after := entryFetches(t, srv)
	if !reflect.DeepEqual(after["INBOX"], append(seq(1, 7), 8)) || !reflect.DeepEqual(after["Sent"], seq(1, 2)) {
		t.Errorf("after the new message fetched %v, want only INBOX 8 more", after)
	}
}

// TestConversations_Expunge: a message removed elsewhere leaves its row.
func TestConversations_Expunge(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	srv.RemoveFromOutside("INBOX", 2)
	srv.RemoveFromOutside("Sent", 1)
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	want := []string{"7:INBOX/7", "6:INBOX/5,INBOX/6", "4:INBOX/4", "3:INBOX/3", "1:INBOX/1"}
	if rs := rowSummary(got.Conversations); !reflect.DeepEqual(rs, want) {
		t.Errorf("rows = %v, want %v", rs, want)
	}
	if f := entryFetches(t, srv); !reflect.DeepEqual(f["INBOX"], seq(1, 7)) {
		t.Errorf("an expunge refetched entries: %v", f)
	}
}

// TestConversations_UIDValidityRebuild: a recreated folder is indexed
// again from scratch; a cursor from before answers 409.
func TestConversations_UIDValidityRebuild(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	page := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "limit=2")))
	if page.NextBefore == nil {
		t.Fatal("first page of 2 has no nextBefore")
	}
	srv.SetUIDValidity("INBOX", 99)

	rec := s.get(t, "user-1", listPath("acct1", "INBOX", "limit=2&before="+url.QueryEscape(*page.NextBefore)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"uid_validity_changed"`) {
		t.Fatalf("stale cursor: status %d body %s, want 409 uid_validity_changed", rec.Code, rec.Body.String())
	}
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if got.UIDValidity != 99 || len(got.Conversations) != 5 || got.Conversations[0].Members[0].UIDValidity != 99 {
		t.Errorf("after the change: uidValidity %d rows %v, want 99 and the same 5 rows", got.UIDValidity, rowSummary(got.Conversations))
	}
	f := entryFetches(t, srv)
	if want := []uint32{1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}; !reflect.DeepEqual(f["INBOX"], want) {
		t.Errorf("INBOX entries fetched %v, want 1-7 twice (rebuilt)", f["INBOX"])
	}
	if !reflect.DeepEqual(f["Sent"], seq(1, 2)) {
		t.Errorf("Sent entries fetched %v, want once: its UIDVALIDITY did not change", f["Sent"])
	}
}

// TestConversations_PagingExtendsWindow: 2,600 messages: the index starts
// with the newest 2,000 and a page past the window's end adds 500 more,
// then the rest; every page is in order and the last has no nextBefore.
func TestConversations_PagingExtendsWindow(t *testing.T) {
	t.Parallel()
	inbox := imaptest.Folder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true}
	for uid := uint32(1); uid <= 2600; uid++ {
		id := fmt.Sprintf("m%d@example.org", uid)
		inbox.Messages = append(inbox.Messages, imaptest.Message{
			UID: uid, From: []string{"bob@example.org"}, Subject: "n", MessageID: id, Flags: []string{`\Seen`},
			Date: convBase.Add(time.Duration(uid) * time.Minute),
			Body: "Subject: n\r\nMessage-ID: <" + id + ">\r\n\r\nx\r\n",
		})
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{inbox}))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	first := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "limit=100")))
	if len(first.Conversations) != 100 || first.Conversations[0].Latest.UID != 2600 || first.NextBefore == nil {
		t.Fatalf("first page: %d rows from %d, nextBefore %v", len(first.Conversations), first.Conversations[0].Latest.UID, first.NextBefore)
	}
	if f := entryFetches(t, srv)["INBOX"]; !reflect.DeepEqual(f, seq(601, 2600)) {
		t.Fatalf("initial window fetched %d UIDs (%d..%d), want 601-2600", len(f), f[0], f[len(f)-1])
	}

	cursorAt := func(uid uint32) string {
		return conversation.Cursor{Date: convBase.Add(time.Duration(uid) * time.Minute), UID: uid, UIDValidity: 1}.String()
	}
	// Right after the window's oldest message: the window grows by 500.
	page := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "limit=100&before="+url.QueryEscape(cursorAt(601)))))
	if len(page.Conversations) != 100 || page.Conversations[0].Latest.UID != 600 || page.Conversations[99].Latest.UID != 501 || page.NextBefore == nil {
		t.Fatalf("page past the window: %v", rowSummary(page.Conversations)[:1])
	}
	if f := entryFetches(t, srv)["INBOX"]; !reflect.DeepEqual(f, seq(101, 2600)) {
		t.Fatalf("after one extension fetched %d UIDs from %d, want 101-2600", len(f), f[0])
	}
	if *page.NextBefore != cursorAt(501) {
		t.Errorf("nextBefore = %q, want %q", *page.NextBefore, cursorAt(501))
	}

	last := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "limit=100&before="+url.QueryEscape(cursorAt(101)))))
	if len(last.Conversations) != 100 || last.Conversations[99].Latest.UID != 1 || last.NextBefore != nil {
		t.Fatalf("last page: %d rows ending %d, nextBefore %v; want 100 ending 1 and none", len(last.Conversations), last.Conversations[len(last.Conversations)-1].Latest.UID, last.NextBefore)
	}
	if f := entryFetches(t, srv)["INBOX"]; !reflect.DeepEqual(f, seq(1, 2600)) {
		t.Errorf("after the second extension fetched %d UIDs, want 1-2600 each once", len(f))
	}
}

// TestConversations_Expiry: an index used within 10 minutes is kept; one
// unused for 10 minutes is dropped and built again.
func TestConversations_Expiry(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	lists := srv.CountCommand("LIST")
	s.clock.Add(10*time.Minute - time.Second)
	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if f := entryFetches(t, srv); !reflect.DeepEqual(f["INBOX"], seq(1, 7)) || srv.CountCommand("LIST") != lists {
		t.Fatalf("at 9:59 the index was rebuilt: %v", f)
	}

	s.clock.Add(10 * time.Minute) // 10:00 since the last use
	decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	f := entryFetches(t, srv)
	if want := []uint32{1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}; !reflect.DeepEqual(f["INBOX"], want) {
		t.Errorf("at 10:00 INBOX entries fetched %v, want 1-7 again", f["INBOX"])
	}
	if srv.CountCommand("LIST") == lists {
		t.Error("at 10:00 special folders were not resolved again")
	}
}

// TestConversations_Forget: dropping an account (WithAccountChanged) drops
// its indexes only.
func TestConversations_Forget(t *testing.T) {
	t.Parallel()
	srv1 := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv1.Close()
	srv2 := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv2.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv1, "acct2": srv2})

	for _, a := range []string{"acct1", "acct2"} {
		decodeOK[convListJSON](t, s.get(t, "user-1", listPath(a, "INBOX", "")))
	}
	s.indexes.Forget("acct1")
	for _, a := range []string{"acct1", "acct2"} {
		decodeOK[convListJSON](t, s.get(t, "user-1", listPath(a, "INBOX", "")))
	}
	if f := entryFetches(t, srv1)["INBOX"]; len(f) != 14 {
		t.Errorf("acct1 fetched %v, want 1-7 twice (forgotten)", f)
	}
	if f := entryFetches(t, srv2)["INBOX"]; !reflect.DeepEqual(f, seq(1, 7)) {
		t.Errorf("acct2 fetched %v, want 1-7 once (kept)", f)
	}
}

// TestConversations_NoSharing: each account has its own index, and an
// account is served only to its owner.
func TestConversations_NoSharing(t *testing.T) {
	t.Parallel()
	srv1 := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv1.Close()
	srv2 := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true, Messages: []imaptest.Message{
		convMsg(1, 0, "carol@example.net", "Other", "o@example.net", "", ""),
	}}}))
	defer srv2.Close()
	srv3 := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true, Messages: []imaptest.Message{
		convMsg(1, 0, "dave@example.org", "Bob's", "q@example.org", "", ""),
	}}}))
	defer srv3.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv1, "acct2": srv2, "acct3": srv3})

	if got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", ""))); len(got.Conversations) != 5 {
		t.Fatalf("acct1 rows = %v, want 5", rowSummary(got.Conversations))
	}
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct2", "INBOX", "")))
	if rs := rowSummary(got.Conversations); !reflect.DeepEqual(rs, []string{"1:INBOX/1"}) || got.Conversations[0].Latest.Envelope.Subject != "Other" {
		t.Errorf("acct2 rows = %v, want its own one row", rs)
	}
	if got := decodeOK[convListJSON](t, s.get(t, "user-2", listPath("acct3", "INBOX", ""))); len(got.Conversations) != 1 || got.Conversations[0].Latest.Envelope.Subject != "Bob's" {
		t.Errorf("acct3 rows = %v, want bob's one row", rowSummary(got.Conversations))
	}
	for _, path := range []string{listPath("acct1", "INBOX", ""), convPath("acct1", "INBOX", 1, "")} {
		if rec := s.get(t, "user-2", path); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("user-2 GET %s: status %d body %s, want 404 not_found", path, rec.Code, rec.Body.String())
		}
	}
}

// TestConversations_Errors: request validation and the contract's error
// answers.
func TestConversations_Errors(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})
	stale := conversation.Cursor{Date: convBase, UID: 3, UIDValidity: 2}.String()

	tests := []struct {
		name, user, path string
		status           int
		code, field      string
	}{
		{"limit 0", "user-1", listPath("acct1", "INBOX", "limit=0"), 400, "invalid_request", "limit"},
		{"limit 101", "user-1", listPath("acct1", "INBOX", "limit=101"), 400, "invalid_request", "limit"},
		{"limit text", "user-1", listPath("acct1", "INBOX", "limit=ten"), 400, "invalid_request", "limit"},
		{"malformed before", "user-1", listPath("acct1", "INBOX", "before=yesterday"), 400, "invalid_request", "before"},
		{"Drafts listed per message", "user-1", listPath("acct1", "Drafts", ""), 400, "invalid_request", ""},
		{"Trash listed per message", "user-1", listPath("acct1", "Trash", ""), 400, "invalid_request", ""},
		{"Spam listed per message", "user-1", listPath("acct1", "Junk", ""), 400, "invalid_request", ""},
		{"stale cursor", "user-1", listPath("acct1", "INBOX", "before="+url.QueryEscape(stale)), 409, "uid_validity_changed", ""},
		{"list unauthenticated", "", listPath("acct1", "INBOX", ""), 401, "unauthenticated", ""},
		{"unknown account", "user-1", listPath("acct9", "INBOX", ""), 404, "not_found", ""},
		{"unknown uid", "user-1", convPath("acct1", "INBOX", 404, ""), 404, "not_found", ""},
		{"wrong v", "user-1", convPath("acct1", "INBOX", 1, "v=2"), 409, "uid_validity_changed", ""},
		{"wrong v in Drafts", "user-1", convPath("acct1", "Drafts", 1, "v=1"), 409, "uid_validity_changed", ""},
		{"bad v", "user-1", convPath("acct1", "INBOX", 1, "v=x"), 400, "bad_request", ""},
		{"bad uid", "user-1", "/api/v1/accounts/acct1/folders/INBOX/messages/x/conversation", 400, "bad_request", ""},
		{"conversation unauthenticated", "", convPath("acct1", "INBOX", 1, ""), 401, "unauthenticated", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := s.get(t, tt.user, tt.path)
			var body struct {
				Error   string `json:"error"`
				Field   string `json:"field"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
			if rec.Code != tt.status || body.Error != tt.code || body.Field != tt.field {
				t.Errorf("status %d body %s, want %d %s field %q", rec.Code, rec.Body.String(), tt.status, tt.code, tt.field)
			}
			if strings.HasSuffix(tt.name, "listed per message") && body.Message != "folder is listed per message" {
				t.Errorf("message = %q, want the contract's", body.Message)
			}
		})
	}

	// A two-part cursor (no UIDVALIDITY) is never stale.
	old := conversation.Cursor{Date: convBase.Add(25 * time.Minute), UID: 7}
	oldStr := strings.TrimSuffix(old.String(), "|0")
	got := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "before="+url.QueryEscape(oldStr))))
	if rs := rowSummary(got.Conversations); len(rs) != 3 || rs[0] != "6:INBOX/5,INBOX/6" {
		t.Errorf("after a two-part cursor rows = %v, want G's row onwards", rs)
	}
}

// TestConversation_SpecialFoldersAlone: in Drafts, Trash and Spam a message
// is its conversation alone, although it replies to A.
func TestConversation_SpecialFoldersAlone(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(vectorFolders(true)))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	for i, folder := range []string{"Drafts", "Trash", "Junk"} {
		conv := decodeOK[convJSON](t, s.get(t, "user-1", convPath("acct1", folder, 1, "v="+strconv.Itoa(7+i))))
		if len(conv.Members) != 1 || conv.Members[0].Folder != folder || conv.Members[0].UID != 1 || conv.Members[0].InReplyTo != "<a@example.org>" {
			t.Errorf("%s: members %+v, want the message alone", folder, conv.Members)
		}
	}
	if rec := s.get(t, "user-1", convPath("acct1", "Trash", 5, "")); rec.Code != http.StatusNotFound {
		t.Errorf("unknown uid in Trash: status %d, want 404", rec.Code)
	}
}

// TestConversation_Truncated: a conversation of 205 gives its newest 200,
// oldest first, with truncated set.
func TestConversation_Truncated(t *testing.T) {
	t.Parallel()
	inbox := imaptest.Folder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true}
	inbox.Messages = append(inbox.Messages, convMsg(1, 0, "bob@example.org", "Long", "root@example.org", "", ""))
	for uid := uint32(2); uid <= 205; uid++ {
		inbox.Messages = append(inbox.Messages, convMsg(uid, int(uid), "bob@example.org", "Re: Long", fmt.Sprintf("r%d@example.org", uid), "root@example.org", "<root@example.org>"))
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{inbox}))
	defer srv.Close()
	s := newConvSetup(t, map[string]*imaptest.Server{"acct1": srv})

	conv := decodeOK[convJSON](t, s.get(t, "user-1", convPath("acct1", "INBOX", 1, "")))
	if !conv.Truncated || len(conv.Members) != 200 || conv.Members[0].UID != 6 || conv.Members[199].UID != 205 {
		t.Fatalf("truncated %v, %d members from %d; want true, 200 from 6 to 205", conv.Truncated, len(conv.Members), conv.Members[0].UID)
	}
	rows := decodeOK[convListJSON](t, s.get(t, "user-1", listPath("acct1", "INBOX", "")))
	if len(rows.Conversations) != 1 || rows.Conversations[0].Count != 205 || len(rows.Conversations[0].Members) != 205 {
		t.Errorf("list row count %d, want one row of 205", rows.Conversations[0].Count)
	}
}
