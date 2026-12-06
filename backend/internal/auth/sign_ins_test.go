package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

func signInContext() context.Context {
	return WithSignInClient(context.Background(), SignInClient{
		Address:   netip.MustParseAddr("192.0.2.7"),
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
	})
}

func results(list []SignIn) []string {
	out := make([]string, len(list))
	for i, in := range list {
		out[i] = in.Result
	}
	return out
}

// A User's sign-ins are kept with the client, each failure under its own
// result; an address that belongs to no one leaves nothing.
func TestSignIns_RecordedForKnownUsersOnly(t *testing.T) {
	refuse := false
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		if refuse {
			return &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}
		}
		return nil
	})
	ctx := signInContext()

	refuse = true
	if _, err := svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "wrong"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown address: %v", err)
	}
	if len(fs.signIns) != 0 {
		t.Fatalf("an unknown address was kept: %+v", fs.signIns)
	}

	refuse = false
	first, err := svc.Login(ctx, sampleLoginRequest())
	if err != nil {
		t.Fatal(err)
	}
	userID := first.Session.UserID

	refuse = true
	if _, err := svc.Login(ctx, sampleLoginRequest()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}

	got := fs.signInsOf(userID)
	if strings.Join(results(got), ",") != "ok,wrong_password" {
		t.Fatalf("results = %v", results(got))
	}
	if got[0].SessionToken != first.Session.Token || got[1].SessionToken != "" {
		t.Errorf("session tokens = %q, %q", got[0].SessionToken, got[1].SessionToken)
	}
	for _, in := range got {
		if in.ClientAddress != "192.0.2.7" || !strings.Contains(in.UserAgent, "Firefox") || in.At.IsZero() {
			t.Errorf("sign-in = %+v", in)
		}
	}

	list, err := svc.ListSignIns(context.Background(), userID, first.Session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Result != SignInWrongPassword || list[0].Current || !list[1].Current {
		t.Fatalf("list = %+v", list)
	}
}

// A wrong second step is kept as two_factor_failed, the right one as ok.
func TestSignIns_TwoFactor(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatal(err)
	}
	ctx := signInContext()
	_, err := svc.Login(ctx, sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login: %v", err)
	}
	if _, err := svc.CompleteTwoFactorLogin(ctx, twoFactor.PendingLoginToken, "000000", netip.Addr{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong code: %v", err)
	}
	if _, err := svc.CompleteTwoFactorLogin(ctx, twoFactor.PendingLoginToken, currentTOTPCode(t, secret), netip.Addr{}); err != nil {
		t.Fatalf("right code: %v", err)
	}
	// The first ok is the sign-in before two-factor was turned on.
	if got := strings.Join(results(fs.signInsOf(userID)), ","); got != "ok,two_factor_failed,ok" {
		t.Fatalf("results = %s", got)
	}
}

// The list holds the last 30 days, newest first, at most 100.
func TestSignIns_ListWindowAndLimit(t *testing.T) {
	svc, fs := newTestService(t, nil)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	fs.signIns = append(fs.signIns, SignIn{UserID: "u1", At: now.Add(-SignInsKeep - time.Minute), Result: SignInOK})
	for i := range 120 {
		fs.signIns = append(fs.signIns, SignIn{UserID: "u1", At: now.Add(time.Duration(i-120) * time.Minute), Result: SignInOK})
	}
	fs.signIns = append(fs.signIns, SignIn{UserID: "u2", At: now, Result: SignInOK})

	list, err := svc.ListSignIns(context.Background(), "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != MaxSignIns || !list[0].At.Equal(now.Add(-time.Minute)) {
		t.Fatalf("got %d, first at %v", len(list), list[0].At)
	}
	for i := 1; i < len(list); i++ {
		if list[i].At.After(list[i-1].At) || list[i].UserID != "u1" || list[i].Current {
			t.Fatalf("entry %d = %+v", i, list[i])
		}
	}
}

// Ending the other sessions keeps this one and says how many ended.
func TestEndOtherSessions(t *testing.T) {
	svc, fs := newTestService(t, nil)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour)
	for _, s := range []Session{{Token: "keep", UserID: "u1"}, {Token: "a", UserID: "u1"}, {Token: "b", UserID: "u1"}, {Token: "c", UserID: "u2"}} {
		s.ExpiresAt = exp
		if err := fs.CreateSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	n, err := svc.EndOtherSessions(ctx, "u1", "keep")
	if err != nil || n != 2 {
		t.Fatalf("ended %d, %v", n, err)
	}
	for token, want := range map[string]bool{"keep": true, "a": false, "b": false, "c": true} {
		if _, err := fs.GetSession(ctx, token); (err == nil) != want {
			t.Errorf("session %s kept = %v, want %v", token, err == nil, want)
		}
	}
}

func TestTruncateUTF8(t *testing.T) {
	if got := truncateUTF8("abc", 5); got != "abc" {
		t.Errorf("short: %q", got)
	}
	if got := truncateUTF8("aé", 2); got != "a" {
		t.Errorf("mid-character: %q", got)
	}
}
