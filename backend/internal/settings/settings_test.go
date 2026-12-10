package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// memRows keeps rows in memory.
type memRows struct {
	mu   sync.Mutex
	rows map[string]Row
}

func newMemRows() *memRows { return &memRows{rows: map[string]Row{}} }

func (m *memRows) ListSettings(context.Context) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memRows) PutSetting(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.Key] = row
	return nil
}

func (m *memRows) DeleteSetting(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[key]
	delete(m.rows, key)
	return ok, nil
}

// xorSealer seals by XOR with the associated data, so a value opens only
// where it was sealed, and never holds the plain text.
type xorSealer struct{}

func (xorSealer) Seal(plain, ad []byte) ([]byte, error) {
	out := make([]byte, len(plain)+1)
	out[0] = 's'
	for i, b := range plain {
		out[i+1] = b ^ ad[i%len(ad)] ^ 0x5a
	}
	return out, nil
}

func (xorSealer) Open(sealed, ad []byte) ([]byte, error) {
	if len(sealed) == 0 || sealed[0] != 's' {
		return nil, errors.New("not sealed")
	}
	out := make([]byte, len(sealed)-1)
	for i, b := range sealed[1:] {
		out[i] = b ^ ad[i%len(ad)] ^ 0x5a
	}
	return out, nil
}

const file = `
signin:
  allow: ["example.com"]
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
webmail: "https://mail.example.com"
`

type fixture struct {
	t     *testing.T
	cfg   *config.Config
	rows  *memRows
	store *Store
	env   map[string]string
}

func newFixture(t *testing.T, yaml string) *fixture {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, cfg: cfg, rows: newMemRows(), env: map[string]string{}}
	f.store = NewStore(cfg, xorSealer{})
	f.store.env = func(k string) string { return f.env[k] }
	if err := f.store.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) put(key, body string) Entry {
	f.t.Helper()
	e, err := f.store.Put(context.Background(), key, []byte(body), "user-1")
	if err != nil {
		f.t.Fatalf("put %s: %v", key, err)
	}
	if e.Source != SourceDashboard {
		f.t.Fatalf("put %s: source %s", key, e.Source)
	}
	return e
}

// asJSON is v as the API writes it, decoded again.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every setting answers its value and where it comes from: the file's, or
// the default when the file says nothing.
func TestSettingsFromFileAndDefault(t *testing.T) {
	f := newFixture(t, file)
	want := map[string]string{
		"signIn":           `{"value":{"allow":["example.com"],"block":[]},"source":"file","fileSet":true}`,
		"addAccount":       `{"value":{"allow":[],"block":[]},"source":"default","fileSet":false}`,
		"assistants":       `{"value":{"enabled":true},"source":"default","fileSet":false}`,
		"mailServers":      `{"value":{"default":null,"domains":[{"domain":"example.com","server":{"imap":{"host":"mail.example.com","port":993,"tls":"tls"},"smtp":{"host":"mail.example.com","port":465,"tls":"tls"},"sieve":null}}]},"source":"file","fileSet":true}`,
		"webmail":          `{"value":{"url":"https://mail.example.com"},"source":"file","fileSet":true}`,
		"systemMail":       `{"value":{"address":"","name":"","mailbox":"","smtp":{"host":"","port":0,"tls":"tls"},"username":"","passwordSet":false,"invitations":{"address":"","mailbox":"","username":"","passwordSet":false}},"source":"default","fileSet":false}`,
		"adminHosts":       `{"value":{"hosts":[]},"source":"default","fileSet":false}`,
		"externalAccounts": `{"value":{"services":{` + allDefaultServices + `}},"source":"default","fileSet":false}`,
		// Read from the file's sign-in list: outside services sign in only
		// where the list let everyone in.
		"access": `{"value":{"rules":[` +
			`{"match":"service:google","signIn":false,"addAccount":true},` +
			`{"match":"service:microsoft","signIn":false,"addAccount":true},` +
			`{"match":"service:yahoo","signIn":false,"addAccount":true},` +
			`{"match":"service:icloud","signIn":false,"addAccount":true},` +
			`{"match":"service:fastmail","signIn":false,"addAccount":true},` +
			`{"match":"service:zoho","signIn":false,"addAccount":true},` +
			`{"match":"service:aol","signIn":false,"addAccount":true},` +
			`{"match":"service:gmx","signIn":false,"addAccount":true},` +
			`{"match":"example.com","signIn":true,"addAccount":true},` +
			`{"match":"*","signIn":false,"addAccount":true}],"domains":[],"blocklist":[]},"source":"file","fileSet":true}`,
	}
	all := f.store.All()
	if len(all) != len(want) {
		t.Fatalf("%d settings, want %d", len(all), len(want))
	}
	for key, w := range want {
		if got := asJSON(t, all[key]); !reflect.DeepEqual(got, mustJSON(t, w)) {
			t.Errorf("%s = %v\nwant %v", key, got, w)
		}
	}
}

