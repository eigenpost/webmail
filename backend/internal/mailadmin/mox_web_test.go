package mailadmin_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
)

// webmailConf is a web server as the install leaves it: a handler of the
// operator's own, and the webmail's.
const webmailConf = `{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[
	{"LogName":"own","Domain":"www.example.com","PathRegexp":"^/","DontRedirectPlainHTTP":false,"Compress":true,
	 "WebStatic":{"StripPrefix":"","Root":"/www","ListFiles":false,"ContinueNotFound":false,"ResponseHeaders":null},
	 "WebRedirect":null,"WebForward":null,"WebInternal":null,"Name":"own","DNSDomain":{"ASCII":"www.example.com","Unicode":""}},
	{"LogName":"imapio","Domain":"mail.example.com","PathRegexp":"^/","DontRedirectPlainHTTP":false,"Compress":false,
	 "WebStatic":null,"WebRedirect":null,
	 "WebForward":{"StripPath":false,"URL":"http://127.0.0.1:8090/","ResponseHeaders":{"Strict-Transport-Security":"max-age=31536000"}},
	 "WebInternal":null,"Name":"imapio","DNSDomain":{"ASCII":"mail.example.com","Unicode":""}}]}`

type handlerView struct {
	LogName    string
	Domain     string
	PathRegexp string
	WebForward *struct {
		URL             string
		ResponseHeaders map[string]string
	}
}

func handlers(t *testing.T, conf json.RawMessage) []handlerView {
	t.Helper()
	var c struct{ WebHandlers []handlerView }
	if err := json.Unmarshal(conf, &c); err != nil {
		t.Fatal(err)
	}
	return c.WebHandlers
}

func logNames(hs []handlerView) []string {
	out := []string{}
	for _, h := range hs {
		out = append(out, h.LogName)
	}
	return out
}

