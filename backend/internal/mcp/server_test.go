package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

const (
	readSecret    = auth.AssistantSecretPrefix + "rrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrr"
	draftSecret   = auth.AssistantSecretPrefix + "ddddddddddddddddddddddddddddddddddddddddddd"
	revokedSecret = auth.AssistantSecretPrefix + "vvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvv"
	accountA      = "11111111-1111-1111-1111-111111111111"
	accountB      = "22222222-2222-2222-2222-222222222222"
	site          = "https://mail.example.com"
)

// fakeAssistants knows the read connection's secret, the draft one's and
// the revoked one's, and keeps the activity and draft rows it is given.
type fakeAssistants struct {
	conn  auth.AssistantConnection
	draft auth.AssistantConnection

	mu      sync.Mutex
	entries []auth.AssistantActivity
	drafts  []auth.AssistantDraft
}

func (f *fakeAssistants) Authenticate(_ context.Context, secret string) (auth.AssistantConnection, error) {
	switch secret {
	case readSecret:
		return f.conn, nil
	case draftSecret:
		return f.draft, nil
	case revokedSecret:
		return auth.AssistantConnection{}, auth.ErrAssistantRevoked
	}
	return auth.AssistantConnection{}, auth.ErrAssistantSecretInvalid
}

func (f *fakeAssistants) Record(_ context.Context, e auth.AssistantActivity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	return nil
}

func (f *fakeAssistants) RecordDraft(_ context.Context, _ string, d auth.AssistantDraft) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drafts = append(f.drafts, d)
	return nil
}

func (f *fakeAssistants) findLocked(accountID, folder string, uidValidity, uid uint32) int {
	return slices.IndexFunc(f.drafts, func(d auth.AssistantDraft) bool {
		return d.AccountID == accountID && d.Folder == folder && d.UIDValidity == uidValidity && d.UID == uid
	})
}

func (f *fakeAssistants) FindDraft(_ context.Context, _, accountID, folder string, uidValidity, uid uint32) (auth.AssistantDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.findLocked(accountID, folder, uidValidity, uid); i >= 0 {
		return f.drafts[i], nil
	}
	return auth.AssistantDraft{}, auth.ErrAssistantDraftNotFound
}

func (f *fakeAssistants) MoveDraft(_ context.Context, _, accountID, folder string, uidValidity, oldUID, newUID uint32, messageID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.findLocked(accountID, folder, uidValidity, oldUID)
	if i < 0 {
		return auth.ErrAssistantDraftNotFound
	}
	f.drafts[i].UID, f.drafts[i].MessageID = newUID, messageID
	return nil
}

func (f *fakeAssistants) ForgetDraft(_ context.Context, _, accountID, folder string, uidValidity, uid uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.findLocked(accountID, folder, uidValidity, uid); i >= 0 {
		f.drafts = slices.Delete(f.drafts, i, i+1)
	}
	return nil
}

func (f *fakeAssistants) draftRows() []auth.AssistantDraft {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.drafts)
}

// Drafts makes the fake the REST handlers' draft authors too.
func (f *fakeAssistants) Drafts(_ context.Context, _, accountID string) ([]auth.AssistantDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []auth.AssistantDraft
	for _, d := range f.drafts {
		if d.AccountID == accountID {
			d.ConnectionName = "Claude"
			out = append(out, d)
		}
	}
	return out, nil
}

type fakeSignatures struct{ signatures []auth.Signature }

func (f *fakeSignatures) ListSignatures(context.Context, string) ([]auth.Signature, error) {
	return f.signatures, nil
}

func (f *fakeAssistants) activity() []auth.AssistantActivity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.entries)
}

type fakePeople struct {
	user     auth.User
	accounts []auth.AccountSummary
}

func (f *fakePeople) GetUser(context.Context, string) (auth.User, error) { return f.user, nil }
func (f *fakePeople) ListAccounts(context.Context, string) ([]auth.AccountSummary, error) {
	return f.accounts, nil
}

type fakeOperator struct{ allowed bool }

func (f *fakeOperator) AssistantsAllowed(string) bool { return f.allowed }

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// recordingReader notes the queries it searched with.
type recordingReader struct {
	MailReader
	mu      *sync.Mutex
	queries *[]imap.SearchQuery
}

