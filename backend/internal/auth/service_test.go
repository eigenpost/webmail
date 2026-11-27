package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/secrets/secretstest"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
	"github.com/pquerna/otp/totp"
)

// newTestService builds a *service directly (bypassing NewService) so
// tests can inject connectIMAP and now, per research.md §6's "injectable
// fake IMAP-connect function" requirement. Being in package
// auth, this test file may construct the unexported service type directly.
func newTestService(t *testing.T, connect imapConnectFunc) (*service, *fakeStore) {
	t.Helper()

	fs := newFakeStore()

	return &service{
		store:           fs,
		keys:            secretstest.Keyring(t),
		tokens:          testTokens(t),
		sessionDuration: time.Hour,
		now:             time.Now,
		connectIMAP:     connect,
		connectSMTP:     func(ctx context.Context, cfg smtp.SMTPConfig) error { return nil },
		connectSieve:    func(ctx context.Context, cfg sieve.SieveConfig) error { return nil },
		pending:         make(map[string]pendingLogin),
		resolver:        &fakeResolver{},
	}, fs
}

func sampleLoginRequest() LoginRequest {
	return LoginRequest{Email: "alice@example.com", Password: "hunter2"}
}

func TestServiceLogin_NewUserCreatedOnFirstLogin(t *testing.T) {
	var gotCfg imap.SessionConfig
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		gotCfg = cfg
		return nil
	})

	req := sampleLoginRequest()
	result, err := svc.Login(context.Background(), req)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Session.Token == "" || result.Session.UserID == "" {
		t.Fatalf("expected a Session with a token and user on first-ever login, got %+v", result.Session)
	}

	// The fake resolver discovers imap./smtp.<domain> with the full
	// address as username.
	if gotCfg.Host != "imap.example.com" || gotCfg.Username != "alice@example.com" || gotCfg.Secret != req.Password {
		t.Fatalf("connectIMAP got cfg = %+v, want the resolved host/username and the submitted password", gotCfg)
	}

	user, err := fs.GetUserByID(context.Background(), result.Session.UserID)
	if err != nil {
		t.Fatalf("expected the new User to be persisted: %v", err)
	}
	primary, err := fs.GetMailAccount(context.Background(), user.ID, user.PrimaryAccountID)
	if err != nil {
		t.Fatalf("expected the new primary Mail Account to be persisted: %v", err)
	}
	if !primary.IsPrimary {
		t.Fatalf("expected the newly created Mail Account to be IsPrimary")
	}
	if got := decryptSecret(t, svc, primary.IMAPSecretEncrypted, IMAPSecretColumn.AD(primary.ID)); got != req.Password {
		t.Fatalf("stored secret decrypts to %q, want %q", got, req.Password)
	}
	if string(primary.IMAPSecretEncrypted) == req.Password {
		t.Fatalf("stored secret must not be the plaintext password")
	}
}

func TestServiceLogin_InvalidAddressNoLookupNoConnect(t *testing.T) {
	for _, email := range []string{"", "alice", "@example.com", "alice@", "alice@b@example.com", "   "} {
		t.Run(email, func(t *testing.T) {
			var dials int
			svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
				dials++
				return nil
			})
			cs := &countingStore{fakeStore: fs}
			svc.store = cs
			res := svc.resolver.(*fakeResolver)

			_, err := svc.Login(context.Background(), LoginRequest{Email: email, Password: "hunter2"})
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("Login(%q) error = %v, want ErrInvalidCredentials", email, err)
			}
			if cs.lookups() != 0 || res.calls() != 0 || dials != 0 {
				t.Fatalf("Login(%q): %d user lookups, %d resolver calls, %d dials; want none", email, cs.lookups(), res.calls(), dials)
			}
		})
	}
}

func TestServiceLogin_InvalidCredentials(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		return &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}
	})

	_, err := svc.Login(context.Background(), sampleLoginRequest())
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
}

func TestServiceLogin_IMAPUnavailablePropagates(t *testing.T) {
	underlying := errors.New("dial tcp: connection refused")
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		return &imap.ErrUnavailable{Err: underlying}
	})

	_, err := svc.Login(context.Background(), sampleLoginRequest())

	var unavailable *imap.ErrUnavailable
	if !errors.As(err, &unavailable) {
		t.Fatalf("Login error = %v, want an *imap.ErrUnavailable", err)
	}
	if !errors.Is(err, underlying) {
		t.Fatalf("Login error does not wrap the underlying dial error")
	}
}

func TestServiceLogin_TwoFactorRequiredReturnsPendingTokenNoSession(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		return nil
	})

	req := sampleLoginRequest()
	first, err := svc.Login(context.Background(), req)
	if err != nil {
		t.Fatalf("first Login (create user): %v", err)
	}
	userID := first.Session.UserID

	if err := fs.UpsertTwoFactorCredential(context.Background(), TwoFactorCredential{
		UserID:              userID,
		TOTPSecretEncrypted: []byte("encrypted-totp-secret"),
	}); err != nil {
		t.Fatalf("UpsertTwoFactorCredential: %v", err)
	}

	result, err := svc.Login(context.Background(), req)
	if err == nil {
		t.Fatalf("expected an error when 2FA is active, got nil (result = %+v)", result)
	}

	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}
	if twoFactor.PendingLoginToken == "" {
		t.Fatalf("expected a non-empty PendingLoginToken")
	}
	if result.Session.Token != "" {
		t.Fatalf("expected no Session to be issued when 2FA is required, got token %q", result.Session.Token)
	}
}