// Each key, set in the admin app, serves at once through the configuration,
// and going back serves the file's again.
func TestSettingsPutEachKey(t *testing.T) {
	f := newFixture(t, file)
	c := f.cfg

	f.put("signIn", `{"allow":["Example.ORG"],"block":["bob@example.org"]}`)
	if !c.SignInAllowed("alice@example.org") || c.SignInAllowed("bob@example.org") || c.SignInAllowed("alice@example.com") {
		t.Error("signIn doesn't apply")
	}
	f.put("addAccount", `{"allow":[],"block":["biz.example"]}`)
	if c.AddAccountAllowed("dave@biz.example") || !c.AddAccountAllowed("dave@example.net") {
		t.Error("addAccount doesn't apply")
	}
	f.put("assistants", `{"enabled":false}`)
	if c.AssistantsAllowed("alice@example.org") {
		t.Error("assistants stay on")
	}
	f.put("assistants", `{"enabled":true}`)
	if !c.AssistantsAllowed("alice@example.org") {
		t.Error("assistants stay off")
	}
	e := f.put("mailServers", `{"default":{"imap":{"host":"IMAP.example.net","port":993,"tls":"tls"},"smtp":{"host":"smtp.example.net","port":587,"tls":"starttls"},"sieve":null},
		"domains":[{"domain":"example.org","server":{"imap":{"host":"imap.example.org","port":993,"tls":"tls"},"smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"sieve":{"host":"imap.example.org","port":4190,"tls":"starttls"}}}]}`)
	if v := e.Value.(MailServers); v.Default.IMAP.Host != "imap.example.net" {
		t.Errorf("the host isn't lower-cased: %+v", v.Default)
	}
	if s, ok := c.ServerFor("example.org"); !ok || s.IMAP.Host != "imap.example.org" || s.Sieve == nil {
		t.Errorf("example.org = %+v", s)
	}
	if s, ok := c.ServerFor("example.net"); !ok || s.IMAP.Host != "imap.example.net" || !s.IsDefault {
		t.Errorf("the default = %+v", s)
	}
	f.put("webmail", `{"url":"https://webmail.example.org/"}`)
	if c.Webmail() != "https://webmail.example.org" {
		t.Errorf("webmail = %q", c.Webmail())
	}
	f.put("systemMail", `{"address":"Mail <no-reply@example.org>","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"system-secret-1"}`)
	if m, ok := c.SystemMailbox(); !ok || m.Username != "no-reply@example.org" || m.Server.Host != "smtp.example.org" {
		t.Errorf("system mail = %+v", m)
	}
	f.put("adminHosts", `{"hosts":["Admin.example.org"]}`)
	if !c.IsAdminHost("admin.example.org") {
		t.Error("adminHosts doesn't apply")
	}

	// Back to the file's.
	for _, key := range Keys {
		e, err := f.store.Delete(context.Background(), key)
		if err != nil {
			t.Fatalf("delete %s: %v", key, err)
		}
		if e.Source == SourceDashboard {
			t.Errorf("%s: still the admin app's", key)
		}
	}
	if !c.SignInAllowed("alice@example.com") || c.SignInAllowed("alice@example.org") || c.Webmail() != "https://mail.example.com" || c.IsAdminHost("admin.example.org") {
		t.Error("the file's values don't serve again")
	}
	if _, ok := c.SystemMailbox(); ok {
		t.Error("system mail stayed")
	}
}

