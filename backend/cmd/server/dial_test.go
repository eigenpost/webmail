package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// directDial is the dial policy of a configuration that trusts every host.
func directDial(string) imap.DialFunc { return nil }

func testOperatorConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`
servers:
  - domains: ["example.com"]
    imap: {host: greenmail, port: 3143, tls: none}
    smtp: {host: greenmail, port: 3025, tls: none}
    username: localpart
default:
  imap: {host: mail.example.net, port: 993, tls: tls}
  smtp: {host: smtp.example.net, port: 587, tls: starttls}
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	return cfg
}

// recordingDial fails every dial and records its address.
type recordingDial struct {
	mu    sync.Mutex
	addrs []string
}

func (r *recordingDial) dial(ctx context.Context, network, address string) (net.Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addrs = append(r.addrs, address)
	return nil, fmt.Errorf("recording dialer: %w", discovery.ErrBlockedAddress)
}

func (r *recordingDial) dialed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.addrs...)
}

func TestDialPolicy(t *testing.T) {
	rec := &recordingDial{}
	policy := dialPolicy(testOperatorConfig(t), rec.dial)
	tests := []struct {
		host    string
		guarded bool
	}{
		{"greenmail", false},        // a servers entry
		{"mail.example.net", false}, // default IMAP
		{"smtp.example.net", false}, // default SMTP
		{"GreenMail", false},
		{"imap.example.org", true}, // discovered or typed in
		{"example.com", true},      // a configured domain is not a host
		{"127.0.0.1", true},
	}
	for _, tt := range tests {
		dial := policy(tt.host)
		if (dial != nil) != tt.guarded {
			t.Errorf("dialPolicy(%q) guarded = %v, want %v", tt.host, dial != nil, tt.guarded)
		}
	}
	if dial := policy("imap.example.org"); dial != nil {
		if _, err := dial(context.Background(), "tcp", "imap.example.org:993"); !errors.Is(err, discovery.ErrBlockedAddress) {
			t.Errorf("guarded dial error = %v", err)
		}
	}
	if got := rec.dialed(); len(got) != 1 || got[0] != "imap.example.org:993" {
		t.Errorf("guarded dialer used for %v, want imap.example.org:993 once", got)
	}
}

// Only a host the config marks gets the header: others keep the plain dialer, and
// the guarded dialer is never wrapped.
func TestDialPolicyProxyProtocol(t *testing.T) {
	cfg, err := config.Parse([]byte(`
servers:
  - domains: ["example.com"]
    imap: {host: marked.example.com, port: 993, tls: tls}
    smtp: {host: marked.example.com, port: 465, tls: tls}
    proxyProtocol: true
  - domains: ["example.org"]
    imap: {host: plain.example.org, port: 993, tls: tls}
    smtp: {host: plain.example.org, port: 465, tls: tls}
