//go:build integration

package mailadmin_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// A domain made as the admin app makes one gets its system addresses from
// the real mox, changes who they reach, and goes again.
func TestSystemAddresses_Real(t *testing.T) {
	server := moxtest.Real(t)
	m, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	domain := moxtest.Unique("s") + ".example.org"
	account, alice, bob, noreply := "postmaster@"+domain, "alice@"+domain, "bob@"+domain, "noreply@"+domain
	must(t, "add domain", m.DomainAdd(ctx, domain, account, "postmaster"))
	for _, a := range []string{alice, bob} {
		must(t, "add mailbox", m.CreateMailbox(ctx, a, "Mailbox-password-1"))
	}
	want := func(state mailadmin.SystemAddressState, deliverTo map[string][]string) {
		t.Helper()
		got, err := m.SystemAddresses(ctx, domain)
		must(t, "system addresses", err)
		for _, a := range got {
			if a.State != state || !slices.Equal(a.DeliverTo, append([]string{}, deliverTo[a.Kind]...)) {
				t.Errorf("%s = %s %v, want %s %v", a.Address, a.State, a.DeliverTo, state, deliverTo[a.Kind])
			}
		}
	}

	want(mailadmin.SystemAddressMissing, nil)
	var rejected *mailadmin.ErrRejected
	if err := m.SetDeliverTo(ctx, domain, mailadmin.Postmaster, []string{"nobody@elsewhere.example.com"}); err == nil {
		t.Error("postmaster to an address elsewhere was taken")
	} else if !errors.As(err, &rejected) && !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("postmaster to an address elsewhere: %v", err)
	}
	if got, err := m.AccountOf(ctx, account); err != nil || got != account {
		t.Errorf("postmaster after the refusal = %q %v", got, err)
	}
	must(t, "ensure", m.EnsureSystemAddresses(ctx, domain, []string{alice}))
	must(t, "ensure again", m.EnsureSystemAddresses(ctx, domain, []string{alice}))
	want(mailadmin.SystemAddressReady, map[string][]string{"postmaster": {alice}, "abuse": {alice}})
	must(t, "abuse to bob", m.SetDeliverTo(ctx, domain, mailadmin.Abuse, []string{bob}))
	want(mailadmin.SystemAddressReady, map[string][]string{"postmaster": {alice}, "abuse": {bob}})
	if _, _, err := m.CreateSendKey(ctx, noreply, "test"); err != nil {
		t.Errorf("send key on noreply: %v", err)
	}

	// The only mailbox abuse reaches can go.
	if err := m.AccountRemove(ctx, bob); err == nil {
		t.Error("mox let a mailbox go that abuse reaches")
	}
	must(t, "bob leaves", m.LeaveSystemAddresses(ctx, bob, alice))
	must(t, "remove bob", m.AccountRemove(ctx, bob))
	want(mailadmin.SystemAddressReady, map[string][]string{"postmaster": {alice}, "abuse": {alice}})
	// With nobody to hand them to, they are no longer set up.
	must(t, "alice leaves", m.LeaveSystemAddresses(ctx, alice, ""))
	must(t, "remove alice", m.AccountRemove(ctx, alice))
	if got, err := m.AccountOf(ctx, account); err != nil || got != account {
		t.Errorf("postmaster with no mailbox left = %q %v", got, err)
	}

	// As the admin app removes a domain.
	own, err := m.Account(ctx, account)
	must(t, "own account", err)
	for _, a := range own.Addresses {
		must(t, "remove "+a, m.AddressRemove(ctx, a))
	}
	must(t, "remove noreply", m.AccountRemove(ctx, noreply))
	must(t, "remove domain", m.DomainRemove(ctx, domain))
	must(t, "remove the reports account", m.AccountRemove(ctx, account))
}
