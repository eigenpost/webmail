package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// fakeServers is what fakeResolver returns for a domain.
type fakeServers struct {
	imap, smtp config.Endpoint
	localPart  bool
	source     discovery.Source
}

// fakeResolver stands in for discovery.Resolver. configured holds the
// operator's entries by domain (Source configured or default); any other
// domain is "discovered" as imap.<domain>:993 / smtp.<domain>:465 unless
// discoverNone is set.
type fakeResolver struct {
	mu           sync.Mutex
	configured   map[string]fakeServers
	discoverNone bool
	resolves     int
	configOnly   int
}

func (r *fakeResolver) result(addr string, s fakeServers) discovery.Result {
	user := addr
	if s.localPart {
		user, _, _ = strings.Cut(addr, "@")
	}
	return discovery.Result{IMAP: s.imap, SMTP: s.smtp, Username: user, Source: s.source}
}

func (r *fakeResolver) Resolve(ctx context.Context, address string) (discovery.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolves++
	_, domain, _ := strings.Cut(address, "@")
	if s, ok := r.configured[domain]; ok {
		return r.result(address, s), nil
	}
	if r.discoverNone {
		return discovery.Result{}, discovery.ErrNotFound
	}
	return r.result(address, fakeServers{
		imap:   config.Endpoint{Host: "imap." + domain, Port: 993, TLS: config.TLS},
		smtp:   config.Endpoint{Host: "smtp." + domain, Port: 465, TLS: config.TLS},
		source: discovery.SourceAutoconfig,
	}), nil
}

func (r *fakeResolver) ConfiguredOnly(address string) (discovery.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.configOnly++
	_, domain, _ := strings.Cut(address, "@")
	if s, ok := r.configured[domain]; ok {
		return r.result(address, s), nil
	}
	return discovery.Result{}, discovery.ErrNotFound
}

func (r *fakeResolver) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolves + r.configOnly
}

func (r *fakeResolver) resolveCalls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolves
}

// countingStore counts the sign-in lookups.
type countingStore struct {
	*fakeStore
	mu sync.Mutex
	n  int
}

func (c *countingStore) count() {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
}

func (c *countingStore) lookups() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func (c *countingStore) FindUserBySignInAddress(ctx context.Context, address string) (User, error) {
	c.count()
	return c.fakeStore.FindUserBySignInAddress(ctx, address)
}

func (c *countingStore) FindUserByPrimaryIMAP(ctx context.Context, host, username string) (User, error) {
	c.count()
	return c.fakeStore.FindUserByPrimaryIMAP(ctx, host, username)
}

// recordingConnect records every IMAP connection Login makes and answers
// with err.
type recordingConnect struct {
	mu   sync.Mutex
	cfgs []imap.SessionConfig
	err  error
}

func (r *recordingConnect) connect(ctx context.Context, cfg imap.SessionConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfgs = append(r.cfgs, cfg)
	return r.err
}

func (r *recordingConnect) last(t *testing.T) imap.SessionConfig {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.cfgs) == 0 {
		t.Fatal("no IMAP connection was made")
	}
	return r.cfgs[len(r.cfgs)-1]
}

func (r *recordingConnect) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cfgs)
}

func newLoginService(t *testing.T, res *fakeResolver) (*service, *fakeStore, *recordingConnect) {
	t.Helper()
	conn := &recordingConnect{}
	svc, fs := newTestService(t, conn.connect)
	svc.resolver = res
	return svc, fs, conn
}

