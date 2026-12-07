package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

type fakeMailAdmin struct {
	err      error
	power    bool
	calls    int
	username string
	current  string
	next     string
}

func (f *fakeMailAdmin) DomainID(context.Context, mailadmin.Credential, string) (string, error) {
	return "", nil
}

func (f *fakeMailAdmin) AccountExists(context.Context, mailadmin.Credential, string, string) (bool, error) {
	return false, nil
}

func (f *fakeMailAdmin) CreateMailbox(context.Context, mailadmin.Credential, string, string, string) error {
	return errors.New("fakeMailAdmin: no mailboxes here")
}

func (f *fakeMailAdmin) HasAccountPower(context.Context, mailadmin.Credential) (bool, error) {
	return f.power, nil
}

func (f *fakeMailAdmin) ChangePassword(_ context.Context, username, current, next string) error {
	f.calls++
	f.username, f.current, f.next = username, current, next
	return f.err
}

type changeFixture struct {
	svc     *service
	store   *fakeStore
	admin   *fakeMailAdmin
	closer  *fakeCloser
	userID  string
	session string
	other   string
}

// newChangeFixture signs alice in twice, with the password hunter2.
func newChangeFixture(t *testing.T) *changeFixture {
	t.Helper()
	svc, store := newTestService(t, func(_ context.Context, cfg imap.SessionConfig) error {
		if cfg.Secret != "hunter2" {
			return errors.New("rejected")
		}
		return nil
	})
	admin, closer := &fakeMailAdmin{}, &fakeCloser{}
	svc.closer = closer
	svc.resetAddressLimit, svc.resetClientLimit = NewLimiter(resetAddressLimit), NewLimiter(resetClientLimit)
	svc.linkLimit = NewLimiter(badLinkLimit)
	WithMailAdmin(func(domain string) MailAdmin {
		if domain == "example.com" {
			return admin
		}
		return nil
	})(svc)
	first, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	second, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	return &changeFixture{svc, store, admin, closer, first.Session.UserID, first.Session.Token, second.Session.Token}
}

func (f *changeFixture) change(current, next string) error {
	ctx := context.Background()
	grant, err := f.svc.Verify(ctx, f.userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPassword, Secret: current})
	if err != nil {
		return err
	}
	return f.svc.ChangePassword(ctx, f.userID, f.session, PasswordChange{Grant: grant, New: next})
}

