package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// fakeIdentity is the bundled server's identity service, checking passwords
// against the fake mox, with what Eigenpost kept and ended.
type fakeIdentity struct {
	mu      sync.Mutex
	check   func(username, password string) bool
	fail    error // answers every grant with this when set
	next    int
	asked   []identity.PasswordRequest
	revoked []string
	kept    map[string]identity.Grant
}

func (f *fakeIdentity) PasswordGrant(ctx context.Context, req identity.PasswordRequest) (identity.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, req)
	if f.fail != nil {
		return identity.Grant{}, f.fail
	}
	if !f.check(req.Username, req.Password) {
		return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrCredentials)
	}
	f.next++
	return identity.Grant{
		AccessToken:  fmt.Sprintf("access-%d", f.next),
		Expiry:       time.Now().Add(15 * time.Minute),
		RefreshToken: fmt.Sprintf("eprt_%d", f.next),
		SessionID:    fmt.Sprintf("sid-%d", f.next),
		Email:        req.Username,
	}, nil
}

func (f *fakeIdentity) Revoke(ctx context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, sessionID)
	return nil
}

func (f *fakeIdentity) Keep(accountID string, g identity.Grant) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kept == nil {
		f.kept = map[string]identity.Grant{}
	}
	f.kept[accountID] = g
}

func (f *fakeIdentity) revokedSessions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.revoked...)
}

// identityFixture is the bundled fixture with its identity service set up
// and bob@example.org on the fake mox.
type identityFixture struct {
	*bundledFixture
	id *fakeIdentity
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	f := &identityFixture{bundledFixture: newBundledFixture(t)}
	f.id = &fakeIdentity{check: f.mox.SignsIn}
	WithIdentity(f.id)(f.svc)
	if err := f.moxc.CreateMailbox(context.Background(), "bob@example.org", "Bob-password-1"); err != nil {
		t.Fatal(err)
	}
	return f
}

// primary returns userID's primary account as stored.
func (f *identityFixture) primary(t *testing.T, userID string) MailAccount {
	t.Helper()
	ctx := context.Background()
	user, err := f.store.GetUserByID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	account, err := f.store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
	if err != nil {
		t.Fatal(err)
	}
	return account
}

// assertSession checks that account signs in with the session sid and holds
// no password.
func (f *identityFixture) assertSession(t *testing.T, account MailAccount, sid string) {
	t.Helper()
	if account.SignInKind != SignInEigenpost || account.IdentitySessionID != sid {
		t.Fatalf("account signs in as %q with session %q, want eigenpost with %q", account.SignInKind, account.IdentitySessionID, sid)
	}
	if account.IMAPSecretEncrypted != nil || account.SMTPSecretEncrypted != nil || account.SieveSecretEncrypted != nil {
		t.Fatal("the account still holds a password")
	}
	refresh, err := f.svc.keys.Open(account.IdentityRefreshEncrypted, IdentityRefreshColumn.AD(account.ID))
	if err != nil {
		t.Fatalf("the refresh token doesn't open: %v", err)
	}
	f.id.mu.Lock()
	kept := f.id.kept[account.ID]
	f.id.mu.Unlock()
	if string(refresh) != kept.RefreshToken || kept.SessionID != sid {
		t.Fatalf("stored refresh token %q, kept grant %+v", refresh, kept)
	}
}

func TestIdentitySignInStoresASessionAndNoPassword(t *testing.T) {
	f := newIdentityFixture(t)
	visitor := netip.MustParseAddr("203.0.113.9")
	ctx := WithSignInClient(context.Background(), SignInClient{Address: visitor, UserAgent: "TestBrowser"})

	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1", ClientIP: visitor})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	account := f.primary(t, login.Session.UserID)
	f.assertSession(t, account, "sid-1")
	if account.SMTPHost == nil || *account.SMTPUsername != "bob@example.org" {
		t.Errorf("the SMTP server isn't stored: %+v", account)
	}
	if asked := f.id.asked[0]; asked.Username != "bob@example.org" || asked.ClientIP != visitor || asked.UserAgent != "TestBrowser" {
		t.Errorf("grant asked as %+v", asked)
	}
	summaries, err := f.svc.ListAccounts(ctx, login.Session.UserID)
	if err != nil || len(summaries) != 1 || summaries[0].SignIn != SignInEigenpost {
		t.Fatalf("summaries = %+v, %v", summaries, err)
	}
	if has, err := f.svc.HasPassword(ctx, login.Session.UserID); err != nil || !has {
		t.Errorf("HasPassword = %v, %v; an eigenpost mailbox has one", has, err)
	}

	// Signing in again replaces the session and ends the old one.
	if _, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"}); err != nil {
		t.Fatalf("second Login: %v", err)
	}
	f.assertSession(t, f.primary(t, login.Session.UserID), "sid-2")
	if revoked := f.id.revokedSessions(); len(revoked) != 1 || revoked[0] != "sid-1" {
		t.Errorf("revoked %v, want the first session", revoked)
	}
}

