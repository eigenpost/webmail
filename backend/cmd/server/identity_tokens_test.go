package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// identityAccountStore keeps one account in memory: the parts of auth.Store
// the identity store and the credential statuses use. Any other call panics
// on the nil embedded Store.
type identityAccountStore struct {
	auth.Store
	mu      sync.Mutex
	account auth.MailAccount
}

func (s *identityAccountStore) GetMailAccount(ctx context.Context, userID, accountID string) (auth.MailAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID != s.account.OwnerUserID || accountID != s.account.ID {
		return auth.MailAccount{}, auth.ErrMailAccountNotFound
	}
	return s.account, nil
}

func (s *identityAccountStore) SetMailAccountCredentialStatus(ctx context.Context, userID, accountID, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account.CredentialStatus = status
	return nil
}

func (s *identityAccountStore) SwitchMailAccountToIdentity(ctx context.Context, userID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ifPassword != nil && (s.account.SignsInWithTokens() || !bytes.Equal(ifPassword, s.account.IMAPSecretEncrypted)) {
		return auth.ErrMailAccountNotFound
	}
	s.account.SignInKind = auth.SignInEigenpost
	s.account.IdentityRefreshEncrypted, s.account.IdentitySessionID = refresh, sessionID
	s.account.IMAPSecretEncrypted, s.account.SMTPSecretEncrypted, s.account.SieveSecretEncrypted = nil, nil, nil
	s.account.CredentialStatus = auth.CredentialStatusOK
	return nil
}

func (s *identityAccountStore) RotateIdentityRefresh(ctx context.Context, userID, accountID, sessionID string, refresh []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.account.SignsInWithTokens() || s.account.IdentitySessionID != sessionID {
		return auth.ErrMailAccountNotFound
	}
	s.account.IdentityRefreshEncrypted = refresh
	return nil
}

func (s *identityAccountStore) snapshot() auth.MailAccount {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account
}

