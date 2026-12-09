//go:build integration

package mailadmin_test

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// signsIn reports whether mox lets address in over IMAP with password.
func signsIn(t *testing.T, server *moxtest.Mox, address, password string) bool {
	t.Helper()
	c, err := server.DialIMAP()
	if err != nil {
		t.Fatalf("dial IMAP: %v", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Errorf("close IMAP: %v", err)
		}
	}()
	return c.Login(address, password).Wait() == nil
}

// Pins what the client and the fake were written from, so a mox upgrade that
// changes a call or a refusal fails here.
func TestMox_Real(t *testing.T) {
	server := moxtest.Real(t)
	m, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	domain := moxtest.Unique("d") + ".example.org"
	postmaster, alice, bob := moxtest.Unique("postmaster"), moxtest.Unique("alice"), moxtest.Unique("bob")
	aliceAddress, bobAddress := "alice@"+domain, "bob@"+domain

	// Domain.
	must(t, "add domain", m.DomainAdd(ctx, domain, postmaster, "postmaster"))
	// A new domain starts requiring a second factor; the mailboxes here sign
	// in with their password, which only an optional domain allows.
	conf, err := m.DomainConfig(ctx, domain)
	must(t, "domain config", err)
	if !conf.SecondFactorSupported || !conf.SecondFactorRequired {
		t.Errorf("a new domain's second factor: supported %v, required %v; want both", conf.SecondFactorSupported, conf.SecondFactorRequired)
	}
	must(t, "second factor optional", m.SetDomainSecondFactor(ctx, domain, false))
	if err := m.DomainAdd(ctx, domain, moxtest.Unique("other"), "postmaster"); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("domain twice: %v", err)
	}
	domains, err := m.Domains(ctx)
	must(t, "domains", err)
	found := false
	for _, d := range domains {
		found = found || d.Name == domain
	}
	if !found {
		t.Errorf("%s not among %+v", domain, domains)
	}
	if _, err := m.Domain(ctx, "unknown.example.com"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("unknown domain: %v", err)
	}

	// Records and check.
	records, err := m.DomainRecords(ctx, domain)
	must(t, "records", err)
	if len(records) == 0 {
		t.Error("no records")
	}
	checks, err := m.CheckDomain(ctx, domain)
	must(t, "check", err)
	if len(checks) != 14 {
		t.Errorf("checks = %+v", checks)
	}
	// Nothing in the test network publishes the domain's MX, so mox must say so.
	for _, c := range checks {
		if c.Area == "MX" && len(c.Errors) == 0 {
			t.Errorf("MX check found nothing wrong: %+v", c)
		}
	}

	// Mailbox and password.
	must(t, "add mailbox", m.AccountAdd(ctx, alice, aliceAddress))
	if err := m.AccountAdd(ctx, moxtest.Unique("alice"), aliceAddress); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("address taken: %v", err)
	}
	if err := m.AccountAdd(ctx, moxtest.Unique("carol"), "carol@unknown.example.com"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("domain missing: %v", err)
	}
	var rejected *mailadmin.ErrRejected
	if err := m.SetPassword(ctx, alice, "short"); !errors.As(err, &rejected) {
		t.Errorf("short password: %v", err)
	}
	const first, second = "Alice-password-one-1", "Alice-password-two-2"
	must(t, "set password", m.SetPassword(ctx, alice, first))
	if !signsIn(t, server, aliceAddress, first) {
		t.Fatal("the new mailbox doesn't sign in")
	}
	must(t, "reset password", m.SetPassword(ctx, alice, second))
	if signsIn(t, server, aliceAddress, first) || !signsIn(t, server, aliceAddress, second) {
		t.Error("the reset didn't replace the password at once")
	}
	if err := m.SetPassword(ctx, moxtest.Unique("nobody"), second); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("password of an unknown account: %v", err)
	}

	// Disable and enable.
	must(t, "disable", m.SetLoginDisabled(ctx, alice, "Disabled by an administrator."))
	if signsIn(t, server, aliceAddress, second) {
		t.Error("a disabled mailbox signs in")
	}
	_, disabled, err := m.Accounts(ctx)
	must(t, "accounts", err)
	isDisabled := false
	for _, name := range disabled {
		isDisabled = isDisabled || name == alice
	}
	if !isDisabled {
		t.Errorf("%s not among the disabled %v", alice, disabled)
	}
	must(t, "enable", m.SetLoginDisabled(ctx, alice, ""))
	if !signsIn(t, server, aliceAddress, second) {
		t.Error("an enabled mailbox doesn't sign in")
	}

	// Extra address.
	extra := "al@" + domain
	must(t, "add address", m.AddressAdd(ctx, extra, alice))
	if err := m.AddressAdd(ctx, extra, alice); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("address twice: %v", err)
	}
	account, err := m.Account(ctx, alice)
	must(t, "account", err)
	if account.Domain != domain || len(account.Addresses) != 2 {
		t.Errorf("account = %+v", account)
	}
	must(t, "remove address", m.AddressRemove(ctx, extra))
	if err := m.AddressRemove(ctx, extra); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("address removed twice: %v", err)
	}

	// Alias.
	must(t, "add bob", m.AccountAdd(ctx, bob, bobAddress))
	if err := m.AliasAdd(ctx, "team", domain, mailadmin.MoxAlias{}); !errors.As(err, &rejected) {
		t.Errorf("alias without members: %v", err)
	}
	must(t, "add alias", m.AliasAdd(ctx, "team", domain, mailadmin.MoxAlias{Addresses: []string{aliceAddress}}))
	if err := m.AliasAdd(ctx, "team", domain, mailadmin.MoxAlias{Addresses: []string{aliceAddress}}); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("alias twice: %v", err)
	}
	must(t, "add member", m.AliasAddressesAdd(ctx, "team", domain, []string{bobAddress}))
	if err := m.AliasAddressesAdd(ctx, "team", domain, []string{bobAddress}); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("member twice: %v", err)
	}
	must(t, "make public", m.AliasUpdate(ctx, "team", domain, true, false, false))
	localparts, aliases, err := m.DomainLocalparts(ctx, domain)
	must(t, "localparts", err)
	if localparts["alice"] != alice || !aliases["team"].PostPublic || len(aliases["team"].Addresses) != 2 {
		t.Errorf("localparts %v, aliases %+v", localparts, aliases)
	}
	must(t, "remove member", m.AliasAddressesRemove(ctx, "team", domain, []string{aliceAddress}))
	if err := m.AliasAddressesRemove(ctx, "team", domain, []string{bobAddress}); !errors.As(err, &rejected) {
		t.Errorf("last member: %v", err)
	}
	must(t, "remove alias", m.AliasRemove(ctx, "team", domain))
	if err := m.AliasRemove(ctx, "team", domain); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("alias removed twice: %v", err)
	}

	// Removal: the domain only once no address in it remains, and the account
	// it was added with, which receives its reports, only after the domain.
	must(t, "remove alice", m.AccountRemove(ctx, alice))
	must(t, "remove bob", m.AccountRemove(ctx, bob))
	if err := m.DomainRemove(ctx, domain); !errors.As(err, &rejected) {
		t.Errorf("removing a domain whose postmaster remains: %v", err)
	}
	if err := m.AccountRemove(ctx, postmaster); !errors.As(err, &rejected) {
		t.Errorf("removing the reports account before its domain: %v", err)
	}
	must(t, "remove postmaster address", m.AddressRemove(ctx, "postmaster@"+domain))
	must(t, "remove domain", m.DomainRemove(ctx, domain))
	must(t, "remove postmaster", m.AccountRemove(ctx, postmaster))
	if err := m.DomainRemove(ctx, domain); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("domain removed twice: %v", err)
	}
}

