package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/imap/imaptest"
	"github.com/imapio/webmail/backend/internal/imap/pool"
	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
)

// bundledHost is the bundled server's IMAP host in these tests.
const bundledHost = "mail.example.org"

// aliceOnBundled is alice's account on the bundled server, its host written
// as a person might have typed it.
var aliceOnBundled = auth.MailAccount{ID: "acct1", IMAPHost: "Mail.Example.org.", IMAPUsername: "Alice@example.org"}

// newBundledMailboxes is a fake bundled server with alice's mailbox, named
// otherwise than her address as mailboxes made outside Imapio often are.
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
	fake, m, mailboxes := newBundledMailboxes(t)
	h := NewJunkHandlers(mailboxes)

	if got := junkGet(t, h); got != (junkSettings{Filter: "normal"}) {
		t.Errorf("a new mailbox = %+v, want normal without keeping rejects", got)
	}

	rec := junkCall(t, h, aliceOnBundled, http.MethodPut, map[string]any{"filter": "strict", "keepRejects": true})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT strict: %d %s", rec.Code, rec.Body.String())
	}
	settings, _ := fake.Settings("alice")
	if settings.JunkFilter["Threshold"] != junkStrictThreshold || !settings.KeepRejects || settings.RejectsMailbox != "Rejects" {
		t.Errorf("saved = %+v, want threshold 0.8, rejects kept in Rejects", settings)
	}
	if got := junkGet(t, h); got != (junkSettings{Filter: "strict", KeepRejects: true}) {
		t.Errorf("after PUT = %+v", got)
	}

	rec = junkCall(t, h, aliceOnBundled, http.MethodPut, map[string]any{"filter": "off", "keepRejects": false})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT off: %d %s", rec.Code, rec.Body.String())
	}
	settings, _ = fake.Settings("alice")
	if settings.JunkFilter != nil || settings.KeepRejects {
		t.Errorf("saved = %+v, want the filter off and rejects not kept", settings)
	}
	if got := junkGet(t, h); got != (junkSettings{Filter: "off"}) {
		t.Errorf("after off = %+v", got)
	}

	// A threshold set outside Imapio reads as the nearer choice, and saving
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
		rec := junkCall(t, h, aliceOnBundled, http.MethodPut, map[string]any{"filter": tt.want, "keepRejects": false})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s: %d %s", tt.want, rec.Code, rec.Body.String())
		}
		if fake.Calls("AccountJunkFilterSave") != before {
			t.Errorf("threshold %v: saving %q again changed the filter", tt.threshold, tt.want)
		}
	}
}

func TestJunk_Invalid(t *testing.T) {
	_, _, mailboxes := newBundledMailboxes(t)
	h := NewJunkHandlers(mailboxes)
	for _, tt := range []struct {
		body  any
		field string
	}{
		{map[string]any{"filter": "lenient", "keepRejects": true}, "filter"},
		{map[string]any{"keepRejects": true}, "filter"},
		{map[string]any{"filter": "normal"}, "keepRejects"},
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
			rec := junkCall(t, tt.h, tt.account, method, map[string]any{"filter": "off", "keepRejects": false})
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
	fake, _, mailboxes := newBundledMailboxes(t)
	fake.SetDown(true)
	rec := junkCall(t, NewJunkHandlers(mailboxes), aliceOnBundled, http.MethodGet, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET with the server down = %d %s, want 503", rec.Code, rec.Body.String())
	}
}

// listRejects lists account's folders on srv and returns
// specialFolders.rejects.
func listRejects(t *testing.T, srv *imaptest.Server, mailboxes *BundledMailboxes, account auth.MailAccount) *string {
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
		SpecialFolders map[string]*string `json:"specialFolders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	rejects, ok := got.SpecialFolders["rejects"]
	if !ok {
		t.Fatal("specialFolders has no rejects key")
	}
	return rejects
}

func TestListFolders_Rejects(t *testing.T) {
	withRejects := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1},
		{Name: "Junk", Delimiter: "/", UIDValidity: 2, Attributes: []string{`\Junk`}},
		{Name: "Rejects", Delimiter: "/", UIDValidity: 3},
	}))
	defer withRejects.Close()
	withoutRejects := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1}}))
	defer withoutRejects.Close()

	fake, _, mailboxes := newBundledMailboxes(t)
	if got := listRejects(t, withRejects, mailboxes, aliceOnBundled); got == nil || *got != "Rejects" {
		t.Errorf("bundled account: rejects = %v, want Rejects", got)
	}
	// Remembered with the account: further lists don't ask the server.
	calls := fake.Calls("Account") + fake.Calls("DomainLocalparts")
	listRejects(t, withRejects, mailboxes, aliceOnBundled)
	if got := fake.Calls("Account") + fake.Calls("DomainLocalparts"); got != calls {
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

	// An account the server keeps no Rejects mailbox for has none.
	fake.SetRejectsMailbox("alice", "")
	_, _, fresh := newBundledMailboxesOn(t, fake)
	if got := listRejects(t, withRejects, fresh, aliceOnBundled); got != nil {
		t.Errorf("no Rejects mailbox: rejects = %q, want null", *got)
	}

	// A server that doesn't answer leaves it out of a list that still works.
	fake.SetDown(true)
	_, _, down := newBundledMailboxesOn(t, fake)
	if got := listRejects(t, withRejects, down, aliceOnBundled); got != nil {
		t.Errorf("server down: rejects = %q, want null", *got)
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
