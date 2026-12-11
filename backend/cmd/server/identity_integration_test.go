//go:build integration

package main

// Bundled mailboxes signing in with tokens, against the test network's mox
// with its identity service and a real PostgreSQL: the server's own wiring
// (operator file, bundled server, identity tokens and their store, the
// account resolvers) over a mailbox made for each test. Nothing here prints a
// password or a token.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
	"github.com/jackc/pgx/v5/pgxpool"
)

// identityRig is the server as main wires it for a bundled mox with an
// identity service, and one mailbox on it.
type identityRig struct {
	pool     *pgxpool.Pool
	store    *auth.PostgresStore
	keyring  *secrets.Keyring
	signer   *auth.TokenSigner
	cfg      *config.Config
	bundled  *bundledServer
	resolver *discovery.Resolver
	dialFor  auth.DialPolicy
	tokens   *identity.Tokens
	creds    mailCredentials
	// client is a second client of the same identity service, for sending
	// what Tokens never would: a spent refresh token.
	client *identity.Client

	address, password string
}

// newIdentityRig makes a domain and a mailbox on the test mox and wires the
// server around it. Skips without the mox, its identity client or the
// database.
func newIdentityRig(t *testing.T) *identityRig {
	t.Helper()
	identityURL := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_URL")
	clientID := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT")
	secret := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET")
	if identityURL == "" || clientID == "" || secret == "" {
		t.Skip("EIGENPOST_TEST_MOX_IDENTITY_URL, _CLIENT and _SECRET not set (make test-integration sets them, see compose.test.yaml)")
	}
	live := moxtest.Real(t)
	pool := keysDatabase(t)
	ctx := context.Background()

	// The operator file as an install beside mox writes it: STARTTLS on mail,
	// HTTPS for administration and calendars, and the identity service.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mox-admin-password"), []byte(live.AdminPassword), 0o600); err != nil {
		t.Fatal(err)
	}
	file := fmt.Sprintf(`bundled:
  imap: {host: %[1]q, port: %[2]d, tls: "starttls"}
  smtp: {host: %[1]q, port: %[3]d, tls: "starttls"}
  sieve: {host: %[1]q, port: 4190, tls: "starttls"}
  admin: %[4]q
  adminPasswordFile: mox-admin-password
  identity: {url: %[5]q, clientId: %[6]q}
`, live.Host, live.IMAPPort, moxtest.SubmissionPort, live.AdminURL, strings.TrimSuffix(identityURL, "/")+"/identity/", clientID)
	path := filepath.Join(dir, "eigenpost.yaml")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := newBundled(cfg)
	if err != nil {
		t.Fatal(err)
	}

	domain := moxtest.Unique("id") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := bundled.mox.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// A new domain requires a second factor; the tests that want it say so,
	// the others sign in with the password alone.
	if err := bundled.mox.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	address := "erin@" + domain
	password := "Erin-password-" + moxtest.Unique("p")
	if err := bundled.mox.CreateMailbox(ctx, address, password); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, step := range []func() error{
			func() error { return bundled.mox.AccountRemove(ctx, address) },
			func() error { return bundled.mox.AddressRemove(ctx, "postmaster@"+domain) },
			func() error { return bundled.mox.DomainRemove(ctx, domain) },
			func() error { return bundled.mox.AccountRemove(ctx, postmaster) },
		} {
			if err := step(); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})

	resolver := discovery.New(cfg, bundled.resolverOptions()...)
	if err := resolver.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !resolver.ServesBundled(domain) {
		t.Fatalf("the bundled server's domains don't include %s", domain)
	}

	keyring := secretstest.Keyring(t)
	t.Setenv(identityClientSecretEnv, secret)
	tokens, idStore, err := bundled.identityTokens(quiet, keyring)
	if err != nil {
		t.Fatal(err)
	}
	if tokens == nil {
		t.Fatal("no identity tokens with the identity service named and its secret set")
	}
	store := auth.NewPostgresStore(pool)
	idStore.store = store
	b, _ := cfg.Bundled()
	client, err := identity.NewClient(b.Identity.URL, clientID, secret)
	if err != nil {
		t.Fatal(err)
	}
	dialFor := dialPolicy(cfg, discovery.NewSafeDialer(nil).DialContext)
	return &identityRig{
		pool: pool, store: store, keyring: keyring, signer: testTokens(t), cfg: cfg, bundled: bundled,
		resolver: resolver, dialFor: dialFor, tokens: tokens, client: client,
		creds:   mailCredentials{keyring: keyring, identity: tokens, bundledIMAPHost: bundled.imapHost()},
		address: address, password: password,
	}
}

