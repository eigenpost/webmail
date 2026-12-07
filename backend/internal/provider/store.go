package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// SecretColumn is where a dashboard registration's client secret is kept,
// sealed with the keyset and bound to its provider's row.
var SecretColumn = secrets.Column{Table: "provider_settings", Name: "secret_sealed", IDColumn: "provider"}

// Setting is one provider's registration as the dashboard stored it.
type Setting struct {
	Provider     string
	ClientID     string
	SecretSealed []byte
	Tenant       string // "" for Google
	UpdatedAt    time.Time
	UpdatedBy    string // "" once that user is gone
}

// Settings keeps the dashboard's registrations. *PostgresSettings is the one
// the server uses.
type Settings interface {
	ListSettings(ctx context.Context) ([]Setting, error)
	PutSetting(ctx context.Context, s Setting) error
	// DeleteSetting reports whether there was one to delete.
	DeleteSetting(ctx context.Context, provider string) (bool, error)
}

// Keys seals and opens the secrets. *secrets.Keyring implements it.
type Keys interface {
	Seal(plaintext, ad []byte) ([]byte, error)
	Open(ciphertext, ad []byte) ([]byte, error)
}

// Problems a test of a registration can find, as the API names them.
const (
	ProblemClientID    = "client_id"
	ProblemSecret      = "secret"
	ProblemUnreachable = "unreachable"
)

var (
	// ErrUnknownProvider is a name other than google or microsoft.
	ErrUnknownProvider = errors.New("provider: unknown provider")
	// ErrNotSet means there is no dashboard registration to remove.
	ErrNotSet = errors.New("provider: not set in the dashboard")
	// ErrDirectoryNeeded means a Microsoft registration that serves many
	// directories was tested without the one directory its app lives in.
	ErrDirectoryNeeded = errors.New("provider: a Microsoft app serving many directories is tested in its own directory")
)

// ErrTestFailed means the provider refused the registration; Problem is
// which part.
type ErrTestFailed struct{ Problem string }

func (e *ErrTestFailed) Error() string {
	return "provider: the registration failed its test: " + e.Problem
}

// Origin says where a provider's registration comes from.
type Origin string

// The origins, in the order they win.
const (
	OriginDashboard Origin = "dashboard"
	OriginFile      Origin = "file"
	OriginNone      Origin = "none"
)

// View is one provider as the dashboard shows it. It never carries a secret.
type View struct {
	Provider string
	Origin   Origin
	ClientID string
	Tenant   string
	// SecretSetAt is when the dashboard's secret was saved, zero for the
	// file's or none.
	SecretSetAt time.Time
}

// Store serves each provider's registration, the dashboard's over the
// operator file's, and swaps the live Set whenever one changes.
type Store struct {
	file *config.Config
	keys Keys
	set  *Set
	// tokenURL is where a registration's test asks for a token; replaced in tests.
	tokenURL func(provider, tenant string) string
	client   *http.Client
	build    func(config.Provider) (*Provider, error)

	mu       sync.Mutex
	settings Settings
	stored   map[string]Setting
}

// StoreOption changes a Store, for tests.
type StoreOption func(*Store)

// WithTestEndpoint sends registration tests to tokenURL instead of the
// providers, and builds providers with opts.
func WithTestEndpoint(tokenURL func(provider, tenant string) string, opts ...Option) StoreOption {
	return func(s *Store) {
		s.tokenURL = tokenURL
		s.build = func(c config.Provider) (*Provider, error) { return New(c, opts...) }
	}
}

// NewStore serves set from the operator file until Open reads the
// dashboard's registrations.
func NewStore(file *config.Config, keys Keys, set *Set, opts ...StoreOption) *Store {
	s := &Store{
		file: file, keys: keys, set: set, stored: map[string]Setting{},
		tokenURL: tokenEndpoint,
		client:   &http.Client{Timeout: requestTimeout},
		build:    func(c config.Provider) (*Provider, error) { return New(c) },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// tokenEndpoint is a provider's token address.
func tokenEndpoint(provider, tenant string) string {
	if provider == Google {
		return "https://oauth2.googleapis.com/token"
	}
	if tenant == "" {
		tenant = config.DefaultMicrosoftTenant
	}
	return "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
}

// Open reads the dashboard's registrations from settings, which later
// changes go to, and puts them in service.
func (s *Store) Open(ctx context.Context, settings Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = settings
	return s.reload(ctx)
}

// reload reads every registration again and swaps the live set. A dashboard
// registration that can't be opened is skipped, logged, for the file's.
// Called with mu held.
func (s *Store) reload(ctx context.Context) error {
	if s.settings == nil {
		return nil
	}
	list, err := s.settings.ListSettings(ctx)
	if err != nil {
		return fmt.Errorf("provider: read the dashboard's registrations: %w", err)
	}
	stored := map[string]Setting{}
	built := map[string]*Provider{}
	for _, name := range []string{Google, Microsoft} {
		if c, ok := s.file.Provider(name); ok {
			p, err := s.build(c)
			if err != nil {
				return err
			}
			built[name] = p
		}
	}
	for _, setting := range list {
		secret, err := s.keys.Open(setting.SecretSealed, SecretColumn.AD(setting.Provider))
		if err != nil {
			slog.Default().ErrorContext(ctx, "provider: a dashboard registration's secret can't be opened; the file's is used", "provider", setting.Provider, "error", err)
			continue
		}
		p, err := s.build(config.Provider{Name: setting.Provider, ClientID: setting.ClientID, ClientSecret: string(secret), Tenant: setting.Tenant})
		if err != nil {
			slog.Default().ErrorContext(ctx, "provider: a dashboard registration can't be used; the file's is", "provider", setting.Provider, "error", err)
			continue
		}
		built[setting.Provider], stored[setting.Provider] = p, setting
	}
	s.stored = stored
	s.set.Swap(built)
	return nil
}

// List is every provider as the dashboard shows it, Google first.
func (s *Store) List() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []View{}
	for _, name := range []string{Google, Microsoft} {
		out = append(out, s.view(name))
	}
	return out
}

// View is one provider as the dashboard shows it.
func (s *Store) View(name string) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view(name)
}

