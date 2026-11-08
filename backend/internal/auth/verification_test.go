package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

var ipZero netip.Addr

func emailCodeFor(code string, expires time.Time) emailCode {
	return emailCode{hash: sha256.Sum256([]byte(code)), expires: expires}
}

// mailedCode reads the code from the last mail sent.
func mailedCode(t *testing.T, m *fakeMailer) string {
	t.Helper()
	sent := m.all()
	if len(sent) == 0 {
		t.Fatal("no mail sent")
	}
	_, after, ok := strings.Cut(sent[len(sent)-1].body, "Your code is ")
	if !ok {
		t.Fatalf("no code in %q", sent[len(sent)-1].body)
	}
	return strings.Fields(after)[0]
}

func TestVerify_EmailedCodeGoesToTheRecoveryAddressOnly(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	if err := f.svc.SendVerificationCode(ctx, f.userID, ipZero); err != nil {
		t.Fatal(err)
	}
	if sent := f.mailer.all(); len(sent) != 1 || sent[0].to != recoveryAddress {
		t.Fatalf("sent %+v", sent)
	}
	code := mailedCode(t, f.mailer)
	req := VerifyRequest{Action: ActionChangeRecovery, Method: MethodEmail, Secret: "000000"}
	if code == "000000" {
		req.Secret = "000001"
	}
	if _, err := f.svc.Verify(ctx, f.userID, req); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: %v", err)
	}
	req.Secret = code
	if _, err := f.svc.Verify(ctx, f.userID, req); err != nil {
		t.Fatalf("right code: %v", err)
	}
	if _, err := f.svc.Verify(ctx, f.userID, req); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("code used twice: %v", err)
	}
}

func TestVerify_NoCodeWithoutARecoveryAddress(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	f.store.mu.Lock()
	delete(f.store.recovery, f.userID)
	f.store.mu.Unlock()
	if err := f.svc.SendVerificationCode(ctx, f.userID, ipZero); !errors.Is(err, ErrNoRecoveryAddress) {
		t.Fatalf("got %v", err)
	}
	options, err := f.svc.VerificationOptions(ctx, f.userID, ActionChangePassword)
	if err != nil || slices.Contains(options.Methods, MethodEmail) {
		t.Fatalf("options %+v, %v", options, err)
	}
}

func TestVerify_CodeDiesAfterTooManyGuesses(t *testing.T) {
	var v verifications
	now := time.Now()
	v.setCode("u", emailCodeFor("123456", now.Add(time.Minute)))
	for range codeMaxTries {
		if v.checkCode("u", "000000", now) {
			t.Fatal("wrong code accepted")
		}
	}
	if v.checkCode("u", "123456", now) {
		t.Fatal("right code still worked after too many guesses")
	}
}

func TestVerify_GrantIsForOneActionAndOneUse(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangeRecovery, Method: MethodPassword, Secret: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangePassword(ctx, f.userID, f.session, PasswordChange{Grant: grant, New: "new-password-1"}); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("for another action: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, "someone-else", TwoFactorProof{Grant: grant}, "carol@example.org"); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("for another person: %v", err)
	}
	// A bad address can be corrected without verifying again.
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, TwoFactorProof{Grant: grant}, "not an address"); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("bad address: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, TwoFactorProof{Grant: grant}, "carol@example.org"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, TwoFactorProof{Grant: grant}, "dave@example.org"); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("used twice: %v", err)
	}
}

func TestVerify_GrantExpires(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangeRecovery, Method: MethodPassword, Secret: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.now = func() time.Time { return time.Now().Add(grantLifetime + time.Second) }
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, TwoFactorProof{Grant: grant}, "carol@example.org"); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("got %v", err)
	}
}

func TestVerify_EmailedCodeChangesThePasswordWithTheStoredCopy(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	if err := f.svc.SendVerificationCode(ctx, f.userID, ipZero); err != nil {
		t.Fatal(err)
	}
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangePassword, Method: MethodEmail, Secret: mailedCode(t, f.mailer)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangePassword(ctx, f.userID, f.session, PasswordChange{Grant: grant, New: "new-password-1"}); err != nil {
		t.Fatal(err)
	}
	if f.admin.current != "hunter2" {
		t.Fatalf("current sent: %q", f.admin.current)
	}
}

func TestVerify_StaleStoredCopyAsksForThePassword(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	user, _ := f.store.GetUserByID(ctx, f.userID)
	stale, err := f.svc.encryptor.Encrypt([]byte("changed-elsewhere"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpdateMailAccountCredentials(ctx, f.userID, user.PrimaryAccountID, MailAccount{IMAPSecretEncrypted: stale, CredentialStatus: CredentialStatusOK}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SendVerificationCode(ctx, f.userID, ipZero); err != nil {
		t.Fatal(err)
	}
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangePassword, Method: MethodEmail, Secret: mailedCode(t, f.mailer)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangePassword(ctx, f.userID, f.session, PasswordChange{Grant: grant, New: "new-password-1"}); !errors.Is(err, ErrPasswordNeeded) {
		t.Fatalf("got %v", err)
	}
	if f.admin.calls != 0 {
		t.Fatal("the stale password reached the mail server's management API")
	}
}

// An emailed code must not be able to remove the stronger factor.
func TestVerify_TurningTwoFactorOffTakesTheAuthenticator(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	secret, _, err := GenerateTOTPSecret("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := f.svc.encryptor.Encrypt([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertTwoFactorCredential(ctx, TwoFactorCredential{UserID: f.userID, TOTPSecretEncrypted: encrypted}); err != nil {
		t.Fatal(err)
	}
	options, err := f.svc.VerificationOptions(ctx, f.userID, ActionTwoFactorManage)
	if err != nil || !slices.Equal(options.Methods, []VerifyMethod{MethodAuthenticator}) {
		t.Fatalf("options %+v, %v", options, err)
	}
	if _, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodPassword, Secret: "hunter2"}); !errors.Is(err, ErrMethodNotAllowed) {
		t.Fatalf("password: %v", err)
	}
	if _, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodEmail, Secret: "123456"}); !errors.Is(err, ErrMethodNotAllowed) {
		t.Fatalf("email: %v", err)
	}
	// A grant for turning it on can't turn it off.
	on, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionTwoFactorOn, Method: MethodPassword, Secret: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DisableTwoFactor(ctx, f.userID, TwoFactorProof{Grant: on}); !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("grant for another action: %v", err)
	}
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionTwoFactorManage, Method: MethodAuthenticator, Secret: code})
	if err != nil {
		t.Fatalf("authenticator: %v", err)
	}
	if err := f.svc.DisableTwoFactor(ctx, f.userID, TwoFactorProof{Grant: grant}); err != nil {
		t.Fatalf("disable: %v", err)
	}
}