// service is the auth service as main builds it; without identity, as a
// version before the identity service, or an install without it, does.
func (r *identityRig) service(withIdentity bool) auth.Service {
	opts := []auth.ServiceOption{auth.WithServerResolver(r.resolver), auth.WithDialPolicy(r.dialFor)}
	opts = append(opts, r.bundled.authOptions(r.resolver)...)
	if withIdentity {
		opts = append(opts, auth.WithIdentity(r.tokens))
	}
	opts = append(opts, auth.WithSieveFinder(auth.NewSieveFinder(r.store, r.resolver)))
	return auth.NewService(r.store, r.keyring, r.signer, opts...)
}

// login signs the mailbox in and returns the result and its primary account.
func (r *identityRig) login(t *testing.T, svc auth.Service, password string) (auth.LoginResult, auth.MailAccount) {
	t.Helper()
	ctx := context.Background()
	login, err := svc.Login(ctx, auth.LoginRequest{Email: r.address, Password: password})
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	return login, r.account(t, login.Session.UserID)
}

// account reads userID's primary account as stored now.
func (r *identityRig) account(t *testing.T, userID string) auth.MailAccount {
	t.Helper()
	ctx := context.Background()
	user, err := r.store.GetUserByID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	account, err := r.store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
	if err != nil {
		t.Fatal(err)
	}
	return account
}

// accountRow is what the row holds, read past the store.
type accountRow struct {
	kind, status                  string
	imapSecret, smtpSecret, sieve bool // set when the column holds a value
	refreshSealed                 []byte
	sessionID                     *string
}

func (r *identityRig) row(t *testing.T, accountID string) accountRow {
	t.Helper()
	var row accountRow
	err := r.pool.QueryRow(context.Background(), `SELECT sign_in_kind, credential_status,
			imap_secret_encrypted IS NOT NULL, smtp_secret_encrypted IS NOT NULL, sieve_secret_encrypted IS NOT NULL,
			identity_refresh_encrypted, identity_session_id
		FROM mail_accounts WHERE id = $1`, accountID).
		Scan(&row.kind, &row.status, &row.imapSecret, &row.smtpSecret, &row.sieve, &row.refreshSealed, &row.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// refresh opens the row's sealed refresh token.
func (r *identityRig) refresh(t *testing.T, accountID string, row accountRow) string {
	t.Helper()
	plain, err := r.keyring.Open(row.refreshSealed, auth.IdentityRefreshColumn.AD(accountID))
	if err != nil {
		t.Fatalf("open the refresh token: %v", err)
	}
	return string(plain)
}

// requireTokenRow fails unless the row is an eigenpost account holding a
// session and no password for any protocol.
func (r *identityRig) requireTokenRow(t *testing.T, accountID string) accountRow {
	t.Helper()
	row := r.row(t, accountID)
	if row.kind != auth.SignInEigenpost || row.status != auth.CredentialStatusOK {
		t.Fatalf("sign-in kind %q, status %q; want eigenpost, ok", row.kind, row.status)
	}
	if row.imapSecret || row.smtpSecret || row.sieve {
		t.Fatalf("a password is stored: imap %v, smtp %v, sieve %v", row.imapSecret, row.smtpSecret, row.sieve)
	}
	if len(row.refreshSealed) == 0 || row.sessionID == nil || *row.sessionID == "" {
		t.Fatal("no sealed refresh token or session id")
	}
	if !strings.HasPrefix(r.refresh(t, accountID, row), "eprt_") {
		t.Fatal("the stored refresh token isn't one of the identity service's")
	}
	return row
}

// requestContext is a request's context after the access token and
// ownership checks, which the account resolvers read the account from.
func (r *identityRig) requestContext(t *testing.T, login auth.LoginResult, accountID string) context.Context {
	t.Helper()
	var ctx context.Context
	h := api.RequireAccessToken(r.signer, api.AccessCheck{})(api.RequireAccountOwnership(r.store.GetMailAccount)(
		http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) { ctx = req.Context() })))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accountID+"/folders", nil)
	req.Header.Set("Authorization", "Bearer "+login.AccessToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if ctx == nil {
		t.Fatalf("the request was refused: %d", rec.Code)
	}
	return ctx
}

