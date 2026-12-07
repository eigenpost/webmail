//go:build integration

package auth

// Integration test suite exercising the real
// postgres_store.go Store implementation (rather than fake_store_test.go's
// in-memory fake) through the full login -> add-second-account -> switch ->
// update-stale-credentials -> enable-2FA -> admin-disables-2FA flow,
// proving the schema/queries created by
// backend/migrations/0001_account_management.up.sql actually work against a
// real PostgreSQL database.
//
// This file is guarded by the `integration` build tag (mirroring
// backend/internal/imap/internal/smtp/internal/sieve's own
// integration_test.go pattern) so it is excluded from the default
// `go test ./...` loop: running it requires a live, migrated PostgreSQL
// instance reachable via EIGENPOST_TEST_DATABASE_URL, which
// is not available in every dev/CI environment. The suite skips cleanly
// (via integrationStore's t.Skip) rather than failing when that env var is
// unset, so `go test -tags integration ./...` is still safe to run without
// Docker/a live database present -- it just skips.
//
// Live IMAP/SMTP/Sieve connectivity itself is NOT re-verified here -- that
// is already covered by internal/imap/internal/smtp/internal/sieve's own
// integration suites against Greenmail/Mailpit/Dovecot Pigeonhole. This
// suite injects fake connectIMAP/connectSMTP/connectSieve funcs (same seam
// service_test.go's newTestService uses for the fake-store unit suite) so
// it exercises exactly one variable at a time: the real Store, not a second
// copy of protocol-connectivity testing.

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp/totp"
)

// integrationStore reads EIGENPOST_TEST_DATABASE_URL and
// returns a *PostgresStore backed by a fresh connection pool, plus a
// cleanup func. It skips the calling test (rather than failing) when the
// env var is unset, matching the sibling packages' integration_test.go
// convention.
func integrationStore(t *testing.T) *PostgresStore {
	t.Helper()

	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run integration tests against a real PostgreSQL database (make test-integration sets it, see compose.test.yaml); migrations must already be applied")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("pool.Ping: %v (is the postgres container from backend/compose.test.yaml running with backend/migrations/ applied?)", err)
	}
	t.Cleanup(pool.Close)

	return NewPostgresStore(pool)
}

// integrationService builds a *service directly (bypassing NewService, same
// as service_test.go's newTestService) so this suite can inject fake
// connectIMAP/connectSMTP/connectSieve funcs while still using the real
// PostgresStore -- see this file's package doc comment for why live
// protocol connectivity is deliberately not re-exercised here.
func integrationService(t *testing.T, store *PostgresStore, connectIMAP imapConnectFunc) *service {
	t.Helper()

	return &service{
		store:           store,
		keys:            secretstest.Keyring(t),
		tokens:          testTokens(t),
		sessionDuration: time.Hour,
		now:             time.Now,
		connectIMAP:     connectIMAP,
		connectSMTP:     func(ctx context.Context, cfg smtp.SMTPConfig) error { return nil },
		connectSieve:    func(ctx context.Context, cfg sieve.SieveConfig) error { return nil },
		pending:         make(map[string]pendingLogin),
		resolver:        &fakeResolver{},
	}
}

// alwaysOKConnect is a connectIMAP seam that always reports success --
// used everywhere in this suite that isn't specifically testing the
// stale-credentials rejection branch.
func alwaysOKConnect(ctx context.Context, cfg imap.SessionConfig) error { return nil }