func (r recordingReader) Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, []imap.SearchFilter, error) {
	r.mu.Lock()
	*r.queries = append(*r.queries, q)
	r.mu.Unlock()
	return r.MailReader.Search(ctx, folder, q)
}

type fixture struct {
	t          *testing.T
	srv        *imaptest.Server
	assistants *fakeAssistants
	signatures *fakeSignatures
	locks      *api.AccountLocks
	people     *fakePeople
	operator   *fakeOperator
	clock      *fakeClock
	url        string

	mu       sync.Mutex
	resolved int
	queries  []imap.SearchQuery
	// resolveErr, when set, is what every resolve answers.
	resolveErr error
}

func sessionConfig(t *testing.T, srv *imaptest.Server, accountID string) imap.SessionConfig {
	t.Helper()
	host, portStr, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return imap.SessionConfig{AccountID: accountID, Host: host, Port: port, TLSMode: imap.TLSModeNone, Username: "user", Secret: "pass"}
}

func connect(ctx context.Context, t *testing.T, srv *imaptest.Server, accountID string) (*imap.Session, error) {
	s := &imap.Session{}
	if err := s.Connect(ctx, sessionConfig(t, srv, accountID)); err != nil {
		return nil, err
	}
	return s, nil
}

func newFixture(t *testing.T, folders []imaptest.Folder) *fixture {
	t.Helper()
	srv := imaptest.NewServer(t, imaptest.WithFolders(folders))
	t.Cleanup(srv.Close)
	address := "alice@example.com"
	f := &fixture{
		t:   t,
		srv: srv,
		assistants: &fakeAssistants{conn: auth.AssistantConnection{
			ID: "conn-1", UserID: "user-1", Name: "Claude", Permission: auth.AssistantPermissionRead, AccountIDs: []string{accountA},
		}, draft: auth.AssistantConnection{
			ID: "conn-2", UserID: "user-1", Name: "Claude", Permission: auth.AssistantPermissionDraft, AccountIDs: []string{accountA},
		}},
		signatures: &fakeSignatures{},
		locks:      api.NewAccountLocks(),
		people: &fakePeople{
			user: auth.User{ID: "user-1", SignInAddress: &address},
			accounts: []auth.AccountSummary{
				{ID: accountA, IMAPUsername: "alice@example.com", IsPrimary: true, CredentialStatus: auth.CredentialStatusOK},
				{ID: accountB, IMAPUsername: "alice@example.org", CredentialStatus: auth.CredentialStatusOK},
			},
		},
		operator: &fakeOperator{allowed: true},
		clock:    &fakeClock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)},
	}
	h, err := NewHandler(Options{
		Assistants: f.assistants,
		People:     f.people,
		Operator:   f.operator,
		Resolve: func(ctx context.Context, userID, accountID string) (MailReader, error) {
			f.mu.Lock()
			f.resolved++
			resolveErr := f.resolveErr
			f.mu.Unlock()
			if resolveErr != nil {
				return nil, resolveErr
			}
			s, err := connect(ctx, t, srv, accountID)
			if err != nil {
				return nil, err
			}
			return recordingReader{MailReader: s, mu: &f.mu, queries: &f.queries}, nil
		},
		Signatures:     f.signatures,
		Language:       func(context.Context, string) (string, error) { return "en", nil },
		LockDrafts:     f.locks.Lock,
		Site:           func(*http.Request) string { return site },
		CallsPerMinute: 60,
		Now:            f.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

// bearer adds the Authorization header to every request.
type bearer struct {
	secret string
	next   http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.secret)
	return b.next.RoundTrip(r)
}

func (f *fixture) client(secret string) *sdk.ClientSession {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := c.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             f.url,
		HTTPClient:           &http.Client{Transport: bearer{secret: secret, next: http.DefaultTransport}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		f.t.Fatalf("connect: %v", err)
	}
	f.t.Cleanup(func() {
		if err := session.Close(); err != nil {
			f.t.Logf("closing the client session: %v", err)
		}
	})
	return session
}

// call calls tool and returns the result with its structured content
// decoded into out (when out is non-nil).
func call(t *testing.T, s *sdk.ClientSession, tool string, args map[string]any, out any) *sdk.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := s.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: no content", tool)
	}
	if text, ok := res.Content[0].(*sdk.TextContent); !ok || text.Text != mailPreface {
		t.Fatalf("%s: first content = %#v, want the mailbox preface", tool, res.Content[0])
	}
	if out != nil {
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: structured content %s: %v", tool, data, err)
		}
	}
	return res
}