func TestIdentitySignInRefusals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
		fail     error
		check    func(t *testing.T, err error)
	}{
		{"wrong password", "Bob-wrong", nil, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v, want invalid credentials", err)
			}
		}},
		{"system mailbox", "Bob-password-1", fmt.Errorf("fake: %w", identity.ErrSystem), func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v, want invalid credentials", err)
			}
		}},
		{"service's limit", "Bob-password-1", &identity.TooManyAttemptsError{RetryAfter: time.Minute}, func(t *testing.T, err error) {
			var tooMany *ErrTooManyAttempts
			if !errors.As(err, &tooMany) || tooMany.RetryAfter != time.Minute {
				t.Fatalf("err = %v, want too many attempts", err)
			}
		}},
		{"service down", "Bob-password-1", fmt.Errorf("fake: %w", identity.ErrUnavailable), func(t *testing.T, err error) {
			var unavailable *imap.ErrUnavailable
			if !errors.As(err, &unavailable) {
				t.Fatalf("err = %v, want the mail server unavailable", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentityFixture(t)
			f.id.fail = tc.fail
			_, err := f.svc.Login(context.Background(), LoginRequest{Email: "bob@example.org", Password: tc.password})
			tc.check(t, err)
			if _, err := f.store.FindUserBySignInAddress(context.Background(), "bob@example.org"); !errors.Is(err, ErrUserNotFound) {
				t.Errorf("a refused sign-in stored a user: %v", err)
			}
		})
	}
}

// A person who signed in with their password before the identity service was
// set up moves to tokens at their next sign-in.
func TestIdentitySignInMovesAPasswordAccount(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	f.svc.identity = nil
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	if account := f.primary(t, login.Session.UserID); account.SignInKind != SignInPassword || account.IMAPSecretEncrypted == nil {
		t.Fatalf("without the identity service: %+v", account)
	}

	f.svc.identity = f.id
	if _, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"}); err != nil {
		t.Fatal(err)
	}
	f.assertSession(t, f.primary(t, login.Session.UserID), "sid-1")

	// Without the service again, the account keeps its password once more.
	f.svc.identity = nil
	if _, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"}); err != nil {
		t.Fatal(err)
	}
	account := f.primary(t, login.Session.UserID)
	if account.SignInKind != SignInPassword || account.IdentityRefreshEncrypted != nil || account.IdentitySessionID != "" {
		t.Fatalf("back without the service: %+v", account)
	}
	stored, err := f.svc.keys.Open(account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID))
	if err != nil || string(stored) != "Bob-password-1" {
		t.Fatalf("stored password %q, %v", stored, err)
	}
}

func TestIdentityAccountAddedAndRemoved(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	summary, err := f.svc.AddAccount(ctx, f.adminID, AccountConfig{
		IMAP: IMAPConnectionConfig{Host: "imap.example.org", Port: 993, TLSMode: imap.TLSModeTLS, Username: "bob@example.org", Secret: "Bob-password-1"},
		SMTP: &SMTPConnectionConfig{Host: "smtp.example.org", Port: 465, TLSMode: imap.TLSModeTLS, Username: "bob@example.org", Secret: "Bob-password-1"},
	})
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}
	if summary.SignIn != SignInEigenpost {
		t.Errorf("SignIn = %q", summary.SignIn)
	}
	account, err := f.store.GetMailAccount(ctx, f.adminID, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.assertSession(t, account, "sid-1")

	var invalid *ErrInvalidAccount
	if _, err := f.svc.AddAccount(ctx, f.adminID, AccountConfig{
		IMAP: IMAPConnectionConfig{Host: "imap.example.org", Port: 993, TLSMode: imap.TLSModeTLS, Username: "bob@example.org", Secret: "Bob-wrong"},
	}); !errors.As(err, &invalid) {
		t.Fatalf("a wrong password: %v", err)
	}

	if err := f.svc.RemoveAccount(ctx, f.adminID, summary.ID); err != nil {
		t.Fatal(err)
	}
	if revoked := f.id.revokedSessions(); len(revoked) != 1 || revoked[0] != "sid-1" {
		t.Errorf("revoked %v, want the removed account's session", revoked)
	}
}

