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
	"github.com/eigenpost/webmail/backend/internal/mailadmin/stalwarttest"
)

// The whole path on a real server: the current password checked over IMAP, the
// change over JMAP, and signing in to IMAP afterwards.
func TestChangePassword_Integration(t *testing.T) {
	server := stalwarttest.Start(t)
	ctx := context.Background()
	const first, second = "Start-password-one-1", "Changed-password-two-2"
	address := server.CreateUser(t, first)

	svc, _ := newTestService(t, defaultIMAPConnect)
	svc.resolver = &fakeResolver{configured: map[string]fakeServers{stalwarttest.Domain: {
		imap:   config.Endpoint{Host: server.Host, Port: stalwarttest.IMAPPort, TLS: config.NoTLS},
		smtp:   config.Endpoint{Host: server.Host, Port: 25, TLS: config.NoTLS},
		source: discovery.SourceConfigured,
	}}}
	adapter := mailadmin.NewStalwart(server.JMAPURL)
	WithMailAdmin(func(string) MailAdmin { return adapter })(svc)

	login, err := svc.Login(ctx, LoginRequest{Email: address, Password: first})
	if err != nil {
		t.Fatalf("first sign-in: %v", err)
	}
	userID := login.Session.UserID

	change := func(current, next string) error {
		grant, err := svc.Verify(ctx, userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPassword, Secret: current})
		if err != nil {
			return err
		}
		return svc.ChangePassword(ctx, userID, login.Session.Token, PasswordChange{Grant: grant, New: next})
	}
	if err := change("not-the-password", second); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	var rejected *mailadmin.ErrRejected
	if err := change(first, "a"); !errors.As(err, &rejected) {
		t.Fatalf("short password: %v", err)
	}
	if !server.SignsIn(t, address, first) {
		t.Fatal("a refused change changed the password")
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
}

// A reset uses only the password Eigenpost keeps, and the mail server's
// administrator gets no link however their recovery address is set.
func TestReset_Integration(t *testing.T) {
	server := stalwarttest.Start(t)
	ctx := context.Background()
	const first, second = "Start-password-one-1", "Reset-password-two-2"
	address := server.CreateUser(t, first)

	svc, store := newTestService(t, defaultIMAPConnect)
	svc.resolver = &fakeResolver{configured: map[string]fakeServers{stalwarttest.Domain: {
		imap:   config.Endpoint{Host: server.Host, Port: stalwarttest.IMAPPort, TLS: config.NoTLS},
		smtp:   config.Endpoint{Host: server.Host, Port: 25, TLS: config.NoTLS},
		source: discovery.SourceConfigured,
	}}}
	mailer := &fakeMailer{}
	adapter := mailadmin.NewStalwart(server.JMAPURL)
	WithMailAdmin(func(string) MailAdmin { return adapter })(svc)
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(svc)

	signIn := func(address, password string) string {
		t.Helper()
		login, err := svc.Login(ctx, LoginRequest{Email: address, Password: password})
		if err != nil {
			t.Fatalf("sign in %s: %v", address, err)
		}
		if err := store.SetRecoveryAddress(ctx, login.Session.UserID, "bob@example.net"); err != nil {
			t.Fatal(err)
		}
		return login.Session.UserID
	}

	signIn(server.Admin, server.AdminKey)
	svc.sendResetLink(ctx, server.Admin, netip.Addr{})
	if sent := mailer.all(); len(sent) != 0 {
		t.Fatalf("the server's administrator got a link: %+v", sent)
	}

	signIn(address, first)
	svc.sendResetLink(ctx, address, netip.Addr{})
	if err := svc.ResetPassword(ctx, PasswordReset{Token: mailer.token(t), New: second}); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if server.SignsIn(t, address, first) || !server.SignsIn(t, address, second) {
		t.Fatal("the password didn't change on the server")
	}
}
