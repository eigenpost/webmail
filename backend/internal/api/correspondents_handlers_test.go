package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// countingFolders is the counting vector in
// docs/api/compose-and-drafts.md#test-vectors-compose: Sent holds two
// messages to "Bob <BOB@example.org>"; INBOX one from bob@example.org and
// four from the caller's own address.
func countingFolders(withSent bool) []imaptest.Folder {
	inbox := imaptest.Folder{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true}
	for uid := uint32(1); uid <= 4; uid++ {
		inbox.Messages = append(inbox.Messages, imaptest.Message{UID: uid, From: []string{"Alice <alice@example.com>"}, To: []string{"alice@example.com"}, Subject: "note to self"})
	}
	inbox.Messages = append(inbox.Messages, imaptest.Message{UID: 5, From: []string{"bob@example.org"}, To: []string{"alice@example.com"}, Subject: "Hi"})
	folders := []imaptest.Folder{inbox}
	if withSent {
		folders = append(folders, imaptest.Folder{Name: "Sent", Delimiter: "/", UIDValidity: 3, RealFetch: true, Attributes: []string{`\Sent`}, Messages: []imaptest.Message{
			{UID: 1, From: []string{"alice@example.com"}, To: []string{"Bob <BOB@example.org>"}, Subject: "Plan"},
			{UID: 2, From: []string{"alice@example.com"}, To: []string{"Bob <BOB@example.org>"}, Subject: "Plan v2"},
		}})
	}
	return folders
}

// correspondentsSetup mounts the handler for user-1 (alice@example.com,
// owning acct1) over srv, with a cache on a settable clock.
type correspondentsSetup struct {
	h     http.Handler
	cache *CorrespondentsCache
	clock *testClock
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// ownedAccounts answers ListAccounts: user-1 owns acct1 (primary) and
// acct2; user-2 owns acct3.
func ownedAccounts(userID string) ([]auth.AccountSummary, error) {
	switch userID {
	case "user-1":
		return []auth.AccountSummary{
			{ID: "acct1", IMAPUsername: "alice", IsPrimary: true, CredentialStatus: "ok"},
			{ID: "acct2", IMAPUsername: "alice@example.net", CredentialStatus: "ok"},
		}, nil
	case "user-2":
		return []auth.AccountSummary{{ID: "acct3", IMAPUsername: "bob@example.org", IsPrimary: true, CredentialStatus: "ok"}}, nil
	}
	return []auth.AccountSummary{}, nil
}

func newCorrespondentsSetup(t *testing.T, resolve ImapResolver) *correspondentsSetup {
	t.Helper()
	clock := &testClock{now: time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)}
	cache := NewCorrespondentsCache()
	cache.now = clock.Now
	svc := &fakeAuthService{ListAccountsFunc: ownedAccounts}
	return &correspondentsSetup{h: NewCorrespondentsHandlers(svc, resolve, cache), cache: cache, clock: clock}
}

