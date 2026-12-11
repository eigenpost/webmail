package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// TLSMode is how a mail connection is secured: "tls", "starttls" or "none".
type TLSMode string

// The accepted tls values.
const (
	TLS      TLSMode = "tls"
	StartTLS TLSMode = "starttls"
	NoTLS    TLSMode = "none"
)

// UsernameForm is what Eigenpost logs in to the mail server with: the full
// address ("email") or its local part ("localpart").
type UsernameForm string

// The accepted username values.
const (
	UsernameEmail     UsernameForm = "email"
	UsernameLocalPart UsernameForm = "localpart"
)

// Endpoint is one mail server: host, port and security.
type Endpoint struct {
	Host string
	Port int
	TLS  TLSMode
}

// Server is the incoming and outgoing server for a domain.
type Server struct {
	IMAP Endpoint
	SMTP Endpoint
	// Sieve is the ManageSieve server, nil when the configuration names
	// none: the account's Sieve server is then discovered.
	// It logs in with the IMAP username and password.
	Sieve    *Endpoint
	Username UsernameForm
	// ProxyProtocol tells these hosts each connection's client address.
	ProxyProtocol bool
	// IsDefault is true when the server came from `default`, not from a
	// `servers` entry. Only a `servers` entry overrides an account's stored
	// settings at sign-in.
	IsDefault bool
	// Webmail is this domain's own webmail address, "" for none: its links
	// use it, and its people sign in only there (SignInOwn), administrators aside.
	Webmail   string
	SignInOwn bool
	// Manage is the adapter for this server's account features, nil for none.
	Manage *Manage
	// Brand is this domain's look, nil for the default.
	Brand *Brand
	// Contacts is the mail server's address book, nil when Eigenpost keeps contacts itself.
	Contacts *Contacts
	// Calendars is the mail server's CalDAV server, nil when the configuration names none:
	// the account's calendar server is then looked for.
	Calendars *Calendars
	// AuthservID is the name the server signs its sender verdicts with; empty means its IMAP host.
	AuthservID string
}

// AdapterStalwart is the only kind of mail server adapter so far.
const AdapterStalwart = "stalwart"

// Manage says how Eigenpost reaches a mail server's account features.
type Manage struct {
	// Type is the kind of server, which picks the adapter.
	Type string
	URL  string
	// Invitations lets mailboxes be created here. It needs a key that can do
	// nothing else.
	Invitations bool
}

// SystemMail is the mailbox Eigenpost's own mail is sent from. Its password is in
// the environment, never in this file. An empty Username sends without signing in.
type SystemMail struct {
	From     string
	Server   Endpoint
	Username string
	// Token means the secret is an API key, sent as a bearer token rather than
	// a password.
	Token bool
	// Invitations is the sender of invitation mail, on the same server; its
	// From is "" when invitations come from this sender too.
	Invitations InvitationMail
}

// InvitationMail is a second sender, for invitation mail only, so invitations
// to people outside can come from an address of their own. Its secret is in
// the environment too. An empty Username sends without signing in.
type InvitationMail struct {
	From     string
	Username string
	Token    bool
}

// InvitationSender is the sender invitation mail goes out from when the
// invitations sender is set: its address and login on m's server. False when
// it isn't, and invitations come from m itself.
func (m SystemMail) InvitationSender() (SystemMail, bool) {
	if m.Invitations.From == "" {
		return SystemMail{}, false
	}
	return SystemMail{From: m.Invitations.From, Server: m.Server, Username: m.Invitations.Username, Token: m.Invitations.Token}, true
}

// Limit is one failure limit: at most Attempts failures per Window.
// Attempts 0 turns the limit off.
type Limit struct {
	Attempts int
	Window   time.Duration
}

// Enabled reports whether the limit is on.
func (l Limit) Enabled() bool { return l.Attempts > 0 }

// Limits are the sign-in and two-factor failure limits.
type Limits struct {
	SignIn    Limit
	TwoFactor Limit
}

// Default limit values, used when a limit or one of its keys is absent.
const (
	DefaultLimitAttempts = 5
	DefaultLimitWindow   = 15 * time.Minute
)

type serverEntry struct {
	domains []Pattern
	server  Server
}

// Config is the loaded operator configuration. It is immutable: every
// accessor returns a copy.
type Config struct {
	brandLogos map[string]*brandLogo
	brandIcons map[string]*brandIcon
	signIn     AccessList
	addAccount AccessList
	servers    []serverEntry
	def        *Server
	limits     Limits
	trustProxy []netip.Prefix
	webmail    string
	systemMail *SystemMail
	// pushOff is true when the operator turned Web Push off; push is on
	// unless they do.
	pushOff    bool
	assistants Assistants
	// externalAccounts are the outside mail services the file sets.
	externalAccounts ExternalAccounts
	// providers holds the configured sign-in providers by name.
	providers map[string]*Provider
	// bundled is the mail server installed beside Eigenpost, nil for none.
	bundled *Bundled
	// adminHosts are the admin app's hosts, none for no admin app.
	adminHosts []string
	// turnstileSiteKey is the human check's site key, "" for no check.
	turnstileSiteKey string
	warnings         []string
	// fileKeys are the settings the admin app can change that the file sets,
	// by their API names.
	fileKeys map[string]bool
	// live holds the admin app's settings over the file's, swapped whole.
	live atomic.Pointer[Overrides]
}

