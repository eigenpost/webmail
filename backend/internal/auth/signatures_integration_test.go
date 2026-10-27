//go:build integration

package auth

// Integration test for specs/021 T018: signatures and per-account defaults
// over the real PostgresStore (migration 0005). Needs a migrated
// PostgreSQL via IMAPIO_TEST_DATABASE_URL; skips without it.

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

func TestSignatures_Integration(t *testing.T) {
	store := integrationStore(t)
	svc := integrationService(t, store, alwaysOKConnect)
	ctx := context.Background()
	runID := time.Now().UnixNano()

	newUser := func(name string) (User, MailAccount) {
		t.Helper()
		u, a, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost:            "imap.example.com",
			IMAPPort:            993,
			IMAPTLSMode:         imap.TLSModeTLS,
			IMAPUsername:        fmt.Sprintf("%s-signatures-%d", name, runID),
			IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
		}
		return u, a
	}
	alice, aliceAccount := newUser("alice")
	bob, bobAccount := newUser("bob")

	full, err := store.CreateSignature(ctx, alice.ID, "Full", "<p><strong>Alice</strong></p>", MaxSignatures)
	if err != nil {
		t.Fatalf("CreateSignature(Full): %v", err)
	}
	short, err := store.CreateSignature(ctx, alice.ID, "Short", "<p>A</p>", MaxSignatures)
	if err != nil {
		t.Fatalf("CreateSignature(Short): %v", err)
	}
	bobs, err := store.CreateSignature(ctx, bob.ID, "Bob", "<p>B</p>", MaxSignatures)
	if err != nil {
		t.Fatalf("CreateSignature(Bob): %v", err)
	}

	listed, err := store.ListSignatures(ctx, alice.ID)
	if err != nil {
		t.Fatalf("ListSignatures: %v", err)
	}
	if len(listed) != 2 || listed[0].ID != full.ID || listed[1].ID != short.ID {
		t.Fatalf("alice's signatures = %+v, want Full then Short", listed)
	}

	if _, err := svc.SetAccountSignatureDefaults(ctx, alice.ID, aliceAccount.ID, &full.ID, &short.ID); err != nil {
		t.Fatalf("SetAccountSignatureDefaults: %v", err)
	}
	accounts, err := svc.ListAccounts(ctx, alice.ID)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 1 || accounts[0].NewSignatureID == nil || *accounts[0].NewSignatureID != full.ID ||
		accounts[0].ReplySignatureID == nil || *accounts[0].ReplySignatureID != short.ID {
		t.Fatalf("accounts = %+v, want new %s reply %s", accounts, full.ID, short.ID)
	}

	// The service refuses bob's signature as alice's default.
	var fieldErr *SignatureFieldError
	if _, err := svc.SetAccountSignatureDefaults(ctx, alice.ID, aliceAccount.ID, &bobs.ID, nil); !errors.As(err, &fieldErr) || fieldErr.Field != "newSignatureId" {
		t.Fatalf("bob's signature as default: err = %v, want SignatureFieldError newSignatureId", err)
	}
	// The SQL guard refuses it too, when the service's check is bypassed.
	if err := store.SetMailAccountSignatureDefaults(ctx, alice.ID, aliceAccount.ID, &bobs.ID, nil); !errors.Is(err, ErrMailAccountNotFound) {
		t.Fatalf("store with bob's signature: err = %v, want ErrMailAccountNotFound", err)
	}
	// And alice can't set defaults on bob's account.
	if err := store.SetMailAccountSignatureDefaults(ctx, alice.ID, bobAccount.ID, &full.ID, nil); !errors.Is(err, ErrMailAccountNotFound) {
		t.Fatalf("store on bob's account: err = %v, want ErrMailAccountNotFound", err)
	}
	a, err := store.GetMailAccount(ctx, alice.ID, aliceAccount.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if a.NewSignatureID == nil || *a.NewSignatureID != full.ID {
		t.Fatalf("refused writes changed alice's newSignatureId to %v", a.NewSignatureID)
	}
	b, err := store.GetMailAccount(ctx, bob.ID, bobAccount.ID)
	if err != nil {
		t.Fatalf("GetMailAccount(bob): %v", err)
	}
	if b.NewSignatureID != nil {
		t.Fatalf("bob's account got newSignatureId %v", *b.NewSignatureID)
	}

	// Another user's signature can't be updated or deleted.
	if _, err := store.UpdateSignature(ctx, alice.ID, bobs.ID, "X", ""); !errors.Is(err, ErrSignatureNotFound) {
		t.Fatalf("UpdateSignature(bob's) err = %v, want ErrSignatureNotFound", err)
	}
	if err := store.DeleteSignature(ctx, alice.ID, bobs.ID); !errors.Is(err, ErrSignatureNotFound) {
		t.Fatalf("DeleteSignature(bob's) err = %v, want ErrSignatureNotFound", err)
	}

	// Deleting the "new" signature leaves newSignatureId null and the
	// reply default in place.
	if err := store.DeleteSignature(ctx, alice.ID, full.ID); err != nil {
		t.Fatalf("DeleteSignature: %v", err)
	}
	accounts, err = svc.ListAccounts(ctx, alice.ID)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if accounts[0].NewSignatureID != nil {
		t.Fatalf("newSignatureId = %s after delete, want null", *accounts[0].NewSignatureID)
	}
	if accounts[0].ReplySignatureID == nil || *accounts[0].ReplySignatureID != short.ID {
		t.Fatalf("replySignatureId = %v after deleting the other signature, want %s", accounts[0].ReplySignatureID, short.ID)
	}

	// The 21st signature is refused.
	for i := 1; i < MaxSignatures; i++ { // alice has Short left
		if _, err := store.CreateSignature(ctx, alice.ID, fmt.Sprintf("S%d", i), "", MaxSignatures); err != nil {
			t.Fatalf("CreateSignature #%d: %v", i+1, err)
		}
	}
	if _, err := store.CreateSignature(ctx, alice.ID, "S21", "", MaxSignatures); !errors.Is(err, ErrTooManySignatures) {
		t.Fatalf("21st CreateSignature err = %v, want ErrTooManySignatures", err)
	}
	if n, err := store.ListSignatures(ctx, alice.ID); err != nil || len(n) != MaxSignatures {
		t.Fatalf("alice has %d signatures (err %v), want %d", len(n), err, MaxSignatures)
	}
	if _, err := store.CreateSignature(ctx, bob.ID, "Bob 2", "", MaxSignatures); err != nil {
		t.Fatalf("bob's second signature: %v", err)
	}
}
