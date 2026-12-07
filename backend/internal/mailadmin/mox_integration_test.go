//go:build integration

package mailadmin_test

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// signsIn reports whether mox lets address in over IMAP with password.
func signsIn(t *testing.T, server *moxtest.Mox, address, password string) bool {
	t.Helper()
	c, err := imapclient.DialInsecure(net.JoinHostPort(server.Host, strconv.Itoa(server.IMAPPort)), nil)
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