// connectIMAP signs a new IMAP session in as the server does for account.
func (r *identityRig) connectIMAP(t *testing.T, ctx context.Context, account auth.MailAccount) (*imap.Session, error) {
	t.Helper()
	cfg, err := imapSessionConfig(r.creds, r.dialFor, account)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token == nil {
		t.Fatal("the IMAP settings sign in with a password")
	}
	s := &imap.Session{}
	if err := s.Connect(ctx, cfg); err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Logf("close IMAP: %v", err)
		}
	})
	return s, nil
}

// findSubject returns the folder holding a message with subject, "" for none.
func (r *identityRig) findSubject(t *testing.T, ctx context.Context, s *imap.Session, subject string) string {
	t.Helper()
	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	for _, f := range folders {
		if slices.Contains(f.Attributes, `\Noselect`) {
			continue
		}
		s.ResetSelection()
		msgs, _, err := s.ListMessages(ctx, f.Name, imap.FetchWindow{Limit: 20})
		if err != nil {
			t.Fatalf("list %s: %v", f.Name, err)
		}
		if slices.ContainsFunc(msgs, func(m imap.MessageSummary) bool { return m.Envelope.Subject == subject }) {
			return f.Name
		}
	}
	return ""
}

// A sign-in on the bundled server trades the password at the identity
// service: the account is stored as eigenpost, with a sealed refresh token
// and its session, and no password for any protocol.
func TestIdentity_Integration_SignInStoresNoPassword(t *testing.T) {
	r := newIdentityRig(t)
	_, account := r.login(t, r.service(true), r.password)
	if !account.SignsInWithTokens() {
		t.Fatalf("the account signs in as %q", account.SignInKind)
	}
	r.requireTokenRow(t, account.ID)

	// A wrong password is refused there too, and stores nothing.
	if _, err := r.service(true).Login(context.Background(), auth.LoginRequest{Email: r.address, Password: "Wrong-password-1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	r.requireTokenRow(t, account.ID)
}

// With nothing but its tokens the account reads mail over IMAP, sends over
// submission, keeps a filter over ManageSieve and makes a calendar event
// over CalDAV, each through the server's own resolvers.
func TestIdentity_Integration_EveryProtocol(t *testing.T) {
	r := newIdentityRig(t)
	login, account := r.login(t, r.service(true), r.password)
	r.requireTokenRow(t, account.ID)
	ctx, cancel := context.WithTimeout(r.requestContext(t, login, account.ID), 3*time.Minute)
	defer cancel()

	t.Run("imap", func(t *testing.T) {
		s, err := r.connectIMAP(t, ctx, account)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		folders, _, err := s.ListFolders(ctx)
		if err != nil {
			t.Fatalf("list folders: %v", err)
		}
		if !slices.ContainsFunc(folders, func(f imap.Folder) bool { return strings.EqualFold(f.Name, "INBOX") }) {
			t.Fatalf("no INBOX among %d folders", len(folders))
		}
		if _, _, err := s.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 10}); err != nil {
			t.Fatalf("select and fetch INBOX: %v", err)
		}
	})

	t.Run("smtp", func(t *testing.T) {
		cfg, err := smtpConfigResolver(r.creds, r.dialFor)(ctx, account.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Token == nil || cfg.Secret != "" {
			t.Fatal("the SMTP settings sign in with a password")
		}
		// The test mox takes incoming mail only from localhost senders (its
		// DNS knows no other domain), so the message goes out from a second
		// address of the same account there, and comes back to the first.
		from := moxtest.Unique("erin") + "@localhost"
		if err := r.bundled.mox.AddressAdd(ctx, from, r.address); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := r.bundled.mox.AddressRemove(context.Background(), from); err != nil {
				t.Errorf("clean up: %v", err)
			}
		})
		subject := "Token send " + moxtest.Unique("s")
		res, err := (&smtp.Client{}).Send(ctx, cfg, smtp.OutgoingMessage{From: from, To: []string{r.address}, Subject: subject, TextBody: "Sent with an access token."})
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		if len(res.Rejected) != 0 || len(res.Accepted) != 1 {
			t.Fatalf("accepted %v, rejected %v", res.Accepted, res.Rejected)
		}
		s, err := r.connectIMAP(t, ctx, account)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		deadline := time.Now().Add(time.Minute)
		for {
			if folder := r.findSubject(t, ctx, s, subject); folder != "" {
				t.Logf("arrived in %s", folder)
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the message sent didn't arrive within a minute")
			}
			time.Sleep(500 * time.Millisecond)
		}
	})

	t.Run("sieve", func(t *testing.T) {
		cfg, err := sieveConfigResolver(r.creds, r.dialFor, sieveSources{bundledIMAPHost: r.bundled.imapHost(), bundledSieve: r.bundled.sieve()})(ctx, account.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Token == nil || cfg.Secret != "" {
			t.Fatal("the ManageSieve settings sign in with a password")
		}
		const name = "token-filter"
		script := "require [\"fileinto\"];\nif header :contains \"subject\" \"invoice\" {\n  fileinto \"Archive\";\n}\n"
		client := &sieve.Client{}
		if err := client.PutScript(ctx, cfg, name, script); err != nil {
			t.Fatalf("put script: %v", err)
		}
		list, err := client.ListScripts(ctx, cfg)
		if err != nil {
			t.Fatalf("list scripts: %v", err)
		}
		if !slices.ContainsFunc(list, func(s sieve.ScriptSummary) bool { return s.Name == name }) {
			t.Fatalf("the script isn't listed: %+v", list)
		}
	})

	t.Run("caldav", func(t *testing.T) {
		open := calendarOpener(newCalendarService(r.cfg, discovery.NewSafeDialer(nil).DialContext), r.creds, calendarSources{
			operator: r.cfg, servesBundled: r.resolver.ServesBundled, user: r.store.GetUserByID,
		})
		c, err := open(ctx, account.ID)
		if err != nil {
			t.Fatalf("open calendars: %v", err)
		}
		list, err := c.Calendars(ctx)
		if err != nil {
			t.Fatalf("list calendars: %v", err)
		}
		i := slices.IndexFunc(list, func(c calendar.Calendar) bool { return !c.ReadOnly })
		var cal calendar.Calendar
		if i < 0 {
			if cal, err = c.CreateCalendar(ctx, "Work", nil); err != nil {
				t.Fatalf("create a calendar: %v", err)
			}
		} else {
			cal = list[i]
		}
		created, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: cal.ID, Title: "Token sync", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z"})
		if err != nil {
			t.Fatalf("create an event: %v", err)
		}
		from, to := time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 12, 0, 0, 0, 0, time.UTC)
		events, err := c.Events(ctx, []string{cal.ID}, from, to)
		if err != nil {
			t.Fatalf("read events: %v", err)
		}
		if !slices.ContainsFunc(events, func(e calendar.Event) bool { return e.EventID == created.EventID && e.Title == "Token sync" }) {
			t.Fatalf("the event made isn't there: %d events", len(events))
		}
	})

	// Still no password after all of it.
	r.requireTokenRow(t, account.ID)
}

