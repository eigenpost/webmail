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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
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
	tokens := provider.NewTokens(provider.NewSet(map[string]*provider.Provider{provider.Microsoft: p}), sealedGrants{store: store, keyring: keyring}, logger)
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
	providers, err := buildProviders(none)
	if err != nil || len(providers) != 0 {
		t.Fatalf("without providers: %v, %v; want none", providers, err)
	}
	// The cache is there anyway: an administrator can set a provider up later.
	if tokens := providerTokens(slog.Default(), provider.NewSet(providers), nil, secretstest.Keyring(t)); tokens == nil {
		t.Fatal("no token cache without providers")
	}
	// Parse reads no secret files, so the secret is missing and set-up fails.
	parsed, err := config.Parse([]byte("providers:\n  google: {clientId: g, clientSecretFile: g}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildProviders(parsed); err == nil {
		t.Fatal("a provider without its secret was set up")
	}
}

// A provider account answers the Sieve routes as an account without a
// Sieve server, with nothing dialled, even where the operator names one
// for its domain.
func TestProviderAccountSieveRoutes(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	operator, err := config.Parse([]byte(`
servers:
  - domains: [gmail.com]
    imap: {host: imap.gmail.com, port: 993, tls: tls}
    smtp: {host: smtp.gmail.com, port: 465, tls: tls}
    sieve: {host: sieve.example.com, port: 4190, tls: starttls}
`))
	if err != nil {
		t.Fatal(err)
	}
	account := auth.MailAccount{ID: "acct-1", OwnerUserID: "user-a", IMAPHost: "imap.gmail.com", IMAPUsername: "alice@gmail.com",
		SignInKind: auth.SignInGoogle, ProviderGrantEncrypted: []byte{1}}
	resolve := sieveConfigResolver(mailCredentials{keyring: keyring}, func(string) imap.DialFunc {
		t.Error("a Sieve connection was dialled for a provider account")
		return nil
	}, sieveSources{operator: operator})

	mux := http.NewServeMux()
	// No manager and no user reader: either being used fails the test.
	mux.Handle("GET /api/v1/accounts/{accountID}/auto-reply", api.NewAutoReplyHandlers(nil, resolve, nil))
	mux.Handle("GET /api/v1/accounts/{accountID}/filters", api.NewFiltersHandlers(nil, resolve, nil))
	handler := api.RequireAccessToken(enc, api.AccessCheck{})(api.RequireAccountOwnership(func(context.Context, string, string) (auth.MailAccount, error) {
		return account, nil
	})(mux))
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-a", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"/api/v1/accounts/acct-1/auto-reply": {http.StatusOK, `{"available":false}`},
		"/api/v1/accounts/acct-1/filters":    {http.StatusNotFound, `"error":"sieve_not_configured"`},
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want.status || !strings.Contains(rec.Body.String(), want.body) {
			t.Errorf("GET %s = %d %s, want %d %s", path, rec.Code, rec.Body, want.status, want.body)
		}
	}
}

// grantUserStore is the accountReader contacts need, for one provider user.
type grantUserStore struct {
	user    auth.User
	account auth.MailAccount
}

func (s grantUserStore) GetUserByID(ctx context.Context, id string) (auth.User, error) {
	return s.user, nil
}
func (s grantUserStore) GetMailAccount(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error) {
	return s.account, nil
}

// A provider user's address book is Eigenpost's own: the server's would need
// the password the account doesn't have.
func TestProviderAccountContacts(t *testing.T) {
	operator, err := config.Parse([]byte(`
servers:
  - domains: [gmail.com]
    imap: {host: imap.gmail.com, port: 993, tls: tls}
    smtp: {host: smtp.gmail.com, port: 465, tls: tls}
    contacts: {type: carddav, url: "https://dav.example.com/card/"}
`))
	if err != nil {
		t.Fatal(err)
	}
	address := "alice@gmail.com"
	store := grantUserStore{
		user:    auth.User{ID: "user-a", PrimaryAccountID: "acct-1", SignInAddress: &address},
		account: auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, ProviderGrantEncrypted: []byte{1}},
	}
	_, where, err := contactsSource(operator, store, secretstest.Keyring(t), nil)(context.Background(), auth.User{ID: "user-a"})
	if err != nil || where != api.ContactsInEigenpost {
		t.Fatalf("contacts: %q, %v; want Eigenpost's own", where, err)
	}
}

func TestMountProviderRoutes(t *testing.T) {
	cfg, err := config.Parse([]byte("providers:\n  google: {clientId: g, clientSecretFile: g}\n"))
	if err != nil {
		t.Fatal(err)
	}
	none := http.NewServeMux()
	mountProviderRoutes(none, slog.Default(), nil, cfg, access.Evaluator{Config: cfg}, nil, secretstest.Keyring(t), nil, true)
	rec := httptest.NewRecorder()
	none.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers/google/start?intent=signin", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without providers: %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	none.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers/match?email=alice@gmail.com", nil))
	if body := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || body != `{"configured":false,"provider":"google"}` {
		t.Fatalf("match without providers: %d %s", rec.Code, body)
	}

	p, err := provider.New(config.Provider{Name: provider.Google, ClientID: "g", ClientSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mountProviderRoutes(mux, slog.Default(), provider.NewSet(map[string]*provider.Provider{provider.Google: p}), cfg, access.Evaluator{Config: cfg}, nil, secretstest.Keyring(t), nil, true)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mail.example.com/api/v1/auth/providers/google/start?intent=signin", nil))
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "https://accounts.google.com/") ||
		!strings.Contains(rec.Header().Get("Location"), url.QueryEscape("https://mail.example.com/api/v1/auth/providers/google/callback")) {
		t.Fatalf("start: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

// An account on the bundled server gets the bundled block's ManageSieve, with
// its IMAP login, and none when the block names no sieve.
func TestBundledAccountSieveConfig(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	sealed, err := keyring.Seal([]byte("mailbox-password-1"), auth.IMAPSecretColumn.AD("acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	account := auth.MailAccount{ID: "acct-1", OwnerUserID: "user-a", IMAPHost: "MOX.", IMAPUsername: "alice@example.org", IMAPSecretEncrypted: sealed}
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-a", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	resolveWith := func(sieveEndpoint *config.Endpoint) (sieve.SieveConfig, error) {
		t.Helper()
		resolve := sieveConfigResolver(mailCredentials{keyring: keyring}, func(string) imap.DialFunc { return nil },
			sieveSources{bundledIMAPHost: "mox", bundledSieve: sieveEndpoint})
		var got sieve.SieveConfig
		var gotErr error
		handler := api.RequireAccessToken(enc, api.AccessCheck{})(api.RequireAccountOwnership(func(context.Context, string, string) (auth.MailAccount, error) {
			return account, nil
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, gotErr = resolve(r.Context(), r.PathValue("accountID"))
		})))
		mux := http.NewServeMux()
		mux.Handle("GET /api/v1/accounts/{accountID}/filters", handler)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct-1/filters", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		mux.ServeHTTP(httptest.NewRecorder(), req)
		return got, gotErr
	}

	if _, err := resolveWith(nil); !errors.Is(err, config.ErrSieveNotConfigured) {
		t.Errorf("without sieve: %v, want ErrSieveNotConfigured", err)
	}
	got, err := resolveWith(&config.Endpoint{Host: "mox", Port: 4190, TLS: config.NoTLS})
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "mox" || got.Port != 4190 || got.TLSMode != imap.TLSModeNone || got.Username != "alice@example.org" || got.Secret != "mailbox-password-1" {
		t.Errorf("config = %+v", got)
	}
}
