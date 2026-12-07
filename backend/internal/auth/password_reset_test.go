package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/pquerna/otp/totp"
)

type sentMail struct{ to, subject, body string }

type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
}

func (m *fakeMailer) SendSystemMail(_ context.Context, to string, msg SystemMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sentMail{to, msg.Subject, msg.Text()})
	return nil
}

func (m *fakeMailer) all() []sentMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]sentMail(nil), m.sent...)
}

// token reads the token from the last link mailed.
func (m *fakeMailer) token(t *testing.T) string {
	t.Helper()
	sent := m.all()
	if len(sent) == 0 {
		t.Fatal("no mail sent")
	}
	_, after, ok := strings.Cut(sent[len(sent)-1].body, "#token=")
	if !ok {
		t.Fatalf("no link in %q", sent[len(sent)-1].body)
	}
	return strings.Fields(after)[0]
}

const recoveryAddress = "bob@example.net"

type resetFixture struct {
	*changeFixture
	mailer *fakeMailer
}

// newResetFixture is alice, signed in twice, with a confirmed recovery address.
func newResetFixture(t *testing.T) *resetFixture {
	t.Helper()
	f := &resetFixture{changeFixture: newChangeFixture(t), mailer: &fakeMailer{}}
	WithSystemMail(f.mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	if err := f.store.SetRecoveryAddress(context.Background(), f.userID, recoveryAddress); err != nil {
		t.Fatal(err)
	}
	return f
}

// requestLink runs the work behind "forgot password" for alice, in the foreground.
func (f *resetFixture) requestLink() {
	f.svc.sendResetLink(context.Background(), "alice@example.com", netip.Addr{})
}

func (f *resetFixture) reset(token, next, code string) error {
	return f.svc.ResetPassword(context.Background(), PasswordReset{Token: token, New: next, Code: code})
}

func (f *resetFixture) updateUser(t *testing.T, change func(*User)) {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u := f.store.users[f.userID]
	change(&u)
	f.store.users[f.userID] = u
}

func TestReset_Works(t *testing.T) {
	f := newResetFixture(t)
	f.requestLink()
	sent := f.mailer.all()
	if len(sent) != 1 || sent[0].to != recoveryAddress || !strings.Contains(sent[0].body, "https://mail.example.com/reset-password#token=") {
		t.Fatalf("mail: %+v", sent)
	}
	token := f.mailer.token(t)

	if err := f.reset(token, "new-password-1", ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if f.admin.current != "hunter2" || f.admin.next != "new-password-1" {
		t.Fatalf("server call: %+v", f.admin)
	}
	if got := f.storedPassword(t); got != "new-password-1" {
		t.Fatalf("stored password is %q", got)
	}
	if f.sessionExists(f.session) || f.sessionExists(f.other) {
		t.Fatal("a session is still there")
	}
	sent = f.mailer.all()
	if notice := sent[len(sent)-1]; notice.to != "alice@example.com" || notice.subject != "Your password was reset" {
		t.Fatalf("notice: %+v", notice)
	}
	if err := f.reset(token, "new-password-2", ""); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("second use: %v", err)
	}
}

// Every reason not to send answers the same to the person asking, and sends nothing.
func TestReset_NothingSent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *resetFixture)
	}{
		{"no recovery address", func(t *testing.T, f *resetFixture) {
			f.store.mu.Lock()
			delete(f.store.recovery, f.userID)
			f.store.mu.Unlock()
		}},
		{"an Eigenpost administrator", func(t *testing.T, f *resetFixture) { f.updateUser(t, func(u *User) { u.IsAdministrator = true }) }},
		{"an account that can manage others", func(t *testing.T, f *resetFixture) { f.admin.power = true }},
		{"the stored password is out of date", func(t *testing.T, f *resetFixture) {
			user, _ := f.store.GetUserByID(context.Background(), f.userID)
			f.store.mu.Lock()
			account := f.store.mailAccounts[user.PrimaryAccountID]
			account.CredentialStatus = CredentialStatusNeedsUpdate
			f.store.mailAccounts[user.PrimaryAccountID] = account
			f.store.mu.Unlock()
		}},
		{"the mail server refuses the stored password", func(t *testing.T, f *resetFixture) {
			ctx := context.Background()
			user, _ := f.store.GetUserByID(ctx, f.userID)
			stale, err := f.svc.keys.Seal([]byte("changed-elsewhere"), IMAPSecretColumn.AD(user.PrimaryAccountID))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.store.UpdateMailAccountCredentials(ctx, f.userID, user.PrimaryAccountID, MailAccount{IMAPSecretEncrypted: stale, CredentialStatus: CredentialStatusOK}); err != nil {
				t.Fatal(err)
			}
		}},
		{"no way to change passwords there", func(t *testing.T, f *resetFixture) {
			WithMailAdmin(func(string) MailAdmin { return nil })(f.svc)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			tc.setup(t, f)
			f.requestLink()
			if sent := f.mailer.all(); len(sent) != 0 {
				t.Fatalf("sent %+v", sent)
			}
		})
	}
	t.Run("an unknown address", func(t *testing.T) {
		f := newResetFixture(t)
		f.svc.sendResetLink(context.Background(), "nobody@example.com", netip.Addr{})
		if sent := f.mailer.all(); len(sent) != 0 {
			t.Fatalf("sent %+v", sent)
		}
	})
}

