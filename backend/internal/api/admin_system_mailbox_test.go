package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// bundledSMTP is the bundled server's submission endpoint in these tests.
var bundledSMTP = config.Endpoint{Host: "mox", Port: 587, TLS: config.StartTLS}

const webmailFile = "webmail: \"https://mail.example.com\"\n"

// failingRows keeps settings in memory, refusing to save while fail is set.
type failingRows struct {
	*memSettingRows
	mu   sync.Mutex
	fail bool
}

func (f *failingRows) PutSetting(ctx context.Context, row settings.Row) error {
	f.mu.Lock()
	fail := f.fail
	f.mu.Unlock()
	if fail {
		return errors.New("database gone")
	}
	return f.memSettingRows.PutSetting(ctx, row)
}

// systemMailboxFixture is the settings routes over a fake bundled mox with
// two system mailboxes, no-reply and invites, one of them with a second
// address, and alice's ordinary one.
type systemMailboxFixture struct {
	t        *testing.T
	fake     *moxtest.Server
	mox      *mailadmin.Mox
	store    *settings.Store
	rows     *failingRows
	activity *memActivity
	handler  http.Handler
	// sent is what each test send got: the sender, and whether the bundled
	// server took its key at the time.
	mu   sync.Mutex
	sent []sentTest
	// sendErr is what the test send answers.
	sendErr error
}

type sentTest struct {
	trial settings.SystemMailTrial
	took  bool
}

type systemMailboxTester struct{ f *systemMailboxFixture }

func (s systemMailboxTester) TestSystemMail(context.Context, string, auth.SystemMailer) error {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	return s.f.sendErr
}

func newSystemMailboxFixture(t *testing.T, yaml string, bundled bool) *systemMailboxFixture {
	t.Helper()
	ctx := context.Background()
	f := &systemMailboxFixture{t: t, fake: moxtest.New(t), activity: &memActivity{}}
	var err error
	if f.mox, err = mailadmin.NewMox(f.fake.URL, moxtest.Password); err != nil {
		t.Fatal(err)
	}
	if err := f.mox.DomainAdd(ctx, "example.org", "postmaster", "postmaster"); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"no-reply@example.org", "invites@example.org"} {
		if err := f.mox.CreateSystemMailbox(ctx, address); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.mox.AddressAdd(ctx, "notices@example.org", "no-reply@example.org"); err != nil {
		t.Fatal(err)
	}
	if err := f.mox.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	f.rows = &failingRows{memSettingRows: &memSettingRows{rows: map[string]settings.Row{}}}
	f.store = settings.NewStore(cfg, prefixSealer{})
	if err := f.store.Open(ctx, f.rows); err != nil {
		t.Fatal(err)
	}
	d := SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: f.store, Activity: f.activity, MailTest: systemMailboxTester{f},
		SenderFor: func(trial settings.SystemMailTrial) auth.SystemMailer {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sent = append(f.sent, sentTest{trial: trial, took: f.fake.SendsWith(f.accountOf(trial.Mailbox.Username), trial.Secret)})
			return nil
		},
	}
	if bundled {
		d.SystemMailboxes = &BundledSystemMail{Server: f.mox, SMTP: bundledSMTP}
	}
	f.handler = NewSettingsAdminHandlers(d)
	return f
}

// accountOf is the fake's account for address: the address an account was
// made with names it.
func (f *systemMailboxFixture) accountOf(address string) string {
	if address == "notices@example.org" {
		return "no-reply@example.org"
	}
	return address
}

func (f *systemMailboxFixture) do(method, path, body string) (int, map[string]any) {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatalf("%v: %s", err, rec.Body)
		}
	}
	return rec.Code, out
}

// keys are the names of the account's send keys.
func (f *systemMailboxFixture) keys(account string) []string {
	f.t.Helper()
	keys, err := f.mox.SendKeys(context.Background(), account)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, k := range keys {
		out = append(out, k.Name)
	}
	return out
}

// systemMailValue is the systemMail value of a GET of every setting.
func (f *systemMailboxFixture) systemMailValue() map[string]any {
	f.t.Helper()
	status, out := f.do("GET", "/api/v1/admin/settings", "")
	if status != http.StatusOK {
		f.t.Fatalf("GET = %d %v", status, out)
	}
	return out["systemMail"].(map[string]any)["value"].(map[string]any)
}