// legacyUser stores a User created before sign-in by address: a primary account with
// the given IMAP settings, optional SMTP, and no sign-in address unless addr
// is set.
func legacyUser(t *testing.T, svc *service, fs *fakeStore, imapHost, username, addr string, withSMTP bool) User {
	t.Helper()
	id, err := NewRowID()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := svc.keys.Seal([]byte("hunter2"), IMAPSecretColumn.AD(id))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	account := MailAccount{
		ID:       id,
		IMAPHost: imapHost, IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: username,
		IMAPSecretEncrypted: secret,
	}
	if withSMTP {
		host, port, mode, user := "out.example.org", 587, imap.TLSModeStartTLS, username
		account.SMTPHost, account.SMTPPort, account.SMTPTLSMode, account.SMTPUsername = &host, &port, &mode, &user
		if account.SMTPSecretEncrypted, err = svc.keys.Seal([]byte("hunter2"), SMTPSecretColumn.AD(id)); err != nil {
			t.Fatalf("Seal: %v", err)
		}
	}
	u, _, err := fs.CreateUserWithPrimaryAccount(context.Background(), account)
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount: %v", err)
	}
	if addr != "" {
		if err := fs.SetSignInAddress(context.Background(), u.ID, addr); err != nil {
			t.Fatalf("SetSignInAddress: %v", err)
		}
	}
	return u
}

func primaryOf(t *testing.T, fs *fakeStore, userID string) MailAccount {
	t.Helper()
	u, err := fs.GetUserByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	a, err := fs.GetMailAccount(context.Background(), userID, u.PrimaryAccountID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	return a
}

func signInAddressOf(t *testing.T, fs *fakeStore, userID string) string {
	t.Helper()
	u, err := fs.GetUserByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if u.SignInAddress == nil {
		return ""
	}
	return *u.SignInAddress
}

func userCount(fs *fakeStore) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return len(fs.users)
}

func smtpOf(a MailAccount) string {
	if a.SMTPHost == nil || a.SMTPPort == nil || a.SMTPTLSMode == nil || a.SMTPUsername == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d/%s as %s", *a.SMTPHost, *a.SMTPPort, *a.SMTPTLSMode, *a.SMTPUsername)
}