// TestServiceLogin_ConcurrentPendingLoginMap stress-tests the in-memory
// pendingLogin map (pendingMu/pending, service.go) under concurrent access
// (tasks.md T048's "specifically stress-test ... the in-memory pending-login
// map" note) -- many goroutines each drive their own Login (2FA-required) ->
// CompleteTwoFactorLogin round trip simultaneously, so `go test -race`
// actually has concurrent readers/writers of the shared map to catch a data
// race against, not just a single-goroutine happy path.
func TestServiceLogin_ConcurrentPendingLoginMap(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		return nil
	})

	const n = 50
	type userSecret struct {
		userID string
		secret string
	}
	users := make([]userSecret, n)

	for i := 0; i < n; i++ {
		req := LoginRequest{Email: fmt.Sprintf("concurrent-user-%d@example.com", i), Password: "hunter2"}
		result, err := svc.Login(context.Background(), req)
		if err != nil {
			t.Fatalf("Login (setup user %d): %v", i, err)
		}

		enrollment, err := svc.EnrollTwoFactor(context.Background(), result.Session.UserID, TwoFactorProof{Password: "hunter2"})
		if err != nil {
			t.Fatalf("EnrollTwoFactor (setup user %d): %v", i, err)
		}
		secret := extractTOTPSecret(t, enrollment.ProvisioningURI)
		if _, err := svc.VerifyTwoFactor(context.Background(), result.Session.UserID, currentTOTPCode(t, secret)); err != nil {
			t.Fatalf("VerifyTwoFactor (setup user %d): %v", i, err)
		}

		users[i] = userSecret{userID: result.Session.UserID, secret: secret}
	}

	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			req := LoginRequest{Email: fmt.Sprintf("concurrent-user-%d@example.com", i), Password: "hunter2"}
			_, err := svc.Login(context.Background(), req)
			var twoFactor *ErrTwoFactorRequired
			if !errors.As(err, &twoFactor) {
				t.Errorf("Login (goroutine %d) error = %v, want *ErrTwoFactorRequired", i, err)
				return
			}

			code := currentTOTPCode(t, users[i].secret)
			session, err := svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, code, netip.Addr{})
			if err != nil {
				t.Errorf("CompleteTwoFactorLogin (goroutine %d) error = %v, want nil", i, err)
				return
			}
			if session.Session.UserID != users[i].userID {
				t.Errorf("CompleteTwoFactorLogin (goroutine %d) session.UserID = %q, want %q", i, session.Session.UserID, users[i].userID)
			}
		}(i)
	}
	wg.Wait()
}

func TestServiceLogout_Idempotent(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	token := result.Session.Token

	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("first Logout: %v", err)
	}
	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("second (idempotent) Logout: %v", err)
	}
	if err := svc.Logout(context.Background(), "never-issued-token"); err != nil {
		t.Fatalf("Logout of an unknown token: %v, want nil (idempotent)", err)
	}
}

func TestServiceCurrentUser_ValidSessionResolvesToRightUser(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	user, err := svc.CurrentUser(context.Background(), result.Session.Token)
	if err != nil {
		t.Fatalf("CurrentUser: %v", err)
	}
	if user.ID != result.Session.UserID {
		t.Fatalf("CurrentUser returned ID %q, want %q", user.ID, result.Session.UserID)
	}
}

