package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// memSettingRows keeps the settings in memory.
type memSettingRows struct {
	mu   sync.Mutex
	rows map[string]settings.Row
}

func (m *memSettingRows) ListSettings(context.Context) ([]settings.Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []settings.Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memSettingRows) PutSetting(_ context.Context, row settings.Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.Key] = row
	return nil
}

func (m *memSettingRows) DeleteSetting(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[key]
	delete(m.rows, key)
	return ok, nil
}

// prefixSealer seals by reversing and marking, so a sealed value never holds
// the plain text as it was.
type prefixSealer struct{}

func (prefixSealer) Seal(plain, _ []byte) ([]byte, error) {
	out := []byte("sealed:")
	for i := len(plain) - 1; i >= 0; i-- {
		out = append(out, plain[i])
	}
	return out, nil
}

func (prefixSealer) Open(sealed, _ []byte) ([]byte, error) {
	body := bytes.TrimPrefix(sealed, []byte("sealed:"))
	out := make([]byte, 0, len(body))
	for i := len(body) - 1; i >= 0; i-- {
		out = append(out, body[i])
	}
	return out, nil
}

func newSettingsStore(t *testing.T, yaml string) (*config.Config, *settings.Store, *memSettingRows) {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	rows := &memSettingRows{rows: map[string]settings.Row{}}
	store := settings.NewStore(cfg, prefixSealer{})
	if err := store.Open(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	return cfg, store, rows
}

// fakeKeys is a keyset of two keys that rotates to a third.
type fakeKeys struct {
	mu      sync.Mutex
	keys    []KeyInfo
	rotated int
}

func (k *fakeKeys) List(context.Context) ([]KeyInfo, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.keys), nil
}

func (k *fakeKeys) Resealing() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.rotated > 0
}

func (k *fakeKeys) ResealFailed() bool { return false }

func (k *fakeKeys) Rotate(context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.rotated++
	for i := range k.keys {
		k.keys[i].Active = false
	}
	k.keys = append(k.keys, KeyInfo{ID: "3003", CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Active: true})
	return "3003", nil
}

type settingsFixture struct {
	t        *testing.T
	cfg      *config.Config
	store    *settings.Store
	rows     *memSettingRows
	activity *memActivity
	keys     *fakeKeys
	fake     *moxtest.Server
	changed  []string
	// finishesSetup is the setting whose change finishes setup.
	finishesSetup string
	inSetup       bool
	handler       http.Handler
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	f := &settingsFixture{t: t, activity: &memActivity{}, fake: moxtest.New(t)}
	f.cfg, f.store, f.rows = newSettingsStore(t, `
signin:
  allow: ["example.com"]
webmail: "https://mail.example.com"
`)
	f.keys = &fakeKeys{keys: []KeyInfo{
		{ID: "1001", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		{ID: "2002", CreatedAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Active: true},
	}}
	f.fake.SetWebserver(`{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[{"LogName":"imapio","Domain":"mail.example.com","PathRegexp":"^/","WebForward":{"StripPath":false,"URL":"http://127.0.0.1:8090/","ResponseHeaders":null}}]}`)
	mox, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: f.store, Activity: f.activity, Keys: f.keys, AdminHosts: mox.SetAdminHosts,
		Test: func(_ context.Context, s config.Server) string {
			if s.SMTP.Host == "down.example.org" {
				return "smtp"
			}
			return ""
		},
		Changed: func(_ context.Context, key string) bool {
			f.changed = append(f.changed, key)
			return key == f.finishesSetup
		},
		InSetup: func() bool { return f.inSetup },
		Discover: func(ctx context.Context, domain string) (config.Server, error) {
			switch domain {
			case "example.org":
				sieve := config.Endpoint{Host: "imap.example.org", Port: 4190, TLS: config.StartTLS}
				return config.Server{IMAP: config.Endpoint{Host: "imap.example.org", Port: 993, TLS: config.TLS},
					SMTP: config.Endpoint{Host: "smtp.example.org", Port: 465, TLS: config.TLS}, Sieve: &sieve}, nil
			case "example.net":
				return config.Server{IMAP: config.Endpoint{Host: "imap.example.net", Port: 993, TLS: config.TLS},
					SMTP: config.Endpoint{Host: "down.example.org", Port: 465, TLS: config.TLS}}, nil
			case "giveup.example.com":
				return config.Server{}, fmt.Errorf("discovery: %w", context.DeadlineExceeded)
			case "slow.example.com":
				<-ctx.Done()
				return config.Server{}, fmt.Errorf("discovery: %w", ctx.Err())
			}
			return config.Server{}, discovery.ErrNotFound
		},
		LookupHost: func(ctx context.Context, host string) ([]netip.Addr, error) {
			switch host {
			case "admin.example.com":
				return []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("::ffff:192.0.2.10"), netip.MustParseAddr("2001:db8::10")}, nil
			case "admin.example.org":
				return []netip.Addr{netip.MustParseAddr("198.51.100.7")}, nil
			case "slow.example.net":
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		},
		PublicAddresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10")}
		},
		checkTimeout: 200 * time.Millisecond,
	})
	return f
}