// Assistants is the operator's switch and limits for assistant connections.
type Assistants struct {
	// Enabled is false when the operator turned assistants off for everyone.
	Enabled bool
	// CallsPerMinute is how many calls one connection may make a minute.
	CallsPerMinute int
	// KeepActivity is how long a connection's activity log is kept.
	KeepActivity time.Duration
}

// Default assistant values, used when a key is absent.
const (
	DefaultAssistantCallsPerMinute = 60
	DefaultAssistantKeepActivity   = 30 * 24 * time.Hour
)

// Load reads and validates the file at path. An empty path gives the open
// configuration: empty lists, no servers, default limits, no trusted proxies.
func Load(path string) (*Config, error) {
	if path == "" {
		return Parse(nil)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if err := cfg.loadBrandFiles(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if err := cfg.loadProviderSecrets(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if err := cfg.loadBundledPassword(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	return cfg, nil
}

// Parse validates YAML configuration. Unknown keys are an error. Empty input
// (or only comments) gives the open configuration.
func Parse(data []byte) (*Config, error) {
	cfg, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

func parse(data []byte) (*Config, error) {
	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, yamlErr(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, yamlErr(err)
		}
		return nil, fmt.Errorf("line %d: only one YAML document is allowed", extra.Line)
	}
	return raw.build()
}

// The decoder names this package's internal types, which mean nothing to an
// operator. Every raw type is a struct, so "into" one means a mapping.
var (
	rawInType = regexp.MustCompile(` in type config\.raw\w+`)
	rawInto   = regexp.MustCompile(` into config\.raw\w+`)
)

// yamlErr rewrites the decoder's errors without internal type names, one
// line each ("line 3: field deny not found").
func yamlErr(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	msgs := make([]string, len(te.Errors))
	for i, m := range te.Errors {
		m = rawInType.ReplaceAllString(m, "")
		msgs[i] = rawInto.ReplaceAllString(m, " where a mapping (key: value) is expected")
	}
	return errors.New(strings.Join(msgs, "; "))
}

// SignIn returns the sign-in access list.
func (c *Config) SignIn() AccessList { return c.signInList() }

// signInList is the sign-in lists in force: the admin app's, else the file's.
func (c *Config) signInList() AccessList {
	if o := c.overrides(); o.SignIn != nil {
		return *o.SignIn
	}
	return c.signIn
}

// addAccountList is the add-account lists in force.
func (c *Config) addAccountList() AccessList {
	if o := c.overrides(); o.AddAccount != nil {
		return *o.AddAccount
	}
	return c.addAccount
}

// AddAccount returns the add-account access list.
func (c *Config) AddAccount() AccessList { return c.addAccountList() }

// SignInAllowed reports whether the sign-in lists let the address in.
func (c *Config) SignInAllowed(address string) bool { return c.signInList().Allowed(address) }

// AddAccountAllowed reports whether the add-account lists let the mailbox be
// added.
func (c *Config) AddAccountAllowed(address string) bool { return c.addAccountList().Allowed(address) }

// Assistants returns the assistant settings.
func (c *Config) Assistants() Assistants {
	a := c.assistants
	if o := c.overrides(); o.Assistants != nil {
		a.Enabled = o.Assistants.Enabled
	}
	return a
}

// AssistantsAllowed reports whether the person signing in with address may use
// assistants. Assistants are on or off for everyone who can sign in; the
// address is asked for so a rule per person, if one is ever needed, has one
// place to go.
func (c *Config) AssistantsAllowed(string) bool {
	return c.Assistants().Enabled
}

// SignInRestricted reports whether sign-in has an allow list.
func (c *Config) SignInRestricted() bool { return len(c.signInList().allow) > 0 }

// ServerFor returns the first `servers` entry matching the domain, else the
// `default` server, else false. The domain is trimmed and lower-cased.
func (c *Config) ServerFor(domain string) (Server, bool) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" {
		return Server{}, false
	}
	file, fileOK := c.fileServerFor(d)
	ms := c.overrides().MailServers
	if ms == nil {
		return file, fileOK
	}
	// The admin app's server for the domain wins over the file's. The file's
	// entry still says what else it says about its domains: how they sign
	// in, their own address, their adapter, brand, address book, calendars and verdicts.
	for _, e := range ms.Domains {
		if p, err := ParsePattern(e.Domain); err == nil && p.matchDomain(d) {
			s := e.Server
			if fileOK && !file.IsDefault {
				s.Username, s.Webmail, s.SignInOwn, s.Manage = file.Username, file.Webmail, file.SignInOwn, file.Manage
				s.Brand, s.Contacts, s.Calendars, s.AuthservID = file.Brand, file.Contacts, file.Calendars, file.AuthservID
			}
			s.IsDefault = false
			return s, true
		}
	}
	if fileOK && !file.IsDefault {
		return file, true
	}
	if ms.Default != nil {
		s := *ms.Default
		s.IsDefault = true
		return s, true
	}
	return file, fileOK
}

// fileServerFor is ServerFor from the operator file alone.
func (c *Config) fileServerFor(d string) (Server, bool) {
	for _, e := range c.servers {
		for _, p := range e.domains {
			if p.matchDomain(d) {
				return e.server, true
			}
		}
	}
	if c.def != nil {
		return *c.def, true
	}
	return Server{}, false
}

// TrustedHost reports whether host is named in the configuration: the IMAP,
// SMTP or Sieve host of any `servers` entry or of `default`, the system mailbox's
// host, or the bundled server's IMAP or SMTP host. Connections to a trusted
// host may reach private addresses (e.g. a mail server on the same network);
// every other host is dialled through the guarded dialer.
// The comparison ignores case, surrounding space and a trailing dot. A nil
// Config trusts nothing.
func (c *Config) TrustedHost(host string) bool {
	if c == nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return false
	}
	named := func(s Server) bool {
		if s.Sieve != nil && strings.TrimSuffix(s.Sieve.Host, ".") == h {
			return true
		}
		return strings.TrimSuffix(s.IMAP.Host, ".") == h || strings.TrimSuffix(s.SMTP.Host, ".") == h
	}
	for _, e := range c.servers {
		if named(e.server) {
			return true
		}
	}
	if c.systemMail != nil && strings.TrimSuffix(c.systemMail.Server.Host, ".") == h {
		return true
	}
	o := c.overrides()
	if o.SystemMail != nil && normalHost(o.SystemMail.Server.Host) == h {
		return true
	}
	if ms := o.MailServers; ms != nil {
		if ms.Default != nil && named(*ms.Default) {
			return true
		}
		for _, e := range ms.Domains {
			if named(e.Server) {
				return true
			}
		}
	}
	if c.bundledHost(h) {
		return true
	}
	return c.def != nil && named(*c.def)
}

// SieveAtIMAPHost reports whether a configured server, a `servers` entry or
// `default` from the file or the admin app, has imapHost as its IMAP host
// and names a Sieve server. The comparison ignores case, surrounding space
// and a trailing dot. A nil Config names none.
func (c *Config) SieveAtIMAPHost(imapHost string) bool {
	if c == nil {
		return false
	}
	h := normalHost(imapHost)
	if h == "" {
		return false
	}
	for _, s := range c.allServers() {
		if s.Sieve != nil && normalHost(s.IMAP.Host) == h {
			return true
		}
	}
	return false
}

// Limits returns the failure limits.
func (c *Config) Limits() Limits { return c.limits }

// TrustedProxies returns the trustProxy ranges.
func (c *Config) TrustedProxies() []netip.Prefix {
	return append([]netip.Prefix(nil), c.trustProxy...)
}

// Webmail returns the default webmail address, "" when none is configured.
func (c *Config) Webmail() string {
	if o := c.overrides(); o.Webmail != nil {
		return *o.Webmail
	}
	return c.webmail
}

// PushEnabled reports whether Web Push is on: unless `push: false`.
func (c *Config) PushEnabled() bool { return !c.pushOff }

// WebmailAtHost returns the configured webmail address, a server entry's or
// the default, served at host (a request's Host, compared without case).
func (c *Config) WebmailAtHost(host string) (string, bool) {
	host = strings.ToLower(host)
	addresses := []string{c.Webmail()}
	for _, e := range c.servers {
		addresses = append(addresses, e.server.Webmail)
	}
	for _, a := range addresses {
		if _, h, ok := strings.Cut(a, "://"); ok && h == host {
			return a, true
		}
	}
	return "", false
}

// WebmailAddresses returns every configured webmail address, the default first, without
// repeats: where a sign-in provider must be told to send people back to.
func (c *Config) WebmailAddresses() []string {
	all := []string{c.Webmail()}
	for _, e := range c.servers {
		all = append(all, e.server.Webmail)
	}
	out := []string{}
	for _, a := range all {
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// WebmailFor returns the webmail address for a domain's links: its own, else the
// default. Links are never built from a request, whose Host header the sender chooses.
func (c *Config) WebmailFor(domain string) string {
	if s, ok := c.ServerFor(domain); ok && s.Webmail != "" {
		return s.Webmail
	}
	return c.Webmail()
}

// SignInAt returns the only webmail address a domain's people may sign in at,
// or "" when they may sign in anywhere. Administrators may sign in anywhere
// regardless; that is decided at sign-in, not here.
func (c *Config) SignInAt(domain string) string {
	if s, ok := c.ServerFor(domain); ok && s.SignInOwn {
		return s.Webmail
	}
	return ""
}

// InvitationDomains returns, sorted, the domains invitations can create
// mailboxes in: the literal domains of entries with manage.invitations that
// the sign-in lists allow. A wildcard entry names no single domain to build an
// address from, so it isn't offered.
func (c *Config) InvitationDomains() []string {
	out := []string{}
	for _, e := range c.servers {
		for _, p := range e.domains {
			d := p.domain
			if strings.Contains(d, "*") || slices.Contains(out, d) {
				continue
			}
			// An earlier entry may claim the domain; invitations follow the
			// entry the domain is served by.
			s, ok := c.ServerFor(d)
			if !ok || s.Manage == nil || !s.Manage.Invitations || !c.signInList().domainAllowed(d) {
				continue
			}
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// SignInBlocked reports whether a signin.block entry refuses the address.
func (c *Config) SignInBlocked(address string) bool { return c.signInList().Blocked(address) }

// AddAccountBlocked reports whether an addAccount.block entry refuses the address.
func (c *Config) AddAccountBlocked(address string) bool { return c.addAccountList().Blocked(address) }

// SignInDomainBlocked reports whether a signin.block entry shuts out the whole domain.
func (c *Config) SignInDomainBlocked(domain string) bool {
	return c.signInList().domainBlocked(strings.ToLower(strings.TrimSpace(domain)))
}

// SignInDomainAllowed reports whether the sign-in lists let some address in
// the domain in: no block entry shuts out the whole domain, and the allow list
// is empty or names it.
func (c *Config) SignInDomainAllowed(domain string) bool {
	return c.signInList().domainAllowed(strings.ToLower(strings.TrimSpace(domain)))
}

// SystemMailbox returns the mailbox Eigenpost's own mail is sent from, or false.
func (c *Config) SystemMailbox() (SystemMail, bool) {
	if o := c.overrides(); o.SystemMail != nil {
		return *o.SystemMail, true
	}
	if c.systemMail == nil {
		return SystemMail{}, false
	}
	return *c.systemMail, true
}

// Warnings returns the start-up warnings: open sign-in, each limit that is
// off, account management over an unencrypted connection, and a retired
// signIn: any.
func (c *Config) Warnings() []string { return append([]string(nil), c.warnings...) }

// --- decoding ---

// ProxyProtocolHost reports whether connections to host state the client address.
func (c *Config) ProxyProtocolHost(host string) bool {
	if c == nil {
		return false
	}
	h := normalHost(host)
	for _, s := range c.allServers() {
		if s.ProxyProtocol && slices.Contains(s.hosts(), h) {
			return true
		}
	}
	return false
}

// checkProxyProtocolHosts refuses a host named both with and without the setting: a mail server
// either insists on the header from this network or can't read it, so one of them would fail.
func (c *Config) checkProxyProtocolHosts() error {
	seen := map[string]bool{}
	for _, s := range c.allServers() {
		for _, h := range s.hosts() {
			if on, ok := seen[h]; ok && on != s.ProxyProtocol {
				return fieldErr("proxyProtocol", 0, "host %q is named both with and without proxyProtocol", h)
			}
			seen[h] = s.ProxyProtocol
		}
	}
	return nil
}

func (c *Config) allServers() []Server {
	var out []Server
	for _, e := range c.servers {
		out = append(out, e.server)
	}
	if c.def != nil {
		out = append(out, *c.def)
	}
	if ms := c.overrides().MailServers; ms != nil {
		if ms.Default != nil {
			out = append(out, *ms.Default)
		}
		for _, e := range ms.Domains {
			out = append(out, e.Server)
		}
	}
	return out
}

func (s Server) hosts() []string {
	out := []string{normalHost(s.IMAP.Host), normalHost(s.SMTP.Host)}
	if s.Sieve != nil {
		out = append(out, normalHost(s.Sieve.Host))
	}
	return out
}

func normalHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// yString is a scalar that remembers its line. Only leaves get a custom
// unmarshaler: one on a struct would bypass KnownFields.
type yString struct {
	val  string
	line int
	set  bool
}

func (s *yString) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected a single value", n.Line)
	}
	s.val, s.line, s.set = n.Value, n.Line, true
	return nil
}

type yInt struct {
	val  int
	line int
	set  bool
}

// yBool is a true/false scalar.
type yBool struct {
	val bool
}

func (b *yBool) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" {
		return fmt.Errorf("line %d: expected true or false", n.Line)
	}
	return n.Decode(&b.val)
}

func (i *yInt) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" {
		return fmt.Errorf("line %d: expected a whole number", n.Line)
	}
	if err := n.Decode(&i.val); err != nil {
		return fmt.Errorf("line %d: expected a whole number: %w", n.Line, err)
	}
	i.line, i.set = n.Line, true
	return nil
}