func TestServiceCurrentUser_MissingOrExpiredSession(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	t.Run("missing token", func(t *testing.T) {
		if _, err := svc.CurrentUser(context.Background(), "no-such-token"); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CurrentUser error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("empty token", func(t *testing.T) {
		if _, err := svc.CurrentUser(context.Background(), ""); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CurrentUser error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("expired session", func(t *testing.T) {
		result, err := svc.Login(context.Background(), sampleLoginRequest())
		if err != nil {
			t.Fatalf("Login: %v", err)
		}

		// Overwrite with an already-expired session (same token, past
		// ExpiresAt) to exercise the expiry branch without needing a real
		// clock seam.
		if err := fs.CreateSession(context.Background(), Session{
			Token:     result.Session.Token,
			UserID:    result.Session.UserID,
			CreatedAt: time.Now().Add(-2 * time.Hour),
			ExpiresAt: time.Now().Add(-time.Hour),
		}); err != nil {
			t.Fatalf("overwrite session: %v", err)
		}

		if _, err := svc.CurrentUser(context.Background(), result.Session.Token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CurrentUser error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("logged out session", func(t *testing.T) {
		result, err := svc.Login(context.Background(), sampleLoginRequest())
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if err := svc.Logout(context.Background(), result.Session.Token); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		if _, err := svc.CurrentUser(context.Background(), result.Session.Token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CurrentUser error = %v, want ErrUnauthenticated", err)
		}
	})
}

func sampleAccountConfig() AccountConfig {
	return AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host:     "mail.example.org",
			Port:     993,
			TLSMode:  imap.TLSModeTLS,
			Username: "alice@example.org",
			Secret:   "hunter3",
		},
	}
}

func TestServiceListAccounts_ScopedToCaller(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	alice, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login (alice): %v", err)
	}

	bobReq := LoginRequest{Email: "bob@example.org", Password: "hunter2"}
	bob, err := svc.Login(context.Background(), bobReq)
	if err != nil {
		t.Fatalf("Login (bob): %v", err)
	}

	if _, err := svc.AddAccount(context.Background(), alice.Session.UserID, sampleAccountConfig()); err != nil {
		t.Fatalf("AddAccount (alice): %v", err)
	}

	aliceAccounts, err := svc.ListAccounts(context.Background(), alice.Session.UserID)
	if err != nil {
		t.Fatalf("ListAccounts (alice): %v", err)
	}
	if len(aliceAccounts) != 2 {
		t.Fatalf("len(alice's accounts) = %d, want 2 (primary + added)", len(aliceAccounts))
	}

	bobAccounts, err := svc.ListAccounts(context.Background(), bob.Session.UserID)
	if err != nil {
		t.Fatalf("ListAccounts (bob): %v", err)
	}
	if len(bobAccounts) != 1 {
		t.Fatalf("len(bob's accounts) = %d, want 1 (primary only) -- must not see alice's accounts", len(bobAccounts))
	}
	for _, a := range bobAccounts {
		if a.IMAPUsername == "alice@example.org" {
			t.Fatalf("bob's account list leaked alice's added account: %+v", a)
		}
	}
}

func TestServiceAddAccount_ValidatesLiveBeforeSaving(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	t.Run("live check failure prevents any write", func(t *testing.T) {
		svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
			return &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}
		}

		_, err := svc.AddAccount(context.Background(), userID, sampleAccountConfig())
		var invalid *ErrInvalidAccount
		if !errors.As(err, &invalid) {
			t.Fatalf("AddAccount error = %v, want *ErrInvalidAccount", err)
		}

		accounts, err := fs.ListMailAccounts(context.Background(), userID)
		if err != nil {
			t.Fatalf("ListMailAccounts: %v", err)
		}
		if len(accounts) != 1 {
			t.Fatalf("len(accounts) = %d, want 1 (only the primary; the failed add must not be persisted)", len(accounts))
		}
	})

	t.Run("SMTP live check failure also prevents the write", func(t *testing.T) {
		svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error { return nil }
		svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error {
			return &smtp.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		}
		defer func() {
			svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error { return nil }
		}()

		cfg := sampleAccountConfig()
		cfg.SMTP = &SMTPConnectionConfig{
			Host: "mail.example.org", Port: 587, TLSMode: imap.TLSModeStartTLS,
			Username: "alice@example.org", Secret: "hunter3",
		}

		_, err := svc.AddAccount(context.Background(), userID, cfg)
		var invalid *ErrInvalidAccount
		if !errors.As(err, &invalid) {
			t.Fatalf("AddAccount error = %v, want *ErrInvalidAccount", err)
		}

		accounts, err := fs.ListMailAccounts(context.Background(), userID)
		if err != nil {
			t.Fatalf("ListMailAccounts: %v", err)
		}
		if len(accounts) != 1 {
			t.Fatalf("len(accounts) = %d, want 1 (SMTP failure must also prevent the write)", len(accounts))
		}
	})

	t.Run("success stores the new non-primary account with encrypted secrets", func(t *testing.T) {
		svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error { return nil }
		svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error { return nil }

		cfg := sampleAccountConfig()
		cfg.SMTP = &SMTPConnectionConfig{
			Host: "mail.example.org", Port: 587, TLSMode: imap.TLSModeStartTLS,
			Username: "alice@example.org", Secret: "smtp-secret",
		}

		summary, err := svc.AddAccount(context.Background(), userID, cfg)
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		if summary.IsPrimary {
			t.Fatalf("added account must not be IsPrimary")
		}
		if summary.IMAPUsername != cfg.IMAP.Username {
			t.Fatalf("summary.IMAPUsername = %q, want %q", summary.IMAPUsername, cfg.IMAP.Username)
		}
		if summary.CredentialStatus != CredentialStatusOK {
			t.Fatalf("summary.CredentialStatus = %q, want %q", summary.CredentialStatus, CredentialStatusOK)
		}

		stored, err := fs.GetMailAccount(context.Background(), userID, summary.ID)
		if err != nil {
			t.Fatalf("GetMailAccount: %v", err)
		}
		if stored.SMTPHost == nil || *stored.SMTPHost != cfg.SMTP.Host {
			t.Fatalf("stored SMTP host = %+v, want %q", stored.SMTPHost, cfg.SMTP.Host)
		}
		decrypted, err := svc.keys.Open(stored.SMTPSecretEncrypted, SMTPSecretColumn.AD(stored.ID))
		if err != nil {
			t.Fatalf("Decrypt stored SMTP secret: %v", err)
		}
		if string(decrypted) != cfg.SMTP.Secret {
			t.Fatalf("decrypted SMTP secret = %q, want %q", decrypted, cfg.SMTP.Secret)
		}
	})
}

func TestServiceRemoveAccount(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	user, err := svc.store.GetUserByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}

	if err := svc.RemoveAccount(context.Background(), userID, user.PrimaryAccountID); !errors.Is(err, ErrPrimaryAccountImmutable) {
		t.Fatalf("RemoveAccount(primary) error = %v, want ErrPrimaryAccountImmutable", err)
	}

	added, err := svc.AddAccount(context.Background(), userID, sampleAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	if err := svc.RemoveAccount(context.Background(), userID, added.ID); err != nil {
		t.Fatalf("RemoveAccount(non-primary): %v", err)
	}

	accounts, err := svc.ListAccounts(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	for _, a := range accounts {
		if a.ID == added.ID {
			t.Fatalf("removed account %q is still listed", added.ID)
		}
	}

	if err := svc.RemoveAccount(context.Background(), userID, "no-such-account"); err == nil {
		t.Fatalf("RemoveAccount(nonexistent) = nil, want an error")
	}
}

// TestServiceUpdateCredentials_SuccessResetsCredentialStatusToOK covers
// tasks.md T028's "successful update re-validates live and resets
// CredentialStatus to ok" case.
func TestServiceUpdateCredentials_SuccessResetsCredentialStatusToOK(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	added, err := svc.AddAccount(context.Background(), userID, sampleAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	// Simulate a prior live-connect failure marking the account stale
	// (mirrors what T031's resolver wiring does in production).
	if err := fs.SetMailAccountCredentialStatus(context.Background(), userID, added.ID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatalf("SetMailAccountCredentialStatus: %v", err)
	}

	var gotCfg imap.SessionConfig
	svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
		gotCfg = cfg
		return nil
	}

	newCfg := sampleAccountConfig()
	newCfg.IMAP.Secret = "new-hunter4"

	if err := svc.UpdateCredentials(context.Background(), userID, added.ID, newCfg); err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	if gotCfg.Secret != "new-hunter4" {
		t.Fatalf("connectIMAP got Secret = %q, want %q (live re-validation)", gotCfg.Secret, "new-hunter4")
	}

	stored, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if stored.CredentialStatus != CredentialStatusOK {
		t.Fatalf("stored.CredentialStatus = %q, want %q", stored.CredentialStatus, CredentialStatusOK)
	}

	decrypted, err := svc.keys.Open(stored.IMAPSecretEncrypted, IMAPSecretColumn.AD(stored.ID))
	if err != nil {
		t.Fatalf("Decrypt stored IMAP secret: %v", err)
	}
	if string(decrypted) != "new-hunter4" {
		t.Fatalf("decrypted IMAP secret = %q, want %q", decrypted, "new-hunter4")
	}
}

// TestServiceUpdateCredentials_StillIncorrectRejectedNoPartialWrite covers
// tasks.md T028's "an update with still-incorrect credentials is rejected
// and the account remains needs_update (no partial write)" case.
func TestServiceUpdateCredentials_StillIncorrectRejectedNoPartialWrite(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	added, err := svc.AddAccount(context.Background(), userID, sampleAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	before, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}

	if err := fs.SetMailAccountCredentialStatus(context.Background(), userID, added.ID, CredentialStatusNeedsUpdate); err != nil {
		t.Fatalf("SetMailAccountCredentialStatus: %v", err)
	}

	svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
		return &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}
	}

	newCfg := sampleAccountConfig()
	newCfg.IMAP.Secret = "still-wrong"

	err = svc.UpdateCredentials(context.Background(), userID, added.ID, newCfg)
	var invalid *ErrInvalidAccount
	if !errors.As(err, &invalid) {
		t.Fatalf("UpdateCredentials error = %v, want *ErrInvalidAccount", err)
	}

	after, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if after.CredentialStatus != CredentialStatusNeedsUpdate {
		t.Fatalf("after.CredentialStatus = %q, want %q (rejected update must not clear needs_update)", after.CredentialStatus, CredentialStatusNeedsUpdate)
	}
	if string(after.IMAPSecretEncrypted) != string(before.IMAPSecretEncrypted) {
		t.Fatalf("stored IMAP secret changed despite rejected update -- no partial write allowed")
	}
}

// fullAccountConfig is sampleAccountConfig with SMTP and Sieve configured
// too, so the credentials-update tests can check what happens to the
// protocols a request leaves out.
func fullAccountConfig() AccountConfig {
	cfg := sampleAccountConfig()
	cfg.SMTP = &SMTPConnectionConfig{
		Host:     "smtp.example.org",
		Port:     587,
		TLSMode:  imap.TLSModeStartTLS,
		Username: "alice@example.org",
		Secret:   "smtp-hunter3",
	}
	cfg.Sieve = &SieveConnectionConfig{
		Host:     "sieve.example.org",
		Port:     4190,
		TLSMode:  imap.TLSModeStartTLS,
		Username: "alice@example.org",
		Secret:   "sieve-hunter3",
	}
	return cfg
}

// decryptSecret opens one stored secret, failing the test on error.
func decryptSecret(t *testing.T, svc *service, encrypted, ad []byte) string {
	t.Helper()
	plain, err := svc.keys.Open(encrypted, ad)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	return string(plain)
}

// TestServiceUpdateCredentials_OmittedProtocolsKeepStoredSecrets covers
// review finding B10: a request that only fixes the IMAP password (the
// frontend sends smtp: null and sieve: null when those toggles are off)
// must leave the stored SMTP and Sieve secrets in place.
func TestServiceUpdateCredentials_OmittedProtocolsKeepStoredSecrets(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	added, err := svc.AddAccount(context.Background(), userID, fullAccountConfig())
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	smtpCalled, sieveCalled := false, false
	svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error {
		smtpCalled = true
		return nil
	}
	svc.connectSieve = func(ctx context.Context, cfg sieve.SieveConfig) error {
		sieveCalled = true
		return nil
	}

	update := sampleAccountConfig() // IMAP only: SMTP and Sieve are nil
	update.IMAP.Secret = "new-hunter4"
	if err := svc.UpdateCredentials(context.Background(), userID, added.ID, update); err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	if smtpCalled || sieveCalled {
		t.Errorf("omitted protocols were live-checked (smtp=%v, sieve=%v), want no check", smtpCalled, sieveCalled)
	}

	stored, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if got := decryptSecret(t, svc, stored.IMAPSecretEncrypted, IMAPSecretColumn.AD(stored.ID)); got != "new-hunter4" {
		t.Errorf("IMAP secret = %q, want %q", got, "new-hunter4")
	}
	if stored.SMTPSecretEncrypted == nil {
		t.Fatalf("SMTP secret was wiped by an IMAP-only update")
	}
	if got := decryptSecret(t, svc, stored.SMTPSecretEncrypted, SMTPSecretColumn.AD(stored.ID)); got != "smtp-hunter3" {
		t.Errorf("SMTP secret = %q, want the original %q", got, "smtp-hunter3")
	}
	if stored.SieveSecretEncrypted == nil {
		t.Fatalf("Sieve secret was wiped by an IMAP-only update")
	}
	if got := decryptSecret(t, svc, stored.SieveSecretEncrypted, SieveSecretColumn.AD(stored.ID)); got != "sieve-hunter3" {
		t.Errorf("Sieve secret = %q, want the original %q", got, "sieve-hunter3")
	}
}

// TestServiceUpdateCredentials_ChecksStoredConnectionDetails covers the
// second half of B10: only the secret is stored, so the live check must
// dial the STORED host, port, TLS mode and username. A request pointing at
// a server that accepts any password must not get a junk secret stored.
func TestServiceUpdateCredentials_ChecksStoredConnectionDetails(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	original := fullAccountConfig()
	added, err := svc.AddAccount(context.Background(), userID, original)
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}

	var gotIMAP imap.SessionConfig
	var gotSMTP smtp.SMTPConfig
	var gotSieve sieve.SieveConfig
	svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
		gotIMAP = cfg
		return nil
	}
	svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error {
		gotSMTP = cfg
		return nil
	}
	svc.connectSieve = func(ctx context.Context, cfg sieve.SieveConfig) error {
		gotSieve = cfg
		return nil
	}

	update := AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host: "accept-anything.example.net", Port: 143, TLSMode: imap.TLSModeNone,
			Username: "bob@example.net", Secret: "new-imap",
		},
		SMTP: &SMTPConnectionConfig{
			Host: "accept-anything.example.net", Port: 25, TLSMode: imap.TLSModeNone,
			Username: "bob@example.net", Secret: "new-smtp",
		},
		Sieve: &SieveConnectionConfig{
			Host: "accept-anything.example.net", Port: 2000, TLSMode: imap.TLSModeNone,
			Username: "bob@example.net", Secret: "new-sieve",
		},
	}
	if err := svc.UpdateCredentials(context.Background(), userID, added.ID, update); err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}

	wantIMAP := imap.SessionConfig{
		AccountID: added.ID, Host: original.IMAP.Host, Port: original.IMAP.Port,
		TLSMode: original.IMAP.TLSMode, Username: original.IMAP.Username, Secret: "new-imap",
	}
	if !reflect.DeepEqual(gotIMAP, wantIMAP) { // Dial is nil: no dial policy here
		t.Errorf("IMAP check got %+v, want the stored details %+v", gotIMAP, wantIMAP)
	}
	wantSMTP := smtp.SMTPConfig{
		Host: original.SMTP.Host, Port: original.SMTP.Port, TLSMode: original.SMTP.TLSMode,
		Username: original.SMTP.Username, Secret: "new-smtp",
	}
	if !reflect.DeepEqual(gotSMTP, wantSMTP) {
		t.Errorf("SMTP check got %+v, want the stored details %+v", gotSMTP, wantSMTP)
	}
	wantSieve := sieve.SieveConfig{
		Host: original.Sieve.Host, Port: original.Sieve.Port, TLSMode: original.Sieve.TLSMode,
		Username: original.Sieve.Username, Secret: "new-sieve",
	}
	if !reflect.DeepEqual(gotSieve, wantSieve) {
		t.Errorf("Sieve check got %+v, want the stored details %+v", gotSieve, wantSieve)
	}

	stored, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if stored.IMAPHost != original.IMAP.Host || stored.IMAPUsername != original.IMAP.Username {
		t.Errorf("stored IMAP host/username = %q/%q, want unchanged %q/%q",
			stored.IMAPHost, stored.IMAPUsername, original.IMAP.Host, original.IMAP.Username)
	}
	if got := decryptSecret(t, svc, stored.SMTPSecretEncrypted, SMTPSecretColumn.AD(stored.ID)); got != "new-smtp" {
		t.Errorf("SMTP secret = %q, want %q", got, "new-smtp")
	}
	if got := decryptSecret(t, svc, stored.SieveSecretEncrypted, SieveSecretColumn.AD(stored.ID)); got != "new-sieve" {
		t.Errorf("Sieve secret = %q, want %q", got, "new-sieve")
	}
}