func (f *settingsFixture) do(userID, method, path, body string) (int, map[string]any) {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if userID != "" {
		req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec.Code, out
}

func (f *settingsFixture) expect(method, path, body string, status int, code string) map[string]any {
	f.t.Helper()
	got, out := f.do(adminID, method, path, body)
	if got != status || (code != "" && out["error"] != code) {
		f.t.Fatalf("%s %s = %d %v, want %d %s", method, path, got, out, status, code)
	}
	return out
}

func TestSettingsAdminGate(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	for _, pattern := range SettingsAdminRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.ReplaceAll(path, "{key}", "signIn")
		if status, out := f.do("someone-else", method, path, "{}"); status != http.StatusForbidden || out["error"] != "administrator_required" {
			t.Errorf("%s as a non-administrator = %d %v", pattern, status, out)
		}
		if status, _ := f.do("", method, path, "{}"); status != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d", pattern, status)
		}
	}
	if f.keys.rotated != 0 || len(f.rows.rows) != 0 {
		t.Error("a refused request changed something")
	}
}

func TestSettingsAdminPutAndDelete(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	all := f.expect("GET", "/api/v1/admin/settings", "", 200, "")
	if got := all["signIn"].(map[string]any); got["source"] != "file" {
		t.Errorf("signIn = %v", got)
	}
	for _, key := range settings.Keys {
		if _, ok := all[key]; !ok {
			t.Errorf("no %s", key)
		}
	}

	out := f.expect("PUT", "/api/v1/admin/settings/signIn", `{"allow":["example.org"],"block":[]}`, 200, "")
	if out["source"] != "dashboard" || out["value"].(map[string]any)["allow"].([]any)[0] != "example.org" {
		t.Errorf("PUT = %v", out)
	}
	// In force at once.
	if !f.cfg.SignInAllowed("alice@example.org") || f.cfg.SignInAllowed("alice@example.com") {
		t.Error("the change isn't in force")
	}
	out = f.expect("PUT", "/api/v1/admin/settings/signIn", `{"allow":["a@b@c"],"block":[]}`, 400, "invalid_request")
	if out["field"] != "allow[0]" {
		t.Errorf("field = %v", out["field"])
	}
	f.expect("PUT", "/api/v1/admin/settings/push", `{}`, 404, "not_found")
	f.expect("PUT", "/api/v1/admin/settings/webmail", `not json`, 400, "invalid_request")

	out = f.expect("DELETE", "/api/v1/admin/settings/signIn", "", 200, "")
	if out["source"] != "file" || !f.cfg.SignInAllowed("alice@example.com") {
		t.Errorf("DELETE = %v", out)
	}
	out = f.expect("DELETE", "/api/v1/admin/settings/addAccount", "", 200, "")
	if out["source"] != "default" {
		t.Errorf("DELETE of an unset one = %v", out)
	}
	f.activity.expect(t, adminID+" settings.signIn ", adminID+" settings.signIn ", adminID+" settings.addAccount ")
	if !slices.Equal(f.changed, []string{"signIn"}) {
		t.Errorf("changed = %v", f.changed)
	}
}

// During setup the sign-in list must name someone; after it, empty means
// anyone.
func TestSettingsAdminSetupAllowList(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	f.inSetup = true
	for _, body := range []string{`{"allow":[],"block":[]}`, `{"block":["bob@example.org"]}`} {
		if out := f.expect("PUT", "/api/v1/admin/settings/signIn", body, 400, "invalid_request"); out["field"] != "allow" {
			t.Errorf("%s: field = %v", body, out["field"])
		}
	}
	if len(f.changed) != 0 {
		t.Errorf("setup moved on: %v", f.changed)
	}
	// Only sign-in's list; adding accounts may still be open to anyone.
	f.expect("PUT", "/api/v1/admin/settings/addAccount", `{"allow":[],"block":[]}`, 200, "")
	f.expect("PUT", "/api/v1/admin/settings/signIn", `{"allow":["example.org"],"block":[]}`, 200, "")
	f.inSetup = false
	f.expect("PUT", "/api/v1/admin/settings/signIn", `{"allow":[],"block":[]}`, 200, "")
}