func TestReset_AnswersAtOnceAndSendsLater(t *testing.T) {
	f := newResetFixture(t)
	if err := f.svc.RequestPasswordReset(context.Background(), "Alice@Example.com", netip.Addr{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RequestPasswordReset(context.Background(), "nobody@example.com", netip.Addr{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(f.mailer.all()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sent := f.mailer.all(); len(sent) != 1 || sent[0].to != recoveryAddress {
		t.Fatalf("sent %+v", sent)
	}
}

func TestReset_RequestsAreLimitedPerAddress(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	for i := range resetAddressLimit.Attempts {
		if err := f.svc.RequestPasswordReset(ctx, "nobody@example.com", netip.MustParseAddr("192.0.2.1")); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	var tooMany *ErrTooManyAttempts
	if err := f.svc.RequestPasswordReset(ctx, "nobody@example.com", netip.MustParseAddr("192.0.2.2")); !errors.As(err, &tooMany) {
		t.Fatalf("got %v", err)
	} // The same client asking for another address is still let through.
	if err := f.svc.RequestPasswordReset(ctx, "other@example.com", netip.MustParseAddr("192.0.2.1")); err != nil {
		t.Fatalf("another address: %v", err)
	}
}

// A refusal that the person can fix leaves the link working.
func TestReset_FixableRefusalsKeepTheLink(t *testing.T) {
	f := newResetFixture(t)
	f.requestLink()
	token := f.mailer.token(t)

	f.admin.err = &mailadmin.ErrRejected{Reason: "too short"}
	var rejected *mailadmin.ErrRejected
	if err := f.reset(token, "a", ""); !errors.As(err, &rejected) {
		t.Fatalf("rejected: %v", err)
	}
	f.admin.err = nil
	if err := f.reset(token, "new-password-1", ""); err != nil {
		t.Fatalf("after a rejected password: %v", err)
	}
}

func TestReset_NeedsTheSecondFactor(t *testing.T) {
	f := newResetFixture(t)
	secret, _, err := GenerateTOTPSecret("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := f.svc.keys.Seal([]byte(secret), TOTPSecretColumn.AD(f.userID))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertTwoFactorCredential(context.Background(), TwoFactorCredential{UserID: f.userID, TOTPSecretEncrypted: encrypted}); err != nil {
		t.Fatal(err)
	}
	f.requestLink()
	token := f.mailer.token(t)

	if err := f.reset(token, "new-password-1", ""); !errors.Is(err, ErrResetCodeRequired) {
		t.Fatalf("no code: %v", err)
	}
	if err := f.reset(token, "new-password-1", "000000"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if f.admin.calls != 0 {
		t.Fatal("the password changed without the code")
	}
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.reset(token, "new-password-1", code); err != nil {
		t.Fatalf("right code: %v", err)
	}
}

func TestRecoveryAddress_ChangeAndConfirm(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	verified := func() TwoFactorProof {
		t.Helper()
		grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangeRecovery, Method: MethodPassword, Secret: "hunter2"})
		if err != nil {
			t.Fatal(err)
		}
		return TwoFactorProof{Grant: grant}
	}
	proof := verified()

	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, TwoFactorProof{}, "carol@example.org"); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("not verified: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, proof, "alice@example.com"); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("own mailbox: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, proof, "not an address"); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("malformed: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, proof, "Carol@Example.org"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if sent := f.mailer.all(); len(sent) != 1 || sent[0].to != "carol@example.org" || !strings.Contains(sent[0].body, "/confirm-recovery#token=") {
		t.Fatalf("mail: %+v", sent)
	}
	state, err := f.svc.RecoveryAddress(ctx, f.userID)
	if err != nil || state.Address != "b***@example.net" || state.Pending != "c***@example.org" {
		t.Fatalf("before confirming: %+v %v", state, err)
	}
	token := f.mailer.token(t)
	if err := f.svc.ConfirmRecoveryAddress(ctx, token, TwoFactorProof{}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	state, err = f.svc.RecoveryAddress(ctx, f.userID)
	if err != nil || state.Address != "c***@example.org" || state.Pending != "" {
		t.Fatalf("after confirming: %+v %v", state, err)
	}
	if err := f.svc.ConfirmRecoveryAddress(ctx, token, TwoFactorProof{}); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("second use: %v", err)
	}
}

func TestRecoveryAddress_NeedsSystemMail(t *testing.T) {
	f := newChangeFixture(t)
	if _, err := f.svc.RecoveryAddress(context.Background(), f.userID); !errors.Is(err, ErrSystemMailOff) {
		t.Fatalf("got %v", err)
	}
	if f.svc.PasswordResetAvailable() {
		t.Fatal("reset available without system mail")
	}
}
