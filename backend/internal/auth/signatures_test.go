package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
)

// newSignatureUser creates a user with a primary account in fs.
func newSignatureUser(t *testing.T, fs *fakeStore, username string) (User, MailAccount) {
	t.Helper()
	u, a, err := fs.CreateUserWithPrimaryAccount(context.Background(), MailAccount{
		IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: username, IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount: %v", err)
	}
	return u, a
}

func createSignature(t *testing.T, fs *fakeStore, userID, name string) Signature {
	t.Helper()
	sig, err := fs.CreateSignature(context.Background(), userID, name, "<p>"+name+"</p>", MaxSignatures)
	if err != nil {
		t.Fatalf("CreateSignature: %v", err)
	}
	return sig
}

// TestSetAccountSignatureDefaults covers the service's ownership checks
// (specs/021 contracts/compose-api.md "Signatures").
func TestSetAccountSignatureDefaults(t *testing.T) {
	ctx := context.Background()
	svc, fs := newTestService(t, nil)
	alice, aliceAccount := newSignatureUser(t, fs, "alice@example.com")
	bob, bobAccount := newSignatureUser(t, fs, "bob@example.org")
	full := createSignature(t, fs, alice.ID, "Full")
	short := createSignature(t, fs, alice.ID, "Short")
	bobs := createSignature(t, fs, bob.ID, "Bob")

	got, err := svc.SetAccountSignatureDefaults(ctx, alice.ID, aliceAccount.ID, &full.ID, &short.ID)
	if err != nil {
		t.Fatalf("SetAccountSignatureDefaults: %v", err)
	}
	if got.ID != aliceAccount.ID || got.NewSignatureID == nil || *got.NewSignatureID != full.ID || got.ReplySignatureID == nil || *got.ReplySignatureID != short.ID {
		t.Fatalf("summary = %+v, want new %s reply %s", got, full.ID, short.ID)
	}

	listed, err := svc.ListAccounts(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].NewSignatureID == nil || *listed[0].NewSignatureID != full.ID {
		t.Fatalf("ListAccounts = %+v, want the defaults", listed)
	}

	refused := []struct {
		name           string
		accountID      string
		newID, replyID *string
		field          string
		notFound       bool
	}{
		{name: "bob's signature as new", accountID: aliceAccount.ID, newID: &bobs.ID, field: "newSignatureId"},
		{name: "bob's signature as reply", accountID: aliceAccount.ID, replyID: &bobs.ID, field: "replySignatureId"},
		{name: "unknown id", accountID: aliceAccount.ID, newID: ptr("00000000-0000-4000-8000-000000000000"), field: "newSignatureId"},
		{name: "bob's account", accountID: bobAccount.ID, newID: &full.ID, notFound: true},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.SetAccountSignatureDefaults(ctx, alice.ID, tt.accountID, tt.newID, tt.replyID)
			var fieldErr *SignatureFieldError
			switch {
			case tt.notFound:
				if !errors.Is(err, ErrMailAccountNotFound) {
					t.Fatalf("err = %v, want ErrMailAccountNotFound", err)
				}
			case !errors.As(err, &fieldErr) || fieldErr.Field != tt.field:
				t.Fatalf("err = %v, want SignatureFieldError %s", err, tt.field)
			}
			a, err := fs.GetMailAccount(ctx, alice.ID, aliceAccount.ID)
			if err != nil {
				t.Fatal(err)
			}
			if a.NewSignatureID == nil || *a.NewSignatureID != full.ID || a.ReplySignatureID == nil || *a.ReplySignatureID != short.ID {
				t.Fatalf("refused call changed alice's defaults: %v %v", a.NewSignatureID, a.ReplySignatureID)
			}
			b, err := fs.GetMailAccount(ctx, bob.ID, bobAccount.ID)
			if err != nil {
				t.Fatal(err)
			}
			if b.NewSignatureID != nil || b.ReplySignatureID != nil {
				t.Fatalf("refused call changed bob's defaults: %v %v", b.NewSignatureID, b.ReplySignatureID)
			}
		})
	}

	t.Run("cleared with null", func(t *testing.T) {
		got, err := svc.SetAccountSignatureDefaults(ctx, alice.ID, aliceAccount.ID, nil, &short.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.NewSignatureID != nil || got.ReplySignatureID == nil || *got.ReplySignatureID != short.ID {
			t.Fatalf("summary = %+v, want new null, reply %s", got, short.ID)
		}
	})

	t.Run("deleting the reply signature leaves replySignatureId null", func(t *testing.T) {
		if err := fs.DeleteSignature(ctx, alice.ID, short.ID); err != nil {
			t.Fatal(err)
		}
		listed, err := svc.ListAccounts(ctx, alice.ID)
		if err != nil {
			t.Fatal(err)
		}
		if listed[0].ReplySignatureID != nil {
			t.Fatalf("replySignatureId = %v after delete, want null", *listed[0].ReplySignatureID)
		}
	})
}

func ptr(s string) *string { return &s }