func (s *Store) view(name string) View {
	if setting, ok := s.stored[name]; ok {
		return View{Provider: name, Origin: OriginDashboard, ClientID: setting.ClientID, Tenant: setting.Tenant, SecretSetAt: setting.UpdatedAt}
	}
	if c, ok := s.file.Provider(name); ok {
		return View{Provider: name, Origin: OriginFile, ClientID: c.ClientID, Tenant: c.Tenant}
	}
	return View{Provider: name, Origin: OriginNone}
}

func known(name string) bool { return name == Google || name == Microsoft }

// storedSecret is the dashboard's saved secret for name, "" for none.
// Called with mu held.
func (s *Store) storedSecret(name string) (string, error) {
	setting, ok := s.stored[name]
	if !ok {
		return "", nil
	}
	secret, err := s.keys.Open(setting.SecretSealed, SecretColumn.AD(name))
	if err != nil {
		return "", fmt.Errorf("provider: open the stored secret: %w", err)
	}
	return string(secret), nil
}

// NeedsDirectory reports whether a Microsoft tenant names many directories
// (common, organizations, consumers, or none, which is common). Microsoft
// only hands an app a token inside one directory, so a registration with
// such a tenant is tested in the app's own directory, given apart.
func NeedsDirectory(tenant string) bool {
	switch tenant {
	case "", "common", "organizations", "consumers":
		return true
	}
	return false
}

// testTenant is the directory a registration is tested in: its own tenant
// when that is one directory, else directory. It is ErrDirectoryNeeded when
// directory is needed and doesn't name one directory.
func testTenant(name, tenant, directory string) (string, error) {
	if name != Microsoft || !NeedsDirectory(tenant) {
		return tenant, nil
	}
	if NeedsDirectory(directory) || !config.TenantValid(directory) {
		return "", ErrDirectoryNeeded
	}
	return directory, nil
}

// Test asks the provider for a token with the registration, and returns
// what it found wrong, "" when it worked. An empty secret tests the stored
// one, and is ProblemSecret when none is stored. A Microsoft tenant that
// names many directories is tested in directory, the app's own, and is
// ErrDirectoryNeeded without it. Nothing is saved.
func (s *Store) Test(ctx context.Context, name, clientID, secret, tenant, directory string) (string, error) {
	if !known(name) {
		return "", ErrUnknownProvider
	}
	at, err := testTenant(name, tenant, directory)
	if err != nil {
		return "", err
	}
	if secret == "" {
		s.mu.Lock()
		stored, err := s.storedSecret(name)
		s.mu.Unlock()
		if err != nil {
			return "", err
		}
		if stored == "" {
			return ProblemSecret, nil
		}
		secret = stored
	}
	return s.test(ctx, name, clientID, secret, at), nil
}

