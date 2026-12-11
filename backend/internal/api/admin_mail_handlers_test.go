package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

const adminID = "admin-1"

// mailAdminAuth is the auth service as the dashboard's mail routes see it:
// adminID is the only administrator, signing in as alice@example.org.
type mailAdminAuth struct {
	mu        sync.Mutex
	invited   []string
	inviteErr error
	// linked are the set-password links sent, "mailbox sendTo"; linkErr is
	// what sending answers instead.
	linked  []string
	linkErr error
	// noLinks says set-password links can't be sent, as without system mail.
	noLinks bool
	// signedOut are the mailboxes whose holders were signed out.
	signedOut []string
}

func (a *mailAdminAuth) SignOutMailbox(_ context.Context, _, mailbox string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.signedOut = append(a.signedOut, mailbox)
	return nil
}

func (a *mailAdminAuth) SetPasswordLinksAvailable(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.noLinks
}

func (a *mailAdminAuth) SendSetPasswordLink(_ context.Context, adminUserID, mailbox, sendTo string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if adminUserID != adminID {
		return auth.ErrNotAdministrator
	}
	if a.linkErr != nil {
		return a.linkErr
	}
	a.linked = append(a.linked, mailbox+" "+sendTo)
	return nil
}

func (a *mailAdminAuth) RequireAdministrator(_ context.Context, userID string) error {
	if userID != adminID {
		return auth.ErrNotAdministrator
	}
	return nil
}

func (a *mailAdminAuth) LastAdministratorMailbox(_ context.Context, _ string, address string) (bool, error) {
	return address == "alice@example.org", nil
}

func (a *mailAdminAuth) ListUsers(_ context.Context, adminUserID string) ([]auth.UserSummary, error) {
	if adminUserID != adminID {
		return nil, auth.ErrNotAdministrator
	}
	return []auth.UserSummary{
		{ID: adminID, Address: "alice@example.org", IsAdministrator: true},
		{ID: "user-2", Address: "bob@example.org"},
	}, nil
}

func (a *mailAdminAuth) CreateInvitation(_ context.Context, by auth.Inviter, address, recovery string) (auth.Invitation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inviteErr != nil {
		return auth.Invitation{}, a.inviteErr
	}
	a.invited = append(a.invited, by.AdminUserID+" "+address+" "+recovery)
	return auth.Invitation{ID: "inv-1", Address: address, RecoveryAddress: recovery, State: auth.InvitationPending}, nil
}

type mailAdminFixture struct {
	t        *testing.T
	fake     *moxtest.Server
	auth     *mailAdminAuth
	activity *memActivity
	h        *mailAdminHandlers
	handler  http.Handler
	refreshs int
	// ahead moves the handlers' clock on, for results to go stale.
	ahead atomic.Int64
}

func newMailAdminFixture(t *testing.T) *mailAdminFixture {
	t.Helper()
	f := &mailAdminFixture{t: t, fake: moxtest.New(t), auth: &mailAdminAuth{}, activity: &memActivity{}}
	server, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Now().Add(time.Duration(f.ahead.Load())) }
	f.h, f.handler = newMailAdminHandlers(MailAdmin{Auth: f.auth, Server: server, Activity: f.activity, Background: t.Context(), Refresh: func(context.Context) error {
		f.refreshs++
		return nil
	}}, clock)
	return f
}

// later moves the handlers' clock d on.
func (f *mailAdminFixture) later(d time.Duration) { f.ahead.Add(int64(d)) }