type rawConfig struct {
	SignIn     *rawList             `yaml:"signin"`
	AddAccount *rawList             `yaml:"addAccount"`
	Servers    []rawServer          `yaml:"servers"`
	Default    *rawDefault          `yaml:"default"`
	Limits     *rawLimits           `yaml:"limits"`
	TrustProxy []yString            `yaml:"trustProxy"`
	Webmail    yString              `yaml:"webmail"`
	SystemMail *rawSystem           `yaml:"systemMail"`
	Push       *yBool               `yaml:"push"`
	Assistants *rawAssistants       `yaml:"assistants"`
	External   *rawExternalAccounts `yaml:"externalAccounts"`
	Providers  *rawProviders        `yaml:"providers"`
	Bundled    *rawBundled          `yaml:"bundled"`
	Admin      *rawAdmin            `yaml:"admin"`
	Turnstile  *rawTurnstile        `yaml:"turnstile"`
}

type rawAssistants struct {
	Enabled        *yBool    `yaml:"enabled"`
	Allow          []yString `yaml:"allow"`
	Block          []yString `yaml:"block"`
	CallsPerMinute yInt      `yaml:"callsPerMinute"`
	KeepActivity   yString   `yaml:"keepActivity"`
}

type rawSystem struct {
	From        yString         `yaml:"from"`
	Host        yString         `yaml:"host"`
	Port        yInt            `yaml:"port"`
	TLS         yString         `yaml:"tls"`
	Username    yString         `yaml:"username"`
	Auth        yString         `yaml:"auth"`
	Invitations *rawInvitations `yaml:"invitations"`
}

