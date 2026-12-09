package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
)

// These tests run POST /api/v1/accounts against the real auth service (a
// memory store, a fake resolver, the in-process IMAP server), so they show
// what is looked up and dialled, not only how errors map.

// memAccountStore keeps mail accounts in memory. Only the methods adding,
// listing and updating an account need are implemented; any other call
// panics on the nil embedded Store.
type memAccountStore struct {
	auth.Store

	mu       sync.Mutex
	accounts []auth.MailAccount
}

// GetUserByID answers the one person adding: who adds decides which add
// list applies.
func (m *memAccountStore) GetUserByID(_ context.Context, userID string) (auth.User, error) {
	address := "alice@example.org"
	return auth.User{ID: userID, SignInAddress: &address}, nil
}

func (m *memAccountStore) InsertMailAccount(ctx context.Context, a auth.MailAccount) (auth.MailAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		a.ID = fmt.Sprintf("acct%d", len(m.accounts)+1)
	}
	m.accounts = append(m.accounts, a)
	return a, nil
}

func (m *memAccountStore) ListMailAccounts(ctx context.Context, owner string) ([]auth.MailAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []auth.MailAccount
	for _, a := range m.accounts {
		if a.OwnerUserID == owner {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memAccountStore) GetMailAccount(ctx context.Context, owner, id string) (auth.MailAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.OwnerUserID == owner && a.ID == id {
			return a, nil
		}
	}
	return auth.MailAccount{}, errors.New("memAccountStore: no such account")
}

func (m *memAccountStore) UpdateMailAccountCredentials(ctx context.Context, owner, id string, upd auth.MailAccount) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, a := range m.accounts {
		if a.OwnerUserID == owner && a.ID == id {
			m.accounts[i].IMAPSecretEncrypted = upd.IMAPSecretEncrypted
			m.accounts[i].CredentialStatus = upd.CredentialStatus
			return nil
		}
	}
	return errors.New("memAccountStore: no such account")
}

func (m *memAccountStore) all() []auth.MailAccount {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]auth.MailAccount(nil), m.accounts...)
}

// stubResolver returns result (or err) for every address and counts calls.
type stubResolver struct {
	result discovery.Result
	err    error
	calls  atomic.Int32
}

func (r *stubResolver) Resolve(ctx context.Context, address string) (discovery.Result, error) {
	r.calls.Add(1)
	if r.err != nil {
		return discovery.Result{}, r.err
	}
	res := r.result
	if res.Username == "" {
		res.Username = address
	}
	return res, nil
}

func (r *stubResolver) ConfiguredOnly(address string) (discovery.Result, error) {
	r.calls.Add(1)
	return discovery.Result{}, discovery.ErrNotFound
}

// switchLists are the rules read from lists a test can change after start.
type switchLists struct {
	mu    sync.Mutex
	rules access.Evaluator
}

func (l *switchLists) set(t *testing.T, yaml string) {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rules = access.Evaluator{Config: cfg}
}

func (l *switchLists) current() access.Evaluator {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rules
}

func (l *switchLists) SignIn(ctx context.Context, address, service string) bool {
	return l.current().SignIn(ctx, address, service)
}

func (l *switchLists) StillSignedIn(ctx context.Context, address string) bool {
	return l.current().StillSignedIn(ctx, address)
}

func (l *switchLists) SignInUndecided(ctx context.Context, address, service string) bool {
	return l.current().SignInUndecided(ctx, address, service)
}

func (l *switchLists) MayAdd(ctx context.Context, adder, address, service string) (bool, string) {
	return l.current().MayAdd(ctx, adder, address, service)
}

// countingPolicy counts how often a dialer is asked for and used. Hosts in
// trusted are dialled directly (nil dialer), like the operator's own
// servers; every other host goes through guarded, if set, else is refused.
type countingPolicy struct {
	trusted map[string]bool
	guarded imap.DialFunc
	asked   atomic.Int32
	dialled atomic.Int32
}

func (p *countingPolicy) policy(host string) imap.DialFunc {
	p.asked.Add(1)
	if p.trusted[host] {
		return nil
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		p.dialled.Add(1)
		if p.guarded == nil {
			return nil, fmt.Errorf("counting dialer: %w", discovery.ErrBlockedAddress)
		}
		return p.guarded(ctx, network, address)
	}
}

// privateDNS answers every name with 127.0.0.1: a typed host whose DNS
// points inside the network.
type privateDNS struct{}

