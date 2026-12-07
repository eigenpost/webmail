package auth

import (
	"context"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// checkTrustedSendersStore is the Store contract for trusted_senders (spec
// 017). It runs against the in-memory fake here and against PostgresStore
// in integration_test.go, so the fake can't drift from the schema. suffix
// keeps the users unique across runs on a database that keeps rows.
func checkTrustedSendersStore(t *testing.T, store Store, suffix string) {
	t.Helper()
	ctx := context.Background()

	newUser := func(name string) User {
		t.Helper()
		u, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost:            "imap.example.com",
			IMAPPort:            993,
			IMAPTLSMode:         imap.TLSModeTLS,
			IMAPUsername:        name + "-trusted-" + suffix,
			IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
		}
		return u
	}
	list := func(u User) []TrustedSender {
		t.Helper()
		got, err := store.ListTrustedSenders(ctx, u.ID)
		if err != nil {
			t.Fatalf("ListTrustedSenders: %v", err)
		}
		return got
	}
	addresses := func(senders []TrustedSender) []string {
		out := []string{}
		for _, s := range senders {
			out = append(out, s.Address)
		}
		return out
	}
	equal := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	alice := newUser("alice")
	bob := newUser("bob")

	if got := list(alice); got == nil || len(got) != 0 {
		t.Fatalf("new user's trusted senders = %#v, want an empty, non-nil list", got)
	}

	for _, a := range []string{"carol@example.org", "bob@example.com", "alice@example.net"} {
		if err := store.AddTrustedSender(ctx, alice.ID, a); err != nil {
			t.Fatalf("AddTrustedSender(%s): %v", a, err)
		}
	}
	want := []string{"alice@example.net", "bob@example.com", "carol@example.org"}
	first := list(alice)
	if !equal(addresses(first), want) {
		t.Fatalf("trusted senders = %v, want %v (sorted by address)", addresses(first), want)
	}
	for _, s := range first {
		if s.CreatedAt.IsZero() {
			t.Errorf("%s: CreatedAt is zero", s.Address)
		}
	}

	// Adding again is a no-op and keeps the original CreatedAt.
	if err := store.AddTrustedSender(ctx, alice.ID, "bob@example.com"); err != nil {
		t.Fatalf("AddTrustedSender repeat: %v", err)
	}
	again := list(alice)
	if !equal(addresses(again), want) {
		t.Fatalf("after a repeat add = %v, want %v", addresses(again), want)
	}
	if !again[1].CreatedAt.Equal(first[1].CreatedAt) {
		t.Errorf("repeat add changed CreatedAt from %v to %v", first[1].CreatedAt, again[1].CreatedAt)
	}

	// Another user's list is separate in both directions.
	if got := list(bob); len(got) != 0 {
		t.Fatalf("bob sees alice's senders: %v", addresses(got))
	}
	if err := store.AddTrustedSender(ctx, bob.ID, "bob@example.com"); err != nil {
		t.Fatalf("AddTrustedSender(bob): %v", err)
	}
	if err := store.RemoveTrustedSender(ctx, bob.ID, "carol@example.org"); err != nil {
		t.Fatalf("RemoveTrustedSender(bob, an address only alice has): %v", err)
	}
	if !equal(addresses(list(alice)), want) {
		t.Fatalf("bob's add/remove changed alice's list: %v", addresses(list(alice)))
	}

	if err := store.RemoveTrustedSender(ctx, alice.ID, "bob@example.com"); err != nil {
		t.Fatalf("RemoveTrustedSender: %v", err)
	}
	if got, w := addresses(list(alice)), []string{"alice@example.net", "carol@example.org"}; !equal(got, w) {
		t.Fatalf("after remove = %v, want %v", got, w)
	}
	if got := addresses(list(bob)); !equal(got, []string{"bob@example.com"}) {
		t.Fatalf("alice's remove changed bob's list: %v", got)
	}

	// Removing what isn't there is fine.
	if err := store.RemoveTrustedSender(ctx, alice.ID, "bob@example.com"); err != nil {
		t.Fatalf("RemoveTrustedSender missing: %v", err)
	}
}

func TestFakeStore_TrustedSenders(t *testing.T) {
	checkTrustedSendersStore(t, newFakeStore(), "fake")
}