type rawInvitations struct {
	From     yString `yaml:"from"`
	Username yString `yaml:"username"`
	Auth     yString `yaml:"auth"`
}

type rawManage struct {
	Type        yString `yaml:"type"`
	URL         yString `yaml:"url"`
	Invitations yBool   `yaml:"invitations"`
}

type rawList struct {
	Allow []yString `yaml:"allow"`
	Block []yString `yaml:"block"`
}

type rawEndpoint struct {
	Host yString `yaml:"host"`
	Port yInt    `yaml:"port"`
	TLS  yString `yaml:"tls"`
}

type rawServer struct {
	Domains  []yString    `yaml:"domains"`
	IMAP     *rawEndpoint `yaml:"imap"`
	SMTP     *rawEndpoint `yaml:"smtp"`
	Sieve    *rawEndpoint `yaml:"sieve"`
	Username yString      `yaml:"username"`
	Proxy    yBool        `yaml:"proxyProtocol"`
	// These are only on `servers`: a mailbox password is only sent to a server
	// the operator named for that domain, never one merely found for it.
	Webmail    yString       `yaml:"webmail"`
	SignIn     yString       `yaml:"signIn"`
	Manage     *rawManage    `yaml:"manage"`
	Brand      *rawBrand     `yaml:"brand"`
	Contacts   *rawContacts  `yaml:"contacts"`
	Calendars  *rawCalendars `yaml:"calendars"`
	AuthservID yString       `yaml:"authservId"`
}

