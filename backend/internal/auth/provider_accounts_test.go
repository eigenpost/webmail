package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

func TestFakeStore_ProviderAccounts(t *testing.T) {
	checkProviderAccountStore(t, newFakeStore(), "fake")
}

// checkProviderAccountStore is the Store contract for provider accounts, run
// against the fake here and PostgresStore in integration_test.go: one round
// trips with its grant and no password, the grant is replaced only on a
// provider account, and a password account reads back as one.
func checkProviderAccountStore(t *testing.T, store Store, suffix string) {
	t.Helper()
	ctx := context.Background()
	smtpHost, smtpPort, smtpTLS, address := "smtp.gmail.com", 465, imap.TLSModeTLS, "alice-"+suffix+"@example.com"
	user, created, err := store.CreateSignedInUser(ctx, MailAccount{
		IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: address,
		SMTPHost: &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &address,
		SignInKind: SignInGoogle, ProviderGrantEncrypted: []byte("sealed-grant-1"),
	}, address)
	if err != nil {
		t.Fatalf("CreateSignedInUser with a provider account: %v", err)
	}
	got, err := store.GetMailAccount(ctx, user.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SignInKind != SignInGoogle || !got.IsProvider() || string(got.ProviderGrantEncrypted) != "sealed-grant-1" ||
		len(got.IMAPSecretEncrypted) != 0 || got.SMTPSecretEncrypted != nil || got.ProviderGrantRenewedAt != nil {
		t.Fatalf("provider account read back as kind %q, grant %q, IMAP secret %x, SMTP secret %x, renewed %v",
			got.SignInKind, got.ProviderGrantEncrypted, got.IMAPSecretEncrypted, got.SMTPSecretEncrypted, got.ProviderGrantRenewedAt)
	}

	renewed := time.Now().UTC().Truncate(time.Second)
	if err := store.SetProviderGrant(ctx, user.ID, created.ID, []byte("sealed-grant-2"), renewed); err != nil {
		t.Fatalf("SetProviderGrant: %v", err)
	}
	got, err = store.GetMailAccount(ctx, user.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.ProviderGrantEncrypted) != "sealed-grant-2" || got.ProviderGrantRenewedAt == nil || !got.ProviderGrantRenewedAt.Equal(renewed) {
		t.Fatalf("after SetProviderGrant: grant %q, renewed %v; want sealed-grant-2 at %v", got.ProviderGrantEncrypted, got.ProviderGrantRenewedAt, renewed)
	}
	later := renewed.Add(time.Hour)
	if err := store.SetProviderGrantRenewedAt(ctx, user.ID, created.ID, later); err != nil {
		t.Fatalf("SetProviderGrantRenewedAt: %v", err)
	}
	got, err = store.GetMailAccount(ctx, user.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.ProviderGrantEncrypted) != "sealed-grant-2" || got.ProviderGrantRenewedAt == nil || !got.ProviderGrantRenewedAt.Equal(later) {
		t.Fatalf("after SetProviderGrantRenewedAt: grant %q, renewed %v; want sealed-grant-2 at %v", got.ProviderGrantEncrypted, got.ProviderGrantRenewedAt, later)
	}

	password, err := store.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: user.ID, IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "bob-" + suffix, IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if password.SignInKind != SignInPassword || password.IsProvider() || password.ProviderGrantEncrypted != nil {
		t.Fatalf("password account read back as kind %q, grant %x", password.SignInKind, password.ProviderGrantEncrypted)
	}
	for name, err := range map[string]error{
		"grant":   store.SetProviderGrant(ctx, user.ID, password.ID, []byte("sealed-grant-3"), renewed),
		"renewal": store.SetProviderGrantRenewedAt(ctx, user.ID, password.ID, renewed),
	} {
		if !errors.Is(err, ErrMailAccountNotFound) {
			t.Errorf("setting the %s of a password account: %v, want ErrMailAccountNotFound", name, err)
		}
	}
	// A password account moves to provider sign-in in one write: its
	// passwords and Sieve settings go.
	sieveHost, sievePort := "sieve.example.org", 4190
	if sieveStore, ok := store.(SieveSettingsStore); ok {
		if err := sieveStore.SetMailAccountSieve(ctx, user.ID, password.ID, MailAccount{SieveHost: &sieveHost, SievePort: &sievePort, SieveTLSMode: &smtpTLS}); err != nil {
			t.Fatal(err)
		}
	}
	bob := "bob-" + suffix + "@example.com"
	moved := MailAccount{
		IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: bob,
		SMTPHost: &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &bob,
		SignInKind: SignInGoogle, ProviderGrantEncrypted: []byte("sealed-grant-bob"),
	}
	if err := store.SwitchMailAccountToProvider(ctx, user.ID, password.ID, moved, renewed); err != nil {
		t.Fatalf("SwitchMailAccountToProvider: %v", err)
	}
	got, err = store.GetMailAccount(ctx, user.ID, password.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SignInKind != SignInGoogle || string(got.ProviderGrantEncrypted) != "sealed-grant-bob" || len(got.IMAPSecretEncrypted) != 0 ||
		got.SieveHost != nil || got.IMAPHost != "imap.gmail.com" || got.SMTPHost == nil || *got.SMTPHost != smtpHost || got.CredentialStatus != CredentialStatusOK {
		t.Fatalf("after the switch: %+v", got)
	}
	if err := store.SwitchMailAccountToProvider(ctx, user.ID, password.ID, moved, renewed); !errors.Is(err, ErrMailAccountNotFound) {
		t.Errorf("switching a provider account: %v, want ErrMailAccountNotFound", err)
	}
	if err := store.SetProviderGrant(ctx, "00000000-0000-4000-8000-000000000000", created.ID, []byte("sealed-grant-3"), renewed); !errors.Is(err, ErrMailAccountNotFound) {
		t.Errorf("setting another user's grant: %v, want ErrMailAccountNotFound", err)
	}
}