func TestLogin_NewUserGetsIMAPAndSMTPAndAddress(t *testing.T) {
	svc, fs, conn := newLoginService(t, &fakeResolver{})

	result, err := svc.Login(context.Background(), LoginRequest{Email: "  Alice@Example.COM ", Password: "hunter2"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	got := conn.last(t)
	if got.Host != "imap.example.com" || got.Port != 993 || got.Username != "alice@example.com" || got.Secret != "hunter2" {
		t.Fatalf("IMAP connection = %s:%d as %s, want the resolved server as alice@example.com", got.Host, got.Port, got.Username)
	}

	primary := primaryOf(t, fs, result.Session.UserID)
	if primary.IMAPHost != "imap.example.com" || primary.IMAPUsername != "alice@example.com" {
		t.Errorf("stored IMAP = %s as %s", primary.IMAPHost, primary.IMAPUsername)
	}
	if s := smtpOf(primary); s != "smtp.example.com:465/tls as alice@example.com" {
		t.Errorf("stored SMTP = %q, want the resolved SMTP server", s)
	}
	if got := decryptSecret(t, svc, primary.SMTPSecretEncrypted, SMTPSecretColumn.AD(primary.ID)); got != "hunter2" {
		t.Errorf("SMTP secret = %q, want the sign-in password", got)
	}
	if a := signInAddressOf(t, fs, result.Session.UserID); a != "alice@example.com" {
		t.Errorf("sign-in address = %q, want alice@example.com", a)
	}
}

func TestLogin_ExistingUserByAddressNeedsNoDiscovery(t *testing.T) {
	res := &fakeResolver{}
	svc, fs, conn := newLoginService(t, res)
	alice := legacyUser(t, svc, fs, "imap.example.org", "alice", "alice@example.com", true)
	res.discoverNone = true

	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Session.UserID != alice.ID {
		t.Fatalf("signed in as %q, want the user with the address (%q)", result.Session.UserID, alice.ID)
	}
	if n := res.resolveCalls(); n != 0 {
		t.Errorf("Resolve called %d times, want 0 for a known address", n)
	}
	got := conn.last(t)
	if got.Host != "imap.example.org" || got.Username != "alice" || got.AccountID != alice.PrimaryAccountID {
		t.Errorf("IMAP connection = %s as %s (account %q), want the stored settings", got.Host, got.Username, got.AccountID)
	}
	if userCount(fs) != 1 {
		t.Errorf("users = %d, want 1", userCount(fs))
	}
}

func TestLogin_ExistingUserByHostAndUsernameGetsAddress(t *testing.T) {
	svc, fs, _ := newLoginService(t, &fakeResolver{})
	alice := legacyUser(t, svc, fs, "imap.example.com", "alice@example.com", "", false)

	result, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Session.UserID != alice.ID {
		t.Fatalf("signed in as %q, want the existing user %q", result.Session.UserID, alice.ID)
	}
	if a := signInAddressOf(t, fs, alice.ID); a != "alice@example.com" {
		t.Errorf("sign-in address = %q, want it recorded", a)
	}
	if userCount(fs) != 1 {
		t.Errorf("users = %d, want 1 (no new user)", userCount(fs))
	}
	// Discovered servers never fill or replace stored settings.
	if s := smtpOf(primaryOf(t, fs, alice.ID)); s != "" {
		t.Errorf("SMTP = %q, want none from discovery", s)
	}
}

func TestLogin_ConfiguredEntryOverridesStoredSettings(t *testing.T) {
	configured := fakeServers{
		imap:      config.Endpoint{Host: "mail.example.net", Port: 143, TLS: config.StartTLS},
		smtp:      config.Endpoint{Host: "mail.example.net", Port: 587, TLS: config.StartTLS},
		localPart: true,
		source:    discovery.SourceConfigured,
	}
	tests := []struct {
		name     string
		host     string
		username string
		addr     string
		withSMTP bool
	}{
		{"found by address, server moved", "imap.example.org", "alice@example.com", "alice@example.com", true},
		{"legacy user found by host and username", "mail.example.net", "alice", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &fakeResolver{configured: map[string]fakeServers{"example.com": configured}}
			svc, fs, conn := newLoginService(t, res)
			alice := legacyUser(t, svc, fs, tt.host, tt.username, tt.addr, tt.withSMTP)

			result, err := svc.Login(context.Background(), sampleLoginRequest())
			if err != nil {
				t.Fatalf("Login: %v", err)
			}
			if result.Session.UserID != alice.ID {
				t.Fatalf("signed in as %q, want %q", result.Session.UserID, alice.ID)
			}
			got := conn.last(t)
			if got.Host != "mail.example.net" || got.Port != 143 || got.TLSMode != imap.TLSModeStartTLS || got.Username != "alice" {
				t.Errorf("IMAP connection = %s:%d/%s as %s, want the configured server", got.Host, got.Port, got.TLSMode, got.Username)
			}
			primary := primaryOf(t, fs, alice.ID)
			if primary.IMAPHost != "mail.example.net" || primary.IMAPPort != 143 || primary.IMAPTLSMode != imap.TLSModeStartTLS || primary.IMAPUsername != "alice" {
				t.Errorf("stored IMAP = %s:%d/%s as %s, want the configured server", primary.IMAPHost, primary.IMAPPort, primary.IMAPTLSMode, primary.IMAPUsername)
			}
			if s := smtpOf(primary); s != "mail.example.net:587/starttls as alice" {
				t.Errorf("stored SMTP = %q, want the configured server", s)
			}
			if got := decryptSecret(t, svc, primary.SMTPSecretEncrypted, SMTPSecretColumn.AD(primary.ID)); got != "hunter2" {
				t.Errorf("SMTP secret = %q, want the sign-in password", got)
			}
			if a := signInAddressOf(t, fs, alice.ID); a != "alice@example.com" {
				t.Errorf("sign-in address = %q", a)
			}
		})
	}
}

func TestLogin_OverrideNotStoredWhenPasswordRejected(t *testing.T) {
	res := &fakeResolver{configured: map[string]fakeServers{"example.com": {
		imap:   config.Endpoint{Host: "mail.example.net", Port: 993, TLS: config.TLS},
		smtp:   config.Endpoint{Host: "mail.example.net", Port: 465, TLS: config.TLS},
		source: discovery.SourceConfigured,
	}}}
	svc, fs, conn := newLoginService(t, res)
	alice := legacyUser(t, svc, fs, "imap.example.org", "alice@example.com", "alice@example.com", false)
	conn.err = &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")}

	if _, err := svc.Login(context.Background(), sampleLoginRequest()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	primary := primaryOf(t, fs, alice.ID)
	if primary.IMAPHost != "imap.example.org" || smtpOf(primary) != "" {
		t.Errorf("stored settings changed after a rejected password: IMAP %s, SMTP %q", primary.IMAPHost, smtpOf(primary))
	}
}

func TestLogin_DefaultServerDoesNotOverride(t *testing.T) {
	def := fakeServers{
		imap:   config.Endpoint{Host: "mail.example.net", Port: 993, TLS: config.TLS},
		smtp:   config.Endpoint{Host: "mail.example.net", Port: 587, TLS: config.StartTLS},
		source: discovery.SourceDefault,
	}
	tests := []struct {
		name     string
		withSMTP bool
		wantSMTP string
	}{
		{"stored SMTP kept", true, "out.example.org:587/starttls as alice@example.com"},
		{"missing SMTP filled from default", false, "mail.example.net:587/starttls as alice@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &fakeResolver{configured: map[string]fakeServers{"example.com": def}}
			svc, fs, conn := newLoginService(t, res)
			alice := legacyUser(t, svc, fs, "imap.example.org", "alice@example.com", "alice@example.com", tt.withSMTP)

			if _, err := svc.Login(context.Background(), sampleLoginRequest()); err != nil {
				t.Fatalf("Login: %v", err)
			}
			if got := conn.last(t); got.Host != "imap.example.org" {
				t.Errorf("IMAP connection to %s, want the stored server", got.Host)
			}
			primary := primaryOf(t, fs, alice.ID)
			if primary.IMAPHost != "imap.example.org" {
				t.Errorf("stored IMAP host = %s, want it unchanged", primary.IMAPHost)
			}
			if s := smtpOf(primary); s != tt.wantSMTP {
				t.Errorf("stored SMTP = %q, want %q", s, tt.wantSMTP)
			}
			if got := decryptSecret(t, svc, primary.SMTPSecretEncrypted, SMTPSecretColumn.AD(primary.ID)); got != "hunter2" {
				t.Errorf("SMTP secret = %q", got)
			}
		})
	}
}

func TestLogin_UnknownDomainNoDialNoUser(t *testing.T) {
	svc, fs, conn := newLoginService(t, &fakeResolver{discoverNone: true})

	_, err := svc.Login(context.Background(), LoginRequest{Email: "alice@example.org", Password: "hunter2"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if n := conn.count(); n != 0 {
		t.Errorf("IMAP connections = %d, want 0", n)
	}
	if userCount(fs) != 0 {
		t.Errorf("users = %d, want 0", userCount(fs))
	}
}

func TestLogin_NoResolverFindsNoServers(t *testing.T) {
	svc, fs, conn := newLoginService(t, nil)
	svc.resolver = nil

	if _, err := svc.Login(context.Background(), sampleLoginRequest()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if conn.count() != 0 || userCount(fs) != 0 {
		t.Errorf("connections = %d, users = %d; want none", conn.count(), userCount(fs))
	}
}

func TestLogin_BlockedServerAddressIsInvalidCredentials(t *testing.T) {
	svc, fs, conn := newLoginService(t, &fakeResolver{})
	alice := legacyUser(t, svc, fs, "imap.example.org", "alice@example.com", "alice@example.com", true)
	conn.err = fmt.Errorf("imap: connect: %w", &imap.ErrUnavailable{Err: fmt.Errorf("dial: %w", discovery.ErrBlockedAddress)})

	if _, err := svc.Login(context.Background(), sampleLoginRequest()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if userCount(fs) != 1 || signInAddressOf(t, fs, alice.ID) != "alice@example.com" {
		t.Errorf("store changed after a refused connection")
	}
}

// guardRecorder is a DialPolicy that trusts trusted and hands every other
// host a dialer that records its use.
type guardRecorder struct {
	trusted string
	mu      sync.Mutex
	asked   []string
	dialed  []string
}

func (g *guardRecorder) policy(host string) imap.DialFunc {
	g.mu.Lock()
	g.asked = append(g.asked, host)
	g.mu.Unlock()
	if host == g.trusted {
		return nil
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		g.mu.Lock()
		g.dialed = append(g.dialed, address)
		g.mu.Unlock()
		return nil, fmt.Errorf("guard: %w", discovery.ErrBlockedAddress)
	}
}

func TestLogin_ConnectionsUseTheDialPolicy(t *testing.T) {
	res := &fakeResolver{configured: map[string]fakeServers{"example.net": {
		imap:   config.Endpoint{Host: "greenmail", Port: 3143, TLS: config.NoTLS},
		smtp:   config.Endpoint{Host: "greenmail", Port: 3025, TLS: config.NoTLS},
		source: discovery.SourceConfigured,
	}}}
	svc, _, conn := newLoginService(t, res)
	g := &guardRecorder{trusted: "greenmail"}
	svc.dialFor = g.policy

	if _, err := svc.Login(context.Background(), LoginRequest{Email: "bob@example.net", Password: "hunter2"}); err != nil {
		t.Fatalf("Login (configured): %v", err)
	}
	if conn.last(t).Dial != nil {
		t.Errorf("connection to a configured host got a guarded dialer")
	}

	if _, err := svc.Login(context.Background(), sampleLoginRequest()); err != nil {
		t.Fatalf("Login (discovered): %v", err)
	}
	dial := conn.last(t).Dial
	if dial == nil {
		t.Fatal("connection to an unconfigured host has no guarded dialer")
	}
	if _, err := dial(context.Background(), "tcp", "imap.example.com:993"); !errors.Is(err, discovery.ErrBlockedAddress) {
		t.Errorf("dial error = %v, want the guarded dialer's", err)
	}
	if len(g.dialed) != 1 {
		t.Errorf("guarded dials = %v, want 1", g.dialed)
	}
}

func TestAccountConnectionsUseTheDialPolicy(t *testing.T) {
	g := &guardRecorder{trusted: "greenmail"}
	var imapDial, smtpDial, sieveDial imap.DialFunc
	svc, _ := newTestService(t, func(ctx context.Context, cfg imap.SessionConfig) error {
		imapDial = cfg.Dial
		return nil
	})
	svc.resolver = &fakeResolver{}
	svc.dialFor = g.policy
	svc.connectSMTP = func(ctx context.Context, cfg smtp.SMTPConfig) error { smtpDial = cfg.Dial; return nil }
	svc.connectSieve = func(ctx context.Context, cfg sieve.SieveConfig) error { sieveDial = cfg.Dial; return nil }

	login, err := svc.Login(context.Background(), sampleLoginRequest())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	cfg := fullAccountConfig()
	summary, err := svc.AddAccount(context.Background(), login.Session.UserID, cfg)
	if err != nil {
		t.Fatalf("AddAccount: %v", err)
	}
	if imapDial == nil || smtpDial == nil || sieveDial == nil {
		t.Fatalf("AddAccount dialers: imap %v, smtp %v, sieve %v; want all guarded", imapDial != nil, smtpDial != nil, sieveDial != nil)
	}

	imapDial, smtpDial, sieveDial = nil, nil, nil
	if err := svc.UpdateCredentials(context.Background(), login.Session.UserID, summary.ID, cfg); err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	if imapDial == nil || smtpDial == nil || sieveDial == nil {
		t.Fatalf("UpdateCredentials dialers: imap %v, smtp %v, sieve %v; want all guarded", imapDial != nil, smtpDial != nil, sieveDial != nil)
	}
	for _, h := range []string{cfg.IMAP.Host, cfg.SMTP.Host, cfg.Sieve.Host} {
		found := false
		for _, a := range g.asked {
			found = found || a == h
		}
		if !found {
			t.Errorf("dial policy never asked about %s (asked %v)", h, g.asked)
		}
	}
}

func TestFakeStore_UpdateMailAccountServers(t *testing.T) {
	checkUpdateMailAccountServersStore(t, newFakeStore(), "fake")
}

// checkUpdateMailAccountServersStore is the Store contract for
// UpdateMailAccountServers, run against the fake here and PostgresStore in
// integration_test.go.
func checkUpdateMailAccountServersStore(t *testing.T, store Store, suffix string) {
	t.Helper()
	ctx := context.Background()
	u, created, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
		IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: "alice-" + suffix, IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatalf("CreateUserWithPrimaryAccount: %v", err)
	}

	// IMAP only: SMTP stays absent, the IMAP secret is kept.
	if err := store.UpdateMailAccountServers(ctx, u.ID, created.ID, MailAccount{
		IMAPHost: "mail.example.net", IMAPPort: 143, IMAPTLSMode: imap.TLSModeStartTLS, IMAPUsername: "alice",
	}); err != nil {
		t.Fatalf("UpdateMailAccountServers (IMAP): %v", err)
	}
	got, err := store.GetMailAccount(ctx, u.ID, created.ID)
	if err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if got.IMAPHost != "mail.example.net" || got.IMAPPort != 143 || got.IMAPTLSMode != imap.TLSModeStartTLS || got.IMAPUsername != "alice" {
		t.Errorf("IMAP = %s:%d/%s as %s", got.IMAPHost, got.IMAPPort, got.IMAPTLSMode, got.IMAPUsername)
	}
	if string(got.IMAPSecretEncrypted) != string([]byte{1}) || got.SMTPHost != nil {
		t.Errorf("IMAP secret or SMTP changed: secret %v, SMTP host %v", got.IMAPSecretEncrypted, got.SMTPHost)
	}

	// With SMTP: all five SMTP fields are written.
	host, port, mode, user := "mail.example.net", 587, imap.TLSModeStartTLS, "alice"
	if err := store.UpdateMailAccountServers(ctx, u.ID, created.ID, MailAccount{
		IMAPHost: "mail.example.net", IMAPPort: 143, IMAPTLSMode: imap.TLSModeStartTLS, IMAPUsername: "alice",
		SMTPHost: &host, SMTPPort: &port, SMTPTLSMode: &mode, SMTPUsername: &user, SMTPSecretEncrypted: []byte{2},
	}); err != nil {
		t.Fatalf("UpdateMailAccountServers (SMTP): %v", err)
	}
	if got, err = store.GetMailAccount(ctx, u.ID, created.ID); err != nil {
		t.Fatalf("GetMailAccount: %v", err)
	}
	if smtpOf(got) != "mail.example.net:587/starttls as alice" || string(got.SMTPSecretEncrypted) != string([]byte{2}) {
		t.Errorf("SMTP = %q, secret %v", smtpOf(got), got.SMTPSecretEncrypted)
	}

	// Partial SMTP is refused; another user's account is not found.
	if err := store.UpdateMailAccountServers(ctx, u.ID, created.ID, MailAccount{
		IMAPHost: "mail.example.net", IMAPPort: 143, IMAPTLSMode: imap.TLSModeStartTLS, IMAPUsername: "alice",
		SMTPHost: &host,
	}); err == nil {
		t.Error("partial SMTP settings accepted")
	}
	if err := store.UpdateMailAccountServers(ctx, "00000000-0000-0000-0000-000000000000", created.ID, got); err == nil {
		t.Error("update scoped to another user succeeded")
	}
}

func TestLogin_AliasKeepsTheFirstAddress(t *testing.T) {
	res := &fakeResolver{configured: map[string]fakeServers{"example.org": {
		imap:   config.Endpoint{Host: "mail.example.net", Port: 993, TLS: config.TLS},
		smtp:   config.Endpoint{Host: "mail.example.net", Port: 465, TLS: config.TLS},
		source: discovery.SourceConfigured,
	}}}
	svc, fs, _ := newLoginService(t, res)
	// alice@example.com signed in before; alice@example.org reaches the same
	// mailbox (same host and username) under another address.
	alice := legacyUser(t, svc, fs, "mail.example.net", "alice@example.org", "alice@example.com", true)

	result, err := svc.Login(context.Background(), LoginRequest{Email: "alice@example.org", Password: "hunter2"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Session.UserID != alice.ID {
		t.Fatalf("signed in as %q, want %q", result.Session.UserID, alice.ID)
	}
	if a := signInAddressOf(t, fs, alice.ID); a != "alice@example.com" {
		t.Errorf("sign-in address = %q, want the first one kept", a)
	}
}