`))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingDial{}
	policy := dialPolicy(cfg, rec.dial)
	if policy("marked.example.com") == nil {
		t.Error("a marked host has no header dialer")
	}
	if policy("plain.example.org") != nil {
		t.Error("an unmarked host's dialer changed")
	}
	if _, err := policy("found.example.net")(context.Background(), "tcp", "found.example.net:993"); err != nil && len(rec.dialed()) != 1 {
		t.Errorf("a host the config doesn't name left the guarded dialer: %v", err)
	}
	if got := rec.dialed(); len(got) != 1 || got[0] != "found.example.net:993" {
		t.Errorf("guarded dialer used for %v", got)
	}
}

// loopbackDNS answers every name with 127.0.0.1: an account host whose DNS
// now points inside the network.
type loopbackDNS struct{}

func (loopbackDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

// countingListener accepts on 127.0.0.1 and counts connections, so a test
// can show a refused dial never reached a listening server.
func countingListener(t *testing.T) (port int, accepted func() int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	n := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			n++
			mu.Unlock()
			if err := c.Close(); err != nil {
				t.Logf("close accepted connection: %v", err)
			}
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Logf("close listener: %v", err)
		}
		<-done
	})
	return ln.Addr().(*net.TCPAddr).Port, func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// requestContextFor runs the access-token and ownership middleware for
// account and returns the request context the resolvers read.
func requestContextFor(t *testing.T, enc *auth.TokenSigner, account auth.MailAccount) context.Context {
	t.Helper()
	var ctx context.Context
	h := api.RequireAccountOwnership(func(context.Context, string, string) (auth.MailAccount, error) {
		return account, nil
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+account.ID+"/sieve/scripts", nil)
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: "user-a", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	api.RequireAccessToken(enc, api.AccessCheck{})(h).ServeHTTP(httptest.NewRecorder(), req)
	if ctx == nil {
		t.Fatal("handler did not run")
	}
	return ctx
}

func accountOn(t *testing.T, keyring *secrets.Keyring, host string, port int) auth.MailAccount {
	t.Helper()
	const id = "acct1"
	seal := func(column secrets.Column) []byte {
		secret, err := keyring.Seal([]byte("hunter2"), column.AD(id))
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	user, mode := "alice@example.org", imap.TLSModeNone
	return auth.MailAccount{
		ID: id, OwnerUserID: "user-a", IsPrimary: true,
		IMAPHost: host, IMAPPort: port, IMAPTLSMode: mode, IMAPUsername: user, IMAPSecretEncrypted: seal(auth.IMAPSecretColumn),
		SMTPHost: &host, SMTPPort: &port, SMTPTLSMode: &mode, SMTPUsername: &user, SMTPSecretEncrypted: seal(auth.SMTPSecretColumn),
		SieveHost: &host, SievePort: &port, SieveTLSMode: &mode, SieveUsername: &user, SieveSecretEncrypted: seal(auth.SieveSecretColumn),
		CredentialStatus: auth.CredentialStatusOK,
	}
}

// TestUnconfiguredAccountHostResolvingToLoopbackIsRefused: an account whose
// host the configuration doesn't name, and whose DNS now answers 127.0.0.1,
// gets no IMAP (pool, live watch), SMTP or Sieve connection, though a server
// is listening there.
func TestUnconfiguredAccountHostResolvingToLoopbackIsRefused(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	port, accepted := countingListener(t)
	policy := dialPolicy(testOperatorConfig(t), discovery.NewSafeDialer(loopbackDNS{}).DialContext)
	account := accountOn(t, keyring, "mail.example.org", port)
	ctx, cancel := context.WithTimeout(requestContextFor(t, enc, account), 10*time.Second)
	defer cancel()

	imapCfg, err := imapSessionConfig(mailCredentials{keyring: keyring}, policy, account)
	if err != nil {
		t.Fatalf("imapSessionConfig: %v", err)
	}
	if err := (&imap.Session{}).Connect(ctx, imapCfg); !errors.Is(err, discovery.ErrBlockedAddress) {
		t.Errorf("IMAP connect error = %v, want ErrBlockedAddress", err)
	}

	watchCfg, err := liveWatchResolver(func(context.Context, string, string) (auth.MailAccount, error) {
		return account, nil
	}, mailCredentials{keyring: keyring}, policy)(ctx, "user-a", "acct1")
	if err != nil {
		t.Fatalf("liveWatchResolver: %v", err)
	}
	if err := (&imap.Session{}).Connect(ctx, watchCfg); !errors.Is(err, discovery.ErrBlockedAddress) {
		t.Errorf("live watch connect error = %v, want ErrBlockedAddress", err)
	}

	smtpCfg, err := smtpConfigResolver(mailCredentials{keyring: keyring}, policy)(ctx, "acct1")
	if err != nil {
		t.Fatalf("smtpConfigResolver: %v", err)
	}
	if _, err := (&smtp.Client{}).Capabilities(ctx, smtpCfg); !errors.Is(err, discovery.ErrBlockedAddress) {
		t.Errorf("SMTP connect error = %v, want ErrBlockedAddress", err)
	}

	sieveCfg, err := sieveConfigResolver(mailCredentials{keyring: keyring}, policy, sieveSources{})(ctx, "acct1")
	if err != nil {
		t.Fatalf("sieveConfigResolver: %v", err)
	}
	if _, err := (&sieve.Client{}).Capabilities(ctx, sieveCfg); !errors.Is(err, discovery.ErrBlockedAddress) {
		t.Errorf("Sieve connect error = %v, want ErrBlockedAddress", err)
	}

	if n := accepted(); n != 0 {
		t.Errorf("listener accepted %d connections, want 0", n)
	}
}

// TestAccountConnectionsTakeTheirDialerFromThePolicy: every resolver hands
// an unconfigured host the guarded dialer and a configured one none.
func TestAccountConnectionsTakeTheirDialerFromThePolicy(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	rec := &recordingDial{}
	policy := dialPolicy(testOperatorConfig(t), rec.dial)

	unconfigured := accountOn(t, keyring, "mail.example.org", 1143)
	ctx := requestContextFor(t, enc, unconfigured)
	imapCfg, err := imapSessionConfig(mailCredentials{keyring: keyring}, policy, unconfigured)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&imap.Session{}).Connect(ctx, imapCfg); err == nil {
		t.Error("IMAP connect through the recording dialer succeeded")
	}
	smtpCfg, err := smtpConfigResolver(mailCredentials{keyring: keyring}, policy)(ctx, "acct1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&smtp.Client{}).Capabilities(ctx, smtpCfg); err == nil {
		t.Error("SMTP connect through the recording dialer succeeded")
	}
	sieveCfg, err := sieveConfigResolver(mailCredentials{keyring: keyring}, policy, sieveSources{})(ctx, "acct1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&sieve.Client{}).Capabilities(ctx, sieveCfg); err == nil {
		t.Error("Sieve connect through the recording dialer succeeded")
	}
	want := net.JoinHostPort("mail.example.org", strconv.Itoa(1143))
	if got := rec.dialed(); len(got) != 3 || got[0] != want || got[1] != want || got[2] != want {
		t.Errorf("recording dialer used for %v, want %s three times", got, want)
	}

	configured := accountOn(t, keyring, "greenmail", 3143)
	ctx = requestContextFor(t, enc, configured)
	if cfg, err := imapSessionConfig(mailCredentials{keyring: keyring}, policy, configured); err != nil || cfg.Dial != nil {
		t.Errorf("IMAP config for a configured host: dial set = %v, err %v", cfg.Dial != nil, err)
	}
	if cfg, err := smtpConfigResolver(mailCredentials{keyring: keyring}, policy)(ctx, "acct1"); err != nil || cfg.Dial != nil {
		t.Errorf("SMTP config for a configured host: dial set = %v, err %v", cfg.Dial != nil, err)
	}
	if cfg, err := sieveConfigResolver(mailCredentials{keyring: keyring}, policy, sieveSources{})(ctx, "acct1"); err != nil || cfg.Dial != nil {
		t.Errorf("Sieve config for a configured host: dial set = %v, err %v", cfg.Dial != nil, err)
	}
}

// TestSMTPResolver_NotConfigured: an account without SMTP resolves to
// config.ErrSMTPNotConfigured, which the send handler answers with 409.
func TestSMTPResolver_NotConfigured(t *testing.T) {
	enc := testTokens(t)
	keyring := secretstest.Keyring(t)
	account := accountOn(t, keyring, "mail.example.org", 993)
	account.SMTPHost, account.SMTPPort, account.SMTPTLSMode, account.SMTPUsername, account.SMTPSecretEncrypted = nil, nil, nil, nil, nil
	ctx := requestContextFor(t, enc, account)
	if _, err := smtpConfigResolver(mailCredentials{keyring: keyring}, directDial)(ctx, "acct1"); !errors.Is(err, config.ErrSMTPNotConfigured) {
		t.Fatalf("error = %v, want config.ErrSMTPNotConfigured", err)
	}
}
