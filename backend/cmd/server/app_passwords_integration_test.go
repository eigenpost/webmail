//go:build integration

package main

// App passwords against the test network's mox with its identity service and a
// real PostgreSQL: made, listed and removed through the webmail's own routes
// with a mailbox signed in with tokens, then used as a phone or mail app uses
// them, over IMAP, submission and CalDAV. Nothing here prints a password, an
// app password or a token.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// The test mox's implicit-TLS listeners: its usual ports plus 1000, as for
// STARTTLS on moxtest.IMAPPort and moxtest.SubmissionPort.
const (
	testIMAPSPort        = 1993
	testSubmissionsPort  = 1465
	appPasswordCallLimit = 2 * time.Minute
)

// syncBuffer is a log destination written from any goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// appPasswordRig is identityRig signed in, with the app password routes
// mounted as main mounts them and every log line captured.
type appPasswordRig struct {
	*identityRig
	svc     auth.Service
	login   auth.LoginResult
	account auth.MailAccount
	routes  http.Handler
	logs    *syncBuffer
}

func newAppPasswordRig(t *testing.T) *appPasswordRig {
	t.Helper()
	r := newIdentityRig(t)

	// Everything logged from here on, by the server's default logger and by
	// the identity tokens, lands in logs.
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	tokens, idStore, err := r.bundled.identityTokens(logger, r.keyring)
	if err != nil {
		t.Fatal(err)
	}
	if tokens == nil {
		t.Fatal("no identity tokens")
	}
	idStore.store = r.store
	r.tokens, r.creds.identity = tokens, tokens

	svc := r.service(true)
	login, account := r.login(t, svc, r.password)
	r.requireTokenRow(t, account.ID)

	sources := calendarSources{operator: r.cfg, servesBundled: r.resolver.ServesBundled, user: r.store.GetUserByID}
	h := api.RequireAccessToken(r.signer, api.AccessCheck{})(api.RequireAccountOwnership(r.store.GetMailAccount)(
		api.NewAppPasswordHandlers(api.AppPasswords{Service: r.tokens, Grants: svc, CalDAV: sources.deviceCalDAV})))
	mux := http.NewServeMux()
	for _, route := range api.AppPasswordRoutes {
		mux.Handle(route, h)
	}
	return &appPasswordRig{identityRig: r, svc: svc, login: login, account: account, routes: mux, logs: logs}
}

// appPasswordItem is an app password as the routes answer it; Password and
// Settings only in the answer to a create.
type appPasswordItem struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Scope       string  `json:"scope"`
	CreatedAt   string  `json:"createdAt"`
	LastUsedAt  *string `json:"lastUsedAt"`
	LastAddress string  `json:"lastAddress"`
	Password    string  `json:"password"`
	Settings    *struct {
		IMAP     deviceEndpoint        `json:"imap"`
		SMTP     deviceEndpoint        `json:"smtp"`
		CalDAV   *struct{ URL string } `json:"caldav"`
		Username string                `json:"username"`
	} `json:"settings"`
}

type deviceEndpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	TLS  bool   `json:"tls"`
}

// call sends a request to the app password routes as the signed-in person and
// returns the status and body. Bodies may hold an app password: callers
// report only the status and the error code.
func (r *appPasswordRig) call(t *testing.T, method, suffix string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "/api/v1/accounts/"+r.account.ID+"/app-passwords"+suffix, reader)
	req.Header.Set("Authorization", "Bearer "+r.login.AccessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.routes.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// errorCode is an error answer's code, never anything else of its body.
func errorCode(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return "(no JSON error)"
	}
	return e.Error
}

// grant verifies with the mailbox's password for action.
func (r *appPasswordRig) grant(t *testing.T, action auth.VerifyAction) string {
	t.Helper()
	g, err := r.svc.Verify(context.Background(), r.login.Session.UserID, auth.VerifyRequest{Action: action, Method: auth.MethodPassword, Secret: r.password})
	if err != nil {
		t.Fatalf("verify for %s: %v", action, err)
	}
	return g
}