func TestMoxWrongPassword_Real(t *testing.T) {
	server := moxtest.Real(t)
	const wrong = "not-the-admin-password-3"
	m, err := mailadmin.NewMox(server.AdminURL, wrong)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Domains(context.Background())
	if !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("wrong password: %v", err)
	}
}

// A system mailbox made through the client refuses its own password over
// IMAP, as does setting a password through the set-password path; turned off
// again, the password it kept signs in.
func TestMoxSystemMailbox_Real(t *testing.T) {
	server, m := realMox(t)
	ctx := context.Background()
	mb := newMoxMailbox(t, m)

	must(t, "system on", m.SetSystem(ctx, mb.account, true))
	t.Cleanup(func() {
		if err := m.SetSystem(context.Background(), mb.account, false); err != nil {
			t.Errorf("system off: %v", err)
		}
	})
	account, err := m.Account(ctx, mb.account)
	must(t, "account", err)
	if !account.System {
		t.Errorf("account = %+v, want a system mailbox", account)
	}
	if signsIn(t, server, mb.address, mb.password) {
		t.Error("a system mailbox signs in with its password")
	}
	if err := m.SetMailboxPassword(ctx, mb.address, "Postmaster-password-2"); !errors.Is(err, mailadmin.ErrSystemMailbox) {
		t.Errorf("a password for a system mailbox: %v", err)
	}

	must(t, "system off", m.SetSystem(ctx, mb.account, false))
	if !signsIn(t, server, mb.address, mb.password) {
		t.Error("the mailbox doesn't sign in once it is no longer a system mailbox")
	}
}