// The system mailbox's password goes in, and never comes back out: not in
// the answer, the log or the activity log.
func TestSettingsAdminSecretNeverShown(t *testing.T) {
	logs := captureLog(t)
	f := newSettingsFixture(t)
	const secret = "System-mail-secret-9"
	body := `{"address":"Mail <no-reply@example.com>","smtp":{"host":"smtp.example.com","port":465,"tls":"tls"},"username":"no-reply@example.com","password":"` + secret + `"}`
	req := httptest.NewRequest("PUT", "/api/v1/admin/settings/systemMail", strings.NewReader(body))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), secret) || !strings.Contains(rec.Body.String(), `"passwordSet":true`) {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	req = httptest.NewRequest("GET", "/api/v1/admin/settings", nil)
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), secret) {
		t.Errorf("GET shows the password: %s", rec.Body)
	}
	// A refused one is never echoed either.
	f.expect("PUT", "/api/v1/admin/settings/systemMail", `{"address":"x","smtp":{"host":"s","port":465,"tls":"tls"},"username":"","password":"`+secret+`"}`, 400, "invalid_request")
	if strings.Contains(logs.String(), secret) {
		t.Errorf("the log holds the password:\n%s", logs.String())
	}
	if strings.Contains(strings.Join(f.activity.lines(), "\n"), secret) {
		t.Error("the activity log holds the password")
	}
	row := f.rows.rows["systemMail"]
	if strings.Contains(string(row.Value), secret) || bytes.Contains(row.Sealed, []byte(secret)) {
		t.Error("the row holds the password in the clear")
	}
	if !strings.Contains(logs.String(), "event=admin.settings.systemMail") {
		t.Error("the change isn't in the log")
	}
}

// The admin hosts are setup's last step: keeping them finishes it, in the
// activity log as such.
func TestSettingsAdminHostsFinishSetup(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	f.inSetup, f.finishesSetup = true, config.KeyAdminHosts
	f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.com"]}`, 200, "")
	f.activity.expect(t, adminID+" settings.adminHosts ", adminID+" setup.finish ")
}

// On the bundled server the admin hosts reach mox's web server before they
// are kept; when mox doesn't answer, nothing is kept.
func TestSettingsAdminHosts(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["Admin.example.com","manage.example.org"]}`, 200, "")
	if !f.cfg.IsAdminHost("manage.example.org") {
		t.Error("the hosts aren't in force")
	}
	if !strings.Contains(string(f.fake.Webserver()), `"imapio-admin-manage.example.org"`) {
		t.Errorf("mox's web server = %s", f.fake.Webserver())
	}
	// An address is an admin host too, but mox gets no handler for it.
	if out := f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.com","[2001:DB8::5]","192.0.2.10"]}`, 200, ""); !reflect.DeepEqual(out["value"], map[string]any{"hosts": []any{"admin.example.com", "2001:db8::5", "192.0.2.10"}}) {
		t.Errorf("PUT = %v", out)
	}
	if !f.cfg.IsAdminHost("[2001:db8::5]:443") || !f.cfg.IsAdminHost("192.0.2.10") {
		t.Error("the addresses aren't in force")
	}
	if strings.Contains(string(f.fake.Webserver()), "192.0.2.10") || strings.Contains(string(f.fake.Webserver()), "2001:db8::5") {
		t.Errorf("mox's web server has an address: %s", f.fake.Webserver())
	}
	if out := f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["192.0.2.10:8080"]}`, 400, "invalid_request"); out["field"] != "hosts[0]" {
		t.Errorf("refusal = %v", out)
	}
	f.fake.SetDown(true)
	f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.net"]}`, 503, "mail_server_unavailable")
	if f.cfg.IsAdminHost("admin.example.net") || !f.cfg.IsAdminHost("admin.example.com") {
		t.Error("the refused hosts were kept")
	}
	f.fake.SetDown(false)
	f.expect("DELETE", "/api/v1/admin/settings/adminHosts", "", 200, "")

	// A host that is already another site on mox, or redirected whole, is
	// refused, pointing at the entry as sent; nothing is kept.
	f.fake.SetWebserver(`{"WebDNSDomainRedirects":[[{"ASCII":"old.example.com","Unicode":""},{"ASCII":"mail.example.com","Unicode":""}]],"WebDomainRedirects":null,"WebHandlers":[
		{"LogName":"site-blog.example.org","Domain":"blog.example.org","PathRegexp":"^/","WebStatic":{"Root":"/sites/blog"},"DNSDomain":{"ASCII":"blog.example.org","Unicode":""}},
		{"LogName":"imapio","Domain":"mail.example.com","PathRegexp":"^/","WebForward":{"StripPath":false,"URL":"http://127.0.0.1:8090/","ResponseHeaders":null}}]}`)
	for body, field := range map[string]string{
		`{"hosts":["admin.example.net","Blog.example.org."]}`: "hosts[1]",
		`{"hosts":["old.example.com"]}`:                       "hosts[0]",
	} {
		if out := f.expect("PUT", "/api/v1/admin/settings/adminHosts", body, 409, "host_in_use"); out["field"] != field {
			t.Errorf("PUT %s = %v, want field %s", body, out, field)
		}
	}
	if f.cfg.IsAdminHost("admin.example.net") || f.cfg.IsAdminHost("blog.example.org") || strings.Contains(string(f.fake.Webserver()), "imapio-admin-") {
		t.Errorf("a refused list was kept: %s", f.fake.Webserver())
	}

	// A web server with no site for the webmail has nothing to copy: refused
	// with its own code, naming the hosts.
	f.fake.SetWebserver(`{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[]}`)
	if out := f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.net"]}`, 409, "webmail_site_missing"); out["field"] != "hosts" || out["message"] != "The mail server has no site for the webmail yet, so the admin app can't be added beside it." {
		t.Errorf("refusal = %v", out)
	}
	if strings.Contains(string(f.fake.Webserver()), "imapio-admin-") {
		t.Errorf("mox keeps the hosts: %s", f.fake.Webserver())
	}
}

