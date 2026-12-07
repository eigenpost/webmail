package auth

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// newHandoffService is a service with alice an administrator and bob not,
// on a clock the test moves.
func newHandoffService(t *testing.T) (*service, *fakeStore, *time.Time) {
	t.Helper()
	svc, fs := newTestService(t, nil)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	seedUsers(fs, []string{"u-alice"}, map[string]string{"u-alice": "alice@example.org", "u-bob": "bob@example.org"})
	return svc, fs, &now
}

var handoffClient = netip.MustParseAddr("192.0.2.1")

func TestHandoffWorksOnce(t *testing.T) {
	svc, fs, _ := newHandoffService(t)
	ctx := context.Background()
	token, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(token) < 22 {
		t.Errorf("token %q is under 128 bits", token)
	}
	// Only a hash of the token is kept.
	fs.mu.Lock()
	for key := range fs.handoffs {
		if key == token || key != HashSessionToken(token) {
			t.Errorf("kept under %q", key)
		}
	}
	fs.mu.Unlock()

	result, err := svc.RedeemHandoff(ctx, token, handoffClient)
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.UserID != "u-alice" || result.Session.Token == "" || result.AccessToken == "" {
		t.Fatalf("result = %+v", result)
	}
	if user, err := svc.CurrentUser(ctx, result.Session.Token); err != nil || user.ID != "u-alice" {
		t.Errorf("the session is %+v, %v", user, err)
	}
	claims, err := svc.tokens.VerifyAccessToken(result.AccessToken, svc.now())
	if err != nil || claims.UserID != "u-alice" || !claims.IsAdministrator {
		t.Errorf("access token = %+v, %v", claims, err)
	}
	if _, err := svc.RedeemHandoff(ctx, token, handoffClient); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("used twice: %v", err)
	}
}

func TestHandoffExpires(t *testing.T) {
	svc, _, now := newHandoffService(t)
	ctx := context.Background()
	early, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	late, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(HandoffLifetime - time.Second)
	if _, err := svc.RedeemHandoff(ctx, early, handoffClient); err != nil {
		t.Errorf("within the minute: %v", err)
	}
	*now = now.Add(time.Second)
	if _, err := svc.RedeemHandoff(ctx, late, handoffClient); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("after the minute: %v", err)
	}
}

// Each token signs in only the person it was made for.
func TestHandoffBoundToItsPerson(t *testing.T) {
	svc, _, _ := newHandoffService(t)
	ctx := context.Background()
	forAlice, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	forBob, err := svc.BeginHandoff(ctx, "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	for token, want := range map[string]string{forBob: "u-bob", forAlice: "u-alice"} {
		result, err := svc.RedeemHandoff(ctx, token, handoffClient)
		if err != nil || result.Session.UserID != want {
			t.Errorf("signed in %q, %v; want %q", result.Session.UserID, err, want)
		}
	}
	for _, token := range []string{"", "not-a-token", forAlice + "x"} {
		if _, err := svc.RedeemHandoff(ctx, token, handoffClient); !errors.Is(err, ErrLinkInvalid) {
			t.Errorf("%q: %v", token, err)
		}
	}
	if _, err := svc.BeginHandoff(ctx, "u-nobody"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("for nobody: %v", err)
	}
}

// Someone with two-factor on gets a session with no second code asked: the
// session the link came from had passed it. Someone who turned it on after
// the link was made must sign in again.
func TestHandoffCarriesTwoFactor(t *testing.T) {
	svc, fs, _ := newHandoffService(t)
	ctx := context.Background()
	fs.twoFactor["u-alice"] = TwoFactorCredential{UserID: "u-alice", TOTPSecretEncrypted: []byte("sealed")}
	token, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	if h := fs.handoffs[HashSessionToken(token)]; !h.TwoFactor {
		t.Errorf("kept = %+v", h)
	}
	result, err := svc.RedeemHandoff(ctx, token, handoffClient)
	if err != nil || result.Session.Token == "" {
		t.Fatalf("with two-factor: %+v, %v", result, err)
	}
	if user, err := svc.CurrentUser(ctx, result.Session.Token); err != nil || !user.TwoFactorEnabled {
		t.Errorf("the session is %+v, %v", user, err)
	}

	token, err = svc.BeginHandoff(ctx, "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	fs.twoFactor["u-bob"] = TwoFactorCredential{UserID: "u-bob", TOTPSecretEncrypted: []byte("sealed")}
	if _, err := svc.RedeemHandoff(ctx, token, handoffClient); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("two-factor turned on since: %v", err)
	}
}

// On the admin app's host only administrators are signed in.
func TestHandoffAdministratorsOnly(t *testing.T) {
	svc, _, _ := newHandoffService(t)
	ctx := AdministratorsOnly(context.Background())
	token, err := svc.BeginHandoff(ctx, "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RedeemHandoff(ctx, token, handoffClient); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("bob on the admin host: %v", err)
	}
	token, err = svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RedeemHandoff(ctx, token, handoffClient); err != nil {
		t.Errorf("alice on the admin host: %v", err)
	}
}

// Bad tokens count against the client as failed sign-ins do.
func TestHandoffLimit(t *testing.T) {
	svc, _, now := newHandoffService(t)
	WithLimits(config.Limits{SignIn: config.Limit{Attempts: 3, Window: time.Minute}})(svc)
	ctx := context.Background()
	token, err := svc.BeginHandoff(ctx, "u-alice")
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := svc.RedeemHandoff(ctx, "guess", handoffClient); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("guess: %v", err)
		}
	}
	var tooMany *ErrTooManyAttempts
	if _, err := svc.RedeemHandoff(ctx, token, handoffClient); !errors.As(err, &tooMany) {
		t.Errorf("past the limit: %v", err)
	}
	if _, err := svc.RedeemHandoff(ctx, token, netip.MustParseAddr("192.0.2.2")); err != nil {
		t.Errorf("another client: %v", err)
	}
	*now = now.Add(time.Minute)
	if _, err := svc.RedeemHandoff(ctx, "guess", handoffClient); !errors.Is(err, ErrLinkInvalid) {
		t.Errorf("after the window: %v", err)
	}
}