// do sends a request as userID ("" for nobody) and decodes a JSON answer.
func (f *mailAdminFixture) do(userID, method, path string, body any) (int, map[string]any, []any) {
	f.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if userID != "" {
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var object map[string]any
	var list []any
	if rec.Body.Len() > 0 {
		if strings.HasPrefix(rec.Body.String(), "[") {
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
				f.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
			}
		} else if err := json.Unmarshal(rec.Body.Bytes(), &object); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec.Code, object, list
}

// expect sends a request as the administrator and checks the status and,
// for an error, its code.
func (f *mailAdminFixture) expect(method, path string, body any, status int, code string) map[string]any {
	f.t.Helper()
	got, object, _ := f.do(adminID, method, path, body)
	if got != status || (code != "" && object["error"] != code) {
		f.t.Fatalf("%s %s = %d %v, want %d %s", method, path, got, object, status, code)
	}
	return object
}

func (f *mailAdminFixture) list(path string) []any {
	f.t.Helper()
	status, object, list := f.do(adminID, http.MethodGet, path, nil)
	if status != http.StatusOK {
		f.t.Fatalf("GET %s = %d %v", path, status, object)
	}
	return list
}

func TestMailAdminGate(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	none := NewMailAdminHandlers(MailAdmin{Auth: f.auth})
	for _, pattern := range MailAdminRoutes() {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.NewReplacer("{domain}", "example.org", "{address}", "bob@example.org", "{extra}", "b@example.org", "{id}", "1").Replace(path)
		if status, object, _ := f.do("someone-else", method, path, map[string]any{}); status != http.StatusForbidden || object["error"] != "administrator_required" {
			t.Errorf("%s as a non-administrator = %d %v", pattern, status, object)
		}
		if status, _, _ := f.do("", method, path, map[string]any{}); status != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d", pattern, status)
		}
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
		rec := httptest.NewRecorder()
		none.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s without a bundled server = %d %s", pattern, rec.Code, rec.Body)
		}
	}
}

func TestMailAdminDomains(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	// Adding the domain starts its check; held until the list has been seen.
	release := f.fake.SlowChecks()
	defer release()
	added := f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": " Example.ORG. "}, 201, "")
	if added["domain"] != "example.org" || added["routedElsewhere"] != false {
		t.Errorf("added = %v", added)
	}
	if f.refreshs != 1 {
		t.Errorf("routing refreshed %d times after adding", f.refreshs)
	}
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 409, "exists")
	if got := f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "not a domain"}, 400, "invalid_request"); got["field"] != "domain" {
		t.Errorf("bad domain names %v", got["field"])
	}

	// Not checked yet but being checked; its postmaster isn't a mailbox.
	unchecked := map[string]any{"domain": "example.org", "ready": nil, "checkedAt": nil, "checking": true, "mailboxes": float64(0), "disabled": false, "catchAll": nil, "signInAt": ""}
	waiting := f.expect("GET", "/api/v1/admin/domains/example.org/checks", nil, 200, "")
	if want := map[string]any{"ready": nil, "checkedAt": nil, "checking": true, "checks": []any{}}; !reflect.DeepEqual(waiting, want) {
		t.Errorf("checks before the first result = %v", waiting)
	}
	if got := f.list("/api/v1/admin/domains"); !reflect.DeepEqual(got, []any{unchecked}) {
		t.Errorf("domains = %v", got)
	}

	records := f.expect("GET", "/api/v1/admin/domains/example.org/records", nil, 200, "")
	lines, _ := records["records"].([]any)
	if len(lines) == 0 || records["checks"] != nil {
		t.Fatalf("records = %v", records)
	}
	for _, l := range lines {
		if s := l.(string); strings.HasPrefix(s, ";") || strings.Contains(s, "  ") {
			t.Errorf("record line %q is a comment or padded", s)
		}
	}

	// The fake's MX check fails, so the domain isn't ready.
	release()
	waitFor(t, "the first check", func() bool { return f.list("/api/v1/admin/domains")[0].(map[string]any)["checkedAt"] != nil })
	result := f.expect("GET", "/api/v1/admin/domains/example.org/checks", nil, 200, "")
	checks, _ := result["checks"].([]any)
	if len(checks) != 14 || result["ready"] != false || result["checkedAt"] == nil || result["checking"] != false {
		t.Fatalf("checks = %v", result)
	}
	areas := map[string]bool{}
	for _, c := range checks {
		areas[c.(map[string]any)["area"].(string)] = true
	}
	if len(areas) != 14 || areas[""] {
		t.Errorf("areas = %v", areas)
	}
	mx := checks[2].(map[string]any)
	if mx["area"] != "mx" || mx["ok"] != false || len(mx["errors"].([]any)) == 0 || len(mx["instructions"].([]any)) == 0 {
		t.Errorf("mx check = %v", mx)
	}
	if dnssec := checks[0].(map[string]any); dnssec["area"] != "dnssec" || dnssec["ok"] != true || dnssec["errors"] == nil {
		t.Errorf("dnssec check = %v", dnssec)
	}
	f.expect("GET", "/api/v1/admin/domains/example.com/records", nil, 404, "not_found")
	f.expect("POST", "/api/v1/admin/domains/example.com/checks", nil, 404, "not_found")
	if got := f.list("/api/v1/admin/domains"); got[0].(map[string]any)["ready"] != false || got[0].(map[string]any)["checkedAt"] == nil {
		t.Errorf("domains after the check = %v", got)
	}

	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	if got := f.list("/api/v1/admin/domains"); got[0].(map[string]any)["mailboxes"] != float64(1) {
		t.Errorf("domains with a mailbox = %v", got)
	}
	f.expect("DELETE", "/api/v1/admin/domains/example.org", nil, 409, "domain_not_empty")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org", map[string]string{"confirm": "bob@example.org"}, 204, "")
	f.expect("DELETE", "/api/v1/admin/domains/example.org", nil, 204, "")
	if f.refreshs != 2 {
		t.Errorf("routing refreshed %d times, want after the add and the removal", f.refreshs)
	}
	if got := f.list("/api/v1/admin/domains"); len(got) != 0 {
		t.Errorf("domains after removal = %v", got)
	}
	if f.fake.Calls("AccountRemove") != 2 {
		t.Errorf("the domain's postmaster mailbox wasn't removed with it (AccountRemove called %d times)", f.fake.Calls("AccountRemove"))
	}
	f.expect("DELETE", "/api/v1/admin/domains/example.org", nil, 404, "not_found")
}