// However the mail server fails to take the admin hosts, the answer has a
// code and a message of Eigenpost's, never the server's or Go's own words, and
// nothing is kept.
func TestSettingsAdminHostsFailures(t *testing.T) {
	t.Parallel()
	const detail = "comparing old/current config: config has changed"
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{mailadmin.ErrNoWebmailSite, 409, "webmail_site_missing"},
		{&mailadmin.ErrHostInUse{Host: "admin.example.net"}, 409, "host_in_use"},
		{&mailadmin.ErrRejected{Reason: detail}, 409, "web_server_refused"},
		{fmt.Errorf("%w: %s", mailadmin.ErrNotFound, detail), 409, "web_server_refused"},
		{fmt.Errorf("%w: %s", mailadmin.ErrAddressTaken, detail), 409, "web_server_refused"},
		{&mailadmin.ErrUnavailable{Err: errors.New(detail)}, 503, "mail_server_unavailable"},
		{fmt.Errorf("%w: %s", mailadmin.ErrForbidden, detail), 503, "mail_server_unavailable"},
		{errors.New(detail), 500, "internal_error"},
	} {
		f := newSettingsFixture(t)
		f.handler = NewSettingsAdminHandlers(SettingsAdmin{
			Auth: &mailAdminAuth{}, Settings: f.store, Activity: f.activity, Keys: f.keys,
			AdminHosts: func(context.Context, []string) error { return tc.err },
		})
		out := f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.net"]}`, tc.status, tc.code)
		if msg, _ := out["message"].(string); msg == "" || strings.Contains(msg, "config") || strings.Contains(msg, "mailadmin") {
			t.Errorf("%v: message = %q", tc.err, msg)
		}
		if f.cfg.IsAdminHost("admin.example.net") {
			t.Errorf("%v: the hosts were kept", tc.err)
		}
	}
}

func TestSettingsAdminTestServer(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	server := func(smtp string) string {
		return `{"imap":{"host":"imap.example.org","port":993,"tls":"tls"},"smtp":{"host":"` + smtp + `","port":465,"tls":"tls"},"sieve":null}`
	}
	if out := f.expect("POST", "/api/v1/admin/settings/mailServers/test", server("smtp.example.org"), 200, ""); out["ok"] != true || out["which"] != nil {
		t.Errorf("a good server = %v", out)
	}
	if out := f.expect("POST", "/api/v1/admin/settings/mailServers/test", server("down.example.org"), 200, ""); out["ok"] != false || out["which"] != "smtp" {
		t.Errorf("a server down = %v", out)
	}
	if out := f.expect("POST", "/api/v1/admin/settings/mailServers/test", server(""), 400, "invalid_request"); out["field"] != "smtp.host" {
		t.Errorf("a bad server = %v", out)
	}
}