type rawDefault struct {
	IMAP  *rawEndpoint `yaml:"imap"`
	SMTP  *rawEndpoint `yaml:"smtp"`
	Sieve *rawEndpoint `yaml:"sieve"`
	Proxy yBool        `yaml:"proxyProtocol"`
}

type rawLimits struct {
	SignIn    *rawLimit `yaml:"signin"`
	TwoFactor *rawLimit `yaml:"twoFactor"`
}

type rawLimit struct {
	Attempts yInt    `yaml:"attempts"`
	Window   yString `yaml:"window"`
}

// fieldErr names the key, and the line when known.
func fieldErr(key string, line int, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if line > 0 {
		return fmt.Errorf("%s (line %d): %s", key, line, msg)
	}
	return fmt.Errorf("%s: %s", key, msg)
}

func (r rawConfig) build() (*Config, error) {
	c := &Config{}
	var err error
	if c.signIn, err = buildList("signin", r.SignIn); err != nil {
		return nil, err
	}
	if c.addAccount, err = buildList("addAccount", r.AddAccount); err != nil {
		return nil, err
	}
	for i, rs := range r.Servers {
		e, err := buildServer(fmt.Sprintf("servers[%d]", i), rs)
		if err != nil {
			return nil, err
		}
		c.servers = append(c.servers, e)
		if rs.SignIn.val == "any" {
			c.warnings = append(c.warnings, fmt.Sprintf("servers[%d].signIn: any is ignored; administrators sign in at any address", i))
		}
		if rs.Brand != nil && e.server.Brand != nil && e.server.Brand.Language == "" && strings.TrimSpace(rs.Brand.Language.val) != "" {
			c.warnings = append(c.warnings, fmt.Sprintf("servers[%d].brand.language: %s is not a shipped language; ignored", i, strings.TrimSpace(rs.Brand.Language.val)))
		}
	}
	if r.Default != nil {
		imap, err := buildEndpoint("default.imap", r.Default.IMAP)
		if err != nil {
			return nil, err
		}
		smtp, err := buildEndpoint("default.smtp", r.Default.SMTP)
		if err != nil {
			return nil, err
		}
		sieve, err := buildOptionalEndpoint("default.sieve", r.Default.Sieve)
		if err != nil {
			return nil, err
		}
		c.def = &Server{IMAP: imap, SMTP: smtp, Sieve: sieve, Username: UsernameEmail, IsDefault: true, ProxyProtocol: r.Default.Proxy.val}
	}
	if err := c.checkProxyProtocolHosts(); err != nil {
		return nil, err
	}
	var rl rawLimits
	if r.Limits != nil {
		rl = *r.Limits
	}
	if c.limits.SignIn, err = buildLimit("limits.signin", rl.SignIn); err != nil {
		return nil, err
	}
	if c.limits.TwoFactor, err = buildLimit("limits.twoFactor", rl.TwoFactor); err != nil {
		return nil, err
	}
	for i, s := range r.TrustProxy {
		p, err := parseProxy(s.val)
		if err != nil {
			return nil, fieldErr(fmt.Sprintf("trustProxy[%d]", i), s.line, "%v", err)
		}
		c.trustProxy = append(c.trustProxy, p)
	}
	if err := c.buildAccountAccess(r); err != nil {
		return nil, err
	}
	c.pushOff = r.Push != nil && !r.Push.val
	if c.assistants, err = buildAssistants(r.Assistants); err != nil {
		return nil, err
	}
	if c.externalAccounts, err = buildExternalAccounts(r.External); err != nil {
		return nil, err
	}
	if c.providers, err = buildProviders(r.Providers); err != nil {
		return nil, err
	}
	if c.bundled, err = buildBundled(r.Bundled); err != nil {
		return nil, err
	}
	if c.adminHosts, err = buildAdmin(r.Admin); err != nil {
		return nil, err
	}
	if c.turnstileSiteKey, err = buildTurnstile(r.Turnstile); err != nil {
		return nil, err
	}

	c.fileKeys = map[string]bool{
		KeySignIn:           r.SignIn != nil,
		KeyAddAccount:       r.AddAccount != nil,
		KeyAssistants:       r.Assistants != nil && r.Assistants.Enabled != nil,
		KeyMailServers:      len(r.Servers) > 0 || r.Default != nil,
		KeyWebmail:          r.Webmail.set,
		KeySystemMail:       r.SystemMail != nil,
		KeyAdminHosts:       r.Admin != nil,
		KeyExternalAccounts: r.External != nil,
	}
	if !c.SignInRestricted() {
		c.warnings = append(c.warnings, "sign-in is open to any address: signin.allow is empty")
	}
	if !c.limits.SignIn.Enabled() {
		c.warnings = append(c.warnings, "limits.signin is off (attempts: 0): failed sign-ins are not slowed down")
	}
	if !c.limits.TwoFactor.Enabled() {
		c.warnings = append(c.warnings, "limits.twoFactor is off (attempts: 0): wrong two-factor codes are not slowed down")
	}
	return c, nil
}

