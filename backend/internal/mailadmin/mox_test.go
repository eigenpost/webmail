package mailadmin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func newMox(t *testing.T, url, password string) *mailadmin.Mox {
	t.Helper()
	m, err := mailadmin.NewMox(url, password)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func isUnavailableErr(err error) bool {
	var unavailable *mailadmin.ErrUnavailable
	return errors.As(err, &unavailable)
}

func isRejectedErr(err error) bool {
	var rejected *mailadmin.ErrRejected
	return errors.As(err, &rejected) && rejected.Reason != ""
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func TestMoxManagesDomainsAndMailboxes(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()

	must(t, "add domain", m.DomainAdd(ctx, "Example.org", "postmaster-example-org", "postmaster"))
	domains, err := m.Domains(ctx)
	must(t, "domains", err)
	if !reflect.DeepEqual(domains, []mailadmin.MoxDomain{{Name: "example.org"}}) {
		t.Errorf("domains = %+v", domains)
	}
	if name, err := m.Domain(ctx, "example.org"); err != nil || name != "example.org" {
		t.Errorf("domain = %q, %v", name, err)
	}

	must(t, "add mailbox", m.AccountAdd(ctx, "alice", "alice@example.org"))
	must(t, "set password", m.SetPassword(ctx, "alice", "Alice-password-1"))
	if !fake.SignsIn("alice", "Alice-password-1") {
		t.Error("the new password doesn't sign in")
	}
	must(t, "reset password", m.SetPassword(ctx, "alice", "Alice-password-2"))
	if fake.SignsIn("alice", "Alice-password-1") || !fake.SignsIn("alice", "Alice-password-2") {
		t.Error("the reset didn't replace the password")
	}

	must(t, "disable", m.SetLoginDisabled(ctx, "alice", "Disabled by an administrator."))
	if fake.SignsIn("alice", "Alice-password-2") {
		t.Error("a disabled mailbox signs in")
	}
	all, disabled, err := m.Accounts(ctx)
	must(t, "accounts", err)
	if !reflect.DeepEqual(all, []string{"alice", "postmaster-example-org"}) || !reflect.DeepEqual(disabled, []string{"alice"}) {
		t.Errorf("accounts = %v, disabled %v", all, disabled)
	}
	must(t, "enable", m.SetLoginDisabled(ctx, "alice", ""))
	if !fake.SignsIn("alice", "Alice-password-2") {
		t.Error("an enabled mailbox doesn't sign in")
	}

	must(t, "add address", m.AddressAdd(ctx, "al@example.org", "alice"))
	account, err := m.Account(ctx, "alice")
	must(t, "account", err)
	want := mailadmin.MoxAccount{Name: "alice", Domain: "example.org", Addresses: []string{"al@example.org", "alice@example.org"}, RejectsMailbox: "Rejects", JunkThreshold: 0.95}
	if !reflect.DeepEqual(account, want) {
		t.Errorf("account = %+v, want %+v", account, want)
	}

	must(t, "add bob", m.AccountAdd(ctx, "bob", "bob@example.org"))
	must(t, "add alias", m.AliasAdd(ctx, "team", "example.org", mailadmin.MoxAlias{Addresses: []string{"alice@example.org"}}))
	must(t, "add member", m.AliasAddressesAdd(ctx, "team", "example.org", []string{"bob@example.org"}))
	must(t, "make public", m.AliasUpdate(ctx, "team", "example.org", true, false, false))
	localparts, aliases, err := m.DomainLocalparts(ctx, "example.org")
	must(t, "localparts", err)
	if localparts["al"] != "alice" || localparts["bob"] != "bob" {
		t.Errorf("localparts = %v", localparts)
	}
	if got := aliases["team"]; !got.PostPublic || !reflect.DeepEqual(got.Addresses, []string{"alice@example.org", "bob@example.org"}) {
		t.Errorf("alias = %+v", got)
	}
	must(t, "remove member", m.AliasAddressesRemove(ctx, "team", "example.org", []string{"alice@example.org"}))
	must(t, "remove alias", m.AliasRemove(ctx, "team", "example.org"))

	records, err := m.DomainRecords(ctx, "example.org")
	must(t, "records", err)
	if len(records) == 0 || !strings.Contains(strings.Join(records, "\n"), "MX") {
		t.Errorf("records = %q", records)
	}
	checks, err := m.CheckDomain(ctx, "example.org")
	must(t, "check", err)
	if len(checks) != 14 || checks[2].Area != "MX" || len(checks[2].Errors) == 0 || len(checks[2].Instructions) == 0 {
		t.Errorf("checks = %+v", checks)
	}
	if checks[0].Area != "DNSSEC" || checks[0].Errors != nil {
		t.Errorf("a clean area = %+v", checks[0])
	}

	must(t, "remove address", m.AddressRemove(ctx, "al@example.org"))
	must(t, "remove alice", m.AccountRemove(ctx, "alice"))
	must(t, "remove bob", m.AccountRemove(ctx, "bob"))
	if err := m.DomainRemove(ctx, "example.org"); !isRejectedErr(err) {
		t.Errorf("removing a domain whose postmaster remains: %v", err)
	}
	if err := m.AccountRemove(ctx, "postmaster-example-org"); !isRejectedErr(err) {
		t.Errorf("removing the reports account before its domain: %v", err)
	}
	must(t, "remove postmaster address", m.AddressRemove(ctx, "postmaster@example.org"))
	must(t, "remove domain", m.DomainRemove(ctx, "example.org"))
	must(t, "remove postmaster", m.AccountRemove(ctx, "postmaster-example-org"))
	if fake.Logins() != 1 {
		t.Errorf("logged in %d times, want once", fake.Logins())
	}
}

func TestMoxRefusals(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster", "postmaster"))
	must(t, "add alice", m.AccountAdd(ctx, "alice", "alice@example.org"))
	must(t, "add alias", m.AliasAdd(ctx, "team", "example.org", mailadmin.MoxAlias{Addresses: []string{"alice@example.org"}}))

	taken := func(err error) bool { return errors.Is(err, mailadmin.ErrAddressTaken) }
	missing := func(err error) bool { return errors.Is(err, mailadmin.ErrNotFound) }
	for _, tc := range []struct {
		name  string
		call  func() error
		check func(error) bool
	}{
		{"domain twice", func() error { return m.DomainAdd(ctx, "example.org", "other", "postmaster") }, taken},
		{"domain with an existing account", func() error { return m.DomainAdd(ctx, "example.net", "alice", "postmaster") }, taken},
		{"account twice", func() error { return m.AccountAdd(ctx, "alice", "alice2@example.org") }, taken},
		{"address of another", func() error { return m.AccountAdd(ctx, "alice2", "Alice@example.org") }, taken},
		{"address that is an alias", func() error { return m.AccountAdd(ctx, "team", "team@example.org") }, taken},
		{"extra address twice", func() error { return m.AddressAdd(ctx, "alice@example.org", "alice") }, taken},
		{"alias twice", func() error {
			return m.AliasAdd(ctx, "team", "example.org", mailadmin.MoxAlias{Addresses: []string{"alice@example.org"}})
		}, taken},
		{"alias over an address", func() error {
			return m.AliasAdd(ctx, "alice", "example.org", mailadmin.MoxAlias{Addresses: []string{"alice@example.org"}})
		}, taken},
		{"member twice", func() error { return m.AliasAddressesAdd(ctx, "team", "example.org", []string{"alice@example.org"}) }, taken},

		{"account in an unknown domain", func() error { return m.AccountAdd(ctx, "bob", "bob@example.com") }, missing},
		{"unknown domain", func() error { _, err := m.Domain(ctx, "example.com"); return err }, missing},
		{"unknown account", func() error { _, err := m.Account(ctx, "nobody"); return err }, missing},
		{"password of an unknown account", func() error { return m.SetPassword(ctx, "nobody", "Long-enough-1") }, missing},
		{"disabling an unknown account", func() error { return m.SetLoginDisabled(ctx, "nobody", "x") }, missing},
		{"removing an unknown account", func() error { return m.AccountRemove(ctx, "nobody") }, missing},
		{"removing an unknown address", func() error { return m.AddressRemove(ctx, "nobody@example.org") }, missing},
		{"removing an unknown domain", func() error { return m.DomainRemove(ctx, "example.com") }, missing},
		{"records of an unknown domain", func() error { _, err := m.DomainRecords(ctx, "example.com"); return err }, missing},
		{"checking an unknown domain", func() error { _, err := m.CheckDomain(ctx, "example.com"); return err }, missing},
		{"unknown alias", func() error { return m.AliasRemove(ctx, "nope", "example.org") }, missing},
		{"alias in an unknown domain", func() error { return m.AliasUpdate(ctx, "team", "example.com", true, false, false) }, missing},
		{"absent member", func() error { return m.AliasAddressesRemove(ctx, "team", "example.org", []string{"bob@example.org"}) }, missing},

		{"short password", func() error { return m.SetPassword(ctx, "alice", "short") }, isRejectedErr},
		{"long password", func() error { return m.SetPassword(ctx, "alice", strings.Repeat("a", 73)) }, isRejectedErr},
		{"alias without members", func() error { return m.AliasAdd(ctx, "empty", "example.org", mailadmin.MoxAlias{}) }, isRejectedErr},
		{"alias with an unknown member", func() error {
			return m.AliasAdd(ctx, "t2", "example.org", mailadmin.MoxAlias{Addresses: []string{"carol@example.net"}})
		}, isRejectedErr},
		{"last member", func() error { return m.AliasAddressesRemove(ctx, "team", "example.org", []string{"alice@example.org"}) }, isRejectedErr},
		{"address that is an alias's last member", func() error { return m.AddressRemove(ctx, "alice@example.org") }, isRejectedErr},
		{"account in an alias", func() error { return m.AccountRemove(ctx, "alice") }, isRejectedErr},
		{"domain with mailboxes", func() error { return m.DomainRemove(ctx, "example.org") }, isRejectedErr},
		{"not a domain", func() error { return m.DomainAdd(ctx, "not a domain", "x", "postmaster") }, isRejectedErr},
		{"not an address", func() error { return m.AccountAdd(ctx, "bob", "bob") }, isRejectedErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); !tc.check(err) {
				t.Errorf("got %v (%T)", err, err)
			}
		})
	}
}