func (privateDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

type addAccountRig struct {
	handler  http.Handler
	store    *memAccountStore
	resolver *stubResolver
	dial     *countingPolicy
	lists    *switchLists
	enc      *auth.TokenSigner
	keys     *secrets.Keyring
	imapSrv  *imaptest.Server
	imapHost string
	imapPort int
}

func newAddAccountRig(t *testing.T, extra ...auth.ServiceOption) *addAccountRig {
	t.Helper()
	srv := imaptest.NewServer(t)
	t.Cleanup(srv.Close)
	host, portStr, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	rig := &addAccountRig{
		store: &memAccountStore{},
		resolver: &stubResolver{result: discovery.Result{
			IMAP:   config.Endpoint{Host: host, Port: port, TLS: config.NoTLS},
			SMTP:   config.Endpoint{Host: "smtp.example.com", Port: 465, TLS: config.TLS},
			Source: discovery.SourceConfigured,
		}},
		dial:     &countingPolicy{trusted: map[string]bool{host: true}},
		lists:    &switchLists{},
		enc:      enc,
		imapSrv:  srv,
		imapHost: host,
		imapPort: port,
	}
	rig.keys = secretstest.Keyring(t)
	svc := auth.NewService(rig.store, rig.keys, enc, append([]auth.ServiceOption{
		auth.WithServerResolver(rig.resolver),
		auth.WithDialPolicy(rig.dial.policy),
		auth.WithAccess(rig.lists),
	}, extra...)...)
	rig.handler = withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
	return rig
}

func (rig *addAccountRig) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	rig.handler.ServeHTTP(rec, req)
	return rec
}

func (rig *addAccountRig) fullShape(host string, port int, username string) string {
	return fmt.Sprintf(`{"imap": {"host": %q, "port": %d, "tlsMode": "none", "username": %q, "secret": "hunter3"}}`, host, port, username)
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != code {
		t.Errorf("error = %q, want %q", body.Error, code)
	}
}

func TestAddAccountByAddress_StoresIMAPAndSMTP(t *testing.T) {
	t.Parallel()
	rig := newAddAccountRig(t)
	rig.resolver.result.Username = "alice" // the resolver says: the local part

	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": " Alice@Example.com", "password": "hunter3"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
	var body accountSummaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if body.ID == "" || body.IMAPUsername != "alice" || body.IsPrimary || body.CredentialStatus != "ok" {
		t.Errorf("body = %+v", body)
	}
	if n := rig.imapSrv.Logins(); n != 1 {
		t.Errorf("IMAP logins = %d, want 1", n)
	}

	accounts := rig.store.all()
	if len(accounts) != 1 {
		t.Fatalf("stored %d accounts, want 1", len(accounts))
	}
	a := accounts[0]
	if a.OwnerUserID != "user-1" || a.IMAPHost != rig.imapHost || a.IMAPPort != rig.imapPort || a.IMAPTLSMode != imap.TLSModeNone || a.IMAPUsername != "alice" {
		t.Errorf("stored IMAP = %s:%d %s %q (owner %q)", a.IMAPHost, a.IMAPPort, a.IMAPTLSMode, a.IMAPUsername, a.OwnerUserID)
	}
	if a.SMTPHost == nil || *a.SMTPHost != "smtp.example.com" || *a.SMTPPort != 465 || *a.SMTPTLSMode != imap.TLSModeTLS || *a.SMTPUsername != "alice" {
		t.Fatalf("stored SMTP = %v %v %v %v, want smtp.example.com:465 tls alice", a.SMTPHost, a.SMTPPort, a.SMTPTLSMode, a.SMTPUsername)
	}
	for name, secret := range map[string]struct{ sealed, ad []byte }{
		"IMAP": {a.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(a.ID)},
		"SMTP": {a.SMTPSecretEncrypted, auth.SMTPSecretColumn.AD(a.ID)},
	} {
		plain, err := rig.keys.Open(secret.sealed, secret.ad)
		if err != nil || string(plain) != "hunter3" {
			t.Errorf("%s secret = %q, %v; want the password", name, plain, err)
		}
	}
	if a.SieveHost != nil {
		t.Errorf("stored Sieve host %q, want none", *a.SieveHost)
	}
}

func TestAddAccountByAddress_WrongPasswordIsInvalidAccount(t *testing.T) {
	t.Parallel()
	rig := newAddAccountRig(t)
	rig.imapSrv.SetPassword("right")

	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": "alice@example.com", "password": "wrong"}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_account")
	if n := len(rig.store.all()); n != 0 {
		t.Errorf("stored %d accounts, want 0", n)
	}
}