// A renewal replaces the stored refresh token, and the replaced one sent
// again ends the session: the stored one no longer works either.
func TestIdentity_Integration_RefreshRotation(t *testing.T) {
	r := newIdentityRig(t)
	_, account := r.login(t, r.service(true), r.password)
	before := r.requireTokenRow(t, account.ID)
	spent := r.refresh(t, account.ID, before)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Dropping the access token held in memory makes the next request renew
	// it, as when it is within a minute of lapsing.
	r.tokens.Forget(account.ID)
	if _, err := r.tokens.Token(ctx, account.OwnerUserID, account.ID); err != nil {
		t.Fatalf("renew: %v", err)
	}
	after := r.requireTokenRow(t, account.ID)
	current := r.refresh(t, account.ID, after)
	if current == spent {
		t.Fatal("the renewal kept the refresh token it spent")
	}
	if *after.sessionID != *before.sessionID {
		t.Fatal("the renewal changed the session")
	}
	// The renewed access token signs in.
	if _, err := r.connectIMAP(t, ctx, account); err != nil {
		t.Fatalf("IMAP with the renewed token: %v", err)
	}

	// The spent one, sent again, is reuse: the service ends the session.
	if _, err := r.client.Refresh(ctx, spent); !errors.Is(err, identity.ErrReused) {
		t.Fatalf("replaying the spent refresh token: %v, want reused", err)
	}
	if _, err := r.client.Refresh(ctx, current); !errors.Is(err, identity.ErrCredentials) {
		t.Fatalf("the stored refresh token after the reuse: %v, want refused", err)
	}
	r.tokens.Forget(account.ID)
	if _, err := r.tokens.Token(ctx, account.OwnerUserID, account.ID); !errors.Is(err, identity.ErrInvalidGrant) {
		t.Fatalf("renewing after the session ended: %v, want refused", err)
	}
}