// A send key made through the client sends through submission the way the
// webmail sends its own mail, for a system mailbox too; it never opens IMAP,
// and once removed submission refuses it.
func TestMoxSendKey_Real(t *testing.T) {
	server, m := realMox(t)
	ctx := context.Background()
	mb := newMoxMailbox(t, m)
	must(t, "system on", m.SetSystem(ctx, mb.account, true))
	t.Cleanup(func() {
		if err := m.SetSystem(context.Background(), mb.account, false); err != nil {
			t.Errorf("system off: %v", err)
		}
	})

	key, info, err := m.CreateSendKey(ctx, mb.account, "tests")
	must(t, "create send key", err)
	if !strings.HasPrefix(key, "epsk_") || info.Name != "tests" || info.ID == 0 {
		t.Fatalf("send key %q, %+v", key[:min(len(key), 5)], info)
	}
	send := func(secret string) error {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err := (&smtp.Client{}).Send(ctx, smtp.SMTPConfig{
			AccountID: "integration-send-key", Host: server.Host, Port: moxtest.SubmissionPort, TLSMode: imap.TLSModeStartTLS,
			Username: mb.address, Secret: secret,
		}, smtp.OutgoingMessage{From: mb.address, To: []string{mb.address}, Subject: "Sent with a send key", TextBody: "Hello."})
		return err
	}
	if err := send(key); err != nil {
		t.Fatalf("send with the key: %v", err)
	}
	if err := send(mb.password); err == nil {
		t.Error("a system mailbox sent with its password")
	}
	keys, err := m.SendKeys(ctx, mb.account)
	must(t, "send keys", err)
	if len(keys) != 1 || keys[0].ID != info.ID || keys[0].LastUsed.IsZero() {
		t.Errorf("send keys = %+v, want the one key, used", keys)
	}
	if signsIn(t, server, mb.address, key) {
		t.Error("the send key signs in over IMAP")
	}

	must(t, "remove send key", m.RemoveSendKey(ctx, mb.account, info.ID))
	if err := send(key); err == nil {
		t.Error("a removed send key still sends")
	}
}