func TestSystemMailMailboxShown(t *testing.T) {
	t.Parallel()
	fileSender := func(host string, port int, username, invitations string) string {
		yaml := webmailFile + "systemMail:\n  from: \"Notices <" + username + ">\"\n  host: \"" + host + "\"\n  port: " + strconv.Itoa(port) + "\n  tls: \"starttls\"\n  username: \"" + username + "\"\n"
		if invitations != "" {
			yaml += "  invitations:\n    from: \"" + invitations + "\"\n    username: \"" + invitations + "\"\n"
		}
		return yaml
	}
	for _, tc := range []struct {
		name                      string
		yaml                      string
		bundled                   bool
		mailbox, display, invites string
	}{
		{name: "the file sends as a system mailbox on the bundled server", yaml: fileSender("mox", 587, "no-reply@example.org", "invites@example.org"),
			bundled: true, mailbox: "no-reply@example.org", display: "Notices", invites: "invites@example.org"},
		{name: "another address of a system mailbox", yaml: fileSender("MOX", 587, "notices@example.org", ""),
			bundled: true, mailbox: "notices@example.org", display: "Notices"},
		{name: "another port of the bundled server", yaml: fileSender("mox", 465, "no-reply@example.org", ""), bundled: true, display: "Notices"},
		{name: "another server", yaml: fileSender("smtp.example.net", 587, "no-reply@example.org", ""), bundled: true, display: "Notices"},
		{name: "an ordinary mailbox", yaml: fileSender("mox", 587, "alice@example.org", ""), bundled: true, display: "Notices"},
		{name: "no bundled server", yaml: fileSender("mox", 587, "no-reply@example.org", ""), display: "Notices"},
		{name: "nothing set", yaml: webmailFile, bundled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newSystemMailboxFixture(t, tc.yaml, tc.bundled)
			v := f.systemMailValue()
			invitations := v["invitations"].(map[string]any)
			if v["mailbox"] != tc.mailbox || v["name"] != tc.display || invitations["mailbox"] != tc.invites {
				t.Errorf("mailbox %q name %q invitations %q, want %q %q %q", v["mailbox"], v["name"], invitations["mailbox"], tc.mailbox, tc.display, tc.invites)
			}
		})
	}
}

func TestSystemMailMailboxShownWhenDown(t *testing.T) {
	t.Parallel()
	f := newSystemMailboxFixture(t, webmailFile, true)
	if status, out := f.do("PUT", "/api/v1/admin/settings/systemMail", `{"mailbox":"no-reply@example.org","name":"Mail"}`); status != http.StatusOK {
		t.Fatalf("PUT = %d %v", status, out)
	}
	f.fake.SetDown(true)
	// The setting still reads; which mailbox can't be told.
	if v := f.systemMailValue(); v["mailbox"] != "" || v["username"] != "no-reply@example.org" {
		t.Errorf("value = %v", v)
	}
}

func TestSystemMailPutMailbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSystemMailboxFixture(t, webmailFile, true)
	// A key of Eigenpost's left from before is replaced; others stay.
	for _, name := range []string{"Eigenpost", "website"} {
		if _, _, err := f.mox.CreateSendKey(ctx, "no-reply@example.org", name); err != nil {
			t.Fatal(err)
		}
	}

	status, out := f.do("PUT", "/api/v1/admin/settings/systemMail",
		`{"mailbox":"No-Reply@example.org","name":"Example Mail","smtp":{"host":"ignored.example.net","port":25,"tls":"none"},"username":"ignored","password":"ignored","invitations":{"mailbox":"invites@example.org"}}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %v", status, out)
	}
	v := out["value"].(map[string]any)
	invitations := v["invitations"].(map[string]any)
	smtp := v["smtp"].(map[string]any)
	if v["address"] != "Example Mail <no-reply@example.org>" || v["name"] != "Example Mail" || v["mailbox"] != "no-reply@example.org" ||
		v["username"] != "no-reply@example.org" || v["passwordSet"] != true ||
		smtp["host"] != "mox" || smtp["port"] != float64(587) || smtp["tls"] != "starttls" ||
		invitations["address"] != "Example Mail <invites@example.org>" || invitations["mailbox"] != "invites@example.org" ||
		invitations["username"] != "invites@example.org" || invitations["passwordSet"] != true {
		t.Fatalf("value = %v", v)
	}
	if body, _ := json.Marshal(out); strings.Contains(string(body), "epsk_") {
		t.Errorf("a key is answered: %s", body)
	}
	if got := f.keys("no-reply@example.org"); !slices.Equal(got, []string{"website", "Eigenpost"}) {
		t.Errorf("no-reply keys = %v", got)
	}
	if got := f.keys("invites@example.org"); !slices.Equal(got, []string{"Eigenpost"}) {
		t.Errorf("invites keys = %v", got)
	}
	// The stored passwords are the new keys, sealed.
	password, err := f.store.SystemMailPassword()
	if err != nil || !f.fake.SendsWith("no-reply@example.org", password) {
		t.Errorf("system password works: %v", err)
	}
	if row := f.rows.rows["systemMail"]; strings.Contains(string(row.Sealed), password) {
		t.Error("the key is kept unsealed")
	}
	invitationsPassword, err := f.store.InvitationMailPassword()
	if err != nil || !f.fake.SendsWith("invites@example.org", invitationsPassword) {
		t.Errorf("invitation password works: %v", err)
	}
	if n := len(f.activity.entries); n != 1 || f.activity.entries[0].Action != "settings.systemMail" || f.activity.entries[0].Target != "no-reply@example.org" {
		t.Errorf("activity = %+v", f.activity.entries)
	}

	// Invitations from the sender's own mailbox: the invites mailbox is left
	// and loses its key; the sender's key is made anew.
	status, out = f.do("PUT", "/api/v1/admin/settings/systemMail", `{"mailbox":"no-reply@example.org","name":""}`)
	if status != http.StatusOK {
		t.Fatalf("PUT again = %d %v", status, out)
	}
	v = out["value"].(map[string]any)
	invitations = v["invitations"].(map[string]any)
	if v["address"] != "no-reply@example.org" || v["name"] != "" || invitations["address"] != "" || invitations["mailbox"] != "" {
		t.Errorf("value = %v", v)
	}
	if got := f.keys("invites@example.org"); len(got) != 0 {
		t.Errorf("invites keys = %v", got)
	}
	if f.fake.SendsWith("no-reply@example.org", password) {
		t.Error("the replaced key still sends")
	}

	// Moving to another mail server leaves the mailbox: its key goes, the
	// administrator's own stays.
	status, out = f.do("PUT", "/api/v1/admin/settings/systemMail",
		`{"mailbox":"","address":"bob@example.net","smtp":{"host":"smtp.example.net","port":587,"tls":"starttls"},"username":"bob@example.net","password":"s3cret"}`)
	if status != http.StatusOK {
		t.Fatalf("PUT another server = %d %v", status, out)
	}
	if v := out["value"].(map[string]any); v["mailbox"] != "" || v["address"] != "bob@example.net" {
		t.Errorf("value = %v", v)
	}
	if got := f.keys("no-reply@example.org"); !slices.Equal(got, []string{"website"}) {
		t.Errorf("no-reply keys = %v", got)
	}
}

func TestSystemMailPutMailboxSharesOneMailboxKey(t *testing.T) {
	t.Parallel()
	f := newSystemMailboxFixture(t, webmailFile, true)
	// Two addresses of one mailbox: one key, signing in as each.
	status, out := f.do("PUT", "/api/v1/admin/settings/systemMail", `{"mailbox":"no-reply@example.org","invitations":{"mailbox":"notices@example.org"}}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %v", status, out)
	}
	if got := f.keys("no-reply@example.org"); !slices.Equal(got, []string{"Eigenpost"}) {
		t.Errorf("keys = %v", got)
	}
	system, err := f.store.SystemMailPassword()
	if err != nil {
		t.Fatal(err)
	}
	invitations, err := f.store.InvitationMailPassword()
	if err != nil || invitations != system || !f.fake.SendsWith("no-reply@example.org", system) {
		t.Errorf("passwords differ or don't send: %v", err)
	}
}

func TestSystemMailPutMailboxRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		yaml    string
		bundled bool
		down    bool
		saveErr bool
		body    string
		status  int
		code    string
		field   string
	}{
		{name: "an ordinary mailbox", bundled: true, body: `{"mailbox":"alice@example.org"}`, status: 422, code: "not_system_mailbox", field: "mailbox"},
		{name: "no mailbox has it", bundled: true, body: `{"mailbox":"nobody@example.org"}`, status: 422, code: "not_system_mailbox", field: "mailbox"},
		{name: "not an address", bundled: true, body: `{"mailbox":"no-reply"}`, status: 422, code: "not_system_mailbox", field: "mailbox"},
		{name: "invitations from an ordinary mailbox", bundled: true, body: `{"mailbox":"no-reply@example.org","invitations":{"mailbox":"alice@example.org"}}`,
			status: 422, code: "not_system_mailbox", field: "invitations.mailbox"},
		{name: "a name with brackets", bundled: true, body: `{"mailbox":"no-reply@example.org","name":"Mail <x>"}`, status: 400, code: "invalid_request", field: "name"},
		{name: "a name with quotes", bundled: true, body: `{"mailbox":"no-reply@example.org","name":"\"Mail\""}`, status: 400, code: "invalid_request", field: "name"},
		{name: "a name too long", bundled: true, body: `{"mailbox":"no-reply@example.org","name":"` + strings.Repeat("é", 65) + `"}`, status: 400, code: "invalid_request", field: "name"},
		{name: "no bundled server", body: `{"mailbox":"no-reply@example.org"}`, status: 404, code: "not_supported"},
		{name: "the server down", bundled: true, down: true, body: `{"mailbox":"no-reply@example.org"}`, status: 503, code: "mail_server_unavailable"},
		{name: "no webmail address", yaml: "\n", bundled: true, body: `{"mailbox":"no-reply@example.org"}`, status: 400, code: "invalid_request", field: "systemMail"},
		{name: "the save fails", bundled: true, saveErr: true, body: `{"mailbox":"no-reply@example.org","invitations":{"mailbox":"invites@example.org"}}`, status: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			yaml := webmailFile
			if tc.yaml != "" {
				yaml = tc.yaml
			}
			f := newSystemMailboxFixture(t, yaml, tc.bundled)
			f.fake.SetDown(tc.down)
			f.rows.fail = tc.saveErr
			status, out := f.do("PUT", "/api/v1/admin/settings/systemMail", tc.body)
			if status != tc.status || (tc.code != "" && out["error"] != tc.code) || (tc.field != "" && out["field"] != tc.field) {
				t.Fatalf("= %d %v, want %d %s %s", status, out, tc.status, tc.code, tc.field)
			}
			f.fake.SetDown(false)
			// A failed save takes back both keys made for it; anything
			// refused earlier made none.
			if made := f.fake.Calls("SendKeyCreate"); (tc.saveErr && made != 2) || (!tc.saveErr && made != 0) {
				t.Errorf("%d keys made", made)
			}
			// Nothing kept, no key left behind.
			if len(f.rows.rows) != 0 || len(f.activity.entries) != 0 {
				t.Errorf("rows %v, activity %v", f.rows.rows, f.activity.entries)
			}
			for _, account := range []string{"no-reply@example.org", "invites@example.org", "alice@example.org"} {
				if got := f.keys(account); len(got) != 0 {
					t.Errorf("%s keys = %v", account, got)
				}
			}
		})
	}
}

func TestSystemMailPutMailboxOnUpstreamMox(t *testing.T) {
	t.Parallel()
	f := newSystemMailboxFixture(t, webmailFile, true)
	f.fake.SetUpstream(true)
	status, out := f.do("PUT", "/api/v1/admin/settings/systemMail", `{"mailbox":"no-reply@example.org"}`)
	if status != http.StatusNotFound || out["error"] != "not_supported" {
		t.Fatalf("= %d %v", status, out)
	}
	status, out = f.do("GET", "/api/v1/admin/settings/systemMail/mailboxes", "")
	if status != http.StatusNotFound || out["error"] != "not_supported" {
		t.Fatalf("mailboxes = %d %v", status, out)
	}
}

// Going back to the file's sender leaves the admin app's mailbox too.
func TestSystemMailDeleteLeavesTheMailbox(t *testing.T) {
	t.Parallel()
	f := newSystemMailboxFixture(t, webmailFile, true)
	if status, out := f.do("PUT", "/api/v1/admin/settings/systemMail", `{"mailbox":"invites@example.org"}`); status != http.StatusOK {
		t.Fatalf("PUT = %d %v", status, out)
	}
	if status, out := f.do("DELETE", "/api/v1/admin/settings/systemMail", ""); status != http.StatusOK {
		t.Fatalf("DELETE = %d %v", status, out)
	}
	if got := f.keys("invites@example.org"); len(got) != 0 {
		t.Errorf("keys = %v", got)
	}
}

