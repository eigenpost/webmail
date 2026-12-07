package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// bundledHost is the bundled server's IMAP host in these tests.
const bundledHost = "mail.example.org"

// aliceOnBundled is alice's account on the bundled server, its host written
// as a person might have typed it.
var aliceOnBundled = auth.MailAccount{ID: "acct1", IMAPHost: "Mail.Example.org.", IMAPUsername: "Alice@example.org"}

// newBundledMailboxes is a fake bundled server with alice's mailbox, named
// otherwise than her address as mailboxes made outside Eigenpost often are.
func newBundledMailboxes(t *testing.T) (*moxtest.Server, *mailadmin.Mox, *BundledMailboxes) {
	t.Helper()
	fake := moxtest.New(t)
	m, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.DomainAdd(t.Context(), "example.org", "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	return fake, m, NewBundledMailboxes(m, bundledHost)
}

// junkCall sends a junk settings request for account.
func junkCall(t *testing.T, h http.Handler, account auth.MailAccount, method string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "/api/v1/accounts/"+account.ID+"/junk", reader)
	req = req.WithContext(withAccountContext(withUserContext(req.Context(), auth.User{ID: "user1"}), account))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func junkGet(t *testing.T, h http.Handler) junkSettings {
	t.Helper()
	rec := junkCall(t, h, aliceOnBundled, http.MethodGet, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET junk: %d %s", rec.Code, rec.Body.String())
	}
	var got junkSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestJunk_GetAndPut(t *testing.T) {
	t.Parallel()
	fake, m, mailboxes := newBundledMailboxes(t)
	h := NewJunkHandlers(mailboxes)

	if got := junkGet(t, h); got != (junkSettings{Filter: "normal"}) {
		t.Errorf("a new mailbox = %+v, want normal without copies of refused mail", got)
	}

	put := func(body map[string]any) {
		t.Helper()
		if rec := junkCall(t, h, aliceOnBundled, http.MethodPut, body); rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %v: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	put(map[string]any{"filter": "strict", "keepRefused": true, "keepRejects": true})
	settings, _ := fake.Settings("alice")
	if settings.JunkFilter["Threshold"] != junkStrictThreshold || !settings.KeepRejects || settings.RejectsMailbox != "Rejects" {
		t.Errorf("saved = %+v, want threshold 0.8, copies kept in Rejects", settings)
	}
	if got := junkGet(t, h); got != (junkSettings{Filter: "strict", KeepRefused: true, KeepRejects: true}) {
		t.Errorf("after PUT = %+v", got)
	}

	put(map[string]any{"filter": "strict", "keepRefused": true, "keepRejects": false})
	if settings, _ := fake.Settings("alice"); settings.RejectsMailbox != "Rejects" || settings.KeepRejects {
		t.Errorf("saved = %+v, want copies in Rejects, removed after a while", settings)
	}

	// Without copies keepRejects is ignored, so it may be left out.
	put(map[string]any{"filter": "off", "keepRefused": false})
	settings, _ = fake.Settings("alice")
	if settings.JunkFilter != nil || settings.KeepRejects || settings.RejectsMailbox != "" {
		t.Errorf("saved = %+v, want the filter off and no copies", settings)
	}
	if got := junkGet(t, h); got != (junkSettings{Filter: "off"}) {
		t.Errorf("after off = %+v", got)
	}
	before := fake.Calls("AccountRejectsSave")
	put(map[string]any{"filter": "off", "keepRefused": false, "keepRejects": true})
	if fake.Calls("AccountRejectsSave") != before {
		t.Error("keepRejects was saved without copies")
	}

	// keepRejects reads false without copies, whatever the server keeps.
	put(map[string]any{"filter": "off", "keepRefused": true, "keepRejects": true})
	fake.SetRejectsMailbox("alice", "")
	if got := junkGet(t, h); got != (junkSettings{Filter: "off"}) {
		t.Errorf("no Rejects mailbox = %+v, want no copies and keepRejects false", got)
	}

	// A threshold set outside Eigenpost reads as the nearer choice, and saving
	// that choice again leaves it as it was.
	for _, tt := range []struct {
		threshold float64
		want      string
	}{{0.9, "normal"}, {0.99, "normal"}, {0.85, "strict"}, {0.5, "strict"}} {
		if err := m.SetJunkThreshold(t.Context(), "alice", tt.threshold); err != nil {
			t.Fatal(err)
		}
		if got := junkGet(t, h); got.Filter != tt.want {
			t.Errorf("threshold %v reads %q, want %q", tt.threshold, got.Filter, tt.want)
		}
		before := fake.Calls("AccountJunkFilterSave")
		put(map[string]any{"filter": tt.want, "keepRefused": false})
		if fake.Calls("AccountJunkFilterSave") != before {
			t.Errorf("threshold %v: saving %q again changed the filter", tt.threshold, tt.want)
		}
	}
}

func TestJunk_Invalid(t *testing.T) {
	t.Parallel()
	_, _, mailboxes := newBundledMailboxes(t)
	h := NewJunkHandlers(mailboxes)
	for _, tt := range []struct {
		body  any
		field string
	}{
		{map[string]any{"filter": "lenient", "keepRefused": true, "keepRejects": true}, "filter"},
		{map[string]any{"keepRefused": true, "keepRejects": true}, "filter"},
		{map[string]any{"filter": "normal", "keepRejects": true}, "keepRefused"},
		{map[string]any{"filter": "normal", "keepRefused": true}, "keepRejects"},
	} {
		rec := junkCall(t, h, aliceOnBundled, http.MethodPut, tt.body)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" || got["field"] != tt.field {
			t.Errorf("PUT %v = %d %v, want 400 invalid_request on %s", tt.body, rec.Code, got, tt.field)
		}
	}
}

func TestJunk_NeedsBundledServer(t *testing.T) {
	t.Parallel()
	fake, _, mailboxes := newBundledMailboxes(t)
	elsewhere := auth.MailAccount{ID: "acct2", IMAPHost: "imap.example.net", IMAPUsername: "alice@example.net"}
	google := auth.MailAccount{ID: "acct3", IMAPHost: bundledHost, IMAPUsername: "alice@example.org", SignInKind: auth.SignInGoogle}
	missing := auth.MailAccount{ID: "acct4", IMAPHost: bundledHost, IMAPUsername: "bob@example.org"}
	for name, tt := range map[string]struct {
		h       http.Handler
		account auth.MailAccount
	}{
		"another server":           {NewJunkHandlers(mailboxes), elsewhere},
		"a provider account":       {NewJunkHandlers(mailboxes), google},
		"no mailbox on the server": {NewJunkHandlers(mailboxes), missing},
		"no bundled server":        {NewJunkHandlers(nil), aliceOnBundled},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			rec := junkCall(t, tt.h, tt.account, method, map[string]any{"filter": "off", "keepRefused": false})
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusConflict || got["error"] != "needs_bundled_server" {
				t.Errorf("%s %s = %d %v, want 409 needs_bundled_server", name, method, rec.Code, got)
			}
		}
	}
	if settings, _ := fake.Settings("alice"); settings.JunkFilter == nil {
		t.Error("alice's filter was turned off by another account's request")
	}
}

func TestJunk_ServerDown(t *testing.T) {
	t.Parallel()
	fake, _, mailboxes := newBundledMailboxes(t)
	fake.SetDown(true)
	rec := junkCall(t, NewJunkHandlers(mailboxes), aliceOnBundled, http.MethodGet, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET with the server down = %d %s, want 503", rec.Code, rec.Body.String())
	}
}

// bundledSpecial is a folder list's specialFolders.rejects and .reports.
type bundledSpecial struct {
	Rejects *string  `json:"rejects"`
	Reports []string `json:"reports"`
}

// listSpecial lists account's folders on srv and returns its bundled
// server's special folders.
func listSpecial(t *testing.T, srv *imaptest.Server, mailboxes *BundledMailboxes, account auth.MailAccount) bundledSpecial {
	t.Helper()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+account.ID+"/folders", nil)
	req = req.WithContext(withAccountContext(withUserContext(req.Context(), auth.User{ID: "user1"}), account))
	rec := httptest.NewRecorder()
	NewImapHandlers(resolve, WithBundledMailboxes(mailboxes)).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list folders: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		SpecialFolders map[string]json.RawMessage `json:"specialFolders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"rejects", "reports"} {
		if _, ok := got.SpecialFolders[key]; !ok {
			t.Fatalf("specialFolders has no %s key", key)
		}
	}
	if string(got.SpecialFolders["reports"]) == "null" {
		t.Fatal("specialFolders.reports is null, want a list")
	}
	var special bundledSpecial
	if err := json.Unmarshal(rec.Body.Bytes(), &struct {
		SpecialFolders *bundledSpecial `json:"specialFolders"`
	}{&special}); err != nil {
		t.Fatal(err)
	}
	return special
}

// listRejects lists account's folders on srv and returns
// specialFolders.rejects.
func listRejects(t *testing.T, srv *imaptest.Server, mailboxes *BundledMailboxes, account auth.MailAccount) *string {
	t.Helper()
	return listSpecial(t, srv, mailboxes, account).Rejects
}

func folderServer(t *testing.T, names ...string) *imaptest.Server {
	t.Helper()
	folders := make([]imaptest.Folder, 0, len(names))
	for i, name := range names {
		folders = append(folders, imaptest.Folder{Name: name, Delimiter: "/", UIDValidity: uint32(i + 1)})
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders(folders))
	t.Cleanup(srv.Close)
	return srv
}

func TestListFolders_Rejects(t *testing.T) {
	t.Parallel()
	withRejects := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1},
		{Name: "Junk", Delimiter: "/", UIDValidity: 2, Attributes: []string{`\Junk`}},
		{Name: "Rejects", Delimiter: "/", UIDValidity: 3},
	}))
	defer withRejects.Close()
	withoutRejects := folderServer(t, "INBOX")

	fake, m, mailboxes := newBundledMailboxes(t)
	if err := m.SetKeepRefused(t.Context(), "alice", true); err != nil {
		t.Fatal(err)
	}
	if got := listRejects(t, withRejects, mailboxes, aliceOnBundled); got == nil || *got != "Rejects" {
		t.Errorf("bundled account: rejects = %v, want Rejects", got)
	}
	// Remembered with the account: further lists don't ask the server.
	calls := fake.Calls("Account") + fake.Calls("DomainLocalparts") + fake.Calls("Domains")
	listRejects(t, withRejects, mailboxes, aliceOnBundled)
	if got := fake.Calls("Account") + fake.Calls("DomainLocalparts") + fake.Calls("Domains"); got != calls {
		t.Errorf("a second list made %d calls to the bundled server, want none", got-calls)
	}

	if got := listRejects(t, withoutRejects, mailboxes, aliceOnBundled); got != nil {
		t.Errorf("before the folder exists: rejects = %q, want null", *got)
	}
	elsewhere := auth.MailAccount{ID: "acct2", IMAPHost: "imap.example.net", IMAPUsername: "alice@example.org"}
	if got := listRejects(t, withRejects, mailboxes, elsewhere); got != nil {
		t.Errorf("another server: rejects = %q, want null", *got)
	}
	if got := listRejects(t, withRejects, nil, aliceOnBundled); got != nil {
		t.Errorf("no bundled server: rejects = %q, want null", *got)
	}

	// An account that keeps no copies any more still answers its Rejects
	// folder while it exists, so the copies kept before stay reachable.
	fake.SetRejectsMailbox("alice", "")
	_, _, fresh := newBundledMailboxesOn(t, fake)
	if got := listRejects(t, withRejects, fresh, aliceOnBundled); got == nil || *got != "Rejects" {
		t.Errorf("no copies, folder kept: rejects = %v, want Rejects", got)
	}
	if got := listRejects(t, withoutRejects, fresh, aliceOnBundled); got != nil {
		t.Errorf("no copies, no folder: rejects = %q, want null", *got)
	}

	// A server that doesn't answer leaves it out of a list that still works.
	fake.SetDown(true)
	_, _, down := newBundledMailboxesOn(t, fake)
	if got := listRejects(t, withRejects, down, aliceOnBundled); got != nil {
		t.Errorf("server down: rejects = %q, want null", *got)
	}
}

// Saving the junk settings shows in the next folder list at once, though
// the Rejects folder is otherwise remembered for an hour.
func TestListFolders_RejectsAfterJunkSave(t *testing.T) {
	t.Parallel()
	srv := folderServer(t, "INBOX", "Rejects", "Refused")
	fake, _, mailboxes := newBundledMailboxes(t)
	if got := listRejects(t, srv, mailboxes, aliceOnBundled); got == nil || *got != "Rejects" {
		t.Fatalf("before: rejects = %v, want Rejects", got)
	}
	// Renamed outside Eigenpost: the remembered answer stands.
	fake.SetRejectsMailbox("alice", "Refused")
	if got := listRejects(t, srv, mailboxes, aliceOnBundled); got == nil || *got != "Rejects" {
		t.Fatalf("remembered: rejects = %v, want Rejects", got)
	}
	rec := junkCall(t, NewJunkHandlers(mailboxes), aliceOnBundled, http.MethodPut, map[string]any{"filter": "normal", "keepRefused": true, "keepRejects": false})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	if got := listRejects(t, srv, mailboxes, aliceOnBundled); got == nil || *got != "Refused" {
		t.Errorf("after a junk save: rejects = %v, want Refused", got)
	}
}

func TestListFolders_Reports(t *testing.T) {
	t.Parallel()
	both := folderServer(t, "INBOX", "Rejects", "DMARC", "TLSRPT")
	dmarcOnly := folderServer(t, "INBOX", "DMARC")
	// alice's domain sends its reports to her, as the domain's first account.
	fake, m, mailboxes := newBundledMailboxes(t)

	if got := listSpecial(t, both, mailboxes, aliceOnBundled).Reports; !slices.Equal(got, []string{"DMARC", "TLSRPT"}) {
		t.Errorf("reports = %v, want [DMARC TLSRPT]", got)
	}
	if got := listSpecial(t, dmarcOnly, mailboxes, aliceOnBundled).Reports; !slices.Equal(got, []string{"DMARC"}) {
		t.Errorf("before TLSRPT exists: reports = %v, want [DMARC]", got)
	}
	elsewhere := auth.MailAccount{ID: "acct2", IMAPHost: "imap.example.net", IMAPUsername: "alice@example.org"}
	if got := listSpecial(t, both, mailboxes, elsewhere).Reports; len(got) != 0 {
		t.Errorf("another server: reports = %v, want []", got)
	}
	if got := listSpecial(t, both, nil, aliceOnBundled).Reports; len(got) != 0 {
		t.Errorf("no bundled server: reports = %v, want []", got)
	}

	// bob receives none, and both of a domain's kinds in one folder show once.
	if err := m.CreateMailbox(t.Context(), "bob@example.org", "Bob-password-1"); err != nil {
		t.Fatal(err)
	}
	bob := auth.MailAccount{ID: "acct3", IMAPHost: bundledHost, IMAPUsername: "bob@example.org"}
	if got := listSpecial(t, both, mailboxes, bob).Reports; len(got) != 0 {
		t.Errorf("bob: reports = %v, want []", got)
	}
	to := mailadmin.MoxReportAddress{Localpart: "reports", Account: "alice", Mailbox: "DMARC"}
	if err := m.SetTLSReportAddress(t.Context(), "example.org", to); err != nil {
		t.Fatal(err)
	}
	_, _, fresh := newBundledMailboxesOn(t, fake)
	if got := listSpecial(t, both, fresh, aliceOnBundled).Reports; !slices.Equal(got, []string{"DMARC"}) {
		t.Errorf("one folder for both: reports = %v, want [DMARC]", got)
	}
}

// newBundledMailboxesOn is a new lookup, with nothing remembered, on fake.
func newBundledMailboxesOn(t *testing.T, fake *moxtest.Server) (*moxtest.Server, *mailadmin.Mox, *BundledMailboxes) {
	t.Helper()
	m, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	return fake, m, NewBundledMailboxes(m, bundledHost)
}

func TestBundledMailboxes_Quiet(t *testing.T) {
	t.Parallel()
	fake, m, mailboxes := newBundledMailboxes(t)
	got, err := mailboxes.Quiet(t.Context(), aliceOnBundled)
	if err != nil {
		t.Fatal(err)
	}
	// Without copies, Rejects stays quiet for those kept before.
	if want := []string{"DMARC", "TLSRPT", "Rejects"}; !slices.Equal(got, want) {
		t.Errorf("alice = %v, want %v", got, want)
	}

	if err := m.SetKeepRefused(t.Context(), "alice", true); err != nil {
		t.Fatal(err)
	}
	fake.SetRejectsMailbox("alice", "Refused")
	_, _, fresh := newBundledMailboxesOn(t, fake)
	if got, err := fresh.Quiet(t.Context(), aliceOnBundled); err != nil || !slices.Equal(got, []string{"DMARC", "TLSRPT", "Refused"}) {
		t.Errorf("copies in Refused = %v, %v", got, err)
	}

	elsewhere := auth.MailAccount{ID: "acct2", IMAPHost: "imap.example.net", IMAPUsername: "alice@example.org"}
	if got, err := fresh.Quiet(t.Context(), elsewhere); err != nil || len(got) != 0 {
		t.Errorf("another server = %v, %v, want none", got, err)
	}
	fake.SetDown(true)
	_, _, down := newBundledMailboxesOn(t, fake)
	if _, err := down.Quiet(t.Context(), aliceOnBundled); err == nil {
		t.Error("server down: no error, want one so the roles stay unknown")
	}
}