// The set-password path the webmail's links use sets a password that signs in
// over IMAP at once, in place of the old one.
func TestMoxSetMailboxPassword_Real(t *testing.T) {
	server, m := realMox(t)
	mb := newMoxMailbox(t, m)
	const chosen = "Postmaster-chosen-2"
	must(t, "set mailbox password", m.SetMailboxPassword(context.Background(), mb.address, chosen))
	if !signsIn(t, server, mb.address, chosen) {
		t.Error("the chosen password doesn't sign in")
	}
	if signsIn(t, server, mb.address, mb.password) {
		t.Error("the old password still signs in")
	}
}

// cramMD5 is a CRAM-MD5 client (RFC 2195), which go-sasl no longer has, to
// show the server turns the mechanism away.
type cramMD5 struct{ username, password string }

func (c cramMD5) Start() (string, []byte, error) { return "CRAM-MD5", nil, nil }

func (c cramMD5) Next(challenge []byte) ([]byte, error) {
	mac := hmac.New(md5.New, []byte(c.password))
	mac.Write(challenge)
	return []byte(c.username + " " + hex.EncodeToString(mac.Sum(nil))), nil
}

// Neither submission (after STARTTLS) nor IMAP offers CRAM-MD5, and asking
// for it with the right password fails on both.
func TestMoxNoCRAMMD5_Real(t *testing.T) {
	server, m := realMox(t)
	mb := newMoxMailbox(t, m)
	cram := cramMD5{username: mb.address, password: mb.password}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sub, err := server.DialSubmission(ctx)
	if err != nil {
		t.Fatalf("dial submission: %v", err)
	}
	defer func() {
		if err := sub.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close submission: %v", err)
		}
	}()
	ok, mechanisms := sub.Extension("AUTH")
	if !ok || !slices.Contains(strings.Fields(mechanisms), "PLAIN") || sub.SupportsAuth("CRAM-MD5") {
		t.Errorf("submission AUTH %q, want PLAIN and no CRAM-MD5", mechanisms)
	}
	if err := sub.Auth(cram); err == nil {
		t.Error("submission took CRAM-MD5")
	}

	c, err := server.DialIMAP()
	if err != nil {
		t.Fatalf("dial IMAP: %v", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Errorf("close IMAP: %v", err)
		}
	}()
	caps, err := c.Capability().Wait()
	must(t, "capability", err)
	for capability := range caps {
		if strings.EqualFold(string(capability), "AUTH=CRAM-MD5") {
			t.Errorf("IMAP offers %s", capability)
		}
	}
	if err := c.Authenticate(cram); err == nil {
		t.Error("IMAP took CRAM-MD5")
	}
}

// The test mox takes a password only over TLS, as the webmail is configured to
// reach it: the webmail's IMAP session signs in with STARTTLS and is refused
// without, and a plain connection to submission is offered no way to sign in.
func TestMoxRequiresTLS_Real(t *testing.T) {
	server, m := realMox(t)
	mb := newMoxMailbox(t, m)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	connect := func(mode imap.TLSMode) error {
		s := &imap.Session{}
		err := s.Connect(ctx, imap.SessionConfig{AccountID: "integration-tls", Host: server.Host, Port: server.IMAPPort, TLSMode: mode, Username: mb.address, Secret: mb.password})
		if err != nil {
			return err
		}
		return s.Close(ctx)
	}
	if err := connect(imap.TLSModeStartTLS); err != nil {
		t.Fatalf("IMAP with STARTTLS: %v", err)
	}
	if err := connect(imap.TLSModeNone); err == nil {
		t.Error("IMAP took the password without TLS")
	}

	// Plain on purpose: the one connection here that must not get anywhere.
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(server.Host, strconv.Itoa(moxtest.SubmissionPort)))
	if err != nil {
		t.Fatalf("dial submission: %v", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
	}
	plain := gosmtp.NewClient(conn)
	defer func() {
		if err := plain.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close submission: %v", err)
		}
	}()
	if plain.SupportsAuth("PLAIN") {
		t.Error("submission offers PLAIN without TLS")
	}
	if err := plain.Auth(sasl.NewPlainClient("", mb.address, mb.password)); err == nil {
		t.Error("submission took the password without TLS")
	}
}
