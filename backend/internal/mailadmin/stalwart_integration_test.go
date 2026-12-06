//go:build integration

package mailadmin_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/stalwarttest"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// Pins what the client was written from, so a Stalwart upgrade that changes it fails here.
func TestChangePassword_Stalwart(t *testing.T) {
	server := stalwarttest.Start(t)
	client := mailadmin.NewStalwart(server.JMAPURL)
	ctx := context.Background()

	const first, second = "Start-password-one-1", "Changed-password-two-2"
	address := server.CreateUser(t, first)

	if err := client.ChangePassword(ctx, address, "not-the-password", second); !errors.Is(err, mailadmin.ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	var rejected *mailadmin.ErrRejected
	if err := client.ChangePassword(ctx, address, first, "a"); !errors.As(err, &rejected) || rejected.Reason == "" {
		t.Fatalf("short password: %v", err)
	}
	if !server.SignsIn(t, address, first) {
		t.Fatal("a refused change changed the password")
	}
	if err := client.ChangePassword(ctx, address, first, second); err != nil {
		t.Fatalf("change: %v", err)
	}
	if server.SignsIn(t, address, first) {
		t.Fatal("the old password still signs in")
	}
	if !server.SignsIn(t, address, second) {
		t.Fatal("the new password doesn't sign in")
	}
}

func TestHasAccountPower_Stalwart(t *testing.T) {
	server := stalwarttest.Start(t)
	client := mailadmin.NewStalwart(server.JMAPURL)
	ctx := context.Background()

	const password = "Start-password-one-1"
	address := server.CreateUser(t, password)

	if power, err := client.HasAccountPower(ctx, mailadmin.Password(address, password)); err != nil || power {
		t.Fatalf("ordinary person: power %v, error %v", power, err)
	}
	if power, err := client.HasAccountPower(ctx, mailadmin.Password(server.Admin, server.AdminKey)); err != nil || !power {
		t.Fatalf("administrator: power %v, error %v", power, err)
	}
}

// What the security of invitations rests on, held against the real server: the
// key Eigenpost is told to use can create a mailbox and do nothing that would let
// it take over another account, and a key that could is spotted.
func TestInvitationKey_Stalwart(t *testing.T) {
	server := stalwarttest.Start(t)
	client := mailadmin.NewStalwart(server.JMAPURL)
	ctx := context.Background()

	invites := mailadmin.APIKey(server.CreateKey(t, "sysAccountCreate", "sysAccountQuery", "sysDomainGet", "sysDomainQuery"))
	const password = "Start-password-one-1"
	victim := server.CreateUser(t, password)

	domainID, err := client.DomainID(ctx, invites, stalwarttest.Domain)
	if err != nil || domainID == "" {
		t.Fatalf("domain: %q %v", domainID, err)
	}
	if power, err := client.HasAccountPower(ctx, invites); err != nil || power {
		t.Fatalf("invitations key: power %v, error %v", power, err)
	}
	name := "invited" + victim[len("user"):len("user")+8]
	if exists, err := client.AccountExists(ctx, invites, name, domainID); err != nil || exists {
		t.Fatalf("exists before: %v %v", exists, err)
	}
	var rejected *mailadmin.ErrRejected
	if err := client.CreateMailbox(ctx, invites, name, domainID, "password"); !errors.As(err, &rejected) {
		t.Fatalf("weak password: %v", err)
	}
	if err := client.CreateMailbox(ctx, invites, name, domainID, "Invited-password-1"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if !server.SignsIn(t, name+"@"+stalwarttest.Domain, "Invited-password-1") {
		t.Fatal("the new mailbox doesn't sign in")
	}
	if err := client.CreateMailbox(ctx, invites, name, domainID, "Invited-password-2"); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Fatalf("create again: %v", err)
	}

	// An invitation key can never change a password or make an administrator.
	if _, _, args, err := callRaw(ctx, server.JMAPURL, invites, "x:Account/set", map[string]any{
		"create": map[string]any{"a": map[string]any{"@type": "User", "name": "evil" + name, "domainId": domainID, "roles": map[string]string{"@type": "Admin"},
			"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": "Evil-password-1"}}}},
	}); err != nil || !containsForbidden(args) {
		t.Fatalf("creating an administrator: %s %v", args, err)
	}
	if server.SignsIn(t, "evil"+name+"@"+stalwarttest.Domain, "Evil-password-1") {
		t.Fatal("an administrator was created")
	}
	_, _, found, err := callRaw(ctx, server.JMAPURL, invites, "x:Account/query", map[string]any{"filter": map[string]string{"name": strings.TrimSuffix(victim, "@"+stalwarttest.Domain)}})
	if err != nil {
		t.Fatal(err)
	}
	victimID := regexp.MustCompile(`"ids":\["([^"]+)"`).FindStringSubmatch(found)
	if victimID == nil {
		t.Fatalf("victim not found: %s", found)
	}
	if _, _, args, err := callRaw(ctx, server.JMAPURL, invites, "x:Account/set", map[string]any{
		"update": map[string]any{victimID[1]: map[string]string{"credentials/0/secret": "Taken-over-1"}},
	}); err != nil || !containsForbidden(args) {
		t.Fatalf("changing a password: %s %v", args, err)
	}
	if !server.SignsIn(t, victim, password) {
		t.Fatal("the victim's password changed")
	}

	// A key the operator gave too much would be spotted before any use.
	tooMuch := mailadmin.APIKey(server.CreateKey(t, "sysAccountCreate", "sysAccountQuery", "sysDomainGet", "sysDomainQuery", "sysAccountUpdate"))
	if power, err := client.HasAccountPower(ctx, tooMuch); err != nil || !power {
		t.Fatalf("key with update: power %v, error %v", power, err)
	}
}

// An API key can send mail when it's presented as a token.
func TestSystemMailByToken_Stalwart(t *testing.T) {
	server := stalwarttest.Start(t)
	address, key := server.CreateKeyAccount(t)
	send := func(token bool) error {
		_, err := (&smtp.Client{}).Send(context.Background(), smtp.SMTPConfig{
			Host: server.Host, Port: stalwarttest.SubmissionPort, TLSMode: imap.TLSModeNone, Username: address, Secret: key, TokenAuth: token,
		}, smtp.OutgoingMessage{From: address, To: []string{address}, Subject: "test", TextBody: "test"})
		return err
	}
	if err := send(true); err != nil {
		t.Fatalf("by token: %v", err)
	}
	if err := send(false); err == nil {
		t.Fatal("the key was accepted as a password")
	}
}
