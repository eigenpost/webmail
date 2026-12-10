package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
)

// emailFactorFixture is the server factor fixture whose account also has the
// emailed code, the right one 654321.
func emailFactorFixture(t *testing.T) (*identityFixture, *[]identity.FactorRequest) {
	t.Helper()
	f, asked := serverFactorFixture(t)
	f.id.emailHint = "b***@example.net"
	others := f.id.factorGrant
	f.id.factorGrant = func(req identity.FactorRequest) (identity.Grant, error) {
		if req.Method != identity.MethodEmail {
			return others(req)
		}
		*asked = append(*asked, req)
		if req.FactorToken != "ft-bob@example.org" {
			return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrCredentials)
		}
		if req.Code != "654321" {
			return identity.Grant{}, fmt.Errorf("fake: %w", identity.ErrFactor)
		}
		return f.id.grantFor("bob@example.org"), nil
	}
	return f, asked
}

func pendingEmailLogin(t *testing.T, f *identityFixture) *ErrTwoFactorRequired {
	t.Helper()
	_, err := f.svc.Login(context.Background(), LoginRequest{Email: "bob@example.org", Password: "Bob-password-1", Origin: "https://mail.example.org"})
	var need *ErrTwoFactorRequired
	if !errors.As(err, &need) {
		t.Fatalf("Login: err = %v, want two-factor required", err)
	}
	return need
}

func TestServerFactorByEmail(t *testing.T) {
	f, asked := emailFactorFixture(t)
	ctx := context.Background()

	need := pendingEmailLogin(t, f)
	if strings.Join(need.Factors, ",") != "totp,passkey,email,recovery" || need.EmailHint != "b***@example.net" {
		t.Fatalf("asked for %v, hint %q", need.Factors, need.EmailHint)
	}
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); err != nil {
		t.Fatalf("SendTwoFactorEmail: %v", err)
	}
	// Sending again, as the person may, keeps the same sign-in.
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); err != nil {
		t.Fatalf("sending again: %v", err)
	}
	f.id.mu.Lock()
	sends := slices.Clone(f.id.emailSends)
	f.id.mu.Unlock()
	if !slices.Equal(sends, []string{"ft-bob@example.org", "ft-bob@example.org"}) {
		t.Errorf("codes mailed for %v", sends)
	}

	if _, err := f.svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, "000000", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong code: err = %v", err)
	}
	result, err := f.svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, " 654321 ", clientIP)
	if err != nil || result.Session.Token == "" {
		t.Fatalf("right code: %+v, %v", result, err)
	}
	if got := (*asked)[len(*asked)-1]; got.Method != identity.MethodEmail || got.Code != "654321" || got.ClientIP != clientIP {
		t.Errorf("factor grant asked %+v", got)
	}
	// The pending sign-in is used up, for sending too.
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("send after signing in: err = %v", err)
	}
	if err := f.svc.SendTwoFactorEmail(ctx, "unknown", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown pending sign-in: err = %v", err)
	}
}

func TestServerFactorByEmailRefusals(t *testing.T) {
	f, _ := emailFactorFixture(t)
	ctx := context.Background()

	// The mail server's sending limit: the sign-in goes on.
	need := pendingEmailLogin(t, f)
	f.id.sendErr = &identity.TooManyCodesError{RetryAfter: 45 * time.Second}
	var tooMany *ErrTooManyAttempts
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); !errors.As(err, &tooMany) || tooMany.RetryAfter != 45*time.Second {
		t.Fatalf("past the sending limit: err = %v", err)
	}
	if _, err := f.svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, "654321", clientIP); err != nil {
		t.Fatalf("a code sent before still works: %v", err)
	}

	// The mail server ended the sign-in: it starts again.
	need = pendingEmailLogin(t, f)
	f.id.sendErr = fmt.Errorf("fake: %w", identity.ErrCredentials)
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("ended by the server: err = %v", err)
	}
	f.id.sendErr = nil
	if _, err := f.svc.CompleteTwoFactorEmail(ctx, need.PendingLoginToken, "654321", clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("after the server ended it: err = %v", err)
	}

	// Without the email factor nothing is mailed.
	f.id.emailHint = ""
	need = pendingEmailLogin(t, f)
	if err := f.svc.SendTwoFactorEmail(ctx, need.PendingLoginToken, clientIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("no email factor: err = %v", err)
	}
	if need.EmailHint != "" {
		t.Errorf("hint %q without an email factor", need.EmailHint)
	}
}