// TestServiceUpdateCredentials_ProtocolNotConfiguredRejected: a secret
// for a protocol the account has no stored host for can't be checked
// against stored details, so it is rejected and nothing is written.
func TestServiceUpdateCredentials_ProtocolNotConfiguredRejected(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID

	added, err := svc.AddAccount(context.Background(), userID, sampleAccountConfig()) // IMAP only
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}
	before, err := fs.GetMailAccount(context.Background(), userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}

	tests := []struct {
		name   string
		update func(*AccountConfig)
	}{
		{"smtp", func(c *AccountConfig) { c.SMTP = fullAccountConfig().SMTP }},
		{"sieve", func(c *AccountConfig) { c.Sieve = fullAccountConfig().Sieve }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			update := sampleAccountConfig()
			update.IMAP.Secret = "new-hunter4"
			tc.update(&update)

			err := svc.UpdateCredentials(context.Background(), userID, added.ID, update)
			var invalid *ErrInvalidAccount
			if !errors.As(err, &invalid) {
				t.Fatalf("UpdateCredentials error = %v, want *ErrInvalidAccount", err)
			}
			after, err := fs.GetMailAccount(context.Background(), userID, added.ID)
			if err != nil {
				t.Fatalf("GetMailAccount: %v", err)
			}
			if string(after.IMAPSecretEncrypted) != string(before.IMAPSecretEncrypted) ||
				after.SMTPSecretEncrypted != nil || after.SieveSecretEncrypted != nil {
				t.Fatalf("rejected update wrote secrets")
			}
		})
	}
}

