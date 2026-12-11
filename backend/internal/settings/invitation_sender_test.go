package settings

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

const systemMailFile = file + `systemMail:
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
  invitations:
    from: "Invitations <invites@example.com>"
    username: "invites@example.com"
    auth: token
`

// sender is a systemMail body with the given invitations part, "" for none.
func sender(invitations string) string {
	body := `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"system-secret-5"`
	if invitations != "" {
		body += `,"invitations":` + invitations
	}
	return body + "}"
}

// The file's invitation sender is shown with whether the environment holds
// its secret, which is sent as a token when the file says so.
func TestInvitationSenderFromFile(t *testing.T) {
	f := newFixture(t, systemMailFile)
	f.env[InvitationMailSecretEnv] = "invite-env"
	e, err := f.store.Get("systemMail")
	if err != nil {
		t.Fatal(err)
	}
	want := mustJSON(t, `{"value":{"address":"Mail <no-reply@example.com>","name":"Mail","mailbox":"","smtp":{"host":"mail.example.com","port":465,"tls":"tls"},"username":"no-reply@example.com","passwordSet":false,
		"invitations":{"address":"Invitations <invites@example.com>","mailbox":"","username":"invites@example.com","passwordSet":true}},"source":"file","fileSet":true}`)
	if got := asJSON(t, e); !reflect.DeepEqual(got, want) {
		t.Errorf("systemMail = %v\nwant %v", got, want)
	}
	if got, err := f.store.InvitationMailPassword(); err != nil || got != "invite-env" {
		t.Errorf("password = %q, %v", got, err)
	}
	if !f.store.InvitationMailToken() || f.store.SystemMailToken() {
		t.Error("only the invitation sender's secret is a token")
	}
}

// The admin app's invitation sender: its password sealed apart from the
// system one, kept when left out, removed with "", and gone with the sender
// when its address is "". The admin app's value wins over the file's.
func TestInvitationSenderPut(t *testing.T) {
	f := newFixture(t, systemMailFile)
	const secret = "invite-secret-1"
	e := f.put("systemMail", sender(`{"address":"invites@example.org","username":"invites@example.org","password":"`+secret+`"}`))
	v := e.Value.(SystemMail)
	if v.Invitations != (InvitationMail{Address: "invites@example.org", Username: "invites@example.org", PasswordSet: true}) || !v.PasswordSet {
		t.Errorf("value = %+v", v)
	}
	row := f.rows.rows["systemMail"]
	if row.InvitationsSealed == nil || bytes.Contains(row.InvitationsSealed, []byte(secret)) || strings.Contains(string(row.Value), secret) {
		t.Errorf("the row holds the password in the open: %s / %q", row.Value, row.InvitationsSealed)
	}
	if strings.Contains(mustString(t, f.store.All()), secret) {
		t.Error("the settings show the password")
	}
	if got, err := f.store.InvitationMailPassword(); err != nil || got != secret {
		t.Errorf("password = %q, %v", got, err)
	}
	if got, err := f.store.SystemMailPassword(); err != nil || got != "system-secret-5" {
		t.Errorf("system password = %q, %v", got, err)
	}
	if f.store.InvitationMailToken() {
		t.Error("the admin app's invitation sender sends a token")
	}
	m, _ := f.cfg.SystemMailbox()
	if s, ok := m.InvitationSender(); !ok || s.From != "invites@example.org" || s.Server.Host != "smtp.example.org" || s.Username != "invites@example.org" {
		t.Errorf("invitation sender in force = %+v, %v", s, ok)
	}

	// Sent back as read: the stored password stays.
	f.put("systemMail", sender(`{"address":"invites@example.org","username":"invites@example.org","passwordSet":true}`))
	if got, err := f.store.InvitationMailPassword(); err != nil || got != secret {
		t.Errorf("password after an edit = %q, %v", got, err)
	}
	// No sign-in: an empty username and password remove it.
	e = f.put("systemMail", sender(`{"address":"invites@example.org","username":"","password":""}`))
	if inv := e.Value.(SystemMail).Invitations; inv.PasswordSet || inv.Username != "" || f.rows.rows["systemMail"].InvitationsSealed != nil {
		t.Errorf("without sign-in = %+v", inv)
	}
	// Off: invitations come from the system sender, and no password stays.
	f.put("systemMail", sender(`{"address":"invites@example.org","username":"invites@example.org","password":"`+secret+`"}`))
	e = f.put("systemMail", sender(`{"address":"","username":"invites@example.org"}`))
	if inv := e.Value.(SystemMail).Invitations; inv != (InvitationMail{}) || f.rows.rows["systemMail"].InvitationsSealed != nil {
		t.Errorf("off = %+v, sealed %q", inv, f.rows.rows["systemMail"].InvitationsSealed)
	}
	m, _ = f.cfg.SystemMailbox()
	if _, ok := m.InvitationSender(); ok {
		t.Error("an invitation sender stays in force")
	}
	// Left out entirely, the same.
	e = f.put("systemMail", sender(""))
	if e.Value.(SystemMail).Invitations != (InvitationMail{}) {
		t.Errorf("left out = %+v", e.Value)
	}

	// Back to the file's.
	e, err := f.store.Delete(context.Background(), "systemMail")
	if err != nil {
		t.Fatal(err)
	}
	if inv := e.Value.(SystemMail).Invitations; e.Source != SourceFile || inv.Address != "Invitations <invites@example.com>" {
		t.Errorf("after delete = %+v", e)
	}
	if !f.store.InvitationMailToken() {
		t.Error("the file's token auth doesn't serve again")
	}
}