func TestMoxLogsInAgainWhenTheSessionEnds(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	if _, err := m.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	fake.Expire()
	must(t, "after expiry", m.DomainAdd(ctx, "example.org", "postmaster", "postmaster"))
	if fake.Logins() != 2 {
		t.Errorf("logged in %d times, want twice", fake.Logins())
	}
	// The call that met the ended session ran once, after the new login.
	if fake.Calls("DomainAdd") != 2 {
		t.Errorf("DomainAdd sent %d times, want twice (refused, then run)", fake.Calls("DomainAdd"))
	}
	if domains, err := m.Domains(ctx); err != nil || len(domains) != 1 {
		t.Errorf("domains = %v, %v", domains, err)
	}
}

func TestMoxLogsInOnceForConcurrentCalls(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	run := func() {
		var wg sync.WaitGroup
		errs := make(chan error, 20)
		for range 20 {
			wg.Go(func() {
				if _, err := m.Domains(ctx); err != nil {
					errs <- err
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	}
	run()
	fake.Expire()
	run()
	if fake.Logins() != 2 {
		t.Errorf("logged in %d times, want once per session", fake.Logins())
	}
}

func TestMoxWrongAdministratorPassword(t *testing.T) {
	fake := moxtest.New(t)
	const wrong = "wrong-admin-password-9"
	m := newMox(t, fake.URL, wrong)
	_, err := m.Domains(context.Background())
	if !errors.Is(err, mailadmin.ErrForbidden) {
		t.Fatalf("wrong password: %v", err)
	}
	if strings.Contains(err.Error(), wrong) {
		t.Errorf("the error shows the password: %v", err)
	}
}

func TestMoxUnavailable(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	fake.SetDown(true)
	if _, err := m.Domains(ctx); !isUnavailableErr(err) {
		t.Errorf("server down: %v", err)
	}
	fake.SetDown(false)
	if _, err := m.Domains(ctx); err != nil {
		t.Errorf("server back: %v", err)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, err := newMox(t, closed.URL+"/admin/", moxtest.Password).Domains(ctx); !isUnavailableErr(err) {
		t.Errorf("nothing listening: %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Domains(cancelled); !isUnavailableErr(err) {
		t.Errorf("cancelled: %v", err)
	}
}

// scripted answers LoginPrep and Login as mox does, then every other call
// with answer.
func scripted(t *testing.T, answer func(function string, params []json.RawMessage) string) (url string, calls func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		function := strings.TrimPrefix(r.URL.Path, "/admin/api/")
		mu.Lock()
		seen = append(seen, function)
		mu.Unlock()
		var body struct {
			Params []json.RawMessage `json:"params"`
		}
		data, err := io.ReadAll(r.Body)
		if err == nil {
			err = json.Unmarshal(data, &body)
		}
		if err != nil {
			t.Errorf("request: %v", err)
		}
		var out string
		switch function {
		case "LoginPrep":
			http.SetCookie(w, &http.Cookie{Name: "webadminlogin", Value: "t", Path: "/admin/"})
			out = `{"result":"t"}`
		case "Login":
			http.SetCookie(w, &http.Cookie{Name: "webadminsession", Value: "s", Path: "/admin/"})
			out = `{"result":"csrf"}`
		default:
			if r.Header.Get("x-mox-csrf") != "csrf" {
				t.Errorf("%s without the session's CSRF token", function)
			}
			if c, err := r.Cookie("webadminsession"); err != nil || c.Value != "s" {
				t.Errorf("%s without the session cookie", function)
			}
			out = answer(function, body.Params)
		}
		if _, err := io.WriteString(w, out); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/admin/", func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// A server that keeps refusing the session gets one more login and no more.
func TestMoxRetriesOnce(t *testing.T) {
	url, calls := scripted(t, func(string, []json.RawMessage) string {
		return `{"error":{"code":"user:noAuth","message":"no session for \"admin\" web interface"}}`
	})
	_, err := newMox(t, url, moxtest.Password).Domains(context.Background())
	if !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("err = %v", err)
	}
	want := []string{"LoginPrep", "Login", "Domains", "LoginPrep", "Login", "Domains"}
	if got := calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

// Whatever the server says back, the administrator password and a new
// mailbox password stay out of the error.
func TestMoxPasswordsNeverInErrors(t *testing.T) {
	const admin, mailbox = "admin-secret-password-7", "Mailbox-secret-password-8"
	for _, code := range []string{"user:error", "server:error", "sherpa:badParams", "user:notFound"} {
		t.Run(code, func(t *testing.T) {
			url, _ := scripted(t, func(function string, params []json.RawMessage) string {
				echo, err := json.Marshal(fmt.Sprintf("%s failed for %s with %s", function, params, admin))
				if err != nil {
					t.Fatal(err)
				}
				return fmt.Sprintf(`{"error":{"code":%q,"message":%s}}`, code, echo)
			})
			err := newMox(t, url, admin).SetPassword(context.Background(), "alice", mailbox)
			if err == nil {
				t.Fatal("no error")
			}
			if msg := fmt.Sprintf("%v %+v %#v", err, err, err); strings.Contains(msg, admin) || strings.Contains(msg, mailbox) {
				t.Errorf("the error shows a password: %s", msg)
			}
		})
	}

	// The login's own refusals, too.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		echo, err := json.Marshal("refused " + string(data))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(w, `{"error":{"code":"user:error","message":%s}}`, echo); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	_, err := newMox(t, srv.URL+"/admin/", admin).Domains(context.Background())
	if err == nil || strings.Contains(fmt.Sprintf("%v %+v", err, err), admin) {
		t.Errorf("login refusal: %v", err)
	}
}

func TestMoxDoesNotFollowRedirects(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	t.Cleanup(elsewhere.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	if _, err := newMox(t, srv.URL+"/admin/", moxtest.Password).Domains(context.Background()); !isUnavailableErr(err) {
		t.Errorf("redirect: %v", err)
	}
}