func (s *correspondentsSetup) get(t *testing.T, userID, signIn, accountID string) *httptest.ResponseRecorder {
	t.Helper()
	h := s.h
	if userID != "" {
		h = withUser(auth.User{ID: userID, SignInAddress: &signIn}, h)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accountID+"/correspondents", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeCorrespondents(t *testing.T, rec *httptest.ResponseRecorder) []correspondent {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		Correspondents []correspondent `json:"correspondents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if body.Correspondents == nil {
		t.Fatalf("correspondents is null: %s", rec.Body.String())
	}
	return body.Correspondents
}

// TestCorrespondents_CountingVector is the contract's vector through
// imaptest: one entry, name Bob, address lower-cased, sent 2, received 1;
// the own address is left out.
func TestCorrespondents_CountingVector(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(countingFolders(true)))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	s := newCorrespondentsSetup(t, resolve)

	got := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	want := []correspondent{{Name: "Bob", Address: "bob@example.org", Sent: 2, Received: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("correspondents = %+v, want %+v", got, want)
	}
}

// TestCorrespondents_NoSentFolder: without a Sent folder every sent count
// is 0 and nothing is created.
func TestCorrespondents_NoSentFolder(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(countingFolders(false)))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	s := newCorrespondentsSetup(t, resolve)

	got := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	want := []correspondent{{Name: "", Address: "bob@example.org", Sent: 0, Received: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("correspondents = %+v, want %+v", got, want)
	}
	if srv.HasFolder("Sent") {
		t.Fatal("a Sent folder was created")
	}
	if n := srv.CountCommand("CREATE"); n != 0 {
		t.Fatalf("CREATE sent %d times, want 0", n)
	}
}

// TestCorrespondents_CacheExpiry: within 10 minutes the cached list is
// served (mail arriving meanwhile doesn't show); at 10 minutes it is
// rebuilt.
func TestCorrespondents_CacheExpiry(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(countingFolders(true)))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	s := newCorrespondentsSetup(t, resolve)

	first := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	searches := srv.CountCommand("UID SEARCH")
	srv.AppendFromOutside("INBOX", imaptest.Message{From: []string{"Carol <carol@example.net>"}, To: []string{"alice@example.com"}, Subject: "New"})

	s.clock.Add(10*time.Minute - time.Second)
	cached := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	if !reflect.DeepEqual(cached, first) {
		t.Fatalf("at 9:59 got %+v, want the cached %+v", cached, first)
	}
	if n := srv.CountCommand("UID SEARCH"); n != searches {
		t.Fatalf("at 9:59 the server was asked again (%d searches, want %d)", n, searches)
	}

	s.clock.Add(time.Second)
	fresh := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	want := []correspondent{
		{Name: "Bob", Address: "bob@example.org", Sent: 2, Received: 1},
		{Name: "Carol", Address: "carol@example.net", Sent: 0, Received: 1},
	}
	if !reflect.DeepEqual(fresh, want) {
		t.Fatalf("at 10:00 got %+v, want rebuilt %+v", fresh, want)
	}
}

// TestCorrespondents_Forget: Forget drops the account's entry at once.
func TestCorrespondents_Forget(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders(countingFolders(true)))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	s := newCorrespondentsSetup(t, resolve)

	decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	srv.AppendFromOutside("INBOX", imaptest.Message{From: []string{"carol@example.net"}, Subject: "New"})
	s.cache.Forget("acct1")
	if got := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1")); len(got) != 2 {
		t.Fatalf("after Forget got %+v, want carol included", got)
	}
}

// TestCorrespondents_ForgetOnAccountChange: the accounts routes call the
// cache's Forget after a credentials update or a removal succeeds, and not
// after one that fails.
func TestCorrespondents_ForgetOnAccountChange(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var forgotten []string
	forget := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		forgotten = append(forgotten, id)
	}
	svc := &fakeAuthService{
		RemoveAccountFunc: func(_, accountID string) error {
			if accountID == "not-mine" {
				return errNotOwned
			}
			return nil
		},
		UpdateCredentialsFunc: func(string, string, auth.AccountConfig) error { return nil },
	}
	h := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc, WithAccountChanged(forget)))
	do := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := do(http.MethodDelete, "/api/v1/accounts/acct2", ""); code != http.StatusNoContent {
		t.Fatalf("DELETE status %d, want 204", code)
	}
	if code := do(http.MethodDelete, "/api/v1/accounts/not-mine", ""); code != http.StatusNotFound {
		t.Fatalf("DELETE not-mine status %d, want 404", code)
	}
	if code := do(http.MethodPut, "/api/v1/accounts/acct1/credentials", addAccountRequestJSON()); code != http.StatusNoContent {
		t.Fatalf("PUT credentials status %d, want 204", code)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(forgotten, []string{"acct2", "acct1"}) {
		t.Fatalf("forgotten = %v, want [acct2 acct1]", forgotten)
	}
}

// TestCorrespondents_NoSharing: each account has its own entry, and
// another user's account is 404 even while its list is cached.
func TestCorrespondents_NoSharing(t *testing.T) {
	t.Parallel()
	srv1 := imaptest.NewServer(t, imaptest.WithFolders(countingFolders(true)))
	defer srv1.Close()
	srv2 := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true,
		Messages: []imaptest.Message{{UID: 1, From: []string{"Carol <carol@example.net>"}, To: []string{"alice@example.net"}, Subject: "Hi"}},
	}}))
	defer srv2.Close()
	resolve1, _ := poolResolver(t, srv1, pool.Config{})
	resolve2, _ := poolResolver(t, srv2, pool.Config{})
	var mu sync.Mutex
	var resolved []string
	resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
		mu.Lock()
		resolved = append(resolved, accountID)
		mu.Unlock()
		if accountID == "acct2" {
			return resolve2(ctx, accountID)
		}
		return resolve1(ctx, accountID)
	}
	s := newCorrespondentsSetup(t, resolve)

	one := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct1"))
	two := decodeCorrespondents(t, s.get(t, "user-1", "alice@example.com", "acct2"))
	if len(one) != 1 || one[0].Address != "bob@example.org" {
		t.Fatalf("acct1 = %+v, want bob only", one)
	}
	if len(two) != 1 || two[0].Address != "carol@example.net" {
		t.Fatalf("acct2 = %+v, want carol only", two)
	}

	mu.Lock()
	before := len(resolved)
	mu.Unlock()
	for _, accountID := range []string{"acct1", "acct2"} {
		rec := s.get(t, "user-2", "bob@example.org", accountID)
		if got := decodeBody(t, rec); rec.Code != http.StatusNotFound || got["error"] != "not_found" {
			t.Fatalf("user-2 on %s: status %d body %v, want 404 not_found", accountID, rec.Code, got)
		}
	}
	mu.Lock()
	after := len(resolved)
	mu.Unlock()
	if after != before {
		t.Fatalf("user-2's requests reached IMAP %d times, want 0", after-before)
	}

	if rec := s.get(t, "", "", "acct1"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no user: status %d, want 401", rec.Code)
	}
}

// TestCountCorrespondents covers the counting rules without IMAP: case
// folding, own addresses, no "@", newest non-empty name, order, Cc/Bcc.
func TestCountCorrespondents(t *testing.T) {
	t.Parallel()
	addr := func(name, mailbox, host string) imap.Address {
		return imap.Address{Name: name, Mailbox: mailbox, Host: host}
	}
	sent := []imap.EnvelopeAddresses{
		{UID: 3, To: []imap.Address{addr("", "carol", "example.net")}, Cc: []imap.Address{addr("Dave", "dave", "example.org")}},
		{UID: 2, To: []imap.Address{addr("Carol N", "CAROL", "example.net")}, Bcc: []imap.Address{addr("", "dave", "example.org")}},
		{UID: 1, To: []imap.Address{addr("Old Carol", "carol", "example.net"), addr("Me", "Alice", "example.com")}},
	}
	inbox := []imap.EnvelopeAddresses{
		{UID: 9, From: []imap.Address{addr("Undisclosed", "undisclosed-recipients", "")}},
		{UID: 8, From: []imap.Address{addr("Erin", "erin", "example.com")}},
		{UID: 7, From: []imap.Address{addr("", "dave", "example.org")}},
	}
	got := countCorrespondents(sent, inbox, map[string]bool{"alice@example.com": true})
	want := []correspondent{
		{Name: "Carol N", Address: "carol@example.net", Sent: 3, Received: 0},
		{Name: "Dave", Address: "dave@example.org", Sent: 2, Received: 1},
		{Name: "Erin", Address: "erin@example.com", Sent: 0, Received: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("countCorrespondents = %+v, want %+v", got, want)
	}

	var many []imap.EnvelopeAddresses
	for i := range maxCorrespondents + 5 {
		many = append(many, imap.EnvelopeAddresses{UID: uint32(i + 1), From: []imap.Address{addr("", "p"+strconv.Itoa(i), "example.org")}})
	}
	if n := len(countCorrespondents(nil, many, nil)); n != maxCorrespondents {
		t.Fatalf("%d people, want at most %d", n, maxCorrespondents)
	}
}