// An invitation sender needs a system sender, and an address that is one.
func TestInvitationSenderRefused(t *testing.T) {
	f := newFixture(t, file)
	for _, body := range []struct{ body, field string }{
		{`{"address":"","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"","invitations":{"address":"invites@example.org","username":""}}`, "invitations.address"},
		{sender(`{"address":"not an address","username":""}`), "invitations.address"},
		{sender(`{"address":"invites@example.org","username":"","extra":1}`), ""},
	} {
		_, err := f.store.Put(context.Background(), "systemMail", []byte(body.body), "user-1")
		var se *config.SettingError
		if !errors.As(err, &se) || se.Field != body.field {
			t.Errorf("%s: %v, want field %q", body.body, err, body.field)
		}
	}
	if len(f.rows.rows) != 0 {
		t.Errorf("refused values were kept: %v", f.rows.rows)
	}
}

// The test tries the sender which names, what the body leaves out taken from
// the setting in force, the stored passwords when none is sent.
func TestInvitationSenderTrial(t *testing.T) {
	f := newFixture(t, file)
	f.put("systemMail", sender(`{"address":"invites@example.org","username":"invites@example.org","password":"invite-secret-2"}`))

	for _, c := range []struct {
		body string
		want SystemMailTrial
	}{
		{``, SystemMailTrial{Mailbox: config.SystemMail{From: "no-reply@example.org", Username: "no-reply@example.org"}, Secret: "system-secret-5"}},
		{`{"which":"system"}`, SystemMailTrial{Mailbox: config.SystemMail{From: "no-reply@example.org", Username: "no-reply@example.org"}, Secret: "system-secret-5"}},
		{`{"which":"invitations"}`, SystemMailTrial{Mailbox: config.SystemMail{From: "invites@example.org", Username: "invites@example.org"}, Secret: "invite-secret-2"}},
		{`{"which":"invitations","invitations":{"address":"other@example.org","password":"typed"}}`,
			SystemMailTrial{Mailbox: config.SystemMail{From: "other@example.org", Username: "invites@example.org"}, Secret: "typed"}},
	} {
		got, err := f.store.TrySystemMail([]byte(c.body))
		if err != nil {
			t.Errorf("%s: %v", c.body, err)
			continue
		}
		if got.Mailbox.Server.Host != "smtp.example.org" || got.Mailbox.Server.Port != 465 {
			t.Errorf("%s: server = %+v", c.body, got.Mailbox.Server)
		}
		got.Mailbox.Server = config.Endpoint{}
		if got != c.want {
			t.Errorf("%s: trial = %+v, want %+v", c.body, got, c.want)
		}
	}

	for _, c := range []struct{ body, field string }{
		{`{"which":"other"}`, "which"},
		{`{"which":"invitations","invitations":{"address":""}}`, "invitations.address"},
	} {
		_, err := f.store.TrySystemMail([]byte(c.body))
		var se *config.SettingError
		if !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%s: %v, want field %q", c.body, err, c.field)
		}
	}
}