// wantRefused checks res is a tool error with reason.
func wantRefused(t *testing.T, res *sdk.CallToolResult, reason string) refusal {
	t.Helper()
	if !res.IsError {
		t.Fatalf("result is not an error: %+v", res)
	}
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r refusal
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("refusal %s: %v", data, err)
	}
	if r.Reason != reason {
		t.Fatalf("reason = %q (%s), want %q", r.Reason, r.Message, reason)
	}
	return r
}

func msg(uid uint32, subject, from string, seen bool, body string) imaptest.Message {
	m := imaptest.Message{
		UID: uid, Subject: subject, From: []string{from}, To: []string{"alice@example.com"},
		Date: time.Date(2026, 11, 20+int(uid%5), 9, 0, 0, 0, time.UTC), MessageID: "m" + strconv.Itoa(int(uid)) + "@example.org",
		Body: body,
	}
	if seen {
		m.Flags = []string{`\Seen`}
	}
	return m
}

func plainBody(subject, text string) string {
	return "From: Bob <bob@example.org>\r\nTo: alice@example.com\r\nSubject: " + subject +
		"\r\nMessage-ID: <x@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + text
}

func inbox(messages ...imaptest.Message) []imaptest.Folder {
	return []imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, Exists: uint32(len(messages)), Unseen: 1, RealFetch: true, Messages: messages},
		{Name: "Sent", Delimiter: "/", UIDValidity: 8, Attributes: []string{`\Sent`}, RealFetch: true},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 9, Attributes: []string{`\Drafts`}, RealFetch: true},
	}
}

func TestToolsList_ReadConnectionHasTheFiveReadTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox())
	s := f.client(readSecret)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := s.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	want := []string{"list_accounts", "list_folders", "read_conversation", "read_message", "search_messages"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

func TestListAccounts_OnlyGranted(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox())
	var out struct {
		Accounts []accountOut `json:"accounts"`
	}
	call(t, f.client(readSecret), "list_accounts", nil, &out)
	want := []accountOut{{ID: accountA, Address: "alice@example.com", Name: "alice@example.com"}}
	if !slices.Equal(out.Accounts, want) {
		t.Fatalf("accounts = %+v, want %+v", out.Accounts, want)
	}
}

func TestListFolders_RolesAndCounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox(msg(1, "Hi", "bob@example.org", false, plainBody("Hi", "hello"))))
	var out struct {
		Folders []folderOut `json:"folders"`
	}
	call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountA}, &out)
	roles := map[string]string{}
	for _, folder := range out.Folders {
		roles[folder.Name] = folder.Role
	}
	if roles["INBOX"] != "inbox" || roles["Sent"] != "sent" || roles["Drafts"] != "drafts" {
		t.Fatalf("roles = %v", roles)
	}
	entries := f.assistants.activity()
	if len(entries) != 1 || entries[0].Tool != "list_folders" || entries[0].AccountID != accountA || entries[0].Outcome != auth.AssistantOK {
		t.Fatalf("activity = %+v", entries)
	}
}