func TestMailAdminMailboxes(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	add := func(address, password string, status int, code string) {
		t.Helper()
		f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": address, "password": password}, status, code)
	}
	add("bob@example.org", "Bob-password-1", 201, "")
	add("Bob@example.org", "Bob-password-1", 409, "exists")
	add("carol@example.org", "short", 422, "password_rejected")
	add("carol@example.com", "Carol-password-1", 404, "not_found")
	add("not-an-address", "Carol-password-1", 400, "invalid_request")
	add("carol@example.org", "", 400, "invalid_request")
	if !f.fake.SignsIn("bob@example.org", "Bob-password-1") || !f.fake.OwnPassword("bob@example.org") {
		t.Error("bob's mailbox isn't ready to sign in and change its password")
	}

	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/password", map[string]string{"password": "Bob-password-2"}, 204, "")
	if f.fake.SignsIn("bob@example.org", "Bob-password-1") || !f.fake.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("the reset didn't replace the password")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/password", map[string]string{"password": "short"}, 422, "password_rejected")
	f.expect("POST", "/api/v1/admin/mailboxes/nobody@example.org/password", map[string]string{"password": "Long-enough-1"}, 404, "not_found")

	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/disabled", map[string]bool{"disabled": true}, 204, "")
	if f.fake.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("a disabled mailbox signs in")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/disabled", map[string]any{}, 400, "invalid_request")

	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/addresses", map[string]string{"address": "hello@example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/addresses", map[string]string{"address": "hello@example.org"}, 409, "exists")
	want := []any{map[string]any{"address": "bob@example.org", "addresses": []any{"hello@example.org"}, "disabled": true, "system": false}}
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org"); !reflect.DeepEqual(got, want) {
		t.Errorf("mailboxes = %v, want %v", got, want)
	}
	f.expect("GET", "/api/v1/admin/mailboxes", nil, 400, "invalid_request")

	// A mailbox is listed under its own address's domain only, though its
	// extra address elsewhere still keeps that domain from being removed.
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.net"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "dave@example.net", "password": "Dave-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes/dave@example.net/addresses", map[string]string{"address": "dave@example.org"}, 201, "")
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org"); len(got) != 1 {
		t.Errorf("example.org lists %v", got)
	}
	if got := f.list("/api/v1/admin/mailboxes?domain=example.net"); len(got) != 1 || got[0].(map[string]any)["addresses"].([]any)[0] != "dave@example.org" {
		t.Errorf("example.net lists %v", got)
	}
	f.expect("DELETE", "/api/v1/admin/mailboxes/dave@example.net", map[string]string{"confirm": "dave@example.net"}, 204, "")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/addresses/bob@example.org", nil, 400, "invalid_request")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/addresses/other@example.org", nil, 404, "not_found")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/addresses/hello@example.org", nil, 204, "")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/disabled", map[string]bool{"disabled": false}, 204, "")
	if !f.fake.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("an enabled mailbox doesn't sign in")
	}

	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org", map[string]string{"confirm": "bob@example.com"}, 400, "confirm_mismatch")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org", nil, 400, "")
	add("alice@example.org", "Alice-password-1", 201, "")
	f.expect("DELETE", "/api/v1/admin/mailboxes/alice@example.org", map[string]string{"confirm": "alice@example.org"}, 409, "last_administrator")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org", map[string]string{"confirm": "BOB@example.org"}, 204, "")
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org"); len(got) != 1 {
		t.Errorf("mailboxes after the removal = %v", got)
	}
}

