package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// setPasswordFixture is the bundled fixture with bob@example.org on the fake
// mox, signed in to Eigenpost once.
type setPasswordFixture struct {
	*bundledFixture
	bobID string
}

func newSetPasswordFixture(t *testing.T) *setPasswordFixture {
	t.Helper()
	f := &setPasswordFixture{bundledFixture: newBundledFixture(t)}
	ctx := context.Background()
	if err := f.moxc.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"); err != nil {
		t.Fatal(err)
	}
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	f.bobID = login.Session.UserID
	return f
}

func (f *setPasswordFixture) send(t *testing.T) string {
	t.Helper()
	if err := f.svc.SendSetPasswordLink(context.Background(), f.adminID, "Bob@Example.org", "bob@example.net"); err != nil {
		t.Fatalf("SendSetPasswordLink: %v", err)
	}
	return f.mailer.token(t)
}

func (f *setPasswordFixture) set(token, password string) error {
	return f.svc.SetPasswordFromLink(context.Background(), SetPassword{Token: token, Password: password})
}

// sessionsOf counts userID's sessions.
func (f *setPasswordFixture) sessionsOf(userID string) int {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	n := 0
	for _, s := range f.store.sessions {
		if s.UserID == userID {
			n++
		}
	}
	return n
}

func TestSetPasswordLink_SetsThePasswordAndSignsHoldersOut(t *testing.T) {
	f := newSetPasswordFixture(t)
	ctx := context.Background()
	// The administrator has added bob's mailbox as an account of their own too.
	if _, err := f.store.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: f.adminID, IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "BOB@example.org", IMAPSecretEncrypted: []byte{1},
	}); err != nil {
		t.Fatal(err)
	}
	assistant, err := f.store.CreateAssistantConnection(ctx, AssistantConnection{UserID: f.bobID, Name: "helper"}, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}

	token := f.send(t)
	sent := f.mailer.all()
	last := sent[len(sent)-1]
	if last.to != "bob@example.net" || last.subject != "Choose a password for bob@example.org" ||
		!strings.Contains(last.body, "https://mail.example.com/set-password#token=") {
		t.Fatalf("mail = %+v", last)
	}
	f.store.mu.Lock()
	var link AccountLink
	for _, l := range f.store.links {
		if l.Kind == LinkSetPassword {
			link = l
		}
	}
	f.store.mu.Unlock()
	if link.Address != "bob@example.org" || link.RecoveryAddress != "bob@example.net" || link.CreatedBy != f.adminID || link.UserID != "" {
		t.Errorf("link = %+v", link)
	}
	if lifetime := time.Until(link.ExpiresAt); lifetime < 71*time.Hour || lifetime > 72*time.Hour {
		t.Errorf("link lasts %v, want 72 hours", lifetime)
	}

	if address, err := f.svc.SetPasswordLinkAddress(ctx, token, netip.Addr{}); err != nil || address != "bob@example.org" {
		t.Fatalf("check = %q, %v", address, err)
	}
	// A refused password keeps the link.
	var rejected *mailadmin.ErrRejected
	if err := f.set(token, "short"); !errors.As(err, &rejected) {
		t.Fatalf("short: %v", err)
	}
	if err := f.set(token, "epsk_not-a-password"); !errors.As(err, &rejected) {
		t.Fatalf("looks like a send key: %v", err)
	}
	if f.sessionsOf(f.bobID) == 0 || f.sessionsOf(f.adminID) == 0 {
		t.Fatal("a refused password ended sessions")
	}

	sessionsBefore := len(f.store.sessions)
	if err := f.set(token, "Bob-password-2"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if f.mox.SignsIn("bob@example.org", "Bob-password-1") || !f.mox.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("the server's password didn't change")
	}
	if n := f.sessionsOf(f.bobID); n != 0 {
		t.Errorf("bob still has %d sessions", n)
	}
	if n := f.sessionsOf(f.adminID); n != 0 {
		t.Errorf("the administrator, holding bob's mailbox too, still has %d sessions", n)
	}
	if len(f.store.sessions) >= sessionsBefore {
		t.Error("setting the password made a session")
	}
	if got, err := f.store.GetAssistantConnection(ctx, f.bobID, assistant.ID); err != nil || got.RevokedAt == nil {
		t.Errorf("assistant connection = %+v, %v; want revoked", got, err)
	}

	// Used once.
	if err := f.set(token, "Bob-password-3"); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("second use: %v", err)
	}
	if _, err := f.svc.SetPasswordLinkAddress(ctx, token, netip.Addr{}); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("check after use: %v", err)
	}
}

func TestSetPasswordLink_Expires(t *testing.T) {
	f := newSetPasswordFixture(t)
	token := f.send(t)
	f.svc.now = func() time.Time { return time.Now().Add(72*time.Hour + time.Minute) }
	if _, err := f.svc.SetPasswordLinkAddress(context.Background(), token, netip.Addr{}); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("check: %v", err)
	}
	if err := f.set(token, "Bob-password-2"); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("set: %v", err)
	}
	if !f.mox.SignsIn("bob@example.org", "Bob-password-1") {
		t.Error("an expired link changed the password")
	}
}