// --- Phase 6 (User Story 4) tests: tasks.md T034 ---
//
// Covers Service.EnrollTwoFactor/VerifyTwoFactor/DisableTwoFactor/
// RegenerateRecoveryCodes/CompleteTwoFactorLogin's Pending->Active
// transition, wrong-code rejection, recovery-code single-use consumption,
// and disable clearing the credential entirely (data-model.md's Two-Factor
// Credential state machine).

// currentTOTPCode decrypts secret's plaintext form is not needed here --
// callers already have the plaintext secret extracted from the
// provisioning URI (extractTOTPSecret) and just need a currently-valid
// code, mirroring totp.go's own VerifyTOTPCode parameters (Period 30, Skew
// 1, Digits 6, SHA1).
func currentTOTPCode(t *testing.T, secret string) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatalf("totp.GenerateCode: %v", err)
	}
	return code
}

// extractTOTPSecret pulls the "secret" query parameter out of an
// otpauth:// provisioning URI (TwoFactorEnrollment.ProvisioningURI), so
// tests can compute a real, currently-valid TOTP code against it without
// needing Service to expose the plaintext secret directly (which it
// deliberately never does outside of totp.go's own GenerateTOTPSecret).
func extractTOTPSecret(t *testing.T, provisioningURI string) string {
	t.Helper()
	u, err := url.Parse(provisioningURI)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", provisioningURI, err)
	}
	secret := u.Query().Get("secret")
	if secret == "" {
		t.Fatalf("provisioning URI %q has no secret query parameter", provisioningURI)
	}
	return secret
}