// A value that doesn't pass is refused with the field at fault, and nothing
// changes.
func TestSettingsRefused(t *testing.T) {
	f := newFixture(t, `{}`)
	for _, c := range []struct{ key, body, field string }{
		{"signIn", `{"allow":["a@b@c"],"block":[]}`, "allow[0]"},
		{"signIn", `{"allow":[],"block":[],"extra":1}`, ""},
		{"assistants", `{}`, "enabled"},
		// The lists of earlier releases are gone, not quietly dropped.
		{"assistants", `{"enabled":true,"allow":["example.org"]}`, ""},
		{"mailServers", `{"default":{"imap":{"host":"","port":993,"tls":"tls"},"smtp":{"host":"s","port":465,"tls":"tls"}},"domains":[]}`, "default.imap.host"},
		{"mailServers", `{"default":null,"domains":[{"domain":"alice@example.org","server":{"imap":{"host":"i","port":993,"tls":"tls"},"smtp":{"host":"s","port":465,"tls":"tls"}}}]}`, "domains[0].domain"},
		{"mailServers", `{"default":null,"domains":[{"domain":"example.org","server":{"imap":{"host":"i","port":993,"tls":"tls"},"smtp":{"host":"s","port":0,"tls":"tls"}}}]}`, "domains[0].server.smtp.port"},
		{"webmail", `{"url":"http://mail.example.com"}`, "url"},
		{"systemMail", `{"address":"not an address","smtp":{"host":"s","port":465,"tls":"tls"},"username":""}`, "address"},
		{"systemMail", `{"address":"no-reply@example.org","smtp":{"host":"s","port":465,"tls":"tls"},"username":""}`, ""},
		{"adminHosts", `{"hosts":["admin.example.org/x"]}`, "hosts[0]"},
		{"externalAccounts", `{"services":{"foo":{"signIn":false}}}`, "services.foo"},
		{"externalAccounts", `{"services":{"google":{"signIn":false,"extra":1}}}`, "services.google"},
		{"externalAccounts", `{"services":{"google":{"signIn":"no"}}}`, "services.google.signIn"},
		{"externalAccounts", `{"services":{"google":{"signIn":0}}}`, "services.google.signIn"},
		{"externalAccounts", `{"services":{"yahoo":{"addAccount":"false"}}}`, "services.yahoo.addAccount"},
		{"externalAccounts", `{"services":{"yahoo":{"enabled":1}}}`, "services.yahoo.enabled"},
		{"externalAccounts", `{"services":{"yahoo":{"enabled":true,"signIn":true}}}`, "services.yahoo.signIn"},
		{"externalAccounts", `{"services":{"google":{"signIn":{"mode":"most","domains":[]}}}}`, "services.google.signIn.mode"},
		{"externalAccounts", `{"services":{"google":{"signIn":{"mode":"all","where":1}}}}`, "services.google.signIn"},
	} {
		_, err := f.store.Put(context.Background(), c.key, []byte(c.body), "user-1")
		var se *config.SettingError
		if !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%s %s: %v, want field %q", c.key, c.body, err, c.field)
		}
	}
	if len(f.rows.rows) != 0 {
		t.Errorf("refused values were kept: %v", f.rows.rows)
	}
	if _, err := f.store.Put(context.Background(), "push", []byte(`{}`), "user-1"); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("an unknown key: %v", err)
	}
}

// The system mailbox's password is kept sealed, never shown back, kept when
// left out, and the environment's serves when the admin app has none.
func TestSettingsSystemMailPassword(t *testing.T) {
	f := newFixture(t, file)
	const secret = "system-secret-2"
	e := f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"`+secret+`"}`)
	if !e.Value.(SystemMail).PasswordSet {
		t.Error("passwordSet is false")
	}
	row := f.rows.rows["systemMail"]
	if bytes.Contains(row.Sealed, []byte(secret)) || strings.Contains(string(row.Value), secret) || strings.Contains(string(row.Value), "password\"") {
		t.Errorf("the row holds the password: %s / %q", row.Value, row.Sealed)
	}
	if got := asJSON(t, f.store.All()); strings.Contains(mustString(t, got), secret) {
		t.Error("the settings show the password")
	}
	if got, err := f.store.SystemMailPassword(); err != nil || got != secret {
		t.Errorf("password = %q, %v", got, err)
	}
	// Sent back as read, with no password: the stored one stays.
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":587,"tls":"starttls"},"username":"no-reply@example.org","passwordSet":true}`)
	if got, err := f.store.SystemMailPassword(); err != nil || got != secret {
		t.Errorf("password after an edit = %q, %v", got, err)
	}
	// An empty one clears it; the environment's then serves.
	f.env[SystemMailSecretEnv] = "env-secret"
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":587,"tls":"starttls"},"username":"no-reply@example.org","password":""}`)
	if got, err := f.store.SystemMailPassword(); err != nil || got != "env-secret" {
		t.Errorf("password = %q, %v", got, err)
	}
	if f.store.SystemMailToken() {
		t.Error("the admin app's sender sends a token")
	}
}