func TestMailAdminInvitation(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	got := f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "Carol@example.org", "invite": "carol@example.net"}, 201, "")
	if got["address"] != "carol@example.org" || got["state"] != "pending" {
		t.Errorf("invitation = %v", got)
	}
	if want := []string{adminID + " carol@example.org carol@example.net"}; !reflect.DeepEqual(f.auth.invited, want) {
		t.Errorf("invited %v", f.auth.invited)
	}
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "carol@example.org", "invite": "carol@example.net", "password": "Carol-password-1"}, 400, "invalid_request")
	f.auth.inviteErr = auth.ErrAddressTaken
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "carol@example.org", "invite": "carol@example.net"}, 409, "exists")
	f.auth.inviteErr = auth.ErrDomainNotAllowed
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "carol@example.org", "invite": "carol@example.net"}, 422, "domain_not_allowed")
}

func TestMailAdminAliases(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	for _, who := range []string{"alice", "bob"} {
		f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": who + "@example.org", "password": "Long-password-1"}, 201, "")
	}
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "Team@example.org", "members": []string{"alice@example.org"}}, 201, "")
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "team@example.org", "members": []string{"alice@example.org"}}, 409, "exists")
	if got := f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "t2@example.org", "members": []string{"carol@example.net"}}, 400, "invalid_request"); got["field"] != "members" {
		t.Errorf("unknown member names %v", got["field"])
	}
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "t3@example.org", "members": []string{}}, 400, "invalid_request")

	f.expect("PUT", "/api/v1/admin/aliases/team@example.org", map[string]any{"members": []string{"bob@example.org"}, "public": true}, 200, "")
	want := []any{map[string]any{"address": "team@example.org", "members": []any{"bob@example.org"}, "public": true}}
	if got := f.list("/api/v1/admin/aliases?domain=example.org"); !reflect.DeepEqual(got, want) {
		t.Errorf("aliases = %v, want %v", got, want)
	}
	f.expect("PUT", "/api/v1/admin/aliases/nope@example.org", map[string]any{"members": []string{"bob@example.org"}}, 404, "not_found")
	f.expect("PUT", "/api/v1/admin/aliases/team@example.org", map[string]any{"address": "other@example.org", "members": []string{"bob@example.org"}}, 400, "invalid_request")
	f.expect("DELETE", "/api/v1/admin/aliases/team@example.org", nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/aliases/team@example.org", nil, 404, "not_found")
}

func TestMailAdminServerDown(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.fake.SetDown(true)
	f.expect("GET", "/api/v1/admin/domains", nil, 503, "mail_server_unavailable")
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 503, "mail_server_unavailable")

	wrong, err := mailadmin.NewMox(f.fake.URL, "not-the-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	f.fake.SetDown(false)
	f.handler = NewMailAdminHandlers(MailAdmin{Auth: f.auth, Server: wrong})
	f.expect("GET", "/api/v1/admin/domains", nil, 503, "mail_server_unavailable")
}