func loginAndEnrollTwoFactor(t *testing.T, svc *service) (userID string, secret string) {
	t.Helper()

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID = login.Session.UserID

	enrollment, err := svc.EnrollTwoFactor(context.Background(), userID, TwoFactorProof{Password: "hunter2"})
	if err != nil {
		t.Fatalf("EnrollTwoFactor: %v", err)
	}
	if enrollment.ProvisioningURI == "" {
		t.Fatalf("expected a non-empty ProvisioningURI")
	}
	return userID, extractTOTPSecret(t, enrollment.ProvisioningURI)
}

func TestServiceEnrollTwoFactor_PendingDoesNotYetRequireCodeAtLogin(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, _ := loginAndEnrollTwoFactor(t, svc)

	// A second Login for the same account must NOT require 2FA yet --
	// data-model.md: "a row with only PendingSecretEncrypted set ... does
	// NOT yet require a code at login".
	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login while enrollment is pending: %v", err)
	}
	if result.Session.UserID != userID {
		t.Fatalf("Login while pending: UserID = %q, want %q", result.Session.UserID, userID)
	}
}

func TestServiceVerifyTwoFactor_PendingToActiveTransition(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)

	recoveryCodes, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret))
	if err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	if len(recoveryCodes) != recoveryCodeCount {
		t.Fatalf("len(recoveryCodes) = %d, want %d", len(recoveryCodes), recoveryCodeCount)
	}
	for _, c := range recoveryCodes {
		if c == "" {
			t.Fatalf("expected no empty recovery codes, got %v", recoveryCodes)
		}
	}

	cred, ok, err := fs.GetTwoFactorCredential(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetTwoFactorCredential: %v", err)
	}
	if !ok {
		t.Fatalf("expected a Two-Factor Credential row to exist after verification")
	}
	if len(cred.TOTPSecretEncrypted) == 0 {
		t.Fatalf("expected TOTPSecretEncrypted to be set (Active) after verification")
	}
	if len(cred.PendingSecretEncrypted) != 0 {
		t.Fatalf("expected PendingSecretEncrypted to be cleared after verification")
	}

	// Login must now require 2FA.
	_, err = svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login after verification: err = %v, want *ErrTwoFactorRequired", err)
	}
}

func TestServiceVerifyTwoFactor_WrongCodeRejected(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, _ := loginAndEnrollTwoFactor(t, svc)

	_, err := svc.VerifyTwoFactor(context.Background(), userID, "000000")
	if !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("VerifyTwoFactor(wrong code) error = %v, want ErrInvalidCode", err)
	}

	cred, ok, err := fs.GetTwoFactorCredential(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetTwoFactorCredential: %v", err)
	}
	if !ok || len(cred.PendingSecretEncrypted) == 0 {
		t.Fatalf("expected the pending enrollment to remain untouched after a wrong code")
	}
	if len(cred.TOTPSecretEncrypted) != 0 {
		t.Fatalf("expected no Active credential after a wrong verification code")
	}
}

func TestServiceVerifyTwoFactor_NoPendingEnrollment(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	_, err = svc.VerifyTwoFactor(context.Background(), login.Session.UserID, "123456")
	if !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("VerifyTwoFactor with no pending enrollment: err = %v, want ErrInvalidCode", err)
	}
}

func TestServiceDisableTwoFactor_ClearsCredentialEntirely(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	if err := svc.DisableTwoFactor(context.Background(), userID, TwoFactorProof{Code: currentTOTPCode(t, secret)}); err != nil {
		t.Fatalf("DisableTwoFactor: %v", err)
	}

	if _, ok, err := fs.GetTwoFactorCredential(context.Background(), userID); err != nil {
		t.Fatalf("GetTwoFactorCredential: %v", err)
	} else if ok {
		t.Fatalf("expected no Two-Factor Credential row after DisableTwoFactor")
	}
	if codes, err := fs.ListRecoveryCodes(context.Background(), userID); err != nil {
		t.Fatalf("ListRecoveryCodes: %v", err)
	} else if len(codes) != 0 {
		t.Fatalf("expected no recovery codes to remain after DisableTwoFactor, got %d", len(codes))
	}

	// Login must no longer require 2FA.
	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login after DisableTwoFactor: %v", err)
	}
	if result.Session.UserID != userID {
		t.Fatalf("Login after DisableTwoFactor: UserID = %q, want %q", result.Session.UserID, userID)
	}
}

func TestServiceDisableTwoFactor_IdempotentWhenNotEnabled(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if err := svc.DisableTwoFactor(context.Background(), login.Session.UserID, TwoFactorProof{}); err != nil {
		t.Fatalf("DisableTwoFactor on a User with no Two-Factor Credential: %v, want nil (idempotent)", err)
	}
}

func TestServiceRegenerateRecoveryCodes_InvalidatesOldOnes(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	oldCodes, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret))
	if err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	newCodes, err := svc.RegenerateRecoveryCodes(context.Background(), userID, TwoFactorProof{Code: currentTOTPCode(t, secret)})
	if err != nil {
		t.Fatalf("RegenerateRecoveryCodes: %v", err)
	}
	if len(newCodes) != recoveryCodeCount {
		t.Fatalf("len(newCodes) = %d, want %d", len(newCodes), recoveryCodeCount)
	}

	stored, err := fs.ListRecoveryCodes(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListRecoveryCodes: %v", err)
	}
	for _, old := range oldCodes {
		for _, s := range stored {
			if VerifyRecoveryCode(old, s.CodeHash) {
				t.Fatalf("an old recovery code %q still verifies against a stored hash after regeneration", old)
			}
		}
	}
}

