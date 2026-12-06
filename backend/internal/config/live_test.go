package config

import (
	"errors"
	"reflect"
	"testing"
)

const liveFile = `
signin:
  allow: ["example.com"]
addAccount:
  block: ["biz.example"]
assistants:
  enabled: true
  callsPerMinute: 10
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    username: localpart
    webmail: "https://mail.example.com"
default:
  imap: {host: "mail.example.net", port: 993, tls: "tls"}
  smtp: {host: "mail.example.net", port: 587, tls: "starttls"}
webmail: "https://webmail.example.com"
admin:
  hosts: ["admin.example.com"]
`

func liveConfig(t *testing.T) *Config {
	t.Helper()
	c, err := Parse([]byte(liveFile))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func list(t *testing.T, key string, allow, block []string) *AccessList {
	t.Helper()
	l, err := NewAccessList(key, allow, block)
	if err != nil {
		t.Fatal(err)
	}
	return &l
}

func endpoint(t *testing.T, host string, port int, tls string) Endpoint {
	t.Helper()
	e, err := NewEndpoint(host, port, tls)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Each setting the admin app sets is read at once by every reader of the
// configuration, and Apply with none puts the file's back.
func TestOverridesApplyAtOnce(t *testing.T) {
	c := liveConfig(t)
	if c.SignInAllowed("alice@example.org") || !c.AddAccountAllowed("alice@example.org") || c.AddAccountAllowed("dave@biz.example") {
		t.Fatal("the file's lists don't hold")
	}
	webmail := "https://mail.example.org"
	hosts := []string{"manage.example.org"}
	mailbox, err := NewSystemMail("Mail <no-reply@example.org>", endpoint(t, "smtp.example.org", 465, "tls"), "no-reply@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(Overrides{
		SignIn:     list(t, KeySignIn, []string{"example.org"}, []string{"bob@example.org"}),
		AddAccount: list(t, KeyAddAccount, nil, []string{"*"}),
		Assistants: &AssistantAccess{Enabled: false},
		Webmail:    &webmail,
		SystemMail: &mailbox,
		AdminHosts: &hosts,
	}); err != nil {
		t.Fatal(err)
	}
	switch {
	case !c.SignInAllowed("alice@example.org"), c.SignInAllowed("alice@example.com"), c.SignInAllowed("bob@example.org"):
		t.Error("signIn isn't the admin app's")
	case !c.SignInRestricted(), !c.SignInBlocked("bob@example.org"), !c.SignInDomainAllowed("example.org"):
		t.Error("signIn's readers aren't the admin app's")
	case c.AddAccountAllowed("alice@example.org"):
		t.Error("addAccount isn't the admin app's")
	case c.AssistantsAllowed("alice@example.org"), c.Assistants().Enabled:
		t.Error("assistants are still on")
	case c.Assistants().CallsPerMinute != 10:
		t.Error("the file's rate went with the switch")
	case c.Webmail() != webmail, c.WebmailFor("example.org") != webmail:
		t.Errorf("webmail = %q", c.Webmail())
	case !c.IsAdminHost("Manage.Example.org:443"), c.IsAdminHost("admin.example.com"):
		t.Error("admin hosts aren't the admin app's")
	case !c.TrustedHost("smtp.example.org"):
		t.Error("the system mailbox's host isn't trusted")
	}
	if got, ok := c.WebmailAtHost("mail.example.org"); !ok || got != webmail {
		t.Errorf("WebmailAtHost = %q, %v", got, ok)
	}
	if m, ok := c.SystemMailbox(); !ok || m.From != "Mail <no-reply@example.org>" {
		t.Errorf("SystemMailbox = %+v, %v", m, ok)
	}
	// The file's values stay readable as the file's.
	if c.FileWebmail() != "https://webmail.example.com" || !reflect.DeepEqual(c.FileAdminHosts(), []string{"admin.example.com"}) || !c.FileSignIn().Allowed("alice@example.com") {
		t.Error("the file's values changed")
	}

	if err := c.Apply(Overrides{}); err != nil {
		t.Fatal(err)
	}
	if !c.SignInAllowed("alice@example.com") || c.Webmail() != "https://webmail.example.com" || !c.IsAdminHost("admin.example.com") || !c.Assistants().Enabled {
		t.Error("the file's values don't serve again")
	}
	if _, ok := c.SystemMailbox(); ok {
		t.Error("system mail stayed on")
	}
}

// The admin app's server for a domain wins; the file's entry still says how
// its people sign in, and other domains keep theirs.
func TestOverridesMailServers(t *testing.T) {
	c := liveConfig(t)
	stalwart := Server{IMAP: endpoint(t, "imap.example.org", 993, "tls"), SMTP: endpoint(t, "smtp.example.org", 465, "tls"), Username: UsernameEmail}
	other := Server{IMAP: endpoint(t, "imap.example.net", 143, "starttls"), SMTP: endpoint(t, "smtp.example.net", 587, "starttls"), Username: UsernameEmail, IsDefault: true}
	if err := c.Apply(Overrides{MailServers: &MailServers{
		Default: &other,
		Domains: []DomainServer{{Domain: "example.com", Server: stalwart}, {Domain: "*.example.org", Server: stalwart}},
	}}); err != nil {
		t.Fatal(err)
	}
	s, ok := c.ServerFor("Example.COM")
	if !ok || s.IMAP.Host != "imap.example.org" || s.IsDefault || s.Username != UsernameLocalPart || s.Webmail != "https://mail.example.com" {
		t.Errorf("example.com = %+v", s)
	}
	if s, ok := c.ServerFor("sub.example.org"); !ok || s.IMAP.Host != "imap.example.org" || s.IsDefault {
		t.Errorf("sub.example.org = %+v", s)
	}
	if s, ok := c.ServerFor("example.net"); !ok || s.IMAP.Host != "imap.example.net" || !s.IsDefault {
		t.Errorf("the default = %+v", s)
	}
	for _, h := range []string{"imap.example.org", "smtp.example.net", "mail.example.com"} {
		if !c.TrustedHost(h) {
			t.Errorf("%s isn't trusted", h)
		}
	}

	// Without a default of its own, the file's still serves the rest.
	if err := c.Apply(Overrides{MailServers: &MailServers{Domains: []DomainServer{{Domain: "example.org", Server: stalwart}}}}); err != nil {
		t.Fatal(err)
	}
	if s, ok := c.ServerFor("example.net"); !ok || s.IMAP.Host != "mail.example.net" {
		t.Errorf("the file's default = %+v", s)
	}
	if s, ok := c.ServerFor("example.com"); !ok || s.IMAP.Host != "mail.example.com" {
		t.Errorf("the file's entry = %+v", s)
	}
}

// A host named with and without the PROXY header is refused, as in the file.
func TestOverridesProxyConflict(t *testing.T) {
	c, err := Parse([]byte(`
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    proxyProtocol: true
`))
	if err != nil {
		t.Fatal(err)
	}
	clash := Server{IMAP: endpoint(t, "mail.example.com", 993, "tls"), SMTP: endpoint(t, "smtp.example.org", 465, "tls")}
	var se *SettingError
	if err := c.Apply(Overrides{MailServers: &MailServers{Default: &clash}}); !errors.As(err, &se) || se.Key != KeyMailServers {
		t.Fatalf("err = %v", err)
	}
	if s, ok := c.ServerFor("example.org"); ok {
		t.Errorf("the refused server serves: %+v", s)
	}
}

// System mail needs the webmail address for its links.
func TestOverridesSystemMailNeedsWebmail(t *testing.T) {
	c, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	mailbox, err := NewSystemMail("no-reply@example.org", endpoint(t, "smtp.example.org", 465, "tls"), "")
	if err != nil {
		t.Fatal(err)
	}
	var se *SettingError
	if err := c.Apply(Overrides{SystemMail: &mailbox}); !errors.As(err, &se) || se.Key != KeySystemMail {
		t.Fatalf("err = %v", err)
	}
	webmail := "https://mail.example.org"
	if err := c.Apply(Overrides{SystemMail: &mailbox, Webmail: &webmail}); err != nil {
		t.Fatal(err)
	}
}

func TestFileSets(t *testing.T) {
	c := liveConfig(t)
	want := map[string]bool{
		KeySignIn: true, KeyAddAccount: true, KeyAssistants: true, KeyMailServers: true,
		KeyWebmail: true, KeySystemMail: false, KeyAdminHosts: true,
	}
	for key, set := range want {
		if c.FileSets(key) != set {
			t.Errorf("FileSets(%s) = %v", key, !set)
		}
	}
	empty, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	for key := range want {
		if empty.FileSets(key) {
			t.Errorf("an empty file sets %s", key)
		}
	}
}

func TestSettingChecks(t *testing.T) {
	var se *SettingError
	if _, err := NewAccessList(KeySignIn, []string{"example.com", "a@b@c"}, nil); !errors.As(err, &se) || se.Field != "allow[1]" {
		t.Errorf("a bad pattern: %v", err)
	}
	for _, c := range []struct {
		host  string
		port  int
		tls   string
		field string
	}{{"", 993, "tls", "host"}, {"mail example.com", 993, "tls", "host"}, {"mail.example.com", 0, "tls", "port"}, {"mail.example.com", 993, "ssl", "tls"}} {
		if _, err := NewEndpoint(c.host, c.port, c.tls); !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for address, ok := range map[string]bool{
		"https://mail.example.com": true, "https://mail.example.com/": true, "http://localhost:8080": true, "http://admin.localhost": true,
		"http://mail.example.com": false, "mail.example.com": false, "https://mail.example.com/webmail": false, "ftp://mail.example.com": false,
	} {
		if _, err := NewWebmailAddress(address); (err == nil) != ok {
			t.Errorf("NewWebmailAddress(%q) = %v", address, err)
		}
	}
	if hosts, err := NewAdminHosts([]string{"Admin.Example.com.", "admin.example.com", "manage.example.org"}); err != nil || !reflect.DeepEqual(hosts, []string{"admin.example.com", "manage.example.org"}) {
		t.Errorf("NewAdminHosts = %v, %v", hosts, err)
	}
	if hosts, err := NewAdminHosts([]string{"192.0.2.10", "[2001:db8::5]", "2001:DB8::5"}); err != nil || !reflect.DeepEqual(hosts, []string{"192.0.2.10", "2001:db8::5"}) {
		t.Errorf("NewAdminHosts with addresses = %v, %v", hosts, err)
	}
	if _, err := NewAdminHosts([]string{"admin.example.com", "https://x"}); !errors.As(err, &se) || se.Field != "hosts[1]" {
		t.Errorf("a bad host: %v", err)
	}
	if _, err := NewMailDomain("alice@example.com"); err == nil {
		t.Error("an address is a domain")
	}
}