func TestSettingsAdminKeys(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	out := f.expect("GET", "/api/v1/admin/keys", "", 200, "")
	keys := out["keys"].([]any)
	if len(keys) != 2 || out["resealing"] != false {
		t.Fatalf("keys = %v", out)
	}
	if k := keys[1].(map[string]any); k["id"] != "2002" || k["active"] != true || k["createdAt"] != "2026-06-01T00:00:00Z" {
		t.Errorf("key = %v", k)
	}
	if status, _ := f.do(adminID, "POST", "/api/v1/admin/keys/rotate", ""); status != http.StatusAccepted {
		t.Fatalf("rotate = %d", status)
	}
	out = f.expect("GET", "/api/v1/admin/keys", "", 200, "")
	if len(out["keys"].([]any)) != 3 || out["resealing"] != true {
		t.Errorf("after rotating = %v", out)
	}
	f.activity.expect(t, adminID+" keys.rotate 3003")
}

// Each name answers what it resolves to, and whether that is this server;
// one that doesn't answer in time costs the check no more than its limit.
func TestSettingsAdminCheckHosts(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	req := httptest.NewRequest("POST", "/api/v1/admin/settings/adminHosts/check",
		strings.NewReader(`{"hosts":["Admin.example.com","admin.example.org","nowhere.example.net","slow.example.net","192.0.2.10","[2001:db8::5]"]}`))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	start := time.Now()
	f.handler.ServeHTTP(rec, req)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the check took %v", took)
	}
	if rec.Code != 200 {
		t.Fatalf("check = %d %s", rec.Code, rec.Body)
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"host": "admin.example.com", "ok": true, "addresses": []any{"192.0.2.10", "2001:db8::10"}},
		{"host": "admin.example.org", "ok": false, "addresses": []any{"198.51.100.7"}},
		{"host": "nowhere.example.net", "ok": false, "addresses": []any{}},
		{"host": "slow.example.net", "ok": false, "addresses": []any{}},
		{"host": "192.0.2.10", "ok": true, "addresses": []any{"192.0.2.10"}},
		{"host": "2001:db8::5", "ok": false, "addresses": []any{"2001:db8::5"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("check = %v\nwant    %v", got, want)
	}

	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf(`"h%d.example.com"`, i)
	}
	if out := f.expect("POST", "/api/v1/admin/settings/adminHosts/check", `{"hosts":[`+strings.Join(many, ",")+`]}`, 400, "invalid_request"); out["field"] != "hosts" {
		t.Errorf("21 names = %v", out)
	}
	if out := f.expect("POST", "/api/v1/admin/settings/adminHosts/check", `{"hosts":["admin.example.com","a b"]}`, 400, "invalid_request"); out["field"] != "hosts[1]" {
		t.Errorf("a bad name = %v", out)
	}
	if len(f.activity.lines()) != 0 {
		t.Error("a check was written to the activity log")
	}
}

// A domain's servers are found as setup finds them, and tested.
func TestSettingsAdminFindServer(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	out := f.expect("POST", "/api/v1/admin/settings/mailServers/find", `{"domain":"Example.ORG"}`, 200, "")
	want := map[string]any{
		"imap":  map[string]any{"host": "imap.example.org", "port": float64(993), "tls": "tls"},
		"smtp":  map[string]any{"host": "smtp.example.org", "port": float64(465), "tls": "tls"},
		"sieve": map[string]any{"host": "imap.example.org", "port": float64(4190), "tls": "starttls"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("found = %v", out)
	}
	if out := f.expect("POST", "/api/v1/admin/settings/mailServers/find", `{"domain":"example.net"}`, 422, "mail_server_unreachable"); out["which"] != "smtp" {
		t.Errorf("found but down = %v", out)
	}
	f.expect("POST", "/api/v1/admin/settings/mailServers/find", `{"domain":"nothing.example.com"}`, 404, "not_found")
	// Discovery running out of its own time found nothing either.
	f.expect("POST", "/api/v1/admin/settings/mailServers/find", `{"domain":"giveup.example.com"}`, 404, "not_found")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest("POST", "/api/v1/admin/settings/mailServers/find", strings.NewReader(`{"domain":"slow.example.com"}`))
	req = req.WithContext(withUserContext(ctx, auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK || rec.Code == http.StatusNotFound {
		t.Errorf("a request that ended = %d", rec.Code)
	}
	for _, body := range []string{`{"domain":""}`, `{"domain":"*.example.com"}`, `{"domain":"alice@example.com"}`} {
		if out := f.expect("POST", "/api/v1/admin/settings/mailServers/find", body, 400, "invalid_request"); out["field"] != "domain" {
			t.Errorf("%s = %v", body, out)
		}
	}
}
