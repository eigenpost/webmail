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
	invitationSender := `  invitations:
    from: "Invitations <invites@example.com>"
    username: "invites@example.com"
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
		{name: "invitation sender", yaml: `webmail: "https://mail.example.com"` + systemMail + invitationSender},
		{name: "invitation sender without signing in", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {from: "invites@example.com"}`},
		{name: "invitation sender by token", yaml: `webmail: "https://mail.example.com"` + systemMail + invitationSender + "    auth: token\n"},
		{name: "invitation sender without an address", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {username: "invites@example.com"}`, wantErr: "systemMail.invitations.from"},
		{name: "invitation sender with a bad address", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {from: "nobody"}`, wantErr: "systemMail.invitations.from"},
		{name: "invitation sender token without a username", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {from: "invites@example.com", auth: token}`, wantErr: "systemMail.invitations.username"},
		{name: "invitation sender with another auth", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {from: "invites@example.com", auth: magic}`, wantErr: "systemMail.invitations.auth"},
		// The same server as systemMail: it has no host of its own.
		{name: "invitation sender with its own server", yaml: `webmail: "https://mail.example.com"` + systemMail + `  invitations: {from: "invites@example.com", host: "smtp.example.org"}`, wantErr: "host"},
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

// The invitation sender goes out through systemMail's server with its own
// address and login; without one, invitations have no sender of their own.
func TestInvitationSender(t *testing.T) {
	cfg, err := Parse([]byte(`webmail: "https://mail.example.com"
systemMail:
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
  invitations:
    from: "Invitations <invites@example.com>"
    username: "invites@example.com"
    auth: token
`))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := cfg.SystemMailbox()
	if !ok {
		t.Fatal("no system mail")
	}
	sender, ok := m.InvitationSender()
	want := SystemMail{From: "Invitations <invites@example.com>", Server: m.Server, Username: "invites@example.com", Token: true}
	if !ok || sender != want {
		t.Errorf("invitation sender = %+v, %v; want %+v", sender, ok, want)
	}
	if m.From != "Mail <no-reply@example.com>" || m.Username != "no-reply@example.com" || m.Token {
		t.Errorf("system mail = %+v", m)
	}

	cfg, err = Parse([]byte(invitationsSetUp))
	if err != nil {
		t.Fatal(err)
	}
	m, _ = cfg.SystemMailbox()
	if _, ok := m.InvitationSender(); ok {
		t.Error("an invitation sender without one set")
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

// entry is one servers entry for domains, with extra lines indented under it.
func entry(domains string, extra ...string) string {
	host := "mail." + strings.Trim(strings.Split(domains, ",")[0], `" *.`)
	s := "\n  - domains: [" + domains + "]\n" +
		"    imap: {host: " + host + ", port: 993, tls: tls}\n" +
		"    smtp: {host: " + host + ", port: 465, tls: tls}\n"
	for _, e := range extra {
		s += "    " + e + "\n"
	}
	return s
}

// Every entry with its own webmail address signs in only there, whatever its
// signIn says; "any" still loads, so a configuration that started before keeps
// starting, and says it is ignored.
func TestEveryWebmailIsOwn(t *testing.T) {
	cfg := mustParse(t, "servers:"+
		entry(`"example.org"`, `webmail: "https://mail.example.org"`)+
		entry(`"example.com"`, `webmail: "https://mail.example.com"`, "signIn: own")+
		entry(`"example.net"`, `webmail: "https://mail.example.net"`, "signIn: any")+
		entry(`"example.edu"`)+
		entry(`"example.info"`, "signIn: any"))
	for _, tc := range []struct{ domain, want string }{
		{"example.org", "https://mail.example.org"},
		{"example.com", "https://mail.example.com"},
		{"example.net", "https://mail.example.net"},
		{"example.edu", ""},
		{"example.info", ""},
	} {
		if got := cfg.SignInAt(tc.domain); got != tc.want {
			t.Errorf("SignInAt(%s) = %q, want %q", tc.domain, got, tc.want)
		}
	}
	var retired []string
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "signIn") {
			retired = append(retired, w)
		}
	}
	want := []string{
		"servers[2].signIn: any is ignored; administrators sign in at any address",
		"servers[4].signIn: any is ignored; administrators sign in at any address",
	}
	if strings.Join(retired, "\n") != strings.Join(want, "\n") {
		t.Errorf("signIn warnings = %q, want %q", retired, want)
	}

	if _, err := Parse([]byte("servers:" + entry(`"example.org"`, "signIn: own"))); err == nil || !strings.Contains(err.Error(), "signIn") {
		t.Errorf("own without webmail: %v, want an error naming signIn", err)
	}
}

const invitationsSetUp = `webmail: "https://mail.example.net"
systemMail:
  from: "Mail <no-reply@example.net>"
  host: "mail.example.net"
  port: 465
  tls: "tls"
  username: "no-reply@example.net"
`

const invites = `manage: {type: stalwart, url: "https://mail.example.com/jmap/", invitations: true}`

func TestInvitationDomains(t *testing.T) {
	manageOnly := strings.TrimSpace(manage)
	for _, tc := range []struct {
		name, yaml string
		want       []string
	}{
		{name: "nothing configured", yaml: "", want: []string{}},
		{name: "no entry takes invitations", yaml: "servers:" + entry(`"example.org"`, manageOnly), want: []string{}},
		{
			name: "sorted, literal domains of entries that take invitations",
			yaml: invitationsSetUp + "servers:" +
				entry(`"example.org", "*.example.org", "example.com"`, invites) +
				entry(`"example.edu"`, manageOnly) +
				entry(`"example.biz"`) +
				entry(`"example.info"`, invites),
			want: []string{"example.com", "example.info", "example.org"},
		},
		{
			// The domain is served by the first entry that names it, so that
			// entry decides whether it takes invitations.
			name: "an earlier entry claiming the domain decides",
			yaml: invitationsSetUp + "servers:" +
				entry(`"example.com", "*.example.org"`, manageOnly) +
				entry(`"example.com", "mail.example.org", "example.info"`, invites) +
				entry(`"example.info"`, manageOnly),
			want: []string{"example.info"},
		},
		{
			name: "an earlier entry that takes them lists the domain once",
			yaml: invitationsSetUp + "servers:" +
				entry(`"example.com"`, invites) +
				entry(`"example.com", "example.org"`, manageOnly),
			want: []string{"example.com"},
		},
		{
			name: "the sign-in lists are respected",
			yaml: invitationsSetUp +
				"signin: {allow: [example.com, example.org, alice@example.info], block: [example.org, bob@example.com]}\n" +
				"servers:" + entry(`"example.com", "example.org", "example.info", "example.edu"`, invites),
			// example.org is blocked whole and example.edu isn't allowed; one
			// blocked or allowed mailbox doesn't decide for its domain.
			want: []string{"example.com", "example.info"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mustParse(t, tc.yaml).InvitationDomains()
			if got == nil {
				t.Fatal("InvitationDomains() = nil, want a list")
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("InvitationDomains() = %q, want %q", got, tc.want)
			}
		})
	}
}