// recoveryFixture is bob signed in on the bundled server with a confirmed
// recovery address, the email factor, and system mail.
type recoveryFixture struct {
	*identityFixture
	mailer   *fakeMailer
	userID   string
	required bool
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	f := &recoveryFixture{identityFixture: newIdentityFixture(t), mailer: &fakeMailer{}, required: true}
	WithSystemMail(f.mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	WithSecondFactorRequired(func(ctx context.Context, address string) (bool, error) {
		return f.required && address == "bob@example.org", nil
	})(f.svc)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	f.userID = login.Session.UserID
	if err := f.store.SetRecoveryAddress(ctx, f.userID, "bob@example.net"); err != nil {
		t.Fatal(err)
	}
	f.id.factors = identity.FactorList{Factors: []identity.Factor{{ID: 11, Type: identity.MethodEmail, Name: "b***@example.net"}}}
	return f
}

func (f *recoveryFixture) grant() TwoFactorProof {
	token := fmt.Sprintf("grant-%d", time.Now().UnixNano())
	f.svc.verifications.addGrant(token, grant{userID: f.userID, action: ActionChangeRecovery, expires: f.svc.now().Add(time.Minute)}, f.svc.now())
	return TwoFactorProof{Grant: token}
}

func TestRecoveryAddressChangeAndTheEmailFactor(t *testing.T) {
	f := newRecoveryFixture(t)
	ctx := context.Background()

	// With a confirmed recovery address, codes go there, whatever is asked.
	address, confirmed, err := f.svc.EmailFactorAddress(ctx, f.userID, "carol@example.net")
	if err != nil || address != "bob@example.net" || !confirmed {
		t.Fatalf("EmailFactorAddress = %q %v, %v", address, confirmed, err)
	}

	// The only factor, where one is required: refused before any link.
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, f.grant(), "carol@example.net"); !errors.Is(err, ErrLastFactor) {
		t.Fatalf("only factor: err = %v, want ErrLastFactor", err)
	}
	if sent := f.mailer.all(); len(sent) != 0 {
		t.Fatalf("mail sent: %+v", sent)
	}

	// Not required: the change goes on, and confirming it removes the factor.
	f.required = false
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, f.grant(), "carol@example.net"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if err := f.svc.ConfirmRecoveryAddress(ctx, f.mailer.token(t), TwoFactorProof{}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	f.id.mu.Lock()
	removed := slices.Clone(f.id.removed)
	f.id.mu.Unlock()
	if !slices.Equal(removed, []int64{11}) {
		t.Errorf("removed %v, want the email factor", removed)
	}
	if address, _, err := f.store.GetRecoveryAddress(ctx, f.userID); err != nil || address != "carol@example.net" {
		t.Errorf("after confirming: %q, %v", address, err)
	}
}

func TestRecoveryAddressChangeWithOtherFactors(t *testing.T) {
	f := newRecoveryFixture(t)
	ctx := context.Background()
	f.id.factors.Factors = append(f.id.factors.Factors, identity.Factor{ID: 3, Type: identity.MethodTOTP, Name: "Phone"})

	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, f.grant(), "carol@example.net"); err != nil {
		t.Fatalf("change with another factor: %v", err)
	}
	// The removal failing leaves the new address standing.
	f.id.removeErr = fmt.Errorf("fake: %w", identity.ErrUnavailable)
	if err := f.svc.ConfirmRecoveryAddress(ctx, f.mailer.token(t), TwoFactorProof{}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if address, _, err := f.store.GetRecoveryAddress(ctx, f.userID); err != nil || address != "carol@example.net" {
		t.Errorf("after confirming: %q, %v", address, err)
	}

	// The factors can't be read: nothing is sent.
	f.id.listErr = fmt.Errorf("fake: %w", identity.ErrUnavailable)
	if err := f.svc.ChangeRecoveryAddress(ctx, f.userID, f.grant(), "dave@example.net"); err == nil {
		t.Error("change without the factors read: no error")
	}
}

// Without a recovery address, the email factor's address is the person's to
// give, and finishing makes it their recovery address.
func TestEmailFactorAtANewAddress(t *testing.T) {
	f := newIdentityFixture(t)
	mailer := &fakeMailer{}
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	ctx := context.Background()
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	userID := login.Session.UserID

	for _, requested := range []string{"", "not an address", "bob@example.org", "BOB@example.org"} {
		if _, _, err := f.svc.EmailFactorAddress(ctx, userID, requested); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("%q: err = %v, want ErrInvalidAddress", requested, err)
		}
	}
	address, confirmed, err := f.svc.EmailFactorAddress(ctx, userID, " Carol@Example.net ")
	if err != nil || address != "carol@example.net" || confirmed {
		t.Fatalf("EmailFactorAddress = %q %v, %v", address, confirmed, err)
	}

	// A change asked for before is cancelled: its link no longer works.
	proof := TwoFactorProof{Grant: "g-recovery"}
	f.svc.verifications.addGrant(proof.Grant, grant{userID: userID, action: ActionChangeRecovery, expires: f.svc.now().Add(time.Minute)}, f.svc.now())
	if err := f.svc.ChangeRecoveryAddress(ctx, userID, proof, "dave@example.net"); err != nil {
		t.Fatal(err)
	}
	link := mailer.token(t)
	if err := f.svc.AdoptRecoveryAddress(ctx, userID, address); err != nil {
		t.Fatalf("AdoptRecoveryAddress: %v", err)
	}
	if got, ok, err := f.store.GetRecoveryAddress(ctx, userID); err != nil || !ok || got != "carol@example.net" {
		t.Fatalf("recovery address %q %v, %v", got, ok, err)
	}
	if pending, ok, _ := f.store.PendingRecoveryAddress(ctx, userID, f.svc.now()); ok {
		t.Errorf("a change still waits: %q", pending)
	}
	if err := f.svc.ConfirmRecoveryAddress(ctx, link, TwoFactorProof{}); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("the older link: err = %v, want ErrLinkInvalid", err)
	}
	// The mailbox hears of it, as when a link confirms the first address.
	sent := mailer.all()
	if last := sent[len(sent)-1]; last.to != "bob@example.org" {
		t.Errorf("notice went to %q", last.to)
	}
}