// buildAccountAccess reads webmail and systemMail and checks what depends on
// them: an emailed link needs an address, and an invitation is an emailed link.
func (c *Config) buildAccountAccess(r rawConfig) error {
	if r.Webmail.set {
		address, err := parseWebmail("webmail", r.Webmail)
		if err != nil {
			return err
		}
		c.webmail = address
	}
	if r.SystemMail != nil {
		if c.webmail == "" {
			return fieldErr("systemMail", 0, "needs webmail, the default address for the links in its mail")
		}
		mailbox, err := buildSystemMail(r.SystemMail)
		if err != nil {
			return err
		}
		c.systemMail = &mailbox
	}
	for i, e := range c.servers {
		m := e.server.Manage
		if m == nil {
			continue
		}
		if m.Invitations && c.systemMail == nil {
			return fieldErr(fmt.Sprintf("servers[%d].manage.invitations", i), 0, "needs systemMail, to send them")
		}
		if strings.HasPrefix(m.URL, "http://") {
			c.warnings = append(c.warnings, fmt.Sprintf("servers[%d].manage.url is not https: passwords travel to it unencrypted", i))
		}
	}
	return nil
}

// parseWebmail accepts an address like https://mail.example.com and returns it
// without a trailing slash.
func parseWebmail(key string, v yString) (string, error) {
	u, err := url.Parse(v.val)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fieldErr(key, v.line, "%q must be an address like https://mail.example.com", v.val)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func buildSystemMail(r *rawSystem) (SystemMail, error) {
	const key = "systemMail"
	from, err := buildSender(key, r.From)
	if err != nil {
		return SystemMail{}, err
	}
	server, err := buildEndpoint(key, &rawEndpoint{Host: r.Host, Port: r.Port, TLS: r.TLS})
	if err != nil {
		return SystemMail{}, err
	}
	token, err := buildSenderAuth(key, r.Username, r.Auth)
	if err != nil {
		return SystemMail{}, err
	}
	mailbox := SystemMail{From: from, Server: server, Username: r.Username.val, Token: token}
	if inv := r.Invitations; inv != nil {
		const key = "systemMail.invitations"
		if mailbox.Invitations.From, err = buildSender(key, inv.From); err != nil {
			return SystemMail{}, err
		}
		if mailbox.Invitations.Token, err = buildSenderAuth(key, inv.Username, inv.Auth); err != nil {
			return SystemMail{}, err
		}
		mailbox.Invitations.Username = inv.Username.val
	}
	return mailbox, nil
}

// buildSender reads a sender's From address, under key.
func buildSender(key string, from yString) (string, error) {
	if !from.set || from.val == "" {
		return "", fieldErr(key+".from", 0, "required")
	}
	if _, err := mail.ParseAddress(from.val); err != nil {
		return "", fieldErr(key+".from", from.line, "%q is not a mail address", from.val)
	}
	return from.val, nil
}

// buildSenderAuth reads how a sender signs in, under key: whether its secret
// is an API key sent as a token, which needs a username.
func buildSenderAuth(key string, username, auth yString) (bool, error) {
	switch auth.val {
	case "", "password":
		return false, nil
	case "token":
		if username.val == "" {
			return false, fieldErr(key+".username", 0, "required with auth: token")
		}
		return true, nil
	default:
		return false, fieldErr(key+".auth", auth.line, "%q must be password or token", auth.val)
	}
}

func buildManage(key string, r *rawManage) (*Manage, error) {
	if r == nil {
		return nil, nil
	}
	if r.Type.val != AdapterStalwart {
		return nil, fieldErr(key+".type", r.Type.line, "%q must be %s, the only kind of mail server supported so far", r.Type.val, AdapterStalwart)
	}
	if !r.URL.set || r.URL.val == "" {
		return nil, fieldErr(key+".url", 0, "required")
	}
	u, err := url.Parse(r.URL.val)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return nil, fieldErr(key+".url", r.URL.line, "%q must be an address like https://mail.example.com/jmap/", r.URL.val)
	}
	return &Manage{Type: r.Type.val, URL: r.URL.val, Invitations: r.Invitations.val}, nil
}

