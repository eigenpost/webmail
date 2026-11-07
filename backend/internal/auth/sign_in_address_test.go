package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
)

// checkSignInAddressStore is the Store contract for users.sign_in_address
// (spec 016, research R4). It runs against the in-memory fake here and
// against PostgresStore in integration_test.go, so the fake can't drift
// from the unique index. suffix keeps addresses unique across runs on a
// database that keeps rows.
func checkSignInAddressStore(t *testing.T, store Store, suffix string) {
	t.Helper()
	ctx := context.Background()

	newUser := func(name string) User {
		t.Helper()
		u, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost:            "imap.example.com",
			IMAPPort:            993,
			IMAPTLSMode:         imap.TLSModeTLS,
			IMAPUsername:        name + "-" + suffix,
			IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
		}
		return u
	}

	alice := newUser("alice")
	bob := newUser("bob")
	carol := newUser("carol")
	aliceAddr := "alice-" + suffix + "@example.com"
	bobAddr := "bob-" + suffix + "@example.org"

	// A new user has no address, and several unset users don't clash.
	for _, u := range []User{alice, bob, carol} {
		got, err := store.GetUserByID(ctx, u.ID)
		if err != nil {
			t.Fatalf("GetUserByID: %v", err)
		}
		if got.SignInAddress != nil {
			t.Fatalf("new user SignInAddress = %q, want nil", *got.SignInAddress)
		}
	}

	if _, err := store.FindUserBySignInAddress(ctx, aliceAddr); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("FindUserBySignInAddress before set: err = %v, want ErrUserNotFound", err)
	}

	if err := store.SetSignInAddress(ctx, alice.ID, aliceAddr); err != nil {
		t.Fatalf("SetSignInAddress(alice): %v", err)
	}
	found, err := store.FindUserBySignInAddress(ctx, aliceAddr)
	if err != nil {
		t.Fatalf("FindUserBySignInAddress(alice): %v", err)
	}
	if found.ID != alice.ID || found.PrimaryAccountID != alice.PrimaryAccountID {
		t.Fatalf("FindUserBySignInAddress = user %s, want %s", found.ID, alice.ID)
	}
	if found.SignInAddress == nil || *found.SignInAddress != aliceAddr {
		t.Fatalf("found SignInAddress = %v, want %q", found.SignInAddress, aliceAddr)
	}
	byID, err := store.GetUserByID(ctx, alice.ID)
	if err != nil {
		t.Fatalf("GetUserByID(alice): %v", err)
	}
	if byID.SignInAddress == nil || *byID.SignInAddress != aliceAddr {
		t.Fatalf("GetUserByID SignInAddress = %v, want %q", byID.SignInAddress, aliceAddr)
	}
	byIMAP, err := store.FindUserByPrimaryIMAP(ctx, "imap.example.com", "alice-"+suffix)
	if err != nil {
		t.Fatalf("FindUserByPrimaryIMAP(alice): %v", err)
	}
	if byIMAP.SignInAddress == nil || *byIMAP.SignInAddress != aliceAddr {
		t.Fatalf("FindUserByPrimaryIMAP SignInAddress = %v, want %q", byIMAP.SignInAddress, aliceAddr)
	}

	// Setting the address the user already has is fine.
	if err := store.SetSignInAddress(ctx, alice.ID, aliceAddr); err != nil {
		t.Fatalf("SetSignInAddress(alice, same address): %v", err)
	}

	// Another user can't take it, and nothing changes for either.
	if err := store.SetSignInAddress(ctx, bob.ID, aliceAddr); !errors.Is(err, ErrSignInAddressTaken) {
		t.Fatalf("SetSignInAddress(bob, alice's address): err = %v, want ErrSignInAddressTaken", err)
	}
	bobNow, err := store.GetUserByID(ctx, bob.ID)
	if err != nil {
		t.Fatalf("GetUserByID(bob): %v", err)
	}
	if bobNow.SignInAddress != nil {
		t.Fatalf("bob SignInAddress after clash = %q, want nil", *bobNow.SignInAddress)
	}
	if found, err := store.FindUserBySignInAddress(ctx, aliceAddr); err != nil || found.ID != alice.ID {
		t.Fatalf("FindUserBySignInAddress after clash = (%s, %v), want alice", found.ID, err)
	}

	// The match is exact: callers lower-case before storing and looking up.
	if _, err := store.FindUserBySignInAddress(ctx, "ALICE-"+suffix+"@example.com"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("FindUserBySignInAddress(upper case): err = %v, want ErrUserNotFound", err)
	}

	// A second address on another user works alongside, and carol stays unset.
	if err := store.SetSignInAddress(ctx, bob.ID, bobAddr); err != nil {
		t.Fatalf("SetSignInAddress(bob): %v", err)
	}
	if found, err := store.FindUserBySignInAddress(ctx, bobAddr); err != nil || found.ID != bob.ID {
		t.Fatalf("FindUserBySignInAddress(bob) = (%s, %v), want bob", found.ID, err)
	}

	if err := store.SetSignInAddress(ctx, "00000000-0000-0000-0000-000000000000", "nobody-"+suffix+"@example.net"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("SetSignInAddress(unknown user): err = %v, want ErrUserNotFound", err)
	}
}

func TestFakeStore_SignInAddress(t *testing.T) {
	checkSignInAddressStore(t, newFakeStore(), "fake")
}