// The bundled server checks the reset's code; an emailed code never counts.
func TestIdentityResetChecksTheServersFactor(t *testing.T) {
	f := newRecoveryFixture(t)
	ctx := context.Background()
	f.id.resetCheck = func(address, code string) error {
		switch {
		case address != "bob@example.org":
			return fmt.Errorf("fake: %w", identity.ErrNotFound)
		case code == "":
			return fmt.Errorf("fake: %w", identity.ErrCodeRequired)
		case code == "429":
			return &identity.TooManyAttemptsError{RetryAfter: 30 * time.Second}
		case code == "123456":
			return nil
		default:
			return fmt.Errorf("fake: %w", identity.ErrInvalidCode)
		}
	}
	f.svc.sendResetLink(ctx, "bob@example.org", netip.Addr{})
	token := f.mailer.token(t)

	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "Bob-password-3"}); !errors.Is(err, ErrResetCodeRequired) {
		t.Fatalf("no code: err = %v", err)
	}
	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "Bob-password-3", Code: "000000"}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: err = %v", err)
	}
	var tooMany *ErrTooManyAttempts
	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "Bob-password-3", Code: "429"}); !errors.As(err, &tooMany) || tooMany.RetryAfter != 30*time.Second {
		t.Fatalf("the server's limit: err = %v", err)
	}
	// A password too short is refused before the code is spent.
	f.id.mu.Lock()
	before := len(f.id.resetChecks)
	f.id.mu.Unlock()
	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "short", Code: "123456"}); err == nil {
		t.Fatal("short password: no error")
	}
	f.id.mu.Lock()
	after := len(f.id.resetChecks)
	f.id.mu.Unlock()
	if after != before {
		t.Errorf("the code was checked for a password refused anyway")
	}
	if f.mox.SignsIn("bob@example.org", "Bob-password-3") {
		t.Fatal("the password changed before the code was right")
	}

	if err := f.svc.ResetPassword(ctx, PasswordReset{Token: token, New: "Bob-password-3", Code: " 123456 "}); err != nil {
		t.Fatalf("right code: %v", err)
	}
	if !f.mox.SignsIn("bob@example.org", "Bob-password-3") {
		t.Error("the server's password didn't change")
	}
	f.id.mu.Lock()
	last := f.id.resetChecks[len(f.id.resetChecks)-1]
	f.id.mu.Unlock()
	if last != "bob@example.org 123456" {
		t.Errorf("last check %q", last)
	}
}

func TestIdentityResetRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check error
		want  func(error) bool
	}{
		{"no factor", nil, func(err error) bool { return err == nil }},
		{"needs an administrator", identity.ErrNeedsAdministrator, func(err error) bool { return errors.Is(err, ErrResetNeedsAdministrator) }},
		{"unknown to the server", identity.ErrNotFound, func(err error) bool {
			return err != nil && !errors.Is(err, ErrResetNeedsAdministrator) && !errors.Is(err, ErrInvalidCode)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRecoveryFixture(t)
			ctx := context.Background()
			f.id.resetCheck = func(address, code string) error {
				if tc.check == nil {
					return nil
				}
				return fmt.Errorf("fake: %w", tc.check)
			}
			f.svc.sendResetLink(ctx, "bob@example.org", netip.Addr{})
			if err := f.svc.ResetPassword(ctx, PasswordReset{Token: f.mailer.token(t), New: "Bob-password-3"}); !tc.want(err) {
				t.Errorf("err = %v", err)
			}
		})
	}
}