// A session ended at the identity service closes the account's open IMAP
// connection within the server's minute, and the next renewal marks the
// account as needing to sign in again.
func TestIdentity_Integration_EndedSessionStopsIMAP(t *testing.T) {
	r := newIdentityRig(t)
	_, account := r.login(t, r.service(true), r.password)
	row := r.requireTokenRow(t, account.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	statuses := newCredentialStatuses(quiet)
	statuses.store, statuses.keyring = r.store, r.keyring
	s, err := r.connectIMAP(t, ctx, account)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, _, err := s.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 1}); err != nil {
		t.Fatalf("select INBOX: %v", err)
	}

	if err := r.tokens.Revoke(ctx, *row.sessionID); err != nil {
		t.Fatalf("end the session: %v", err)
	}
	ended := time.Now()
	// The server checks each connection's session once a minute; the
	// connection sits idle meanwhile, so only the server can close it.
	for s.Usable() {
		if time.Since(ended) > 75*time.Second {
			t.Fatal("the IMAP connection is still open 75s after its session ended")
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Logf("IMAP closed %s after the session ended", time.Since(ended).Round(time.Second))

	// The next renewal is refused, which marks the account.
	r.tokens.Forget(account.ID)
	cfg, err := imapSessionConfig(r.creds, r.dialFor, account)
	if err != nil {
		t.Fatal(err)
	}
	done, err := statuses.start(account.OwnerUserID, cfg)
	if err != nil {
		t.Fatalf("start a login: %v", err)
	}
	err = (&imap.Session{}).Connect(ctx, cfg)
	done(err)
	var reauth *imap.ErrReauthRequired
	if !errors.As(err, &reauth) {
		t.Fatalf("connect after the session ended: %v, want reauth", err)
	}
	if got := r.row(t, account.ID).status; got != auth.CredentialStatusNeedsUpdate {
		t.Fatalf("credential status %q, want needs_update", got)
	}
}

// An account a version before the identity service stored with its
// password moves at its next token request: the password is traded once and
// deleted, and the account signs in with tokens from then on.
func TestIdentity_Integration_PasswordAccountMoves(t *testing.T) {
	r := newIdentityRig(t)
	_, account := r.login(t, r.service(false), r.password)
	old := r.row(t, account.ID)
	if old.kind != auth.SignInPassword || !old.imapSecret || !old.smtpSecret || old.refreshSealed != nil {
		t.Fatalf("before: kind %q, imap %v, smtp %v, refresh %v", old.kind, old.imapSecret, old.smtpSecret, old.refreshSealed != nil)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// The server's first IMAP sign-in for the account is its next use.
	s, err := r.connectIMAP(t, ctx, account)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, _, err := s.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 1}); err != nil {
		t.Fatalf("select INBOX: %v", err)
	}
	r.requireTokenRow(t, account.ID)

	// From the stored session alone, after the token in memory is gone.
	r.tokens.Forget(account.ID)
	if _, err := r.connectIMAP(t, ctx, r.account(t, account.OwnerUserID)); err != nil {
		t.Fatalf("connect with the stored session: %v", err)
	}
	r.requireTokenRow(t, account.ID)
}