// Contacts says where a mail server keeps people's address books.
type Contacts struct {
	// URL is the server's CardDAV address, such as https://mail.example.org/dav/card/.
	URL string
}

type rawContacts struct {
	Type yString `yaml:"type"`
	URL  yString `yaml:"url"`
}

// ContactsCardDAV is the only kind of address book Eigenpost reads so far.
const ContactsCardDAV = "carddav"

func buildContacts(key string, r *rawContacts) (*Contacts, error) {
	if r == nil {
		return nil, nil
	}
	if r.Type.val != ContactsCardDAV {
		return nil, fieldErr(key+".type", r.Type.line, "%q must be %s", r.Type.val, ContactsCardDAV)
	}
	u, err := url.Parse(r.URL.val)
	if !r.URL.set || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return nil, fieldErr(key+".url", r.URL.line, "%q must be an address like https://mail.example.com/dav/card/", r.URL.val)
	}
	return &Contacts{URL: r.URL.val}, nil
}

// buildWebmail reads a servers entry's own address and where its people sign in.
func buildWebmail(key string, r rawServer, s *Server) error {
	if r.Webmail.set {
		address, err := parseWebmail(key+".webmail", r.Webmail)
		if err != nil {
			return err
		}
		s.Webmail = address
	}
	// A domain with its own address always signs in there; only administrators
	// sign in anywhere. "any" used to open every address to the domain's people,
	// so it still parses, with a start-up warning that it is ignored, rather than stop a
	// configuration that started before.
	switch r.SignIn.val {
	case "", "any":
	case "own":
		if s.Webmail == "" {
			return fieldErr(key+".signIn", r.SignIn.line, "own needs this entry's webmail")
		}
	default:
		return fieldErr(key+".signIn", r.SignIn.line, "%q must be own or any", r.SignIn.val)
	}
	s.SignInOwn = s.Webmail != ""
	return nil
}

func buildList(key string, r *rawList) (AccessList, error) {
	if r == nil {
		return AccessList{}, nil
	}
	allow, err := buildPatterns(key+".allow", r.Allow)
	if err != nil {
		return AccessList{}, err
	}
	block, err := buildPatterns(key+".block", r.Block)
	if err != nil {
		return AccessList{}, err
	}
	return AccessList{allow: allow, block: block}, nil
}

func buildPatterns(key string, entries []yString) ([]Pattern, error) {
	var out []Pattern
	for i, s := range entries {
		p, err := ParsePattern(s.val)
		if err != nil {
			return nil, fieldErr(fmt.Sprintf("%s[%d]", key, i), s.line, "%v", err)
		}
		out = append(out, p)
	}
	return out, nil
}

func buildServer(key string, r rawServer) (serverEntry, error) {
	if len(r.Domains) == 0 {
		return serverEntry{}, fieldErr(key+".domains", 0, "at least one domain is required")
	}
	var e serverEntry
	for i, s := range r.Domains {
		k := fmt.Sprintf("%s.domains[%d]", key, i)
		p, err := ParsePattern(s.val)
		if err != nil {
			return serverEntry{}, fieldErr(k, s.line, "%v", err)
		}
		if strings.Contains(p.text, "@") {
			return serverEntry{}, fieldErr(k, s.line, "%q is an address; domains takes domains only", s.val)
		}
		e.domains = append(e.domains, p)
	}
	e.server.ProxyProtocol = r.Proxy.val
	var err error
	if e.server.Manage, err = buildManage(key+".manage", r.Manage); err != nil {
		return serverEntry{}, err
	}
	if err := buildWebmail(key, r, &e.server); err != nil {
		return serverEntry{}, err
	}
	if e.server.Contacts, err = buildContacts(key+".contacts", r.Contacts); err != nil {
		return serverEntry{}, err
	}
	if e.server.Calendars, err = buildCalendars(key+".calendars", r.Calendars); err != nil {
		return serverEntry{}, err
	}
	e.server.AuthservID = strings.ToLower(strings.TrimSpace(r.AuthservID.val))
	if e.server.Brand, err = buildBrand(key+".brand", e.domains[0].text, r.Brand); err != nil {
		return serverEntry{}, err
	}
	if e.server.IMAP, err = buildEndpoint(key+".imap", r.IMAP); err != nil {
		return serverEntry{}, err
	}
	if e.server.SMTP, err = buildEndpoint(key+".smtp", r.SMTP); err != nil {
		return serverEntry{}, err
	}
	if e.server.Sieve, err = buildOptionalEndpoint(key+".sieve", r.Sieve); err != nil {
		return serverEntry{}, err
	}
	switch UsernameForm(r.Username.val) {
	case "":
		if r.Username.set {
			return serverEntry{}, fieldErr(key+".username", r.Username.line, "must be email or localpart")
		}
		e.server.Username = UsernameEmail
	case UsernameEmail, UsernameLocalPart:
		e.server.Username = UsernameForm(r.Username.val)
	default:
		return serverEntry{}, fieldErr(key+".username", r.Username.line, "%q must be email or localpart", r.Username.val)
	}
	return e, nil
}

