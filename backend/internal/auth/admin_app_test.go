package auth

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

func (f *fakeStore) sessionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

// On the admin app only administrators sign in; anyone else is refused
// before any session exists.
func TestAdministratorsOnlyLogin(t *testing.T) {
	svc, fs := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	adminCtx := AdministratorsOnly(context.Background())

	if _, err := svc.Login(adminCtx, LoginRequest{Email: "bob@example.com", Password: "hunter2"}); !errors.Is(err, ErrNotAdministrator) {
		t.Fatalf("non-administrator: %v", err)
	}
	if n := fs.sessionCount(); n != 0 {
		t.Fatalf("%d sessions after a refused sign-in", n)
	}

	first, err := svc.Login(context.Background(), LoginRequest{Email: "alice@example.com", Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	promoteToAdministrator(fs, first.Session.UserID)
	admin, err := svc.Login(adminCtx, LoginRequest{Email: "alice@example.com", Password: "hunter2"})
	if err != nil || admin.Session.Token == "" {
		t.Fatalf("administrator: %+v, %v", admin, err)
	}
	// The webmail still admits everyone.
	if _, err := svc.Login(context.Background(), LoginRequest{Email: "bob@example.com", Password: "hunter2"}); err != nil {
		t.Errorf("non-administrator on the webmail: %v", err)
	}
}

// The bootstrap address is promoted before the check, so a fresh install's
// first sign-in can be on the admin app itself.
func TestAdministratorsOnlyLoginPromotesTheBootstrapAddress(t *testing.T) {
	svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	WithBootstrapAdmin("alice@example.com")(svc)
	if _, err := svc.Login(AdministratorsOnly(context.Background()), LoginRequest{Email: "alice@example.com", Password: "hunter2"}); err != nil {
		t.Fatalf("bootstrap address on the admin app: %v", err)
	}
}

// A pending two-factor sign-in, even one begun on the webmail, finishes on
// the admin app only for an administrator, and is spent either way.
func TestAdministratorsOnlyTwoFactor(t *testing.T) {
	svc, fs := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatal(err)
	}
	before := fs.sessionCount()
	pending := func() string {
		t.Helper()
		_, err := svc.Login(context.Background(), sampleLoginRequest())
		var twoFactor *ErrTwoFactorRequired
		if !errors.As(err, &twoFactor) {
			t.Fatalf("Login = %v, want two-factor", err)
		}
		return twoFactor.PendingLoginToken
	}
	token := pending()
	adminCtx := AdministratorsOnly(context.Background())
	if _, err := svc.CompleteTwoFactorLogin(adminCtx, token, currentTOTPCode(t, secret), netip.Addr{}); !errors.Is(err, ErrNotAdministrator) {
		t.Fatalf("non-administrator: %v", err)
	}
	if fs.sessionCount() != before {
		t.Fatal("a session was created")
	}
	if _, err := svc.CompleteTwoFactorLogin(context.Background(), token, currentTOTPCode(t, secret), netip.Addr{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("the refused pending sign-in still works: %v", err)
	}

	promoteToAdministrator(fs, userID)
	if result, err := svc.CompleteTwoFactorLogin(adminCtx, pending(), currentTOTPCode(t, secret), netip.Addr{}); err != nil || result.Session.Token == "" {
		t.Errorf("administrator: %+v, %v", result, err)
	}
}

// Session cookies name no domain, so each host keeps its own session: one on
// the admin app never signs in the webmail, or the reverse.
func TestSessionCookiesAreHostOnly(t *testing.T) {
	for name, set := range map[string]string{
		"session": NewSessionCookie("token", time.Now().Add(time.Hour), true).String(),
		"expired": ExpiredSessionCookie(true).String(),
	} {
		if strings.Contains(strings.ToLower(set), "domain=") {
			t.Errorf("%s cookie names a domain: %s", name, set)
		}
	}
	rec := httptest.NewRecorder()
	rec.Header().Add("Set-Cookie", NewSessionCookie("token", time.Now().Add(time.Hour), true).String())
	for _, c := range rec.Result().Cookies() {
		if c.Domain != "" {
			t.Errorf("cookie %s has Domain %q", c.Name, c.Domain)
		}
	}
}
