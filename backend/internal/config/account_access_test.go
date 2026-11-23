package config

import (
	"strings"
	"testing"
)

const mailServers = `
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
`

const manage = `    manage: {type: stalwart, url: "https://mail.example.com/jmap/"}`

func TestAccountAccessConfig(t *testing.T) {
	systemMail := `
systemMail:
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
`
	for _, tc := range []struct {
		name, yaml, wantErr string
	}{
		{name: "nothing configured", yaml: ""},
		{name: "change password alone", yaml: "servers:" + mailServers + manage},
		{name: "everything", yaml: `webmail: "https://mail.example.com"` + systemMail + "servers:" + mailServers +
			`    webmail: "https://mail.example.org"` + "\n" + `    signIn: own` + "\n" +
			`    manage: {type: stalwart, url: "https://mail.example.com/jmap/", invitations: true}`},
		{name: "address with a path", yaml: `webmail: "https://example.com/mail"`, wantErr: "webmail"},
		{name: "address without a scheme", yaml: `webmail: "mail.example.com"`, wantErr: "webmail"},
		{name: "system mail without an address", yaml: systemMail, wantErr: "needs webmail"},
		{name: "system mail with a bad sender", yaml: `webmail: "https://mail.example.com"` + strings.Replace(systemMail, "Mail <no-reply@example.com>", "nobody", 1), wantErr: "systemMail.from"},
		{name: "system mail without signing in", yaml: `webmail: "https://mail.example.com"` + strings.Replace(systemMail, `username: "no-reply@example.com"`, "", 1)},
		{name: "system mail by token", yaml: `webmail: "https://mail.example.com"` + strings.Replace(systemMail, `tls: "tls"`, `tls: "tls"`+"\n  auth: token", 1)},
		{name: "system mail token without a username", yaml: `webmail: "https://mail.example.com"` + strings.Replace(strings.Replace(systemMail, `tls: "tls"`, `tls: "tls"`+"\n  auth: token", 1), `username: "no-reply@example.com"`, "", 1), wantErr: "systemMail.username"},
		{name: "system mail with another auth", yaml: `webmail: "https://mail.example.com"` + strings.Replace(systemMail, `tls: "tls"`, `tls: "tls"`+"\n  auth: magic", 1), wantErr: "systemMail.auth"},
		{name: "system mail with no host", yaml: `webmail: "https://mail.example.com"` + strings.Replace(systemMail, `host: "mail.example.com"`, "", 1), wantErr: "systemMail.host"},
		{name: "invitations without system mail", yaml: "servers:" + mailServers + `    manage: {type: stalwart, url: "https://mail.example.com/jmap/", invitations: true}`, wantErr: "needs systemMail"},
		{name: "adapter of an unknown kind", yaml: "servers:" + mailServers + `    manage: {type: mox, url: "https://mail.example.com/jmap/"}`, wantErr: "manage.type"},
		{name: "adapter with no address", yaml: "servers:" + mailServers + `    manage: {type: stalwart}`, wantErr: "manage.url"},
		{name: "adapter address holding a password", yaml: "servers:" + mailServers + `    manage: {type: stalwart, url: "https://a:b@mail.example.com/jmap/"}`, wantErr: "manage.url"},
		{name: "own sign-in without its own address", yaml: "servers:" + mailServers + `    signIn: own`, wantErr: "signIn"},
		{name: "sign-in neither own nor any", yaml: "servers:" + mailServers + `    webmail: "https://mail.example.org"` + "\n" + `    signIn: here`, wantErr: "signIn"},
		{name: "adapter on default is not a key", yaml: `
default:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  manage: {type: stalwart, url: "https://mail.example.com/jmap/"}
`, wantErr: "manage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Parse: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Parse: got %v, want an error naming %q", err, tc.wantErr)
			}
		})
	}
}

func TestWebmailPerDomain(t *testing.T) {
	cfg, err := Parse([]byte(`webmail: "https://mail.example.net/"
servers:
  - domains: ["example.org"]
    imap: {host: "mail.example.org", port: 993, tls: "tls"}
    smtp: {host: "mail.example.org", port: 465, tls: "tls"}
    webmail: "https://Mail.Example.org"
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    webmail: "https://mail.example.com"
    signIn: any
  - domains: ["example.edu"]
    imap: {host: "mail.example.edu", port: 993, tls: "tls"}
    smtp: {host: "mail.example.edu", port: 465, tls: "tls"}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		domain, webmail, signInAt string
	}{
		{"example.org", "https://mail.example.org", "https://mail.example.org"},
		{"example.com", "https://mail.example.com", "https://mail.example.com"},
		{"example.edu", "https://mail.example.net", ""},
		{"example.info", "https://mail.example.net", ""},
	} {
		if got := cfg.WebmailFor(tc.domain); got != tc.webmail {
			t.Errorf("WebmailFor(%s) = %q, want %q", tc.domain, got, tc.webmail)
		}
		if got := cfg.SignInAt(tc.domain); got != tc.signInAt {
			t.Errorf("SignInAt(%s) = %q, want %q", tc.domain, got, tc.signInAt)
		}
	}
}

func TestManageIsFoundByDomain(t *testing.T) {
	cfg, err := Parse([]byte("servers:" + mailServers + manage))
	if err != nil {
		t.Fatal(err)
	}
	server, ok := cfg.ServerFor("example.com")
	if !ok || server.Manage == nil || server.Manage.Type != AdapterStalwart || server.Manage.URL != "https://mail.example.com/jmap/" {
		t.Fatalf("ServerFor: got %+v, %v", server, ok)
	}
}

func TestUnencryptedManageWarns(t *testing.T) {
	cfg, err := Parse([]byte("servers:" + mailServers + `    manage: {type: stalwart, url: "http://mail:8080/jmap/"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.Warnings(), "\n"); !strings.Contains(got, "not https") {
		t.Fatalf("Warnings: %q", got)
	}
}