// The same filters find the same messages through the tool as through the
// app's search, with the same query.
func TestSearchMessages_SameAsTheAppsSearch(t *testing.T) {
	t.Parallel()
	folders := inbox(
		msg(1, "Old", "bob@example.org", true, plainBody("Old", "seen")),
		msg(2, "New", "bob@example.org", false, plainBody("New", "unseen")),
		msg(3, "Other", "carol@example.net", false, plainBody("Other", "unseen too")),
	)
	f := newFixture(t, folders)

	var out struct {
		Messages []summaryOut `json:"messages"`
		Next     *string      `json:"next"`
	}
	call(t, f.client(readSecret), "search_messages", map[string]any{
		"account": accountA, "folder": "INBOX", "filters": map[string]any{"unread": true},
	}, &out)
	var got []uint32
	for _, m := range out.Messages {
		got = append(got, m.UID)
		if !m.Unread {
			t.Errorf("message %d not unread", m.UID)
		}
	}

	// The app's search, on the same fake server.
	var restQueries []imap.SearchQuery
	var mu sync.Mutex
	rest := api.NewImapHandlers(func(ctx context.Context, accountID string) (imap.Engine, error) {
		s, err := connect(ctx, t, f.srv, accountID)
		if err != nil {
			return nil, err
		}
		return recordingEngine{Engine: s, mu: &mu, queries: &restQueries}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accountA+"/search?folder=INBOX&unread=1", nil)
	rec := httptest.NewRecorder()
	rest.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("REST search: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Results []struct {
			Message struct {
				UID uint32 `json:"uid"`
			} `json:"message"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var want []uint32
	for _, r := range body.Results {
		want = append(want, r.Message.UID)
	}
	if len(want) != 2 || !slices.Equal(got, want) {
		t.Fatalf("tool UIDs = %v, REST UIDs = %v", got, want)
	}

	f.mu.Lock()
	toolQuery := f.queries[0]
	f.mu.Unlock()
	restQuery := restQueries[0]
	if toolQuery.Keyword != restQuery.Keyword || toolQuery.Filters != restQuery.Filters || toolQuery.Scope != restQuery.Scope {
		t.Fatalf("tool query %+v, REST query %+v", toolQuery, restQuery)
	}

	entries := f.assistants.activity()
	if len(entries) != 1 || entries[0].Folder != "INBOX" || entries[0].Count == nil || *entries[0].Count != 2 {
		t.Fatalf("activity = %+v", entries)
	}
}

type recordingEngine struct {
	imap.Engine
	mu      *sync.Mutex
	queries *[]imap.SearchQuery
}

func (r recordingEngine) Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, []imap.SearchFilter, error) {
	r.mu.Lock()
	*r.queries = append(*r.queries, q)
	r.mu.Unlock()
	return r.Engine.Search(ctx, folder, q)
}

func TestSearchMessages_FiltersMapToTheAppsOnes(t *testing.T) {
	t.Parallel()
	larger := 5
	q, bad := buildSearch(searchInput{Folder: "all", Query: "invoice", Filters: &filtersInput{
		Flagged: true, Attachments: true, From: "alice", To: "bob", After: "2026-11-20", Before: "2026-11-27", LargerThan: &larger,
	}})
	if bad != "" {
		t.Fatal(bad)
	}
	want := imap.SearchFilters{
		Flagged: true, Attachments: true, From: "alice", To: "bob",
		Since: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Until: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC),
		LargerBytes: 5 << 20,
	}
	if q.Filters != want || q.Scope != imap.SearchScopeAllFolders || q.Keyword != "invoice" || q.Window.Limit != maxMessages {
		t.Fatalf("query = %+v", q)
	}
	for _, tt := range []struct {
		in   searchInput
		want string
	}{
		{searchInput{Folder: "INBOX"}, "query or a filter is required"},
		{searchInput{Folder: "INBOX", Filters: &filtersInput{After: "2026-13-01"}}, "filters.after"},
		{searchInput{Folder: "INBOX", Filters: &filtersInput{After: "2026-11-27", Before: "2026-11-20"}}, "filters.before"},
		{searchInput{Folder: "INBOX", Filters: &filtersInput{LargerThan: new(int)}}, "filters.largerThan"},
		{searchInput{Folder: "INBOX", Query: "x", Cursor: "abc"}, "cursor"},
		{searchInput{Query: "x"}, "folder is required"},
	} {
		if _, bad := buildSearch(tt.in); !strings.Contains(bad, tt.want) {
			t.Errorf("buildSearch(%+v) = %q, want it to name %q", tt.in, bad, tt.want)
		}
	}
}

func TestSearchMessages_PagesWithNext(t *testing.T) {
	t.Parallel()
	var messages []imaptest.Message
	for uid := uint32(1); uid <= 3; uid++ {
		messages = append(messages, msg(uid, "S", "bob@example.org", false, plainBody("S", "x")))
	}
	f := newFixture(t, inbox(messages...))
	s := f.client(readSecret)
	var page struct {
		Messages []summaryOut `json:"messages"`
		Next     *string      `json:"next"`
	}
	args := map[string]any{"account": accountA, "folder": "INBOX", "filters": map[string]any{"unread": true}, "limit": 2}
	call(t, s, "search_messages", args, &page)
	if len(page.Messages) != 2 || page.Next == nil || *page.Next != "2" {
		t.Fatalf("first page = %+v next %v", page.Messages, page.Next)
	}
	args["cursor"] = *page.Next
	page.Next = nil
	call(t, s, "search_messages", args, &page)
	if len(page.Messages) != 1 || page.Messages[0].UID != 1 || page.Next != nil {
		t.Fatalf("second page = %+v next %v", page.Messages, page.Next)
	}
}

func TestReadMessage_TextHeadersAndAttachments(t *testing.T) {
	t.Parallel()
	body := "From: Bob <bob@example.org>\r\nTo: alice@example.com\r\nSubject: Report\r\nMessage-ID: <r@example.org>\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<html><head><title>t</title></head><body><p>Hello <b>Alice</b></p><img src=\"https://example.net/track.png\"><script>steal()</script><p>Bye</p></body></html>\r\n" +
		"--b\r\nContent-Type: application/pdf; name=report.pdf\r\nContent-Disposition: attachment; filename=report.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0=\r\n" +
		"--b--\r\n"
	f := newFixture(t, inbox(msg(5, "Report", "Bob <bob@example.org>", false, body)))
	var out messageOut
	call(t, f.client(readSecret), "read_message", map[string]any{"account": accountA, "folder": "INBOX", "uid": 5}, &out)
	if out.Text != "Hello Alice\n\nBye" {
		t.Errorf("text = %q", out.Text)
	}
	if strings.Contains(out.Text, "example.net") || strings.Contains(out.Text, "steal") {
		t.Errorf("text carries markup or remote content: %q", out.Text)
	}
	if out.Subject != "Report" || out.MessageID != "<r@example.org>" || !strings.Contains(out.From, "bob@example.org") {
		t.Errorf("headers = %+v", out.summaryOut)
	}
	if len(out.Attachments) != 1 || out.Attachments[0].Name != "report.pdf" || out.Attachments[0].Type != "application/pdf" {
		t.Errorf("attachments = %+v", out.Attachments)
	}
	if out.Truncated || out.FullLength != len("Hello Alice\n\nBye") {
		t.Errorf("truncated %v fullLength %d", out.Truncated, out.FullLength)
	}
	// Reading never marks the message read.
	if slices.Contains(f.srv.Commands(), "UID STORE") || slices.Contains(f.srv.Commands(), "STORE") {
		t.Errorf("commands = %v, want no STORE", f.srv.Commands())
	}
}

func TestReadMessage_LongTextIsCut(t *testing.T) {
	t.Parallel()
	line := strings.Repeat("a", 999)
	text := strings.Repeat(line+"\r\n", 300) // 300,000 characters once line ends are \n
	f := newFixture(t, inbox(msg(1, "Long", "bob@example.org", false, plainBody("Long", text))))
	var out messageOut
	call(t, f.client(readSecret), "read_message", map[string]any{"account": accountA, "folder": "INBOX", "uid": 1}, &out)
	if !out.Truncated || out.FullLength != 300_000 || len([]rune(out.Text)) > textBudget {
		t.Fatalf("truncated %v fullLength %d text %d", out.Truncated, out.FullLength, len([]rune(out.Text)))
	}
}

func TestTextBudget_WholeMessagesWherePossible(t *testing.T) {
	t.Parallel()
	b := &textBudgetLeft{left: textBudget}
	var first, second, third messageOut
	b.fit(&first, strings.Repeat("x", 60_000))
	b.fit(&second, strings.Repeat("y", 50_000))
	b.fit(&third, "z")
	if first.Truncated || len(first.Text) != 60_000 {
		t.Errorf("first: truncated %v, %d", first.Truncated, len(first.Text))
	}
	if !second.Truncated || second.Text != "" || second.FullLength != 50_000 {
		t.Errorf("second: truncated %v, %d of %d", second.Truncated, len(second.Text), second.FullLength)
	}
	if !third.Truncated || third.Text != "" {
		t.Errorf("third: truncated %v, %q", third.Truncated, third.Text)
	}
}

func TestReadConversation_OldestFirstWithSent(t *testing.T) {
	t.Parallel()
	folders := inbox(
		imaptest.Message{UID: 1, Subject: "Plan", From: []string{"bob@example.org"}, Date: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC), MessageID: "a@example.org",
			Body: "From: bob@example.org\r\nSubject: Plan\r\nMessage-ID: <a@example.org>\r\n\r\nShall we?"},
		imaptest.Message{UID: 2, Subject: "Unrelated", From: []string{"carol@example.net"}, Date: time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC), MessageID: "u@example.net",
			Body: "From: carol@example.net\r\nSubject: Unrelated\r\nMessage-ID: <u@example.net>\r\n\r\nNo."},
	)
	folders[1].Messages = []imaptest.Message{{UID: 4, Subject: "Re: Plan", From: []string{"alice@example.com"}, Date: time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC),
		MessageID: "b@example.com", InReplyTo: "<a@example.org>", Flags: []string{`\Seen`},
		Body: "From: alice@example.com\r\nSubject: Re: Plan\r\nMessage-ID: <b@example.com>\r\nIn-Reply-To: <a@example.org>\r\nReferences: <a@example.org>\r\n\r\nYes."}}
	f := newFixture(t, folders)
	var out struct {
		Messages []messageOut `json:"messages"`
	}
	call(t, f.client(readSecret), "read_conversation", map[string]any{"account": accountA, "folder": "INBOX", "uid": 1}, &out)
	var got []string
	for _, m := range out.Messages {
		got = append(got, m.Folder+"/"+strconv.Itoa(int(m.UID))+":"+m.Text)
	}
	want := []string{"INBOX/1:Shall we?", "Sent/4:Yes."}
	if !slices.Equal(got, want) {
		t.Fatalf("conversation = %v, want %v", got, want)
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	folders := inbox(msg(1, "Hi", "bob@example.org", false, plainBody("Hi", "hello")))

	t.Run("account not granted", func(t *testing.T) {
		f := newFixture(t, folders)
		wantRefused(t, call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountB}, nil), reasonAccount)
		entries := f.assistants.activity()
		if len(entries) != 1 || entries[0].Outcome != auth.AssistantRefused || entries[0].Reason != reasonAccount || entries[0].AccountID != "" {
			t.Fatalf("activity = %+v", entries)
		}
	})
	t.Run("account gone", func(t *testing.T) {
		f := newFixture(t, folders)
		f.people.accounts = f.people.accounts[1:]
		wantRefused(t, call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountA}, nil), reasonAccount)
	})
	t.Run("off", func(t *testing.T) {
		f := newFixture(t, folders)
		f.operator.allowed = false
		r := wantRefused(t, call(t, f.client(readSecret), "list_accounts", nil, nil), reasonOff)
		if !strings.Contains(r.Message, "turned off by the administrator") {
			t.Errorf("message = %q", r.Message)
		}
	})
	t.Run("revoked", func(t *testing.T) {
		f := newFixture(t, folders)
		wantRefused(t, call(t, f.client(revokedSecret), "list_accounts", nil, nil), reasonRevoked)
	})
	t.Run("permission", func(t *testing.T) {
		f := newFixture(t, folders)
		wantRefused(t, call(t, f.client(readSecret), "create_draft", map[string]any{"account": accountA}, nil), reasonPermission)
	})
	t.Run("credentials", func(t *testing.T) {
		f := newFixture(t, folders)
		f.people.accounts[0].CredentialStatus = auth.CredentialStatusNeedsUpdate
		wantRefused(t, call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountA}, nil), reasonCredentials)
	})
	t.Run("credentials from the server", func(t *testing.T) {
		f := newFixture(t, folders)
		f.resolveErr = &imap.ErrReauthRequired{Err: errors.New("refused")}
		wantRefused(t, call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountA}, nil), reasonCredentials)
	})
	t.Run("unreachable", func(t *testing.T) {
		f := newFixture(t, folders)
		f.resolveErr = &imap.ErrUnavailable{Err: errors.New("no answer")}
		wantRefused(t, call(t, f.client(readSecret), "list_folders", map[string]any{"account": accountA}, nil), reasonUnreachable)
		entries := f.assistants.activity()
		if len(entries) != 1 || entries[0].Outcome != auth.AssistantFailed || entries[0].Reason != reasonUnreachable {
			t.Fatalf("activity = %+v", entries)
		}
	})
	t.Run("not found", func(t *testing.T) {
		f := newFixture(t, folders)
		s := f.client(readSecret)
		wantRefused(t, call(t, s, "read_message", map[string]any{"account": accountA, "folder": "INBOX", "uid": 999}, nil), reasonNotFound)
		wantRefused(t, call(t, s, "read_conversation", map[string]any{"account": accountA, "folder": "INBOX", "uid": 999}, nil), reasonNotFound)
	})
}

func TestRateLimit_61stCallInAMinuteIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox())
	s := f.client(readSecret)
	for i := 0; i < 60; i++ {
		call(t, s, "list_accounts", nil, nil)
	}
	r := wantRefused(t, call(t, s, "list_accounts", nil, nil), reasonRate)
	if r.RetryAfter < 1 {
		t.Fatalf("retryAfter = %d, want at least 1", r.RetryAfter)
	}
	entries := f.assistants.activity()
	if last := entries[len(entries)-1]; last.Reason != reasonRate || last.Outcome != auth.AssistantRefused {
		t.Fatalf("last activity = %+v", last)
	}

	// Once the bucket has refilled, calls go through again.
	f.clock.mu.Lock()
	f.clock.now = f.clock.now.Add(time.Minute)
	f.clock.mu.Unlock()
	if res := call(t, s, "list_accounts", nil, nil); res.IsError {
		t.Fatalf("after a minute: %+v", res)
	}
}

func TestLimiter_DropsIdleConnections(t *testing.T) {
	t.Parallel()
	l := newLimiter(60)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	l.allow("a", now)
	l.allow("b", now)
	l.allow("b", now.Add(limiterIdle))
	if n := l.size(); n != 1 {
		t.Fatalf("buckets = %d, want 1 after a's went idle", n)
	}
}

// No tool reaches the mail server for an account the connection wasn't
// granted, whatever its arguments.
func TestUngrantedAccount_NothingReachesTheServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox(msg(1, "Hi", "bob@example.org", false, plainBody("Hi", "hello"))))
	s := f.client(readSecret)
	for tool, args := range map[string]map[string]any{
		"list_folders":      {"account": accountB},
		"search_messages":   {"account": accountB, "folder": "INBOX", "query": "hi"},
		"read_message":      {"account": accountB, "folder": "INBOX", "uid": 1},
		"read_conversation": {"account": accountB, "folder": "INBOX", "uid": 1},
		"create_draft":      {"account": accountB},
		"update_draft":      {"account": accountB, "uid": 1},
	} {
		res := call(t, s, tool, args, nil)
		if !res.IsError {
			t.Errorf("%s: not refused", tool)
		}
	}
	f.mu.Lock()
	resolved := f.resolved
	f.mu.Unlock()
	if resolved != 0 || f.srv.Logins() != 0 || len(f.srv.Commands()) != 0 {
		t.Fatalf("resolved %d, logins %d, commands %v; want nothing", resolved, f.srv.Logins(), f.srv.Commands())
	}
}

func TestUnauthorized(t *testing.T) {
	t.Parallel()
	f := newFixture(t, inbox())
	for name, set := range map[string]func(*http.Request){
		"no header":        func(*http.Request) {},
		"unknown secret":   func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+auth.AssistantSecretPrefix+"nope") },
		"app access token": func(r *http.Request) { r.Header.Set("Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.e30.sig") },
		"session cookie":   func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "imapio_session", Value: "abc"}) },
		"basic":            func(r *http.Request) { r.SetBasicAuth("alice", "secret") },
	} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, f.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			set(req)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			want := `Bearer resource_metadata="` + site + `/.well-known/oauth-protected-resource"`
			if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != want {
				t.Fatalf("status %d, WWW-Authenticate %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
			}
		})
	}
}

type fakePruner struct {
	mu    sync.Mutex
	keeps []time.Duration
	calls chan struct{}
}

func (p *fakePruner) PruneActivity(_ context.Context, keep time.Duration) (int64, error) {
	p.mu.Lock()
	p.keeps = append(p.keeps, keep)
	p.mu.Unlock()
	p.calls <- struct{}{}
	return 1, nil
}

func TestPruneLoop_PrunesAtOnceThenOnEachTickUntilCancelled(t *testing.T) {
	t.Parallel()
	p := &fakePruner{calls: make(chan struct{}, 4)}
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		pruneLoop(ctx, p, 720*time.Hour, nil, tick)
		close(done)
	}()
	<-p.calls
	tick <- time.Now()
	<-p.calls
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pruneLoop did not return after cancel")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.keeps) != 2 || p.keeps[0] != 720*time.Hour {
		t.Fatalf("keeps = %v", p.keeps)
	}
}