// Every change is logged with who made it, what and to what; no password is.
func TestMailAdminAudit(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	f := newMailAdminFixture(t)
	const mailboxPassword, newPassword = "Mailbox-secret-password-1", "Mailbox-secret-password-2"
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": mailboxPassword}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/password", map[string]string{"password": newPassword}, 204, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "carol@example.org", "password": "Sh0rt!x"}, 422, "password_rejected")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/disabled", map[string]bool{"disabled": true}, 204, "")
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "team@example.org", "members": []string{"bob@example.org"}}, 201, "")
	f.expect("DELETE", "/api/v1/admin/aliases/team@example.org", nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org", map[string]string{"confirm": "bob@example.org"}, 204, "")
	f.expect("DELETE", "/api/v1/admin/domains/example.org", nil, 204, "")
	f.fake.SetDown(true)
	f.expect("GET", "/api/v1/admin/domains", nil, 503, "mail_server_unavailable")

	logs := buf.String()
	for _, event := range []string{"admin.domain.add", "admin.mailbox.add", "admin.mailbox.password", "admin.mailbox.disable", "admin.alias.add", "admin.alias.remove", "admin.mailbox.remove", "admin.domain.remove"} {
		if !strings.Contains(logs, "event="+event) {
			t.Errorf("no %s in the log", event)
		}
	}
	if !strings.Contains(logs, "adminUserID="+adminID) || !strings.Contains(logs, "target=bob@example.org") {
		t.Errorf("the log doesn't say who and what:\n%s", logs)
	}
	f.activity.expect(t,
		adminID+" domain.add example.org",
		adminID+" mailbox.add bob@example.org",
		adminID+" mailbox.password bob@example.org",
		adminID+" mailbox.disable bob@example.org",
		adminID+" alias.add team@example.org",
		adminID+" alias.remove team@example.org",
		adminID+" mailbox.remove bob@example.org",
		adminID+" domain.remove example.org",
	)
	stored := strings.Join(f.activity.lines(), "\n")
	for _, secret := range []string{mailboxPassword, newPassword, "Sh0rt!x", moxtest.Password} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log holds a password (%s):\n%s", secret, logs)
		}
		if strings.Contains(stored, secret) {
			t.Errorf("the activity log holds a password (%s):\n%s", secret, stored)
		}
	}
}

func TestDNSRecords(t *testing.T) {
	t.Parallel()
	got := dnsRecords([]string{
		"; a comment",
		"$TTL 300",
		"",
		"example.org.                    MX 10 mail.example.org.",
		"a._domainkey.example.org.   TXT (\n \t\t\"v=DKIM1;p=AAA\"\n \t\t\"BBB\"\n\t)",
		`_smtp._tls.example.org.         TXT "v=TLSRPTv1; rua=mailto:tlsreports@example.org"`,
	})
	want := []string{
		"example.org. MX 10 mail.example.org.",
		`a._domainkey.example.org. TXT "v=DKIM1;p=AAABBB"`,
		`_smtp._tls.example.org. TXT "v=TLSRPTv1; rua=mailto:tlsreports@example.org"`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dnsRecords = %q, want %q", got, want)
	}
}

// A domain added while a servers entry still routes it to another server
// says so.
func TestMailAdminDomainRoutedElsewhere(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.h.RoutedElsewhere = func(domain string) bool { return domain == "example.com" }
	if got := f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "Example.COM"}, 201, ""); got["routedElsewhere"] != true {
		t.Errorf("added = %v", got)
	}
	if got := f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, ""); got["routedElsewhere"] != false {
		t.Errorf("added = %v", got)
	}
}

// Each domain names its own webmail address in force, "" when its people
// sign in anywhere.
func TestMailAdminDomainsSignInAt(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.h, f.handler = newMailAdminHandlers(MailAdmin{
		Auth: f.auth, Server: f.h.Server, Background: t.Context(),
		SignInAt: func(domain string) string {
			if domain == "example.org" {
				return "https://mail.example.org"
			}
			return ""
		},
	}, time.Now)
	if added := f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, ""); added["signInAt"] != "https://mail.example.org" {
		t.Errorf("added = %v", added)
	}
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.net"}, 201, "")
	got := map[string]any{}
	for _, d := range f.list("/api/v1/admin/domains") {
		d := d.(map[string]any)
		got[d["domain"].(string)] = d["signInAt"]
	}
	if got["example.org"] != "https://mail.example.org" || got["example.net"] != "" {
		t.Errorf("signInAt = %v", got)
	}
}