func TestMoxAdminHosts(t *testing.T) {
	fake := moxtest.New(t)
	fake.SetWebserver(webmailConf)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()

	if err := m.SetAdminHosts(ctx, []string{"admin.example.com", "manage.example.org"}); err != nil {
		t.Fatal(err)
	}
	hs := handlers(t, fake.Webserver())
	if got, want := logNames(hs), []string{"imapio-admin-admin.example.com", "imapio-admin-manage.example.org", "own", "imapio"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("handlers = %v, want %v", got, want)
	}
	// Each new one forwards as the webmail's does, for every path.
	for _, h := range hs[:2] {
		if h.PathRegexp != "^/" || h.WebForward == nil || h.WebForward.URL != "http://127.0.0.1:8090/" || h.WebForward.ResponseHeaders["Strict-Transport-Security"] == "" {
			t.Errorf("handler %s = %+v", h.LogName, h)
		}
	}
	if got, err := m.AdminHosts(ctx); err != nil || !reflect.DeepEqual(got, []string{"admin.example.com", "manage.example.org"}) {
		t.Errorf("AdminHosts = %v, %v", got, err)
	}

	// The same hosts again save nothing.
	saves := fake.Calls("WebserverConfigSave")
	if err := m.SetAdminHosts(ctx, []string{"manage.example.org", "admin.example.com"}); err != nil {
		t.Fatal(err)
	}
	if fake.Calls("WebserverConfigSave") != saves {
		t.Error("an unchanged list was saved")
	}

	// A host no longer listed goes; the others stay as they were.
	if err := m.SetAdminHosts(ctx, []string{"manage.example.org"}); err != nil {
		t.Fatal(err)
	}
	if got, want := logNames(handlers(t, fake.Webserver())), []string{"imapio-admin-manage.example.org", "own", "imapio"}; !reflect.DeepEqual(got, want) {
		t.Errorf("handlers = %v, want %v", got, want)
	}
	if err := m.SetAdminHosts(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := logNames(handlers(t, fake.Webserver())), []string{"own", "imapio"}; !reflect.DeepEqual(got, want) {
		t.Errorf("handlers = %v, want %v", got, want)
	}
}

// Without the webmail's handler there's nothing to copy, and nothing is saved.
func TestMoxAdminHostsWithoutWebmail(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	var rejected *mailadmin.ErrRejected
	if err := m.SetAdminHosts(context.Background(), []string{"admin.example.com"}); !errors.As(err, &rejected) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if fake.Calls("WebserverConfigSave") != 0 {
		t.Error("saved without a handler to copy")
	}
}

// An IP address among the hosts gets no handler; the names beside it do.
func TestMoxAdminHostsSkipsAddresses(t *testing.T) {
	fake := moxtest.New(t)
	fake.SetWebserver(webmailConf)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	if err := m.SetAdminHosts(ctx, []string{"192.0.2.10", "admin.example.com", "2001:db8::5"}); err != nil {
		t.Fatal(err)
	}
	if got, want := logNames(handlers(t, fake.Webserver())), []string{"imapio-admin-admin.example.com", "own", "imapio"}; !reflect.DeepEqual(got, want) {
		t.Errorf("handlers = %v, want %v", got, want)
	}
	// Addresses alone change nothing, so nothing is saved.
	saves := fake.Calls("WebserverConfigSave")
	if err := m.SetAdminHosts(ctx, []string{"admin.example.com", "192.0.2.11"}); err != nil {
		t.Fatal(err)
	}
	if fake.Calls("WebserverConfigSave") != saves {
		t.Error("a list differing only in addresses was saved")
	}
}

// Addresses alone need no webmail handler to copy.
func TestMoxAdminHostsAddressesWithoutWebmail(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	if err := m.SetAdminHosts(context.Background(), []string{"192.0.2.10"}); err != nil {
		t.Fatalf("err = %v", err)
	}
}

// withRedirect is webmailConf with a whole-domain redirect, as mox reads it
// back: in WebDNSDomainRedirects only.
var withRedirect = strings.Replace(webmailConf, `"WebDNSDomainRedirects":[]`,
	`"WebDNSDomainRedirects":[[{"ASCII":"old.example.com","Unicode":""},{"ASCII":"www.example.com","Unicode":""}]]`, 1)

type redirectView struct{ ASCII, Unicode string }

func redirects(t *testing.T, conf json.RawMessage) [][2]redirectView {
	t.Helper()
	var c struct{ WebDNSDomainRedirects [][2]redirectView }
	if err := json.Unmarshal(conf, &c); err != nil {
		t.Fatal(err)
	}
	return c.WebDNSDomainRedirects
}

// mox gives the redirects back in one form and takes them in another; saving
// admin hosts keeps every one.
func TestMoxAdminHostsKeepsRedirects(t *testing.T) {
	fake := moxtest.New(t)
	fake.SetWebserver(withRedirect)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	want := [][2]redirectView{{{ASCII: "old.example.com"}, {ASCII: "www.example.com"}}}
	if err := m.SetAdminHosts(ctx, []string{"admin.example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := redirects(t, fake.Webserver()); !reflect.DeepEqual(got, want) {
		t.Errorf("redirects after adding = %v, want %v", got, want)
	}
	if err := m.SetAdminHosts(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := redirects(t, fake.Webserver()); !reflect.DeepEqual(got, want) {
		t.Errorf("redirects after removing = %v, want %v", got, want)
	}
}

// A host mox already serves as another site isn't taken over, whatever its
// case; the webmail's own host is Imapio's, so it may be an admin host too.
func TestMoxAdminHostsInUse(t *testing.T) {
	site := strings.Replace(withRedirect, `"WebHandlers":[`,
		`"WebHandlers":[{"LogName":"site-blog.example.org","Domain":"Blog.example.org","PathRegexp":"^/","DontRedirectPlainHTTP":false,"Compress":false,
		 "WebStatic":{"StripPrefix":"","Root":"/sites/blog","ListFiles":false,"ContinueNotFound":false,"ResponseHeaders":null},
		 "WebRedirect":null,"WebForward":null,"WebInternal":null,"Name":"","DNSDomain":{"ASCII":"blog.example.org","Unicode":""}},`, 1)
	for _, tc := range []struct {
		name  string
		hosts []string
		used  string
	}{
		{"handler", []string{"admin.example.com", "blog.example.org"}, "blog.example.org"},
		{"operator's handler", []string{"www.example.com"}, "www.example.com"},
		{"redirect", []string{"old.example.com"}, "old.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := moxtest.New(t)
			fake.SetWebserver(site)
			m := newMox(t, fake.URL, moxtest.Password)
			var inUse *mailadmin.ErrHostInUse
			if err := m.SetAdminHosts(context.Background(), tc.hosts); !errors.As(err, &inUse) || inUse.Host != tc.used {
				t.Fatalf("err = %v, want %s in use", err, tc.used)
			}
			if fake.Calls("WebserverConfigSave") != 0 {
				t.Error("saved a host in use")
			}
		})
	}

	fake := moxtest.New(t)
	fake.SetWebserver(site)
	m := newMox(t, fake.URL, moxtest.Password)
	if err := m.SetAdminHosts(context.Background(), []string{"mail.example.com", "www.example.net"}); err != nil {
		t.Fatalf("the webmail's host and a free one: %v", err)
	}
}