func TestServiceRegenerateRecoveryCodes_NotEnabled(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	_, err = svc.RegenerateRecoveryCodes(context.Background(), login.Session.UserID, TwoFactorProof{})
	if !errors.Is(err, ErrTwoFactorNotEnabled) {
		t.Fatalf("RegenerateRecoveryCodes with no active credential: err = %v, want ErrTwoFactorNotEnabled", err)
	}
}

// promoteToAdministrator directly flips a fakeStore User's IsAdministrator
// field, standing in for the operator-driven bootstrap mechanism
// (cmd/server/main.go, tasks.md T046) that is the only real way this ever
// happens outside of tests -- there is deliberately no self-service Service
// method for it.
func promoteToAdministrator(fs *fakeStore, userID string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	u := fs.users[userID]
	u.IsAdministrator = true
	fs.users[userID] = u
}

func TestServiceAdminDisableTwoFactor_NotAdministratorRejected(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	callerLogin, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login (caller): %v", err)
	}

	targetUserID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), targetUserID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	err = svc.AdminDisableTwoFactor(context.Background(), callerLogin.Session.UserID, targetUserID)
	if !errors.Is(err, ErrNotAdministrator) {
		t.Fatalf("AdminDisableTwoFactor by a non-administrator: err = %v, want ErrNotAdministrator", err)
	}

	// The target's Two-Factor Credential must be untouched by the rejected
	// attempt.
	if _, ok, err := fs.GetTwoFactorCredential(context.Background(), targetUserID); err != nil {
		t.Fatalf("GetTwoFactorCredential: %v", err)
	} else if !ok {
		t.Fatalf("expected the target's Two-Factor Credential to remain after a rejected non-administrator attempt")
	}
}

func TestServiceAdminDisableTwoFactor_SuccessClearsCredentialAndRecordsAction(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	adminLogin, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login (admin): %v", err)
	}
	promoteToAdministrator(fs, adminLogin.Session.UserID)

	targetUserID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), targetUserID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	targetSession, err := svc.issueSession(context.Background(), targetUserID)
	if err != nil {
		t.Fatalf("issueSession (target): %v", err)
	}

	if err := svc.AdminDisableTwoFactor(context.Background(), adminLogin.Session.UserID, targetUserID); err != nil {
		t.Fatalf("AdminDisableTwoFactor: %v", err)
	}

	if _, ok, err := fs.GetTwoFactorCredential(context.Background(), targetUserID); err != nil {
		t.Fatalf("GetTwoFactorCredential: %v", err)
	} else if ok {
		t.Fatalf("expected no Two-Factor Credential row for the target after AdminDisableTwoFactor")
	}

	if _, err := fs.GetSession(context.Background(), targetSession.Token); err == nil {
		t.Fatalf("expected the target's existing session to be invalidated by AdminDisableTwoFactor")
	}

	records, err := fs.ListRecoveryActionRecords(context.Background())
	if err != nil {
		t.Fatalf("ListRecoveryActionRecords: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("len(records) = %d, want 1", len(records))
	}
	r := records[0]
	if r.AdministratorUserID != adminLogin.Session.UserID {
		t.Errorf("AdministratorUserID = %q, want %q", r.AdministratorUserID, adminLogin.Session.UserID)
	}
	if r.AffectedUserID != targetUserID {
		t.Errorf("AffectedUserID = %q, want %q", r.AffectedUserID, targetUserID)
	}
	if r.Action != RecoveryActionDisableTwoFactor {
		t.Errorf("Action = %q, want %q", r.Action, RecoveryActionDisableTwoFactor)
	}
}

func TestServiceListRecoveryActions_RestrictedToAdministrators(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	adminLogin, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login (admin): %v", err)
	}
	promoteToAdministrator(fs, adminLogin.Session.UserID)

	nonAdminLogin, err := svc.Login(context.Background(), LoginRequest{Email: "bob@example.com", Password: "hunter2"})
	if err != nil {
		t.Fatalf("Login (non-admin): %v", err)
	}

	if _, err := svc.ListRecoveryActions(context.Background(), nonAdminLogin.Session.UserID); !errors.Is(err, ErrNotAdministrator) {
		t.Fatalf("ListRecoveryActions by a non-administrator: err = %v, want ErrNotAdministrator", err)
	}

	targetUserID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), targetUserID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	if err := svc.AdminDisableTwoFactor(context.Background(), adminLogin.Session.UserID, targetUserID); err != nil {
		t.Fatalf("AdminDisableTwoFactor: %v", err)
	}

	records, err := svc.ListRecoveryActions(context.Background(), adminLogin.Session.UserID)
	if err != nil {
		t.Fatalf("ListRecoveryActions by an administrator: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("len(records) = %d, want 1", len(records))
	}
}

func TestServiceCompleteTwoFactorLogin_ValidTOTPCode(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	_, err := svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}

	session, err := svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, currentTOTPCode(t, secret), netip.Addr{})
	if err != nil {
		t.Fatalf("CompleteTwoFactorLogin: %v", err)
	}
	if session.Session.UserID != userID || session.Session.Token == "" {
		t.Fatalf("CompleteTwoFactorLogin session = %+v, want a non-empty token for user %q", session, userID)
	}
}

func TestServiceCompleteTwoFactorLogin_WrongCodeRejected(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	_, err := svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}

	_, err = svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, "000000", netip.Addr{})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin(wrong code) error = %v, want ErrInvalidCredentials", err)
	}
}

func TestServiceCompleteTwoFactorLogin_UnknownOrExpiredToken(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	_, err := svc.CompleteTwoFactorLogin(context.Background(), "never-issued-token", "123456", netip.Addr{})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin(unknown token) error = %v, want ErrInvalidCredentials", err)
	}
}