// identityEndpoint is the identity service for alice@example.org with the
// password "Alice-password-1": the password gives access-1 with refresh-1,
// which lapses at once; refresh-1 gives access-2 with refresh-2; anything
// else is refused.
func identityEndpoint(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		answer := map[string]any{"error": "invalid_grant", "reason": "credentials"}
		status := http.StatusBadRequest
		switch {
		case r.PostForm.Get("grant_type") == "password" && r.PostForm.Get("username") == "alice@example.org" && r.PostForm.Get("password") == "Alice-password-1":
			answer = map[string]any{"access_token": "access-1", "token_type": "Bearer", "expires_in": 30, "refresh_token": "refresh-1", "session_id": "sid-1"}
			status = http.StatusOK
		case r.PostForm.Get("grant_type") == "refresh_token" && r.PostForm.Get("refresh_token") == "refresh-1":
			answer = map[string]any{"access_token": "access-2", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-2", "session_id": "sid-1"}
			status = http.StatusOK
		}
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A password account on the bundled server trades its stored password once
// at its first sign-in, after which it holds only the sealed refresh token;
// IMAP signs in with the access token, renewed from the stored session; SMTP,
// ManageSieve and CalDAV get the same tokens; a refused refresh marks the
// account needs_update, as a refused password does; no token or password
// reaches a log line.
func TestIdentityAccountSessions(t *testing.T) {
	keyring := secretstest.Keyring(t)
	endpoint := identityEndpoint(t)
	client, err := identity.NewClient(endpoint.URL+"/identity/", "eigenpost-webmail", "epcs_test", identity.WithHTTPClient(endpoint.Client()))
	if err != nil {
		t.Fatal(err)
	}
	imapSrv := imaptest.NewServer(t)
	t.Cleanup(imapSrv.Close)
	host, portText, err := net.SplitHostPort(imapSrv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}

	password, err := keyring.Seal([]byte("Alice-password-1"), auth.IMAPSecretColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	smtpPassword, err := keyring.Seal([]byte("Alice-password-1"), auth.SMTPSecretColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	address := "alice@example.org"
	smtpHost, smtpPort, smtpTLS := host, 587, imap.TLSModeStartTLS
	store := &identityAccountStore{account: auth.MailAccount{
		ID: "acct-1", OwnerUserID: "user-1", IMAPHost: host, IMAPPort: port, IMAPTLSMode: imap.TLSModeNone, IMAPUsername: address,
		IMAPSecretEncrypted: password,
		SMTPHost:            &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &address, SMTPSecretEncrypted: smtpPassword,
		SignInKind: auth.SignInPassword, CredentialStatus: auth.CredentialStatusOK,
	}}

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	tokens := identity.NewTokens(client, &identityStore{store: store, keyring: keyring}, identity.WithLogger(logger))
	creds := mailCredentials{keyring: keyring, identity: tokens, bundledIMAPHost: host}
	statuses := newCredentialStatuses(logger)
	statuses.store, statuses.keyring = store, keyring
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	login := func() error {
		cfg, err := imapSessionConfig(creds, directDial, store.snapshot())
		if err != nil {
			return err
		}
		if cfg.Secret != "" || cfg.Token == nil {
			t.Fatalf("bundled account IMAP config has a secret or no token source")
		}
		done, err := statuses.start("user-1", cfg)
		if err != nil {
			return err
		}
		s := &imap.Session{Logger: logger}
		err = s.Connect(ctx, cfg)
		done(err)
		if cerr := s.Close(ctx); cerr != nil {
			t.Error(cerr)
		}
		return err
	}

	// The first sign-in trades the stored password.
	imapSrv.SetToken("access-1")
	if err := login(); err != nil {
		t.Fatalf("sign-in with the traded token: %v", err)
	}
	moved := store.snapshot()
	if moved.SignInKind != auth.SignInEigenpost || moved.IdentitySessionID != "sid-1" || moved.IMAPSecretEncrypted != nil || moved.SMTPSecretEncrypted != nil {
		t.Fatalf("after the trade: %+v", moved)
	}
	refresh, err := keyring.Open(moved.IdentityRefreshEncrypted, auth.IdentityRefreshColumn.AD("acct-1"))
	if err != nil || string(refresh) != "refresh-1" {
		t.Fatalf("stored refresh token %q, %v", refresh, err)
	}

	// access-1 lapses within the minute, so the next sign-in renews it.
	imapSrv.SetToken("access-2")
	if err := login(); err != nil {
		t.Fatalf("sign-in with the renewed token: %v", err)
	}
	if refresh, err := keyring.Open(store.snapshot().IdentityRefreshEncrypted, auth.IdentityRefreshColumn.AD("acct-1")); err != nil || string(refresh) != "refresh-2" {
		t.Fatalf("stored refresh token %q, %v; want the rotated one", refresh, err)
	}

	smtpCfg, err := smtpConfigFor(creds, directDial, store.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if token, err := smtpCfg.Token(ctx); err != nil || token != "access-2" || smtpCfg.Secret != "" {
		t.Fatalf("SMTP token %q, %v", token, err)
	}
	sieveCfg, err := sieveConfigResolver(creds, directDial, sieveSources{
		bundledIMAPHost: host, bundledSieve: &config.Endpoint{Host: host, Port: 4190, TLS: config.NoTLS},
	})(requestContextFor(t, testTokens(t), store.snapshot()), "acct-1")
	if err != nil {
		t.Fatal(err)
	}
	if token, err := sieveCfg.Token(ctx); err != nil || token != "access-2" || sieveCfg.Secret != "" {
		t.Fatalf("ManageSieve token %q, %v", token, err)
	}

	// The session ends at the service: the next renewal is refused.
	tokens.Forget("acct-1")
	err = login()
	var reauth *imap.ErrReauthRequired
	if !errors.As(err, &reauth) || !errors.Is(err, identity.ErrInvalidGrant) {
		t.Fatalf("sign-in after the session ended: %v, want ErrReauthRequired", err)
	}
	if got := store.snapshot().CredentialStatus; got != auth.CredentialStatusNeedsUpdate {
		t.Fatalf("credential status %q, want needs_update", got)
	}
	if err := login(); !errors.Is(err, errStoredPasswordRefused) {
		t.Fatalf("next sign-in: %v, want it refused without trying", err)
	}
	var smtpReauth *smtp.ErrReauthRequired
	if _, err := smtpCfg.Token(ctx); !errors.As(err, &smtpReauth) {
		t.Fatalf("SMTP token after the session ended: %v, want smtp.ErrReauthRequired", err)
	}
	var sieveReauthErr *sieve.ErrReauthRequired
	if _, err := sieveCfg.Token(ctx); !errors.As(err, &sieveReauthErr) {
		t.Fatalf("ManageSieve token after the session ended: %v, want reauth", err)
	}

	for _, secret := range []string{"Alice-password-1", "refresh-1", "refresh-2", "access-1", "access-2", "epcs_test"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("a log line carries %q", secret)
		}
	}

	// Without the identity service an eigenpost account has nothing to sign
	// in with, and is asked to sign in again.
	off := mailCredentials{keyring: keyring}
	cfg, err := imapSessionConfig(off, directDial, store.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Token(ctx); !errors.As(err, &reauth) {
		t.Fatalf("without the identity service: %v, want reauth", err)
	}
}

// A stored password the server no longer takes isn't deleted: the account is
// marked needs_update and the password isn't sent again.
func TestIdentityTradeOfAStalePassword(t *testing.T) {
	keyring := secretstest.Keyring(t)
	endpoint := identityEndpoint(t)
	client, err := identity.NewClient(endpoint.URL+"/identity/", "eigenpost-webmail", "epcs_test", identity.WithHTTPClient(endpoint.Client()))
	if err != nil {
		t.Fatal(err)
	}
	imapSrv := imaptest.NewServer(t)
	t.Cleanup(imapSrv.Close)
	host, portText, err := net.SplitHostPort(imapSrv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := keyring.Seal([]byte("Alice-password-0"), auth.IMAPSecretColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	store := &identityAccountStore{account: auth.MailAccount{
		ID: "acct-1", OwnerUserID: "user-1", IMAPHost: host, IMAPPort: port, IMAPTLSMode: imap.TLSModeNone,
		IMAPUsername: "alice@example.org", IMAPSecretEncrypted: stale, CredentialStatus: auth.CredentialStatusOK,
	}}
	creds := mailCredentials{keyring: keyring, identity: identity.NewTokens(client, &identityStore{store: store, keyring: keyring}), bundledIMAPHost: host}
	statuses := newCredentialStatuses(slog.Default())
	statuses.store, statuses.keyring = store, keyring

	cfg, err := imapSessionConfig(creds, directDial, store.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	done, err := statuses.start("user-1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &imap.Session{}
	err = s.Connect(context.Background(), cfg)
	done(err)
	if !errors.As(err, new(*imap.ErrReauthRequired)) {
		t.Fatalf("err = %v, want reauth", err)
	}
	account := store.snapshot()
	if account.CredentialStatus != auth.CredentialStatusNeedsUpdate || account.SignInKind == auth.SignInEigenpost || !bytes.Equal(account.IMAPSecretEncrypted, stale) {
		t.Fatalf("after a refused trade: %+v", account)
	}
	if imapSrv.Logins() != 0 {
		t.Errorf("%d IMAP logins without a token", imapSrv.Logins())
	}
}