// A sender without a username signs in as no one: an empty password removes
// the stored one, and the environment's isn't counted as set.
func TestSettingsSystemMailWithoutSignIn(t *testing.T) {
	f := newFixture(t, file)
	f.env[SystemMailSecretEnv] = "env-secret"
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"no-reply@example.org","password":"system-secret-3"}`)
	e := f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"","password":""}`)
	if v := e.Value.(SystemMail); v.PasswordSet || v.Username != "" {
		t.Errorf("value = %+v", v)
	}
	if f.rows.rows["systemMail"].Sealed != nil {
		t.Error("the stored password stays")
	}
	if m, ok := f.cfg.SystemMailbox(); !ok || m.Username != "" {
		t.Errorf("sender in force = %+v, %v", m, ok)
	}
	// Left out, a stored password stays, even unused.
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"","password":"system-secret-4"}`)
	e = f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":""}`)
	if !e.Value.(SystemMail).PasswordSet || f.rows.rows["systemMail"].Sealed == nil {
		t.Error("an omitted password removed the stored one")
	}
}

func mustString(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A store opened again (a restart) serves what was kept; a stored value that
// no longer passes is skipped for the file's.
func TestSettingsReopen(t *testing.T) {
	f := newFixture(t, file)
	f.put("signIn", `{"allow":["example.org"],"block":[]}`)
	f.rows.rows["webmail"] = Row{Key: "webmail", Value: json.RawMessage(`{"url":"ftp://nowhere"}`)}

	cfg, err := config.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	again := NewStore(cfg, xorSealer{})
	if err := again.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	if !cfg.SignInAllowed("alice@example.org") {
		t.Error("the kept signIn doesn't serve")
	}
	if e, err := again.Get("webmail"); err != nil || e.Source != SourceFile || cfg.Webmail() != "https://mail.example.com" {
		t.Errorf("webmail = %+v, %v", e, err)
	}
}

// Without a database, the file's settings serve and nothing can be kept.
func TestSettingsWithoutDatabase(t *testing.T) {
	cfg, err := config.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(cfg, xorSealer{})
	if _, err := s.Put(context.Background(), "signIn", []byte(`{"allow":[],"block":[]}`), "user-1"); !errors.Is(err, ErrNoDatabase) {
		t.Errorf("put = %v", err)
	}
	if e, err := s.Get("signIn"); err != nil || e.Source != SourceFile {
		t.Errorf("signIn = %+v, %v", e, err)
	}
}

// The webmail address can't go while system mail needs it for its links.
func TestSettingsWebmailNeededBySystemMail(t *testing.T) {
	f := newFixture(t, `{}`)
	f.put("webmail", `{"url":"https://mail.example.org"}`)
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":""}`)
	var se *config.SettingError
	if _, err := f.store.Delete(context.Background(), "webmail"); !errors.As(err, &se) {
		t.Fatalf("delete webmail = %v", err)
	}
	if f.cfg.Webmail() != "https://mail.example.org" {
		t.Error("webmail went")
	}
}

// allDefaultServices is every outside service with the defaults, in the
// table's order.
var allDefaultServices = func() string {
	var parts []string
	for _, name := range config.ExternalServices {
		parts = append(parts, `"`+name+`":{"signIn":true,"addAccount":true}`)
	}
	return strings.Join(parts, ",")
}()

// externalJSON is the externalAccounts entry as the API writes it.
func externalJSON(t *testing.T, s *Store) string {
	t.Helper()
	e, err := s.Get("externalAccounts")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// externalAccounts answers every service in the table's order, filled with
// the defaults; a PUT stores the services it is sent and leaves the others
// as they were; the rules serve at once; DELETE goes back to the file's.
func TestSettingsExternalAccounts(t *testing.T) {
	f := newFixture(t, file+`
externalAccounts:
  services:
    yahoo: {signIn: false}
    gmx: {addAccount: false}
`)
	fileServices := strings.NewReplacer(
		`"yahoo":{"signIn":true,`, `"yahoo":{"signIn":false,`,
		`"gmx":{"signIn":true,"addAccount":true}`, `"gmx":{"signIn":true,"addAccount":false}`,
	).Replace(allDefaultServices)
	if got, want := externalJSON(t, f.store), `{"value":{"services":{`+fileServices+`}},"source":"file","fileSet":true}`; got != want {
		t.Errorf("from the file:\n%s\nwant\n%s", got, want)
	}

	// A subset: Google may not sign in, Microsoft not be added. A field left
	// out is true.
	f.put("externalAccounts", `{"services":{"google":{"signIn":false,"addAccount":true},"microsoft":{"addAccount":false}}}`)
	if s := f.cfg.ExternalService("google"); s != (config.ExternalService{SignIn: false, AddAccount: true}) {
		t.Errorf("google = %+v", s)
	}
	if s := f.cfg.ExternalService("microsoft"); s != (config.ExternalService{SignIn: true, AddAccount: false}) {
		t.Errorf("microsoft = %+v", s)
	}
	// The file's still serve for the services the admin app left alone.
	if f.cfg.ExternalService("yahoo").SignIn {
		t.Error("the file's yahoo rule went")
	}

	// A second PUT names only Yahoo: Google and Microsoft stay as they were.
	f.put("externalAccounts", `{"services":{"yahoo":{"signIn":true,"addAccount":false}}}`)
	if f.cfg.ExternalService("google").SignIn || f.cfg.ExternalService("microsoft").AddAccount {
		t.Error("a PUT of yahoo changed the others")
	}
	want := strings.NewReplacer(
		`"google":{"signIn":true,"addAccount":true}`, `"google":{"signIn":false,"addAccount":true}`,
		`"microsoft":{"signIn":true,"addAccount":true}`, `"microsoft":{"signIn":true,"addAccount":false}`,
		`"yahoo":{"signIn":false,"addAccount":true}`, `"yahoo":{"signIn":true,"addAccount":false}`,
	).Replace(fileServices)
	if got := externalJSON(t, f.store); got != `{"value":{"services":{`+want+`}},"source":"dashboard","fileSet":true}` {
		t.Errorf("after two PUTs:\n%s\nwant services\n%s", got, want)
	}
	// Only what the admin app set is kept.
	var kept map[string]map[string]any
	if err := json.Unmarshal(f.rows.rows["externalAccounts"].Value, &kept); err != nil || len(kept["services"]) != 3 {
		t.Errorf("kept %s (%v)", f.rows.rows["externalAccounts"].Value, err)
	}

	// A restart serves what was kept.
	cfg, err := config.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	again := NewStore(cfg, xorSealer{})
	if err := again.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	if cfg.ExternalService("microsoft").AddAccount || cfg.ExternalService("google").SignIn {
		t.Error("the kept rules don't serve after a restart")
	}

	if _, err := f.store.Delete(context.Background(), "externalAccounts"); err != nil {
		t.Fatal(err)
	}
	if got := externalJSON(t, f.store); got != `{"value":{"services":{`+fileServices+`}},"source":"file","fileSet":true}` {
		t.Errorf("after DELETE: %s", got)
	}
}

// A value kept in the earlier shape, {enabled, signIn: {mode, domains},
// addAccount}, serves as signIn: enabled && mode != none, addAccount:
// enabled && addAccount, and the next PUT writes it back in the new shape.
func TestSettingsExternalAccountsOldShapeStored(t *testing.T) {
	f := newFixture(t, file)
	f.rows.rows["externalAccounts"] = Row{Key: "externalAccounts", UpdatedBy: "user-1", Value: []byte(`{"services":{` +
		`"google":{"enabled":true,"signIn":{"mode":"some","domains":["example.org"]},"addAccount":false},` +
		`"microsoft":{"enabled":true,"signIn":{"mode":"none","domains":[]},"addAccount":true},` +
		`"yahoo":{"enabled":false,"signIn":{"mode":"all","domains":[]},"addAccount":true}}}`)}
	if err := f.store.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]config.ExternalService{
		"google":    {SignIn: true, AddAccount: false},
		"microsoft": {SignIn: false, AddAccount: true},
		"yahoo":     {SignIn: false, AddAccount: false},
		"gmx":       config.DefaultExternalService(),
	} {
		if got := f.cfg.ExternalService(name); got != want {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	want := strings.NewReplacer(
		`"google":{"signIn":true,"addAccount":true}`, `"google":{"signIn":true,"addAccount":false}`,
		`"microsoft":{"signIn":true,"addAccount":true}`, `"microsoft":{"signIn":false,"addAccount":true}`,
		`"yahoo":{"signIn":true,"addAccount":true}`, `"yahoo":{"signIn":false,"addAccount":false}`,
	).Replace(allDefaultServices)
	if got := externalJSON(t, f.store); got != `{"value":{"services":{`+want+`}},"source":"dashboard","fileSet":false}` {
		t.Errorf("read from the old shape:\n%s\nwant services\n%s", got, want)
	}

	f.put("externalAccounts", `{"services":{"gmx":{"signIn":false}}}`)
	if got, want := string(f.rows.rows["externalAccounts"].Value), `{"services":{`+
		`"google":{"signIn":true,"addAccount":false},"microsoft":{"signIn":false,"addAccount":true},`+
		`"yahoo":{"signIn":false,"addAccount":false},"gmx":{"signIn":false,"addAccount":true}}}`; got != want {
		t.Errorf("kept after a PUT:\n%s\nwant\n%s", got, want)
	}
}
