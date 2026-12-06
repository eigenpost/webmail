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

	svc, _ := newTestService(t, defaultIMAPConnect)
	svc.resolver = &fakeResolver{configured: map[string]fakeServers{domain: {
		imap:   config.Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: config.NoTLS},
		smtp:   config.Endpoint{Host: server.Host, Port: 1587, TLS: config.NoTLS},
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