func TestSystemMailMailboxes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		bundled bool
		down    bool
		status  int
		want    string
	}{
		{name: "every address of every system mailbox", bundled: true, status: 200,
			want: `{"mailboxes":["invites@example.org","no-reply@example.org","notices@example.org"]}`},
		{name: "no bundled server", status: 404, want: `not_supported`},
		{name: "the server down", bundled: true, down: true, status: 503, want: `mail_server_unavailable`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newSystemMailboxFixture(t, webmailFile, tc.bundled)
			f.fake.SetDown(tc.down)
			req := httptest.NewRequest("GET", "/api/v1/admin/settings/systemMail/mailboxes", nil)
			req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("= %d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.want)
			}
		})
	}
}

func TestSystemMailTestFromMailbox(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		body    string
		sendErr error
		status  int
		// from and username are the sender tried.
		from, username string
	}{
		{name: "the system sender", body: `{"mailbox":"no-reply@example.org","name":"Mail"}`, status: 204,
			from: "Mail <no-reply@example.org>", username: "no-reply@example.org"},
		{name: "the invitation sender", body: `{"which":"invitations","mailbox":"no-reply@example.org","name":"Mail","invitations":{"mailbox":"invites@example.org"}}`,
			status: 204, from: "Mail <invites@example.org>", username: "invites@example.org"},
		{name: "invitations from the sender's mailbox", body: `{"which":"invitations","mailbox":"no-reply@example.org","invitations":{"mailbox":""}}`,
			status: 204, from: "no-reply@example.org", username: "no-reply@example.org"},
		{name: "a send that fails", body: `{"mailbox":"no-reply@example.org"}`, sendErr: errors.New("connection reset"), status: 500,
			from: "no-reply@example.org", username: "no-reply@example.org"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newSystemMailboxFixture(t, webmailFile, true)
			f.sendErr = tc.sendErr
			status, out := f.do("POST", "/api/v1/admin/settings/systemMail/test", tc.body)
			if status != tc.status {
				t.Fatalf("= %d %v, want %d", status, out, tc.status)
			}
			if len(f.sent) != 1 {
				t.Fatalf("sent %d", len(f.sent))
			}
			got := f.sent[0]
			if got.trial.Mailbox.From != tc.from || got.trial.Mailbox.Username != tc.username ||
				got.trial.Mailbox.Server != bundledSMTP || got.trial.Token || !got.took {
				t.Errorf("tried %+v from %q, key taken %v", got.trial.Mailbox, got.trial.Mailbox.From, got.took)
			}
			// The test's key is gone, whatever happened; nothing is kept.
			for _, account := range []string{"no-reply@example.org", "invites@example.org"} {
				if keys := f.keys(account); len(keys) != 0 {
					t.Errorf("%s keys = %v", account, keys)
				}
			}
			if len(f.rows.rows) != 0 {
				t.Errorf("kept %v", f.rows.rows)
			}
		})
	}
}

func TestSystemMailTestFromMailboxRefused(t *testing.T) {
	t.Parallel()
	f := newSystemMailboxFixture(t, webmailFile, true)
	for _, tc := range []struct {
		body   string
		status int
		code   string
		field  string
	}{
		{`{"mailbox":"alice@example.org"}`, 422, "not_system_mailbox", "mailbox"},
		{`{"mailbox":"no-reply@example.org","which":"both"}`, 400, "invalid_request", "which"},
		{`{"mailbox":"no-reply@example.org","name":"<Mail>"}`, 400, "invalid_request", "name"},
	} {
		status, out := f.do("POST", "/api/v1/admin/settings/systemMail/test", tc.body)
		if status != tc.status || out["error"] != tc.code || out["field"] != tc.field {
			t.Errorf("%s = %d %v", tc.body, status, out)
		}
	}
	if len(f.sent) != 0 || len(f.keys("alice@example.org")) != 0 {
		t.Errorf("sent %v", f.sent)
	}
}
