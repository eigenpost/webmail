package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// sessionCount is how many sessions fs holds.
func sessionCount(fs *fakeStore) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return len(fs.sessions)
}

// signInLists is the rules read from an operator configuration holding only
// lists.
func signInLists(t *testing.T, yaml string) access.Evaluator {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	return access.Evaluator{Config: cfg}
}

const (
	openLists       = ``
	allowExampleCom = `signin: {allow: ["example.com"]}`
	blockAlice      = `signin: {block: ["alice@example.com"]}`
)

// TestLogin_SignInLists checks the lists right after normalisation: a
// refused address is invalid_credentials with no store lookup, no resolve
// and no connection.
func TestLogin_SignInLists(t *testing.T) {
	tests := []struct {
		name    string
		lists   string
		address string
		allowed bool
	}{
		{"open lists", openLists, "alice@example.com", true},
		{"allowed domain", allowExampleCom, "alice@example.com", true},
		{"allowed address", `signin: {allow: ["alice@example.org"]}`, "Alice@Example.ORG", true},
		{"domain not on the allow list", allowExampleCom, "alice@example.org", false},
		{"blocked address", blockAlice, "alice@example.com", false},
		{"blocked address, other address open", blockAlice, "bob@example.com", true},
		{"wildcard allow", `signin: {allow: ["*.example.net"]}`, "alice@mail.example.net", true},
		{"wildcard allow, bare domain", `signin: {allow: ["*.example.net"]}`, "alice@example.net", false},
		{"block wins over allow", `signin: {allow: ["example.com"], block: ["bob@example.com"]}`, "bob@example.com", false},
		{"block wins over allow, other user", `signin: {allow: ["example.com"], block: ["bob@example.com"]}`, "alice@example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &fakeResolver{}
			svc, fs, conn := newLoginService(t, res)
			store := &countingStore{fakeStore: fs}
			svc.store = store
			svc.access = signInLists(t, tt.lists)

			_, err := svc.Login(context.Background(), LoginRequest{Email: tt.address, Password: "hunter2"})
			if tt.allowed {
				if err != nil {
					t.Fatalf("Login: %v, want success", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
			}
			if n := store.lookups(); n != 0 {
				t.Errorf("store lookups = %d, want 0", n)
			}
			if n := res.calls(); n != 0 {
				t.Errorf("resolver calls = %d, want 0", n)
			}
			if n := conn.count(); n != 0 {
				t.Errorf("IMAP connections = %d, want 0", n)
			}
			if n := userCount(fs); n != 0 {
				t.Errorf("users = %d, want 0", n)
			}
		})
	}
}

// TestLogin_RestrictedListsNeverResolveRefusedDomain: with an
// allow list, discovery only ever sees allowed addresses.
func TestLogin_RestrictedListsNeverResolveRefusedDomain(t *testing.T) {
	res := &fakeResolver{}
	svc, _, _ := newLoginService(t, res)
	svc.access = signInLists(t, allowExampleCom)

	for _, addr := range []string{"alice@example.org", "bob@example.net", "alice@sub.example.com"} {
		if _, err := svc.Login(context.Background(), LoginRequest{Email: addr, Password: "hunter2"}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("Login(%s) error = %v, want ErrInvalidCredentials", addr, err)
		}
	}
	if n := res.resolveCalls(); n != 0 {
		t.Fatalf("Resolve called %d times for refused domains, want 0", n)
	}

	if _, err := svc.Login(context.Background(), sampleLoginRequest()); err != nil {
		t.Fatalf("Login(allowed): %v", err)
	}
	if n := res.resolveCalls(); n != 1 {
		t.Errorf("Resolve called %d times, want 1 (the allowed address)", n)
	}
}

// TestLogin_AliasOfRefusedAddressRefused: a User keeps the address they
// first signed in with, and every request is checked against it, so
// signing in through an allowed alias of a blocked address is refused too.
func TestLogin_AliasOfRefusedAddressRefused(t *testing.T) {
	svc, fs, conn := newLoginService(t, &fakeResolver{})
	legacyUser(t, svc, fs, "imap.example.org", "alice@example.org", "alice@example.com", true)
	svc.access = signInLists(t, blockAlice)

	_, err := svc.Login(context.Background(), LoginRequest{Email: "alice@example.org", Password: "hunter2"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if n := conn.count(); n != 0 {
		t.Errorf("IMAP connections = %d, want 0", n)
	}
}

// TestCompleteTwoFactorLogin_BlockedInBetween: a User blocked between the
// password and the code gets no session, and the pending sign-in is gone.
func TestCompleteTwoFactorLogin_BlockedInBetween(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	svc.access = signInLists(t, openLists)

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	_, err := svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}
	sessionsBefore := sessionCount(fs)

	svc.access = signInLists(t, blockAlice)
	if _, err := svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, currentTOTPCode(t, secret), netip.Addr{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin error = %v, want ErrInvalidCredentials", err)
	}
	if n := sessionCount(fs); n != sessionsBefore {
		t.Errorf("sessions = %d, want %d (none issued)", n, sessionsBefore)
	}

	// Unblocking doesn't revive the pending sign-in.
	svc.access = signInLists(t, openLists)
	if _, err := svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, currentTOTPCode(t, secret), netip.Addr{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin after unblocking error = %v, want ErrInvalidCredentials", err)
	}
}

// TestCurrentUser_SignInLists: a session outlives a restart, so the lists
// loaded now decide; a refused User's sessions are all deleted. A legacy
// User without an address is checked by the primary IMAP username.
func TestCurrentUser_SignInLists(t *testing.T) {
	tests := []struct {
		name     string
		username string // primary IMAP username
		address  string // sign-in address; "" for a legacy user
		lists    string
		allowed  bool
	}{
		{"allowed", "alice", "alice@example.com", allowExampleCom, true},
		{"removed after restart", "alice", "alice@example.com", blockAlice, false},
		{"domain dropped from the allow list", "alice", "alice@example.com", `signin: {allow: ["example.org"]}`, false},
		{"wildcard allow", "alice", "alice@mail.example.net", `signin: {allow: ["*.example.net"]}`, true},
		{"legacy user without address, open lists", "test", "", openLists, true},
		{"legacy user without address, allow list", "test", "", allowExampleCom, false},
		{"legacy user without address, block list only", "test", "", `signin: {block: ["example.org"]}`, true},
		{"legacy user with an address as username", "alice@example.com", "", allowExampleCom, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
			user := legacyUser(t, svc, fs, "imap.example.org", tt.username, tt.address, false)
			first, err := svc.issueSession(context.Background(), user.ID)
			if err != nil {
				t.Fatalf("issueSession: %v", err)
			}
			second, err := svc.issueSession(context.Background(), user.ID)
			if err != nil {
				t.Fatalf("issueSession: %v", err)
			}

			// The new start's configuration.
			svc.access = signInLists(t, tt.lists)
			got, err := svc.CurrentUser(context.Background(), first.Token)
			if tt.allowed {
				if err != nil {
					t.Fatalf("CurrentUser: %v, want the user", err)
				}
				if got.ID != user.ID {
					t.Fatalf("CurrentUser = %q, want %q", got.ID, user.ID)
				}
				return
			}
			if !errors.Is(err, ErrSignInRefused) || !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("CurrentUser error = %v, want ErrSignInRefused (an ErrUnauthenticated)", err)
			}
			for _, s := range []Session{first, second} {
				if _, err := fs.GetSession(context.Background(), s.Token); err == nil {
					t.Errorf("session %s… still stored, want every session of the user deleted", s.Token[:6])
				}
			}
		})
	}
}