func TestSetPasswordLink_ResendCancelsTheOpenOne(t *testing.T) {
	f := newSetPasswordFixture(t)
	first := f.send(t)
	second := f.send(t)
	if err := f.set(first, "Bob-password-2"); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("first link after a resend: %v", err)
	}
	if err := f.set(second, "Bob-password-2"); err != nil {
		t.Errorf("second link: %v", err)
	}
}

// The mail server not answering leaves the link for another try.
func TestSetPasswordLink_ServerDownKeepsTheLink(t *testing.T) {
	f := newSetPasswordFixture(t)
	token := f.send(t)
	f.mox.SetDown(true)
	var unavailable *mailadmin.ErrUnavailable
	if err := f.set(token, "Bob-password-2"); !errors.As(err, &unavailable) {
		t.Fatalf("server down: %v", err)
	}
	f.mox.SetDown(false)
	if err := f.set(token, "Bob-password-2"); err != nil {
		t.Errorf("retry: %v", err)
	}
}

func TestSetPasswordLink_MailboxGone(t *testing.T) {
	f := newSetPasswordFixture(t)
	token := f.send(t)
	if err := f.moxc.AccountRemove(context.Background(), "bob@example.org"); err != nil {
		t.Fatal(err)
	}
	if err := f.set(token, "Bob-password-2"); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("got %v", err)
	}
}

func TestSendSetPasswordLink_Refusals(t *testing.T) {
	f := newSetPasswordFixture(t)
	ctx := context.Background()
	if err := f.svc.SendSetPasswordLink(ctx, f.bobID, "bob@example.org", "bob@example.net"); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("not an administrator: %v", err)
	}
	for _, sendTo := range []string{"", "not an address", "BOB@example.org"} {
		if err := f.svc.SendSetPasswordLink(ctx, f.adminID, "bob@example.org", sendTo); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("sendTo %q: %v", sendTo, err)
		}
	}
	if !f.svc.SetPasswordLinksAvailable("bob@example.org") {
		t.Error("not available on the bundled server with system mail")
	}
	// Not on the bundled server.
	if f.svc.SetPasswordLinksAvailable("carol@example.com") {
		t.Error("available off the bundled server")
	}
	if err := f.svc.SendSetPasswordLink(ctx, f.adminID, "carol@example.com", "bob@example.net"); !errors.Is(err, ErrSystemMailOff) {
		t.Errorf("off the bundled server: %v", err)
	}
	f.svc.mailer = nil
	if f.svc.SetPasswordLinksAvailable("bob@example.org") {
		t.Error("available without system mail")
	}
	if err := f.svc.SendSetPasswordLink(ctx, f.adminID, "bob@example.org", "bob@example.net"); !errors.Is(err, ErrSystemMailOff) {
		t.Errorf("without system mail: %v", err)
	}
}

// Both routes count only links that didn't work: a person retyping a
// password with a working link is never slowed down, a client guessing
// tokens is, and only that client.
func TestSetPasswordLink_CountsLinksThatDidntWork(t *testing.T) {
	f := newSetPasswordFixture(t)
	f.svc.linkLimit = NewLimiter(config.Limit{Attempts: 2, Window: time.Hour})
	token := f.send(t)
	ctx := context.Background()
	client := netip.MustParseAddr("192.0.2.7")
	for i := 0; i < 5; i++ {
		if _, err := f.svc.SetPasswordLinkAddress(ctx, token, client); err != nil {
			t.Fatalf("check %d with a working link: %v", i, err)
		}
		if err := f.svc.SetPasswordFromLink(ctx, SetPassword{Token: token, Password: "short", ClientIP: client}); errors.As(err, new(*ErrTooManyAttempts)) || err == nil {
			t.Fatalf("short password %d: %v", i, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := f.svc.SetPasswordLinkAddress(ctx, "wrong", client); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("wrong token %d: %v", i, err)
		}
	}
	var tooMany *ErrTooManyAttempts
	if _, err := f.svc.SetPasswordLinkAddress(ctx, token, client); !errors.As(err, &tooMany) || tooMany.RetryAfter <= 0 {
		t.Errorf("check past the limit: %v", err)
	}
	if err := f.svc.SetPasswordFromLink(ctx, SetPassword{Token: token, Password: "Bob-password-2", ClientIP: client}); !errors.As(err, &tooMany) {
		t.Errorf("set past the limit: %v", err)
	}
	// Another client isn't held back.
	if _, err := f.svc.SetPasswordLinkAddress(ctx, token, netip.MustParseAddr("192.0.2.8")); err != nil {
		t.Errorf("another client: %v", err)
	}
}

func TestSetPasswordLink_RefusedOnceTheMailboxIsSystem(t *testing.T) {
	f := newSetPasswordFixture(t)
	ctx := context.Background()
	token := f.send(t)
	account, err := f.moxc.AccountOf(ctx, "bob@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.moxc.SetSystem(ctx, account, true); err != nil {
		t.Fatal(err)
	}
	if err := f.set(token, "New-password-1"); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("got %v, want ErrLinkInvalid", err)
	}
	if f.sessionsOf(f.bobID) == 0 {
		t.Error("sessions ended although no password was set")
	}
}