// integrationExtractTOTPSecret mirrors service_test.go's
// extractTOTPSecret -- duplicated rather than shared across a _test.go/
// integration_test.go build-tag boundary (both are package auth, but
// service_test.go's helper is itself only compiled into the default,
// non-integration-tagged test binary).
func integrationExtractTOTPSecret(t *testing.T, provisioningURI string) string {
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

// TestService_Integration exercises the full login -> add-second-account ->
// switch -> update-stale-credentials -> enable-2FA ->
// admin-disables-2FA-for-lockout-recovery flow against a
// real PostgreSQL database, proving postgres_store.go's schema/queries
// actually work end-to-end, not just the fake-store-backed unit suite.
func TestService_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()

	// Unique per run (rather than a fixed username) so this suite can be
	// re-run repeatedly against a database that already has rows from a
	// prior run, without tripping the (owner_user_id, imap_host,
	// imap_username) uniqueness constraint.
	runID := time.Now().UnixNano()

	// --- Login (first-time) creates a new User + primary Mail Account. ---
	svc := integrationService(t, store, alwaysOKConnect)

	loginReq := LoginRequest{Email: fmt.Sprintf("alice-integration-%d@example.com", runID), Password: "alicepass"}
	loginResult, err := svc.Login(ctx, loginReq)
	if err != nil {
		t.Fatalf("Login (first-time) error = %v, want nil", err)
	}
	if loginResult.Session.Token == "" {
		t.Fatalf("Login (first-time) returned an empty Session.Token")
	}

	// The database keeps a hash of the token, never the token.
	var rawStored bool
	if err := store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash = $1)`, loginResult.Session.Token).Scan(&rawStored); err != nil {
		t.Fatalf("look for the raw session token: %v", err)
	}
	if rawStored {
		t.Fatalf("the sessions table holds the raw session token")
	}

	user, err := svc.CurrentUser(ctx, loginResult.Session.Token)
	if err != nil {
		t.Fatalf("CurrentUser error = %v, want nil", err)
	}
	if user.PrimaryAccountID == "" {
		t.Fatalf("CurrentUser() PrimaryAccountID is empty, want the newly-created primary Mail Account's ID")
	}

	// Repeat login re-validates against the STORED settings rather than
	// creating a second User.
	loginResult2, err := svc.Login(ctx, loginReq)
	if err != nil {
		t.Fatalf("Login (repeat) error = %v, want nil", err)
	}
	user2, err := svc.CurrentUser(ctx, loginResult2.Session.Token)
	if err != nil {
		t.Fatalf("CurrentUser (repeat) error = %v, want nil", err)
	}
	if user2.ID != user.ID {
		t.Fatalf("repeat Login created a distinct User (%q != %q), want the same User re-validated", user2.ID, user.ID)
	}

	// --- Add a second, non-primary account. ---
	secondCfg := AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host:     "integration-test-2.example.com",
			Port:     993,
			TLSMode:  imap.TLSModeTLS,
			Username: fmt.Sprintf("alice-second-integration-%d", runID),
			Secret:   "secondpass",
		},
	}
	second, err := svc.AddAccount(ctx, user.ID, secondCfg)
	if err != nil {
		t.Fatalf("AddAccount error = %v, want nil", err)
	}
	if second.IsPrimary {
		t.Fatalf("AddAccount() returned IsPrimary = true, want false")
	}

	// --- List/switch: both accounts show up, scoped to this User. ---
	accounts, err := svc.ListAccounts(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListAccounts error = %v, want nil", err)
	}
	if len(accounts) != 2 {
		t.Fatalf("ListAccounts() returned %d accounts, want 2", len(accounts))
	}

	// --- Update-stale-credentials: a rejected re-validation leaves the
	// account needs_update; a correct update restores ok. ---
	svcRejecting := integrationService(t, store, func(ctx context.Context, cfg imap.SessionConfig) error {
		return ErrInvalidCredentials
	})
	err = svcRejecting.UpdateCredentials(ctx, user.ID, second.ID, secondCfg)
	var invalidAccount *ErrInvalidAccount
	if !errors.As(err, &invalidAccount) {
		t.Fatalf("UpdateCredentials (rejected) error = %v, want *ErrInvalidAccount", err)
	}

	updatedCfg := secondCfg
	updatedCfg.IMAP.Secret = "newsecondpass"
	if err := svc.UpdateCredentials(ctx, user.ID, second.ID, updatedCfg); err != nil {
		t.Fatalf("UpdateCredentials (accepted) error = %v, want nil", err)
	}
	accounts, err = svc.ListAccounts(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListAccounts (after update) error = %v, want nil", err)
	}
	for _, a := range accounts {
		if a.ID == second.ID && a.CredentialStatus != CredentialStatusOK {
			t.Fatalf("account %q CredentialStatus = %q after successful UpdateCredentials, want %q", a.ID, a.CredentialStatus, CredentialStatusOK)
		}
	}

	// --- Enable 2FA: enroll, verify (real TOTP code computed via
	// pquerna/otp, not oathtool), and confirm login now requires a second
	// factor. ---
	enrollment, err := svc.EnrollTwoFactor(ctx, user.ID, TwoFactorProof{Password: loginReq.Password})
	if err != nil {
		t.Fatalf("EnrollTwoFactor error = %v, want nil", err)
	}
	secret := integrationExtractTOTPSecret(t, enrollment.ProvisioningURI)
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatalf("totp.GenerateCode: %v", err)
	}
	if _, err := svc.VerifyTwoFactor(ctx, user.ID, code); err != nil {
		t.Fatalf("VerifyTwoFactor error = %v, want nil", err)
	}

	if _, err := svc.Login(ctx, loginReq); err == nil {
		t.Fatalf("Login after enabling 2FA succeeded outright, want ErrTwoFactorRequired")
	} else {
		var twoFactorRequired *ErrTwoFactorRequired
		if !errors.As(err, &twoFactorRequired) {
			t.Fatalf("Login after enabling 2FA error = %v, want *ErrTwoFactorRequired", err)
		}

		completeCode, err := totp.GenerateCode(secret, time.Now().UTC())
		if err != nil {
			t.Fatalf("totp.GenerateCode: %v", err)
		}
		if _, err := svc.CompleteTwoFactorLogin(ctx, twoFactorRequired.PendingLoginToken, completeCode, netip.Addr{}); err != nil {
			t.Fatalf("CompleteTwoFactorLogin error = %v, want nil", err)
		}
	}

	// --- Admin disables 2FA for lockout recovery. ---
	// The fake resolver logs in with the full address.
	adminUsername := fmt.Sprintf("admin-integration-%d@example.org", runID)
	adminLoginReq := LoginRequest{Email: adminUsername, Password: "adminpass"}
	adminLoginResult, err := svc.Login(ctx, adminLoginReq)
	if err != nil {
		t.Fatalf("Login (admin) error = %v, want nil", err)
	}
	adminUser, err := svc.CurrentUser(ctx, adminLoginResult.Session.Token)
	if err != nil {
		t.Fatalf("CurrentUser (admin) error = %v, want nil", err)
	}

	before, err := store.CountAdministrators(ctx)
	if err != nil {
		t.Fatalf("CountAdministrators error = %v", err)
	}
	promoted, err := store.PromoteAdministratorByAddress(ctx, adminUsername)
	if err != nil {
		t.Fatalf("PromoteAdministratorByAddress error = %v, want nil", err)
	}
	if !promoted {
		t.Fatalf("PromoteAdministratorByAddress(%q) = false, want true", adminUsername)
	}
	if after, err := store.CountAdministrators(ctx); err != nil || after != before+1 {
		t.Fatalf("CountAdministrators = %d, %v; want %d", after, err, before+1)
	}

	// A non-administrator (alice) cannot perform the admin action.
	if err := svc.AdminDisableTwoFactor(ctx, user.ID, user.ID); !errors.Is(err, ErrNotAdministrator) {
		t.Fatalf("AdminDisableTwoFactor by non-administrator error = %v, want ErrNotAdministrator", err)
	}

	if err := svc.AdminDisableTwoFactor(ctx, adminUser.ID, user.ID); err != nil {
		t.Fatalf("AdminDisableTwoFactor (by real administrator) error = %v, want nil", err)
	}

	// 2FA is now cleared -- login succeeds directly again, with no
	// ErrTwoFactorRequired branch.
	finalLogin, err := svc.Login(ctx, loginReq)
	if err != nil {
		t.Fatalf("Login after admin-disable-2FA error = %v, want nil", err)
	}
	if finalLogin.Session.Token == "" {
		t.Fatalf("Login after admin-disable-2FA returned an empty Session.Token")
	}

	actions, err := svc.ListRecoveryActions(ctx, adminUser.ID)
	if err != nil {
		t.Fatalf("ListRecoveryActions error = %v, want nil", err)
	}
	foundRecord := false
	for _, a := range actions {
		if a.AdministratorUserID == adminUser.ID && a.AffectedUserID == user.ID && a.Action == RecoveryActionDisableTwoFactor {
			foundRecord = true
			break
		}
	}
	if !foundRecord {
		t.Fatalf("ListRecoveryActions() = %+v, want a record for administrator %q disabling user %q's 2FA", actions, adminUser.ID, user.ID)
	}

	// --- Two-tier auth: the access token minted alongside a real login's
	// Session round-trips against the real User fetched from the real
	// store, and an expired-claims token is rejected. ---
	if finalLogin.AccessToken == "" {
		t.Fatalf("Login (after admin-disable-2FA) returned an empty AccessToken -- want the two-tier auth design's bearer token minted alongside every successful login")
	}

	claims, err := svc.tokens.VerifyAccessToken(finalLogin.AccessToken, time.Now())
	if err != nil {
		t.Fatalf("VerifyAccessToken(finalLogin.AccessToken) error = %v, want nil", err)
	}
	if claims.UserID != user.ID {
		t.Fatalf("VerifyAccessToken claims.UserID = %q, want %q", claims.UserID, user.ID)
	}

	mintedToken, mintedExpiresAt, err := svc.MintAccessToken(ctx, user)
	if err != nil {
		t.Fatalf("MintAccessToken error = %v, want nil", err)
	}
	if mintedExpiresAt.Before(time.Now()) {
		t.Fatalf("MintAccessToken() expiresAt = %v, want a time in the future", mintedExpiresAt)
	}
	roundTripClaims, err := svc.tokens.VerifyAccessToken(mintedToken, time.Now())
	if err != nil {
		t.Fatalf("VerifyAccessToken(MintAccessToken's own token) error = %v, want nil", err)
	}
	if roundTripClaims.UserID != user.ID {
		t.Fatalf("VerifyAccessToken(MintAccessToken's token) claims.UserID = %q, want %q", roundTripClaims.UserID, user.ID)
	}

	expiredToken, err := svc.tokens.MintAccessToken(AccessTokenClaims{
		UserID:    user.ID,
		ExpiresAt: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("MintAccessToken (expired claims) error = %v, want nil", err)
	}
	if _, err := svc.tokens.VerifyAccessToken(expiredToken, time.Now()); !errors.Is(err, ErrAccessTokenExpired) {
		t.Fatalf("VerifyAccessToken(expired token) error = %v, want ErrAccessTokenExpired", err)
	}
}

// TestService_Integration_UpdateCredentialsKeepsOmittedSecrets covers
// TestServiceUpdateCredentials_OmittedProtocolsKeepStoredSecrets against
// the real PostgresStore: an IMAP-only
// credentials update must keep the stored SMTP and Sieve secrets (the
// COALESCE in UpdateMailAccountCredentials), and an update that does send
// SMTP must replace it.
func TestService_Integration_UpdateCredentialsKeepsOmittedSecrets(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	runID := time.Now().UnixNano()
	svc := integrationService(t, store, alwaysOKConnect)

	loginResult, err := svc.Login(ctx, LoginRequest{Email: fmt.Sprintf("alice-b10-integration-%d@example.com", runID), Password: "alicepass"})
	if err != nil {
		t.Fatalf("Login error = %v, want nil", err)
	}
	userID := loginResult.Session.UserID

	username := fmt.Sprintf("alice-b10-second-%d", runID)
	added, err := svc.AddAccount(ctx, userID, AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host: "integration-test-2.example.com", Port: 993, TLSMode: imap.TLSModeTLS,
			Username: username, Secret: "imappass",
		},
		SMTP: &SMTPConnectionConfig{
			Host: "integration-test-2.example.com", Port: 587, TLSMode: imap.TLSModeStartTLS,
			Username: username, Secret: "smtppass",
		},
		Sieve: &SieveConnectionConfig{
			Host: "integration-test-2.example.com", Port: 4190, TLSMode: imap.TLSModeStartTLS,
			Username: username, Secret: "sievepass",
		},
	})
	if err != nil {
		t.Fatalf("AddAccount error = %v, want nil", err)
	}

	decrypt := func(label string, encrypted, ad []byte) string {
		t.Helper()
		if encrypted == nil {
			t.Fatalf("%s secret is NULL, want it kept", label)
		}
		plain, err := svc.keys.Open(encrypted, ad)
		if err != nil {
			t.Fatalf("Decrypt %s secret: %v", label, err)
		}
		return string(plain)
	}

	imapOnly := AccountConfig{IMAP: IMAPConnectionConfig{Secret: "imappass2"}}
	if err := svc.UpdateCredentials(ctx, userID, added.ID, imapOnly); err != nil {
		t.Fatalf("UpdateCredentials (IMAP only) error = %v, want nil", err)
	}
	stored, err := store.GetMailAccount(ctx, userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount error = %v, want nil", err)
	}
	for _, c := range []struct{ label, got, want string }{
		{"IMAP", decrypt("IMAP", stored.IMAPSecretEncrypted, IMAPSecretColumn.AD(stored.ID)), "imappass2"},
		{"SMTP", decrypt("SMTP", stored.SMTPSecretEncrypted, SMTPSecretColumn.AD(stored.ID)), "smtppass"},
		{"Sieve", decrypt("Sieve", stored.SieveSecretEncrypted, SieveSecretColumn.AD(stored.ID)), "sievepass"},
	} {
		if c.got != c.want {
			t.Errorf("%s secret after IMAP-only update = %q, want %q", c.label, c.got, c.want)
		}
	}

	withSMTP := AccountConfig{
		IMAP: IMAPConnectionConfig{Secret: "imappass3"},
		SMTP: &SMTPConnectionConfig{Secret: "smtppass2"},
	}
	if err := svc.UpdateCredentials(ctx, userID, added.ID, withSMTP); err != nil {
		t.Fatalf("UpdateCredentials (IMAP + SMTP) error = %v, want nil", err)
	}
	stored, err = store.GetMailAccount(ctx, userID, added.ID)
	if err != nil {
		t.Fatalf("GetMailAccount error = %v, want nil", err)
	}
	if got := decrypt("SMTP", stored.SMTPSecretEncrypted, SMTPSecretColumn.AD(stored.ID)); got != "smtppass2" {
		t.Errorf("SMTP secret after SMTP update = %q, want %q", got, "smtppass2")
	}
	if got := decrypt("Sieve", stored.SieveSecretEncrypted, SieveSecretColumn.AD(stored.ID)); got != "sievepass" {
		t.Errorf("Sieve secret after SMTP update = %q, want %q", got, "sievepass")
	}
	if stored.SMTPHost == nil || *stored.SMTPHost != "integration-test-2.example.com" {
		t.Errorf("stored SMTP host changed by a credentials update: %v", stored.SMTPHost)
	}
}

// TestService_Integration_SignInRace runs the first sign-in race
// (sign_in_race_test.go) against the real unique index, a few times since
// one round can go either way, and counts the rows it left.
func TestService_Integration_SignInRace(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	for round := range 5 {
		addr := fmt.Sprintf("alice-race-%d-%d@example.com", time.Now().UnixNano(), round)
		checkSignInRace(t, integrationService(t, store, nil), store, addr)

		var users, accounts int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE sign_in_address = $1`, addr).Scan(&users); err != nil {
			t.Fatalf("count users: %v", err)
		}
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM mail_accounts WHERE imap_username = $1`, addr).Scan(&accounts); err != nil {
			t.Fatalf("count accounts: %v", err)
		}
		if users != 1 || accounts != 1 {
			t.Fatalf("round %d: %d users and %d accounts, want one of each", round, users, accounts)
		}
	}
}

// TestPostgresStore_Integration_SignInAddress runs the sign-in address
// Store contract (sign_in_address_test.go) against the real schema: set,
// find, a clash on the unique index, and unset users never clashing.
func TestPostgresStore_Integration_SignInAddress(t *testing.T) {
	store := integrationStore(t)
	checkSignInAddressStore(t, store, fmt.Sprintf("%d", time.Now().UnixNano()))
}

// TestPostgresStore_Integration_UpdateMailAccountServers runs the
// UpdateMailAccountServers contract (login_test.go) against PostgreSQL.
func TestPostgresStore_Integration_UpdateMailAccountServers(t *testing.T) {
	store := integrationStore(t)
	checkUpdateMailAccountServersStore(t, store, fmt.Sprintf("%d", time.Now().UnixNano()))
}

// TestPostgresStore_Integration_TrustedSenders runs the trusted senders
// Store contract (trusted_senders_test.go) against 0003_trusted_senders.
func TestPostgresStore_Integration_TrustedSenders(t *testing.T) {
	store := integrationStore(t)
	checkTrustedSendersStore(t, store, fmt.Sprintf("%d", time.Now().UnixNano()))
}

// TestPostgresStore_Integration_Preferences runs the preferences Store
// contract (preferences_test.go) against 0004_user_preferences, including
// concurrent patches to different fields of one row.
func TestPostgresStore_Integration_Preferences(t *testing.T) {
	store := integrationStore(t)
	checkPreferencesStore(t, store, fmt.Sprintf("%d", time.Now().UnixNano()))
}

// TestPostgresStore_Integration_ProviderAccounts runs the provider account
// Store contract (provider_accounts_test.go) against 0014_provider_accounts,
// and shows the row check refusing an account that mixes a password and a
// grant.
func TestPostgresStore_Integration_ProviderAccounts(t *testing.T) {
	store := integrationStore(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	checkProviderAccountStore(t, store, suffix)

	ctx := context.Background()
	u, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
		IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "carol-" + suffix, IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: u.ID, IMAPHost: "outlook.office365.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "carol-" + suffix + "@example.net", IMAPSecretEncrypted: []byte{1},
		SignInKind: SignInMicrosoft, ProviderGrantEncrypted: []byte{2},
	})
	if err == nil {
		t.Fatal("a provider account with a password was stored")
	}
	accounts, err := store.ListMailAccounts(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 {
		t.Fatalf("%d accounts after the refused insert, want only the primary", len(accounts))
	}
}