func (f *changeFixture) storedPassword(t *testing.T) string {
	t.Helper()
	user, err := f.store.GetUserByID(context.Background(), f.userID)
	if err != nil {
		t.Fatal(err)
	}
	account, err := f.store.GetMailAccount(context.Background(), f.userID, user.PrimaryAccountID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.svc.keys.Open(account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID))
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

func (f *changeFixture) sessionExists(token string) bool {
	_, err := f.store.GetSession(context.Background(), token)
	return err == nil
}

func TestChangePassword_UpdatesEverythingAndKeepsThisSession(t *testing.T) {
	f := newChangeFixture(t)
	if err := f.change("hunter2", "new-password-1"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if f.admin.current != "hunter2" || f.admin.next != "new-password-1" || f.admin.username == "" {
		t.Fatalf("server call: %+v", f.admin)
	}
	if got := f.storedPassword(t); got != "new-password-1" {
		t.Fatalf("stored password is %q", got)
	}
	if at, err := f.svc.PasswordChangedAt(context.Background(), f.userID); err != nil || at == nil {
		t.Fatalf("changed at: %v, %v", at, err)
	}
	if !f.sessionExists(f.session) {
		t.Fatal("this session ended")
	}
	if f.sessionExists(f.other) {
		t.Fatal("the other session is still there")
	}
	if len(f.closer.accounts) != 1 {
		t.Fatalf("connections closed for %v", f.closer.accounts)
	}
}

func TestChangePassword_SMTPSecretFollowsOnlyIfItWasTheSamePassword(t *testing.T) {
	ctx := context.Background()
	f := newChangeFixture(t)
	user, _ := f.store.GetUserByID(ctx, f.userID)
	separate, err := f.svc.keys.Seal([]byte("separate-smtp-secret"), SMTPSecretColumn.AD(user.PrimaryAccountID))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpdateMailAccountCredentials(ctx, f.userID, user.PrimaryAccountID, MailAccount{SMTPSecretEncrypted: separate, CredentialStatus: CredentialStatusOK}); err != nil {
		t.Fatal(err)
	}
	if err := f.change("hunter2", "new-password-1"); err != nil {
		t.Fatal(err)
	}
	account, _ := f.store.GetMailAccount(ctx, f.userID, user.PrimaryAccountID)
	plain, err := f.svc.keys.Open(account.SMTPSecretEncrypted, SMTPSecretColumn.AD(account.ID))
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != "separate-smtp-secret" {
		t.Fatalf("smtp secret became %q", plain)
	}
}

// A failure must leave the password stored and every session alone.
func TestChangePassword_FailureChangesNothing(t *testing.T) {
	for _, tc := range []struct {
		name          string
		current, next string
		serverErr     error
		wantCalls     int
		check         func(error) bool
	}{
		{
			name: "wrong current password never reaches the account server", current: "wrong", next: "new-password-1",
			check: func(err error) bool { return errors.Is(err, ErrInvalidCredentials) },
		},
		{
			name: "server refuses the current password", current: "hunter2", next: "new-password-1",
			serverErr: mailadmin.ErrWrongPassword, wantCalls: 1,
			check: func(err error) bool { return errors.Is(err, ErrInvalidCredentials) },
		},
		{
			name: "server refuses the new password", current: "hunter2", next: "a",
			serverErr: &mailadmin.ErrRejected{Reason: "too short"}, wantCalls: 1,
			check: func(err error) bool {
				var rejected *mailadmin.ErrRejected
				return errors.As(err, &rejected) && rejected.Reason == "too short"
			},
		},
		{
			name: "no new password", current: "hunter2", next: "",
			check: func(err error) bool {
				var rejected *mailadmin.ErrRejected
				return errors.As(err, &rejected)
			},
		},
		{
			name: "server down", current: "hunter2", next: "new-password-1",
			serverErr: &mailadmin.ErrUnavailable{Err: errors.New("down")}, wantCalls: 1,
			check: func(err error) bool {
				var unavailable *mailadmin.ErrUnavailable
				return errors.As(err, &unavailable)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChangeFixture(t)
			f.admin.err = tc.serverErr
			if err := f.change(tc.current, tc.next); !tc.check(err) {
				t.Fatalf("got %v", err)
			}
			if f.admin.calls != tc.wantCalls {
				t.Fatalf("server called %d times, want %d", f.admin.calls, tc.wantCalls)
			}
			if got := f.storedPassword(t); got != "hunter2" {
				t.Fatalf("stored password became %q", got)
			}
			if at, _ := f.svc.PasswordChangedAt(context.Background(), f.userID); at != nil {
				t.Fatal("a failed change was recorded")
			}
			if !f.sessionExists(f.session) || !f.sessionExists(f.other) {
				t.Fatal("a session ended")
			}
		})
	}
}

func TestChangePassword_UnsupportedServer(t *testing.T) {
	f := newChangeFixture(t)
	WithMailAdmin(func(string) MailAdmin { return nil })(f.svc)
	ctx := context.Background()
	supported, err := f.svc.PasswordChangeSupported(ctx, f.userID)
	if err != nil || supported {
		t.Fatalf("supported = %v, %v", supported, err)
	}
	if err := f.change("hunter2", "new-password-1"); !errors.Is(err, ErrPasswordChangeUnsupported) {
		t.Fatalf("got %v", err)
	}
	if f.admin.calls != 0 {
		t.Fatal("the server was called")
	}
}

func TestChangePassword_WrongPasswordsHitTheSignInLimit(t *testing.T) {
	f := newChangeFixture(t)
	WithLimits(config.Limits{
		SignIn:    config.Limit{Attempts: 2, Window: time.Minute},
		TwoFactor: config.Limit{Attempts: 2, Window: time.Minute},
	})(f.svc)
	for range 2 {
		if err := f.change("wrong", "new-password-1"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("got %v", err)
		}
	}
	var tooMany *ErrTooManyAttempts
	if err := f.change("hunter2", "new-password-1"); !errors.As(err, &tooMany) {
		t.Fatalf("got %v", err)
	}
	if f.admin.calls != 0 {
		t.Fatal("the server was called")
	}
}