func buildEndpoint(key string, r *rawEndpoint) (Endpoint, error) {
	if r == nil {
		return Endpoint{}, fieldErr(key, 0, "required (host, port, tls)")
	}
	if !r.Host.set || r.Host.val == "" {
		return Endpoint{}, fieldErr(key+".host", r.Host.line, "required")
	}
	if strings.IndexFunc(r.Host.val, unicode.IsSpace) >= 0 || strings.Contains(r.Host.val, "/") {
		return Endpoint{}, fieldErr(key+".host", r.Host.line, "%q is not a host name", r.Host.val)
	}
	if !r.Port.set {
		return Endpoint{}, fieldErr(key+".port", 0, "required")
	}
	if r.Port.val < 1 || r.Port.val > 65535 {
		return Endpoint{}, fieldErr(key+".port", r.Port.line, "%d is not between 1 and 65535", r.Port.val)
	}
	mode := TLSMode(r.TLS.val)
	switch mode {
	case TLS, StartTLS, NoTLS:
	default:
		if !r.TLS.set {
			return Endpoint{}, fieldErr(key+".tls", 0, "required (tls, starttls or none)")
		}
		return Endpoint{}, fieldErr(key+".tls", r.TLS.line, "%q must be tls, starttls or none", r.TLS.val)
	}
	return Endpoint{Host: strings.ToLower(r.Host.val), Port: r.Port.val, TLS: mode}, nil
}

// buildOptionalEndpoint is buildEndpoint for a key that may be left out
// (nil). Once given, it is validated like imap and smtp.
func buildOptionalEndpoint(key string, r *rawEndpoint) (*Endpoint, error) {
	if r == nil {
		return nil, nil
	}
	e, err := buildEndpoint(key, r)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func buildLimit(key string, r *rawLimit) (Limit, error) {
	l := Limit{Attempts: DefaultLimitAttempts, Window: DefaultLimitWindow}
	if r == nil {
		return l, nil
	}
	if r.Attempts.set {
		if r.Attempts.val < 0 {
			return Limit{}, fieldErr(key+".attempts", r.Attempts.line, "%d is negative (0 turns the limit off)", r.Attempts.val)
		}
		l.Attempts = r.Attempts.val
	}
	if r.Window.set {
		d, err := time.ParseDuration(r.Window.val)
		if err != nil {
			return Limit{}, fieldErr(key+".window", r.Window.line, "%q is not a duration such as 15m", r.Window.val)
		}
		if d <= 0 {
			return Limit{}, fieldErr(key+".window", r.Window.line, "%q must be longer than zero", r.Window.val)
		}
		l.Window = d
	}
	return l, nil
}

func buildAssistants(r *rawAssistants) (Assistants, error) {
	a := Assistants{Enabled: true, CallsPerMinute: DefaultAssistantCallsPerMinute, KeepActivity: DefaultAssistantKeepActivity}
	if r == nil {
		return a, nil
	}
	if r.Enabled != nil {
		a.Enabled = r.Enabled.val
	}
	// The lists of earlier releases are refused rather than ignored once they
	// name anyone: ignoring one would let in everyone it kept out. Empty ones,
	// as the example file had them, keep no one out and are let be.
	for _, old := range []struct {
		key  string
		list []yString
	}{{"assistants.allow", r.Allow}, {"assistants.block", r.Block}} {
		if len(old.list) > 0 {
			return Assistants{}, fieldErr(old.key, old.list[0].line, "is no longer read: assistants are on or off for everyone (assistants.enabled); remove it")
		}
	}
	if r.CallsPerMinute.set {
		if r.CallsPerMinute.val < 1 {
			return Assistants{}, fieldErr("assistants.callsPerMinute", r.CallsPerMinute.line, "%d must be at least 1 (enabled: false turns assistants off)", r.CallsPerMinute.val)
		}
		a.CallsPerMinute = r.CallsPerMinute.val
	}
	if r.KeepActivity.set {
		d, err := time.ParseDuration(r.KeepActivity.val)
		if err != nil {
			return Assistants{}, fieldErr("assistants.keepActivity", r.KeepActivity.line, "%q is not a duration such as 720h", r.KeepActivity.val)
		}
		if d <= 0 {
			return Assistants{}, fieldErr("assistants.keepActivity", r.KeepActivity.line, "%q must be longer than zero", r.KeepActivity.val)
		}
		a.KeepActivity = d
	}
	return a, nil
}

// parseProxy accepts a CIDR range, or a single IP as its one-address range.
func parseProxy(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%q is not a CIDR range", s)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not a CIDR range or IP address", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}