func TestServiceCompleteTwoFactorLogin_RecoveryCodeSingleUseConsumption(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	recoveryCodes, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret))
	if err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	firstCode := recoveryCodes[0]

	_, err = svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}

	session, err := svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, firstCode, netip.Addr{})
	if err != nil {
		t.Fatalf("CompleteTwoFactorLogin(recovery code): %v", err)
	}
	if session.Session.UserID != userID {
		t.Fatalf("session.UserID = %q, want %q", session.Session.UserID, userID)
	}

	// Re-using the same recovery code on a fresh pending login must fail
	// (single-use, data-model.md).
	_, err = svc.Login(context.Background(), sampleLoginRequest())
	if !errors.As(err, &twoFactor) {
		t.Fatalf("second Login error = %v, want *ErrTwoFactorRequired", err)
	}

	_, err = svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, firstCode, netip.Addr{})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin(reused recovery code) error = %v, want ErrInvalidCredentials", err)
	}
}

func TestServiceCompleteTwoFactorLogin_PendingTokenExpires(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })

	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}

	base := time.Now()
	svc.now = func() time.Time { return base }

	_, err := svc.Login(context.Background(), sampleLoginRequest())
	var twoFactor *ErrTwoFactorRequired
	if !errors.As(err, &twoFactor) {
		t.Fatalf("Login error = %v, want *ErrTwoFactorRequired", err)
	}

	svc.now = func() time.Time { return base.Add(pendingLoginTTL + time.Second) }

	_, err = svc.CompleteTwoFactorLogin(context.Background(), twoFactor.PendingLoginToken, currentTOTPCode(t, secret), netip.Addr{})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CompleteTwoFactorLogin(expired token) error = %v, want ErrInvalidCredentials", err)
	}
}

func TestServiceGetUser(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	ctx := context.Background()
	user, _, err := fs.CreateUserWithPrimaryAccount(ctx, MailAccount{IMAPHost: "imap.example.com", IMAPUsername: "test"})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount: %v", err)
	}
	if err := fs.SetSignInAddress(ctx, user.ID, "test@example.com"); err != nil {
		t.Fatalf("SetSignInAddress: %v", err)
	}

	got, err := svc.GetUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if got.SignInAddress == nil || *got.SignInAddress != "test@example.com" {
		t.Errorf("SignInAddress = %v, want %q", got.SignInAddress, "test@example.com")
	}

	if _, err := svc.GetUser(ctx, "no-such-user"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("GetUser(unknown) error = %v, want ErrUserNotFound", err)
	}
}

// A session alone can't change the second factor: a wrong code leaves
// two-factor on and the recovery codes as they were.
func TestServiceTwoFactorChanges_NeedACode(t *testing.T) {
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	before, err := fs.ListRecoveryCodes(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListRecoveryCodes: %v", err)
	}

	for _, code := range []string{"", "000000"} {
		wrong := TwoFactorProof{Code: code, Password: "hunter2"}
		if err := svc.DisableTwoFactor(context.Background(), userID, wrong); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("DisableTwoFactor(code %q) err = %v, want ErrInvalidCode", code, err)
		}
		if _, err := svc.RegenerateRecoveryCodes(context.Background(), userID, wrong); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("RegenerateRecoveryCodes(code %q) err = %v, want ErrInvalidCode", code, err)
		}
		if _, err := svc.EnrollTwoFactor(context.Background(), userID, wrong); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("EnrollTwoFactor(code %q) err = %v, want ErrInvalidCode", code, err)
		}
	}

	cred, ok, err := fs.GetTwoFactorCredential(context.Background(), userID)
	if err != nil || !ok || len(cred.TOTPSecretEncrypted) == 0 || len(cred.PendingSecretEncrypted) != 0 {
		t.Fatalf("credential changed by wrong codes: %+v ok=%v err=%v", cred, ok, err)
	}
	after, err := fs.ListRecoveryCodes(context.Background(), userID)
	if err != nil || len(after) != len(before) || after[0].CodeHash[0] != before[0].CodeHash[0] {
		t.Fatalf("recovery codes changed by wrong codes (err %v)", err)
	}
}

// Turning two-factor on needs the mail password, checked against the server.
func TestServiceEnrollTwoFactor_NeedsThePassword(t *testing.T) {
	reject := false
	svc, fs := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		if reject {
			return errors.New("login rejected")
		}
		return nil
	})
	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	reject = true

	_, err = svc.EnrollTwoFactor(context.Background(), login.Session.UserID, TwoFactorProof{Password: "wrong"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("EnrollTwoFactor err = %v, want ErrInvalidCredentials", err)
	}
	if _, ok, err := fs.GetTwoFactorCredential(context.Background(), login.Session.UserID); err != nil || ok {
		t.Fatalf("a wrong password started enrolment (ok=%v err=%v)", ok, err)
	}
}

// Wrong codes on a two-factor change run into the sign-in limit, or a stolen
// session could simply guess six digits.
func TestServiceTwoFactorChanges_AreLimited(t *testing.T) {
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error { return nil })
	svc.twoFactorLimit = NewLimiter(config.Limit{Attempts: 2, Window: time.Hour})
	userID, secret := loginAndEnrollTwoFactor(t, svc)
	if _, err := svc.VerifyTwoFactor(context.Background(), userID, currentTOTPCode(t, secret)); err != nil {
		t.Fatalf("VerifyTwoFactor: %v", err)
	}
	wrong := TwoFactorProof{Code: "000000"}
	for range 2 {
		if err := svc.DisableTwoFactor(context.Background(), userID, wrong); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("DisableTwoFactor err = %v, want ErrInvalidCode", err)
		}
	}
	var tooMany *ErrTooManyAttempts
	if err := svc.DisableTwoFactor(context.Background(), userID, TwoFactorProof{Code: currentTOTPCode(t, secret)}); !errors.As(err, &tooMany) {
		t.Fatalf("DisableTwoFactor past the limit err = %v, want *ErrTooManyAttempts", err)
	}
}