// A refused refresh marks the account; the new password trades for a new
// session, and a wrong one counts as refused.
func TestIdentityMailPassword(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID
	account := f.primary(t, userID)
	if err := f.store.SetMailAccountCredentialStatus(ctx, userID, account.ID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatal(err)
	}
	if err := f.moxc.SetMailboxPassword(ctx, "bob@example.org", "Bob-password-2"); err != nil {
		t.Fatal(err)
	}

	if err := f.svc.ChangeMailPassword(ctx, userID, account.ID, "Bob-password-1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("the old password: %v", err)
	}
	if err := f.svc.ChangeMailPassword(ctx, userID, account.ID, "Bob-password-2"); err != nil {
		t.Fatalf("the new password: %v", err)
	}
	moved := f.primary(t, userID)
	f.assertSession(t, moved, "sid-2")
	if moved.CredentialStatus != CredentialStatusOK {
		t.Errorf("status = %q", moved.CredentialStatus)
	}

	f.id.fail = fmt.Errorf("fake: %w", identity.ErrUnavailable)
	var unavailable *imap.ErrUnavailable
	if err := f.svc.ChangeMailPassword(ctx, userID, account.ID, "Bob-password-2"); !errors.As(err, &unavailable) {
		t.Fatalf("service down: %v", err)
	}
}

// A password change for a mailbox signing in with tokens is made as the
// bundled server's administrator, never needs the stored password, and gets
// the account a new session.
func TestIdentityPasswordChange(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID
	grant, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPassword, Secret: "Bob-password-1"})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	// The verification's own password is never what changes it.
	f.svc.verifications.mu.Lock()
	for token, g := range f.svc.verifications.grants {
		g.password = nil
		f.svc.verifications.grants[token] = g
	}
	f.svc.verifications.mu.Unlock()
	if err := f.svc.ChangePassword(ctx, userID, login.Session.Token, PasswordChange{Grant: grant, New: "Bob-password-2"}); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if f.mox.SignsIn("bob@example.org", "Bob-password-1") || !f.mox.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("the server's password didn't change")
	}
	// One administrator call made the mailbox, the other changed it.
	if f.mox.Calls("SetPassword") != 2 || f.mox.Calls("account.SetPassword") != 0 {
		t.Errorf("admin SetPassword %d, account SetPassword %d; want the administrator's", f.mox.Calls("SetPassword"), f.mox.Calls("account.SetPassword"))
	}
	f.assertSession(t, f.primary(t, userID), "sid-2")
}

// A reset on the bundled server sets the password as its administrator even
// when the stored copy is out of date, then signs everyone holding the
// mailbox out.
func TestIdentityReset(t *testing.T) {
	f := newIdentityFixture(t)
	mailer := &fakeMailer{}
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID
	if err := f.store.SetRecoveryAddress(ctx, userID, "bob@example.net"); err != nil {
		t.Fatal(err)
	}
	// The administrator holds bob's mailbox too, with a password.
	if _, err := f.store.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: f.adminID, IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "bob@example.org", IMAPSecretEncrypted: []byte{1},
	}); err != nil {
		t.Fatal(err)
	}
	account := f.primary(t, userID)
	if err := f.store.SetMailAccountCredentialStatus(ctx, userID, account.ID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatal(err)
	}

	f.svc.sendResetLink(ctx, "bob@example.org", netip.Addr{})
	token := mailer.token(t)
	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "Bob-password-3"}); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if !f.mox.SignsIn("bob@example.org", "Bob-password-3") {
		t.Error("the server's password didn't change")
	}
	f.assertSession(t, f.primary(t, userID), "sid-2")
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	for _, s := range f.store.sessions {
		if s.UserID == userID || s.UserID == f.adminID {
			t.Errorf("user %s keeps a session", s.UserID)
		}
	}
}