func TestEndSessions_DeletesSessionsAndClosesConnections(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	closer := &fakeCloser{}
	svc.closer = closer
	alice := legacyUser(t, svc, fs, "imap.example.org", "alice", "alice@example.com", false)
	bob := legacyUser(t, svc, fs, "imap.example.org", "bob", "bob@example.com", false)
	aliceSession, err := svc.issueSession(context.Background(), alice.ID)
	if err != nil {
		t.Fatalf("issueSession: %v", err)
	}
	bobSession, err := svc.issueSession(context.Background(), bob.ID)
	if err != nil {
		t.Fatalf("issueSession: %v", err)
	}

	if err := svc.EndSessions(context.Background(), alice.ID); err != nil {
		t.Fatalf("EndSessions: %v", err)
	}
	if _, err := fs.GetSession(context.Background(), aliceSession.Token); err == nil {
		t.Error("alice's session still stored")
	}
	if _, err := fs.GetSession(context.Background(), bobSession.Token); err != nil {
		t.Errorf("bob's session gone: %v", err)
	}
	if got := closer.users; len(got) != 1 || got[0] != alice.ID {
		t.Errorf("closed users = %v, want [%s]", got, alice.ID)
	}
}

// TestMintAccessToken_CarriesSignInSubject: the access token carries what
// the lists are checked against, so RequireAccessToken needs no query.
func TestMintAccessToken_CarriesSignInSubject(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	withAddress := legacyUser(t, svc, fs, "imap.example.org", "alice", "alice@example.com", false)
	legacy := legacyUser(t, svc, fs, "imap.example.org", "test", "", false)

	for _, tc := range []struct {
		userID string
		want   string
	}{{withAddress.ID, "alice@example.com"}, {legacy.ID, "test"}} {
		user, err := fs.GetUserByID(context.Background(), tc.userID)
		if err != nil {
			t.Fatalf("GetUserByID: %v", err)
		}
		token, _, err := svc.MintAccessToken(context.Background(), user)
		if err != nil {
			t.Fatalf("MintAccessToken: %v", err)
		}
		claims, err := svc.tokens.VerifyAccessToken(token, time.Now())
		if err != nil {
			t.Fatalf("VerifyAccessToken: %v", err)
		}
		if claims.SignIn != tc.want {
			t.Errorf("SignIn claim = %q, want %q", claims.SignIn, tc.want)
		}
	}
}

func TestAccessToken_SignInClaimRoundTripsAndOldFormatRefused(t *testing.T) {
	enc, err := NewTokenSigner(testKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	exp := time.Now().Add(time.Minute)
	token, err := enc.MintAccessToken(AccessTokenClaims{UserID: "u1", ExpiresAt: exp, SignIn: "a|b@example.com"})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	claims, err := enc.VerifyAccessToken(token, time.Now())
	if err != nil {
		t.Fatalf("VerifyAccessToken: %v", err)
	}
	if claims.SignIn != "a|b@example.com" {
		t.Errorf("SignIn = %q, want the separator kept", claims.SignIn)
	}

	// A correctly signed token in the format before the SignIn claim.
	payload := []byte("u1|false|" + strconv.FormatInt(exp.Unix(), 10))
	old := base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(hmacSHA256(enc.subkey, payload))
	if _, err := enc.VerifyAccessToken(old, time.Now()); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatalf("old-format token error = %v, want ErrInvalidAccessToken", err)
	}
}