func TestAddAccount_RefusedByListsBeforeAnyLookupOrDial(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		lists string
		body  func(rig *addAccountRig) string
	}{
		"short shape, blocked domain": {
			lists: "addAccount:\n  block: [\"biz.example\"]\n",
			body:  func(*addAccountRig) string { return `{"email": "Dave@Biz.EXAMPLE", "password": "hunter3"}` },
		},
		"short shape, not on the allow list": {
			lists: "addAccount:\n  allow: [\"example.com\"]\n",
			body:  func(*addAccountRig) string { return `{"email": "carol@example.org", "password": "hunter3"}` },
		},
		"full shape, blocked username": {
			lists: "addAccount:\n  block: [\"biz.example\"]\n",
			body:  func(r *addAccountRig) string { return r.fullShape("mail.biz.example", 993, "dave@biz.example") },
		},
		"full shape, non-address username with an allow list": {
			lists: "addAccount:\n  allow: [\"example.com\"]\n",
			body:  func(r *addAccountRig) string { return r.fullShape("mail.example.com", 993, "alice") },
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newAddAccountRig(t)
			rig.lists.set(t, tc.lists)

			rec := rig.do(t, http.MethodPost, "/api/v1/accounts", tc.body(rig))
			wantError(t, rec, http.StatusForbidden, "account_not_allowed")
			if n := rig.resolver.calls.Load(); n != 0 {
				t.Errorf("resolver calls = %d, want 0", n)
			}
			if asked, dialled := rig.dial.asked.Load(), rig.dial.dialled.Load(); asked != 0 || dialled != 0 {
				t.Errorf("dial policy asked %d, dialled %d; want 0, 0", asked, dialled)
			}
			if n := rig.imapSrv.Logins(); n != 0 {
				t.Errorf("IMAP logins = %d, want 0", n)
			}
			if n := len(rig.store.all()); n != 0 {
				t.Errorf("stored %d accounts, want 0", n)
			}
		})
	}
}

func TestAddAccount_NonAddressUsernameWithoutAllowList(t *testing.T) {
	t.Parallel()
	rig := newAddAccountRig(t)
	rig.lists.set(t, "addAccount:\n  block: [\"biz.example\"]\n")

	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", rig.fullShape(rig.imapHost, rig.imapPort, "alice"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
}

func TestAddAccountByAddress_NothingFoundIsDiscoveryFailed(t *testing.T) {
	t.Parallel()
	rig := newAddAccountRig(t)
	rig.resolver.err = discovery.ErrNotFound

	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": "alice@example.net", "password": "hunter3"}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "discovery_failed")
	if n := rig.resolver.calls.Load(); n != 1 {
		t.Errorf("resolver calls = %d, want 1", n)
	}
	if n := rig.dial.dialled.Load(); n != 0 {
		t.Errorf("dialled %d times, want 0", n)
	}
	if n := len(rig.store.all()); n != 0 {
		t.Errorf("stored %d accounts, want 0", n)
	}
}

// A host nobody configured is dialled through the guarded dialer: one whose
// DNS points at a private address is refused before reaching it, whether it
// was typed into the form or found by discovery.
func TestAddAccount_PrivateHostRefusedByGuardedDialer(t *testing.T) {
	t.Parallel()
	cases := map[string]func(rig *addAccountRig) string{
		"full shape, typed host": func(r *addAccountRig) string {
			return r.fullShape("mail.example.org", r.imapPort, "alice@example.org")
		},
		"short shape, discovered host": func(r *addAccountRig) string {
			r.resolver.result.IMAP.Host = "imap.example.org"
			r.resolver.result.Source = discovery.SourceAutoconfig
			return `{"email": "alice@example.org", "password": "hunter3"}`
		},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newAddAccountRig(t)
			rig.dial.guarded = discovery.NewSafeDialer(privateDNS{}).DialContext

			rec := rig.do(t, http.MethodPost, "/api/v1/accounts", body(rig))
			wantError(t, rec, http.StatusUnprocessableEntity, "invalid_account")
			if n := rig.dial.dialled.Load(); n == 0 {
				t.Error("the guarded dialer was not used")
			}
			if n := rig.imapSrv.MaxOpenConnections(); n != 0 {
				t.Errorf("the IMAP server saw %d connections, want 0", n)
			}
			if n := len(rig.store.all()); n != 0 {
				t.Errorf("stored %d accounts, want 0", n)
			}
		})
	}
}

// Mailboxes are checked against the add-account lists only when added: one
// added before its domain was blocked is still listed and its credentials
// can still be updated.
func TestAddAccount_ExistingMailboxKeepsWorkingAfterBlock(t *testing.T) {
	t.Parallel()
	rig := newAddAccountRig(t)

	rec := rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": "dave@biz.example", "password": "hunter3"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
	var added accountSummaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	rig.lists.set(t, "addAccount:\n  block: [\"biz.example\"]\n")

	rec = rig.do(t, http.MethodGet, "/api/v1/accounts", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), added.ID) {
		t.Fatalf("list: status = %d, body = %s; want the account listed", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodPut, "/api/v1/accounts/"+added.ID+"/credentials", rig.fullShape("ignored.biz.example", 993, "dave@biz.example"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("update credentials: status = %d, want 204; body = %s", rec.Code, rec.Body.String())
	}

	// A new mailbox on that domain is refused.
	rec = rig.do(t, http.MethodPost, "/api/v1/accounts", `{"email": "erin@biz.example", "password": "hunter3"}`)
	wantError(t, rec, http.StatusForbidden, "account_not_allowed")
}
