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

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/imap/imaptest"
	"github.com/imapio/webmail/backend/internal/provider"
	"github.com/imapio/webmail/backend/internal/secrets/secretstest"
	"github.com/imapio/webmail/backend/internal/smtp"
)

// grantAccountStore keeps one provider account in memory: the parts of
// auth.Store the token source and the credential statuses use. Any other
// call panics on the nil embedded Store.
type grantAccountStore struct {
	auth.Store
	mu      sync.Mutex
	account auth.MailAccount
}

func (s *grantAccountStore) GetMailAccount(ctx context.Context, userID, accountID string) (auth.MailAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID != s.account.OwnerUserID || accountID != s.account.ID {
		return auth.MailAccount{}, auth.ErrMailAccountNotFound
	}
	return s.account, nil
}

func (s *grantAccountStore) SetMailAccountCredentialStatus(ctx context.Context, userID, accountID, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account.CredentialStatus = status
	return nil
}

func (s *grantAccountStore) SetProviderGrant(ctx context.Context, userID, accountID string, grant []byte, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account.ProviderGrantEncrypted, s.account.ProviderGrantRenewedAt = grant, &at
	return nil
}

func (s *grantAccountStore) SetProviderGrantRenewedAt(ctx context.Context, userID, accountID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account.ProviderGrantRenewedAt = &at
	return nil
}

func (s *grantAccountStore) snapshot() auth.MailAccount {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account
}

// tokenEndpoint answers refresh requests: refresh-1 rotates to refresh-2
// with access-1; any other grant is invalid_grant.
func tokenEndpoint(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		answer := map[string]any{"access_token": "access-1", "refresh_token": "refresh-2", "token_type": "Bearer", "expires_in": 3600}
		if r.PostForm.Get("refresh_token") != "refresh-1" {
			w.WriteHeader(http.StatusBadRequest)
			answer = map[string]any{"error": "invalid_grant"}
		}
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A provider account signs in to IMAP and SMTP with tokens renewed from its
// sealed grant; the rotated grant is stored sealed; a grant the provider
// withdrew marks the account needs_update, as a refused password does, and
// no token reaches a log line.
func TestProviderAccountSessions(t *testing.T) {
	keyring := secretstest.Keyring(t)
	endpoint := tokenEndpoint(t)
	p, err := provider.New(config.Provider{Name: provider.Microsoft, ClientID: "client", ClientSecret: "client-secret"},
		provider.WithEndpoint(endpoint.URL+"/authorize", endpoint.URL+"/token"), provider.WithHTTPClient(endpoint.Client()))
	if err != nil {
		t.Fatal(err)
	}

	imapSrv := imaptest.NewServer(t)
	t.Cleanup(imapSrv.Close)
	imapSrv.SetToken("access-1")
	host, portText, err := net.SplitHostPort(imapSrv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}

	sealed, err := keyring.Seal([]byte("refresh-1"), auth.ProviderGrantColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	address := "alice@example.org"
	smtpHost, smtpPort, smtpTLS := "smtp.example.org", 587, imap.TLSModeStartTLS
	store := &grantAccountStore{account: auth.MailAccount{
		ID: "acct-1", OwnerUserID: "user-1", IMAPHost: host, IMAPPort: port, IMAPTLSMode: imap.TLSModeNone, IMAPUsername: address,
		SMTPHost: &smtpHost, SMTPPort: &smtpPort, SMTPTLSMode: &smtpTLS, SMTPUsername: &address,
		SignInKind: auth.SignInMicrosoft, ProviderGrantEncrypted: sealed, CredentialStatus: auth.CredentialStatusOK,
	}}

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	tokens := provider.NewTokens(map[string]*provider.Provider{provider.Microsoft: p}, sealedGrants{store: store, keyring: keyring}, logger)
	creds := mailCredentials{keyring: keyring, tokens: tokens}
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
			t.Fatalf("provider account IMAP config has a secret or no token source")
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

	if err := login(); err != nil {
		t.Fatalf("sign-in with the renewed token: %v", err)
	}
	stored := store.snapshot()
	refresh, err := keyring.Open(stored.ProviderGrantEncrypted, auth.ProviderGrantColumn.AD("acct-1"))
	if err != nil || string(refresh) != "refresh-2" || stored.ProviderGrantRenewedAt == nil {
		t.Fatalf("stored grant %q (%v), renewed %v; want the rotated grant sealed for its row", refresh, err, stored.ProviderGrantRenewedAt)
	}

	smtpCfg, err := smtpConfigFor(creds, directDial, stored)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := smtpCfg.Token(ctx); err != nil || token != "access-1" || smtpCfg.Secret != "" {
		t.Fatalf("SMTP token %q, %v", token, err)
	}

	// The provider withdraws the grant: the stored one no longer renews.
	withdrawn, err := keyring.Seal([]byte("refresh-withdrawn"), auth.ProviderGrantColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProviderGrant(ctx, "user-1", "acct-1", withdrawn, time.Now()); err != nil {
		t.Fatal(err)
	}
	tokens.Forget("acct-1")

	err = login()
	var reauth *imap.ErrReauthRequired
	if !errors.As(err, &reauth) || !errors.Is(err, provider.ErrInvalidGrant) {
		t.Fatalf("sign-in with a withdrawn grant: %v, want ErrReauthRequired", err)
	}
	if got := store.snapshot().CredentialStatus; got != auth.CredentialStatusNeedsUpdate {
		t.Fatalf("credential status %q, want needs_update", got)
	}
	if err := login(); !errors.Is(err, errStoredPasswordRefused) {
		t.Fatalf("next sign-in: %v, want it refused without trying", err)
	}
	smtpCfg, err = smtpConfigFor(creds, directDial, store.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var smtpReauth *smtp.ErrReauthRequired
	if _, err := smtpCfg.Token(ctx); !errors.As(err, &smtpReauth) {
		t.Fatalf("SMTP token with a withdrawn grant: %v, want smtp.ErrReauthRequired", err)
	}

	for _, secret := range []string{"refresh-1", "refresh-2", "refresh-withdrawn", "access-1", "client-secret"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("a log line carries %q", secret)
		}
	}

	// Without a configured provider, a provider account can't sign in.
	if _, err := imapSessionConfig(mailCredentials{keyring: keyring}, directDial, stored); err == nil {
		t.Error("an IMAP config was built without the provider")
	}
	if _, err := smtpConfigFor(mailCredentials{keyring: keyring}, directDial, stored); err == nil {
		t.Error("an SMTP config was built without the provider")
	}
}

func TestProviderTokensSetup(t *testing.T) {
	none, err := config.Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := providerTokens(slog.Default(), none, nil, secretstest.Keyring(t))
	if err != nil || tokens != nil {
		t.Fatalf("without providers: %v, %v; want none", tokens, err)
	}
	// Parse reads no secret files, so the secret is missing and set-up fails.
	parsed, err := config.Parse([]byte("providers:\n  google: {clientId: g, clientSecretFile: g}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := providerTokens(slog.Default(), parsed, nil, secretstest.Keyring(t)); err == nil {
		t.Fatal("a provider without its secret was set up")
	}
}