// create makes an app password through the route, with a grant of its own.
func (r *appPasswordRig) create(t *testing.T, name, scope string) appPasswordItem {
	t.Helper()
	status, body := r.call(t, http.MethodPost, "", map[string]string{"grant": r.grant(t, auth.ActionAppPassword), "name": name, "scope": scope})
	if status != http.StatusCreated {
		t.Fatalf("create %s: %d %s", name, status, errorCode(body))
	}
	var item appPasswordItem
	if err := json.Unmarshal(body, &item); err != nil {
		t.Fatalf("create %s: unreadable answer", name)
	}
	if !strings.HasPrefix(item.Password, identity.AppPasswordPrefix) || item.ID == "" || item.Name != name || item.Scope != scope {
		t.Fatalf("create %s: id %q, name %q, scope %q, value with the prefix %v", name, item.ID, item.Name, item.Scope, strings.HasPrefix(item.Password, identity.AppPasswordPrefix))
	}
	if item.LastUsedAt != nil || item.LastAddress != "" {
		t.Fatalf("create %s: a new app password shows a use", name)
	}
	return item
}

// list lists the app passwords through the route.
func (r *appPasswordRig) list(t *testing.T) []appPasswordItem {
	t.Helper()
	status, body := r.call(t, http.MethodGet, "", nil)
	if status != http.StatusOK {
		t.Fatalf("list: %d %s", status, errorCode(body))
	}
	var answer struct {
		AppPasswords bool              `json:"appPasswords"`
		Items        []appPasswordItem `json:"items"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatal("list: unreadable answer")
	}
	if !answer.AppPasswords {
		t.Fatal("list: appPasswords false for a mailbox signed in with tokens")
	}
	for _, item := range answer.Items {
		if item.Password != "" || item.Settings != nil {
			t.Fatalf("list: %s carries its value or settings", item.Name)
		}
	}
	return answer.Items
}

// ids returns the items' ids.
func ids(items []appPasswordItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

// imapLogin signs in over IMAP with password, after STARTTLS or with TLS from
// the start, and logs out. A refusal is a *goimap.Error.
func (r *appPasswordRig) imapLogin(ctx context.Context, implicitTLS bool, username, password string) error {
	host := r.bundled.imapHost()
	port := moxtest.IMAPPort
	if implicitTLS {
		port = testIMAPSPort
	}
	ctx, cancel := context.WithTimeout(ctx, appPasswordCallLimit)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return errors.Join(err, conn.Close())
		}
	}
	var c *imapclient.Client
	if implicitTLS {
		tc := tls.Client(conn, &tls.Config{ServerName: host, NextProtos: []string{"imap"}})
		if err := tc.HandshakeContext(ctx); err != nil {
			return errors.Join(err, conn.Close())
		}
		c = imapclient.New(tc, nil)
	} else if c, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: &tls.Config{ServerName: host}}); err != nil {
		// NewStartTLS closes the connection when it fails.
		return err
	}
	loginErr := c.Login(username, password).Wait()
	if loginErr == nil {
		loginErr = c.Logout().Wait()
	}
	return errors.Join(loginErr, c.Close())
}

// submissionAuth signs in to submission with AUTH PLAIN, after STARTTLS or
// with TLS from the start. A refusal is a *gosmtp.SMTPError.
func (r *appPasswordRig) submissionAuth(ctx context.Context, implicitTLS bool, username, password string) error {
	ctx, cancel := context.WithTimeout(ctx, appPasswordCallLimit)
	defer cancel()
	var c *gosmtp.Client
	if implicitTLS {
		host := r.bundled.imapHost()
		dialer := &tls.Dialer{Config: &tls.Config{ServerName: host}}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(testSubmissionsPort)))
		if err != nil {
			return err
		}
		if deadline, ok := ctx.Deadline(); ok {
			if err := conn.SetDeadline(deadline); err != nil {
				return errors.Join(err, conn.Close())
			}
		}
		c = gosmtp.NewClient(conn)
	} else {
		var err error
		if c, err = (&moxtest.Mox{Host: r.bundled.imapHost()}).DialSubmission(ctx); err != nil {
			return err
		}
	}
	if err := c.Auth(sasl.NewPlainClient("", username, password)); err != nil {
		return errors.Join(err, c.Close())
	}
	// QUIT closes the connection too.
	return c.Quit()
}

// caldavLogin opens the account's calendars over CalDAV with HTTP Basic,
// through the webmail's own CalDAV client, and lists them. A refusal is
// calendar.ErrSignInRefused. Eigenpost's own address of the listener is used:
// the device's, on 443, is the same listener behind the install's proxy.
func (r *appPasswordRig) caldavLogin(ctx context.Context, username, password string) error {
	ctx, cancel := context.WithTimeout(ctx, appPasswordCallLimit)
	defer cancel()
	b, _ := r.cfg.Bundled()
	service := newCalendarService(r.cfg, discovery.NewSafeDialer(nil).DialContext)
	c, err := service.Open(ctx, calendar.Account{ID: moxtest.Unique("device"), URL: b.CalendarsURL, IMAPHost: b.IMAP.Host, Username: username, Password: password})
	if err != nil {
		return err
	}
	_, err = c.Calendars(ctx)
	return err
}

// requireIMAPRefused fails unless IMAP refuses password as credentials, not
// for any other reason.
func (r *appPasswordRig) requireIMAPRefused(t *testing.T, ctx context.Context, what, password string) {
	t.Helper()
	err := r.imapLogin(ctx, false, r.address, password)
	var refused *goimap.Error
	if !errors.As(err, &refused) || refused.Type != goimap.StatusResponseTypeNo {
		t.Fatalf("IMAP with %s: %v, want NO", what, err)
	}
}

// requireCalDAVRefused fails unless CalDAV refuses password.
func (r *appPasswordRig) requireCalDAVRefused(t *testing.T, ctx context.Context, what, password string) {
	t.Helper()
	if err := r.caldavLogin(ctx, r.address, password); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Fatalf("CalDAV with %s: %v, want refused", what, err)
	}
}

// requireNotLogged fails if any of values was logged.
func (r *appPasswordRig) requireNotLogged(t *testing.T, values ...string) {
	t.Helper()
	logged := r.logs.String()
	if logged == "" {
		t.Fatal("nothing was logged: the capture isn't working")
	}
	for i, v := range values {
		if v != "" && strings.Contains(logged, v) {
			t.Fatalf("secret %d of %d was logged", i+1, len(values))
		}
	}
}

// One app password per device, limited to its scope: a mail one signs in to
// IMAP and submission, over STARTTLS and TLS from the start, and is refused
// at CalDAV; a calendar one the other way round. The answer says what to type
// into the device, the list shows both used, and a removed one stops working
// at once. No value is ever logged.
func TestAppPasswords_Integration_ScopesListAndRemove(t *testing.T) {
	r := newAppPasswordRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Making one takes a grant for app_password, used once.
	if status, body := r.call(t, http.MethodPost, "", map[string]string{"name": "Phone", "scope": "mail"}); status != http.StatusForbidden || errorCode(body) != "verification_required" {
		t.Fatalf("create without a grant: %d %s", status, errorCode(body))
	}
	wrongGrant := r.grant(t, auth.ActionChangePassword)
	if status, body := r.call(t, http.MethodPost, "", map[string]string{"grant": wrongGrant, "name": "Phone", "scope": "mail"}); status != http.StatusForbidden || errorCode(body) != "verification_required" {
		t.Fatalf("create with another action's grant: %d %s", status, errorCode(body))
	}

	mail := r.create(t, "Phone mail", identity.ScopeMail)
	cal := r.create(t, "Phone calendar", identity.ScopeCalendar)

	t.Run("settings", func(t *testing.T) {
		b, _ := r.cfg.Bundled()
		for _, item := range []appPasswordItem{mail, cal} {
			s := item.Settings
			if s == nil {
				t.Fatalf("%s: no settings", item.Name)
			}
			host := r.account.IMAPHost
			if host == "" || s.IMAP != (deviceEndpoint{Host: host, Port: 993, TLS: true}) || s.SMTP != (deviceEndpoint{Host: host, Port: 465, TLS: true}) {
				t.Fatalf("%s: imap %+v, smtp %+v; want %s on 993 and 465 with TLS", item.Name, s.IMAP, s.SMTP, host)
			}
			if s.Username != r.address {
				t.Fatalf("%s: username %q", item.Name, s.Username)
			}
			want := calendar.PhoneURL(b.CalendarsURL, b.IMAP.Host)
			if s.CalDAV == nil || want == "" || s.CalDAV.URL != want {
				t.Fatalf("%s: caldav %+v, want %q", item.Name, s.CalDAV, want)
			}
		}
	})

	t.Run("mail", func(t *testing.T) {
		for _, implicit := range []bool{false, true} {
			if err := r.imapLogin(ctx, implicit, r.address, mail.Password); err != nil {
				t.Fatalf("IMAP (TLS from the start %v): %v", implicit, err)
			}
			if err := r.submissionAuth(ctx, implicit, r.address, mail.Password); err != nil {
				t.Fatalf("submission AUTH PLAIN (TLS from the start %v): %v", implicit, err)
			}
		}
		r.requireCalDAVRefused(t, ctx, "the mail app password", mail.Password)
	})

	t.Run("calendar", func(t *testing.T) {
		if err := r.caldavLogin(ctx, r.address, cal.Password); err != nil {
			t.Fatalf("CalDAV: %v", err)
		}
		r.requireIMAPRefused(t, ctx, "the calendar app password", cal.Password)
		err := r.submissionAuth(ctx, false, r.address, cal.Password)
		var refused *gosmtp.SMTPError
		if !errors.As(err, &refused) || refused.Code != 535 {
			t.Fatalf("submission with the calendar app password: %v, want 535", err)
		}
	})

	t.Run("list", func(t *testing.T) {
		items := r.list(t)
		if got, want := ids(items), []string{mail.ID, cal.ID}; !slices.Equal(got, want) {
			t.Fatalf("list %v, want %v oldest first", got, want)
		}
		// Written at most once a minute, but the first use always is.
		for _, item := range items {
			if item.LastUsedAt == nil || item.LastAddress == "" {
				t.Fatalf("%s: last used %v, address %q after its use", item.Name, item.LastUsedAt, item.LastAddress)
			}
			if _, err := time.Parse(time.RFC3339, *item.LastUsedAt); err != nil {
				t.Fatalf("%s: lastUsedAt %q", item.Name, *item.LastUsedAt)
			}
		}
	})

	t.Run("remove", func(t *testing.T) {
		if status, body := r.call(t, http.MethodDelete, "/"+mail.ID, nil); status != http.StatusNoContent {
			t.Fatalf("remove: %d %s", status, errorCode(body))
		}
		r.requireIMAPRefused(t, ctx, "the removed app password", mail.Password)
		if got := ids(r.list(t)); !slices.Equal(got, []string{cal.ID}) {
			t.Fatalf("list after the removal %v, want only %s", got, cal.ID)
		}
		if status, body := r.call(t, http.MethodDelete, "/"+mail.ID, nil); status != http.StatusNotFound || errorCode(body) != "not_found" {
			t.Fatalf("remove again: %d %s", status, errorCode(body))
		}
		// The other one still works.
		if err := r.caldavLogin(ctx, r.address, cal.Password); err != nil {
			t.Fatalf("CalDAV with the one kept: %v", err)
		}
	})

	r.requireNotLogged(t, mail.Password, cal.Password, r.password)
}

// A password change made through the webmail, which the bundled server makes
// as its administrator, takes every app password with it.
func TestAppPasswords_Integration_PasswordChangeRemovesAll(t *testing.T) {
	r := newAppPasswordRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	mail := r.create(t, "Laptop", identity.ScopeMail)
	cal := r.create(t, "Tablet", identity.ScopeCalendar)
	if err := r.imapLogin(ctx, false, r.address, mail.Password); err != nil {
		t.Fatalf("IMAP before the change: %v", err)
	}

	newPassword := "Erin-new-password-" + moxtest.Unique("p")
	change := auth.PasswordChange{Grant: r.grant(t, auth.ActionChangePassword), New: newPassword}
	if err := r.svc.ChangePassword(ctx, r.login.Session.UserID, r.login.Session.Token, change); err != nil {
		t.Fatalf("change the password: %v", err)
	}
	// The account signed in again with the new password, so the list is
	// asked with a session that still works.
	r.requireTokenRow(t, r.account.ID)

	r.requireIMAPRefused(t, ctx, "a mail app password after the change", mail.Password)
	r.requireCalDAVRefused(t, ctx, "a calendar app password after the change", cal.Password)
	if items := r.list(t); len(items) != 0 {
		t.Fatalf("%d app passwords listed after the change, want none", len(items))
	}
	admin, err := r.bundled.mox.AppPasswords(ctx, r.address)
	if err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if len(admin) != 0 {
		t.Fatalf("the administrator sees %d app passwords after the change, want none", len(admin))
	}
	// The new password itself signs in.
	if err := r.imapLogin(ctx, false, r.address, newPassword); err != nil {
		t.Fatalf("IMAP with the new password: %v", err)
	}
	r.requireNotLogged(t, mail.Password, cal.Password, r.password, newPassword)
}

// The administrator lists a mailbox's app passwords, never their values, and
// removes one, which then stops working; the person's list follows.
func TestAppPasswords_Integration_Administrator(t *testing.T) {
	r := newAppPasswordRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	mail := r.create(t, "Desktop mail", identity.ScopeMail)
	both := r.create(t, "Phone", identity.ScopeBoth)

	list, err := r.bundled.mox.AppPasswords(ctx, r.address)
	if err != nil {
		t.Fatalf("admin list: %v", err)
	}
	got := make([]string, 0, len(list))
	for _, p := range list {
		got = append(got, strconv.FormatInt(p.ID, 10)+" "+p.Name+" "+p.Scope)
		if p.Created.IsZero() {
			t.Fatalf("%s: no creation time", p.Name)
		}
	}
	want := []string{mail.ID + " Desktop mail mail", both.ID + " Phone both"}
	if !slices.Equal(got, want) {
		t.Fatalf("admin list %v, want %v", got, want)
	}

	// Both scopes: mail and calendars.
	if err := r.imapLogin(ctx, true, r.address, both.Password); err != nil {
		t.Fatalf("IMAP with a both app password: %v", err)
	}
	if err := r.caldavLogin(ctx, r.address, both.Password); err != nil {
		t.Fatalf("CalDAV with a both app password: %v", err)
	}

	id, err := strconv.ParseInt(both.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundled.mox.RemoveAppPassword(ctx, r.address, id); err != nil {
		t.Fatalf("admin remove: %v", err)
	}
	r.requireIMAPRefused(t, ctx, "an app password the administrator removed", both.Password)
	r.requireCalDAVRefused(t, ctx, "an app password the administrator removed", both.Password)
	if got := ids(r.list(t)); !slices.Equal(got, []string{mail.ID}) {
		t.Fatalf("the person's list after the administrator's removal %v, want only %s", got, mail.ID)
	}
	if err := r.bundled.mox.RemoveAppPassword(ctx, r.address, id); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Fatalf("admin remove again: %v, want not found", err)
	}
	if err := r.imapLogin(ctx, false, r.address, mail.Password); err != nil {
		t.Fatalf("IMAP with the one kept: %v", err)
	}
	r.requireNotLogged(t, mail.Password, both.Password, r.password)
}
