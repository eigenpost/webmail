//go:build integration

package auth

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// A stored password out of date no longer stops a reset on the bundled
// server: the reset sets the new password as its administrator, the account
// signs in again with it through the identity service and keeps no password,
// and the person signs in with it. On a real mox with its identity service.
func TestIdentityStalePasswordReset_Integration(t *testing.T) {
	identityURL := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_URL")
	clientID := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT")
	secret := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET")
	if identityURL == "" || clientID == "" || secret == "" {
		t.Skip("EIGENPOST_TEST_MOX_IDENTITY_URL, _CLIENT and _SECRET not set (make test-integration sets them, see compose.test.yaml)")
	}
	server := moxtest.Real(t)
	ctx := context.Background()
	moxClient, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	domain := moxtest.Unique("r") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := moxClient.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// A new domain requires a second factor, which this test isn't about:
	// the password signs in only where the domain leaves it optional.
	if err := moxClient.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	address := "frank@" + domain
	const first, elsewhere, chosen = "Frank-password-one-1", "Frank-password-two-2", "Frank-password-three-3"
	if err := moxClient.CreateMailbox(ctx, address, first); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, step := range []func() error{
			func() error { return moxClient.AccountRemove(ctx, address) },
			func() error { return moxClient.AddressRemove(ctx, "postmaster@"+domain) },
			func() error { return moxClient.DomainRemove(ctx, domain) },
			func() error { return moxClient.AccountRemove(ctx, postmaster) },
		} {
			if err := step(); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})

	// Signed in before the identity service was set up: the password is
	// stored.
	svc, store, mailer := bundledMox(t, server, moxClient, domain)
	login, err := svc.Login(ctx, LoginRequest{Email: address, Password: first})
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	userID := login.Session.UserID
	if err := store.SetRecoveryAddress(ctx, userID, "frank@example.net"); err != nil {
		t.Fatal(err)
	}
	user, err := store.GetUserByID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	accountID := user.PrimaryAccountID

	// The password changed elsewhere, and the server refused the stored one.
	if err := moxClient.SetMailboxPassword(ctx, address, elsewhere); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	account := store.mailAccounts[accountID]
	account.CredentialStatus = CredentialStatusNeedsUpdate
	store.mailAccounts[accountID] = account
	store.mu.Unlock()

	// The identity service is set up now. Nothing here renews an access
	// token, so its store is never read.
	client, err := identity.NewClient(strings.TrimSuffix(identityURL, "/")+"/identity/", clientID, secret)
	if err != nil {
		t.Fatal(err)
	}
	WithIdentity(identity.NewTokens(client, nil))(svc)

	svc.sendResetLink(ctx, address, netip.Addr{})
	if err := svc.ResetPassword(ctx, PasswordReset{Token: mailer.token(t), New: chosen}); err != nil {
		t.Fatalf("reset: %v", err)
	}

	stored, err := store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.SignsInWithTokens() || stored.CredentialStatus != CredentialStatusOK || stored.IdentitySessionID == "" {
		t.Fatalf("after the reset: kind %q, status %q, session %v", stored.SignInKind, stored.CredentialStatus, stored.IdentitySessionID != "")
	}
	if stored.IMAPSecretEncrypted != nil || stored.SMTPSecretEncrypted != nil || stored.SieveSecretEncrypted != nil {
		t.Fatal("a password is still stored after the reset")
	}

	for _, old := range []string{first, elsewhere} {
		if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: old}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("an old password signs in: %v", err)
		}
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: chosen}); err != nil {
		t.Fatalf("sign in with the new password: %v", err)
	}
}
