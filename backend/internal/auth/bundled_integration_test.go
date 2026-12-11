//go:build integration

package auth

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// The whole path on a real mox: an invitation creates the mailbox through the
// administration interface, the invitee signs in over IMAP, and changes their
// own password through the account interface.
func TestBundledInvitation_Integration(t *testing.T) {
	server := moxtest.Real(t)
	ctx := context.Background()
	moxClient, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	domain := moxtest.Unique("i") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := moxClient.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// A new domain requires a second factor, which this test isn't about:
	// the password signs in only where the domain leaves it optional.
	if err := moxClient.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}

	svc, _, mailer := bundledMox(t, server, moxClient, domain)

	address := "carol@" + domain
	if _, err := svc.CreateInvitation(ctx, Inviter{Operator: true}, address, "carol@example.net"); err != nil {
		t.Fatalf("invite: %v", err)
	}
	const first, second = "Carol-password-one-1", "Carol-password-two-2"
	login, err := svc.AcceptInvitation(ctx, mailer.token(t), first, netip.Addr{})
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := svc.CreateInvitation(ctx, Inviter{Operator: true}, address, "carol@example.net"); !errors.Is(err, ErrAddressTaken) {
		t.Errorf("invite again: %v", err)
	}

	userID := login.Session.UserID
	change := func(current, next string) error {
		grant, err := svc.Verify(ctx, userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPassword, Secret: current})
		if err != nil {
			return err
		}
		return svc.ChangePassword(ctx, userID, login.Session.Token, PasswordChange{Grant: grant, New: next})
	}
	var rejected *mailadmin.ErrRejected
	if err := change(first, "short"); !errors.As(err, &rejected) {
		t.Fatalf("short password: %v", err)
	}
	if err := change(first, second); err != nil {
		t.Fatalf("change: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: first}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password over IMAP: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: second}); err != nil {
		t.Fatalf("new password over IMAP: %v", err)
	}

	// Leave mox as it was, in the order it allows.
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
}

// bundledMox is the service with domain on the real mox as its bundled
// server, reached as the webmail reaches it: STARTTLS for mail and HTTPS for
// administration.
func bundledMox(t *testing.T, server *moxtest.Mox, moxClient *mailadmin.Mox, domain string) (*service, *fakeStore, *fakeMailer) {
	t.Helper()
	svc, store := newTestService(t, defaultIMAPConnect)
	svc.resolver = &fakeResolver{configured: map[string]fakeServers{domain: {
		imap:   config.Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: config.StartTLS},
		smtp:   config.Endpoint{Host: server.Host, Port: moxtest.SubmissionPort, TLS: config.StartTLS},
		source: discovery.SourceBundled,
	}}}
	svc.linkLimit = NewLimiter(badLinkLimit)
	mailer := &fakeMailer{}
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(svc)
	WithBundled(server.Host, false, func(d string) BundledServer {
		if d == domain {
			return moxClient
		}
		return nil
	})(svc)
	return svc, store, mailer
}

// A set-password link on a real mox, through the path its endpoint takes: an
// administrator sends it, the owner chooses a password with it, and that
// password signs in over IMAP while the old one no longer does.
func TestBundledSetPasswordLink_Integration(t *testing.T) {
	server := moxtest.Real(t)
	ctx := context.Background()
	moxClient, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	domain := moxtest.Unique("s") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := moxClient.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// A new domain requires a second factor, which this test isn't about:
	// the password signs in only where the domain leaves it optional.
	if err := moxClient.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	address := "dave@" + domain
	const first, second = "Dave-password-one-1", "Dave-password-two-2"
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

	svc, store, mailer := bundledMox(t, server, moxClient, domain)
	// The administrator is the mailbox's own person here, signed in once.
	login, err := svc.Login(ctx, LoginRequest{Email: address, Password: first})
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	adminID := login.Session.UserID
	store.mu.Lock()
	admin := store.users[adminID]
	admin.IsAdministrator = true
	store.users[adminID] = admin
	store.mu.Unlock()

	if err := svc.SendSetPasswordLink(ctx, adminID, address, "dave@example.net"); err != nil {
		t.Fatalf("send link: %v", err)
	}
	if err := svc.SetPasswordFromLink(ctx, SetPassword{Token: mailer.token(t), Password: second}); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: first}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password over IMAP: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: address, Password: second}); err != nil {
		t.Fatalf("chosen password over IMAP: %v", err)
	}
}