// Put tests the registration and, if the provider takes it, saves it and
// puts it in service at once. An empty secret keeps the stored one. The
// test runs in directory as Test's does; directory is never saved. It
// returns *ErrTestFailed when the provider refuses it.
func (s *Store) Put(ctx context.Context, name, clientID, secret, tenant, directory, adminID string) error {
	if !known(name) {
		return ErrUnknownProvider
	}
	at, err := testTenant(name, tenant, directory)
	if err != nil {
		return err
	}
	s.mu.Lock()
	ready := s.settings != nil
	stored, err := s.storedSecret(name)
	s.mu.Unlock()
	switch {
	case !ready:
		return errors.New("provider: no database to keep the registration in")
	case err != nil:
		return err
	case secret == "" && stored == "":
		return &ErrTestFailed{Problem: ProblemSecret}
	case secret == "":
		secret = stored
	}
	// The test waits on the provider, so it runs without holding the store.
	if problem := s.test(ctx, name, clientID, secret, at); problem != "" {
		return &ErrTestFailed{Problem: problem}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sealed, err := s.keys.Seal([]byte(secret), SecretColumn.AD(name))
	if err != nil {
		return fmt.Errorf("provider: seal the secret: %w", err)
	}
	if name == Google {
		tenant = ""
	}
	if err := s.settings.PutSetting(ctx, Setting{Provider: name, ClientID: clientID, SecretSealed: sealed, Tenant: tenant, UpdatedBy: adminID}); err != nil {
		return fmt.Errorf("provider: save: %w", err)
	}
	return s.reload(ctx)
}

// Delete removes the dashboard's registration, so the file's serves again,
// or none.
func (s *Store) Delete(ctx context.Context, name string) error {
	if !known(name) {
		return ErrUnknownProvider
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings == nil {
		return ErrNotSet
	}
	found, err := s.settings.DeleteSetting(ctx, name)
	if err != nil {
		return fmt.Errorf("provider: delete: %w", err)
	}
	if !found {
		return ErrNotSet
	}
	return s.reload(ctx)
}

// tokenError is an OAuth error answer.
type tokenError struct {
	Error       string `json:"error"`
	Description string `json:"error_description"`
	// Codes is Microsoft's list of AADSTS numbers.
	Codes []int `json:"error_codes"`
}

// test asks the provider's token endpoint for a token with the
// registration and reads which part the provider refused. It never needs a
// user: each provider checks the client and its secret before the grant.
//
// Microsoft is asked with the client-credentials grant, which gives any
// confidential app a token, so a token means both parts are right. It names
// what's wrong in its AADSTS codes: 700016 is an application not found in
// the directory, 90002 a directory that doesn't exist, and invalid_client
// (7000215 a wrong secret, 7000222 an expired one) is the secret.
//
// Google has no client-credentials grant and refuses it before looking at
// the client, so it is asked to refresh a token that doesn't exist. It
// checks the client first: invalid_client "The OAuth client was not found."
// is the id, invalid_client "The provided client secret is invalid." the
// secret, and invalid_grant means both were accepted.
//
// Only a missing answer, a server error, a rate limit or an answer that
// isn't an OAuth error is ProblemUnreachable; every refusal is one part.
func (s *Store) test(ctx context.Context, name, clientID, secret, tenant string) string {
	if strings.TrimSpace(clientID) == "" {
		return ProblemClientID
	}
	form := url.Values{"client_id": {clientID}, "client_secret": {secret}}
	if name == Microsoft {
		form.Set("grant_type", "client_credentials")
		form.Set("scope", "https://graph.microsoft.com/.default")
	} else {
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", googleTestToken)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL(name, tenant), strings.NewReader(form.Encode()))
	if err != nil {
		slog.Default().WarnContext(ctx, "provider: registration test: no request", "provider", name, "error", err)
		return ProblemUnreachable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		slog.Default().WarnContext(ctx, "provider: registration test: no answer", "provider", name, "error", err)
		return ProblemUnreachable
	}
	defer func() {
		// Nothing more is wanted from a closing answer.
		_ = res.Body.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		slog.Default().WarnContext(ctx, "provider: registration test: answer cut off", "provider", name, "error", err)
		return ProblemUnreachable
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return ""
	}
	var answer tokenError
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests || json.Unmarshal(data, &answer) != nil || answer.Error == "" {
		slog.Default().WarnContext(ctx, "provider: registration test: no OAuth answer", "provider", name, "status", res.StatusCode)
		return ProblemUnreachable
	}
	problem := readProblem(name, answer)
	// The provider's own words, which never hold the secret, help when the
	// mapping above turns out wrong.
	slog.Default().InfoContext(ctx, "provider: registration test refused", "provider", name, "status", res.StatusCode, "error", answer.Error, "description", answer.Description, "codes", answer.Codes, "problem", problem)
	return problem
}

// googleTestToken is the refresh token a Google test offers. No such token
// exists, so a client Google accepts gets invalid_grant, never a token.
const googleTestToken = "eigenpost-registration-test"

// readProblem maps a provider's OAuth refusal to the part that's wrong, ""
// when the refusal shows both parts were accepted.
func readProblem(name string, answer tokenError) string {
	has := func(code int, text string) bool {
		for _, c := range answer.Codes {
			if c == code {
				return true
			}
		}
		return strings.Contains(answer.Description, text)
	}
	if name == Microsoft {
		switch {
		case has(700016, "AADSTS700016"), has(90002, "AADSTS90002"):
			return ProblemClientID
		case has(7000215, "AADSTS7000215"), has(7000222, "AADSTS7000222"), answer.Error == "invalid_client":
			return ProblemSecret
		}
		return ProblemClientID
	}
	secret := strings.Contains(strings.ToLower(answer.Description), "secret")
	switch {
	case answer.Error == "invalid_grant", answer.Error == "unauthorized_client":
		return ""
	case answer.Error == "invalid_client" && secret, answer.Error == "invalid_request" && secret:
		return ProblemSecret
	}
	return ProblemClientID
}
