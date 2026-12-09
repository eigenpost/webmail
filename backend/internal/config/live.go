package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// Overrides are the settings the admin app sets over the operator file. Each
// field left nil keeps the file's value. They are swapped whole (Apply), so
// every reader of the Config sees a change at once, without a restart.
type Overrides struct {
	SignIn     *AccessList
	AddAccount *AccessList
	// Assistants replaces the switch; the rate and how long activity is
	// kept stay the file's.
	Assistants  *AssistantAccess
	MailServers *MailServers
	Webmail     *string
	SystemMail  *SystemMail
	AdminHosts  *[]string
	// ExternalAccounts are the outside services the admin app set; each
	// one it names wins over the file's for that service, the others keep
	// the file's. Nil sets none.
	ExternalAccounts ExternalAccounts
	// Access is the rules the admin app stored; once there they alone
	// decide who may sign in and be added, over the lists and the services'
	// rules. Nil reads those into rules.
	Access *AccessRules
	// AccessDomains are the domains' own lists, stored with Access; read
	// only while Access is set.
	AccessDomains []AccessDomain
	// AccessBlocklist is what may neither sign in nor be added, stored with
	// Access; read only while Access is set.
	AccessBlocklist AccessRules
}

// AssistantAccess is whether assistants are on, for everyone who can sign in.
type AssistantAccess struct {
	Enabled bool
}

// MailServers are the mail servers for domains the bundled server doesn't
// serve: one per domain, and a default for the rest.
type MailServers struct {
	Default *Server
	Domains []DomainServer
}

// DomainServer is one domain's server.
type DomainServer struct {
	Domain string
	Server Server
}

// The settings the admin app can set, by the name the API gives them.
const (
	KeySignIn      = "signIn"
	KeyAddAccount  = "addAccount"
	KeyAssistants  = "assistants"
	KeyMailServers = "mailServers"
	KeyWebmail     = "webmail"
	KeySystemMail  = "systemMail"
	KeyAdminHosts  = "adminHosts"
)

// overrides returns the admin app's settings in force, empty for none.
func (c *Config) overrides() *Overrides {
	if c == nil {
		return &Overrides{}
	}
	if o := c.live.Load(); o != nil {
		return o
	}
	return &Overrides{}
}

// Apply puts o in force at once, after Check. A nil Config refuses.
func (c *Config) Apply(o Overrides) error {
	if c == nil {
		return errors.New("config: no configuration to apply settings to")
	}
	if err := c.Check(o); err != nil {
		return err
	}
	o = o.clone()
	c.live.Store(&o)
	return nil
}

// Check reports whether o can be put in force over the file: system mail
// needs a webmail address for its links, and no host may be named both with
// and without the PROXY header. The error names the setting at fault.
func (c *Config) Check(o Overrides) error {
	webmail := c.webmail
	if o.Webmail != nil {
		webmail = *o.Webmail
	}
	if o.SystemMail != nil && webmail == "" {
		return &SettingError{Key: KeySystemMail, Field: "", Reason: "needs the webmail address, for the links in its mail"}
	}
	seen := map[string]bool{}
	var all []Server
	for _, e := range c.servers {
		all = append(all, e.server)
	}
	if c.def != nil {
		all = append(all, *c.def)
	}
	if o.MailServers != nil {
		if o.MailServers.Default != nil {
			all = append(all, *o.MailServers.Default)
		}
		for _, d := range o.MailServers.Domains {
			all = append(all, d.Server)
		}
	}
	for _, s := range all {
		for _, h := range s.hosts() {
			if on, ok := seen[h]; ok && on != s.ProxyProtocol {
				return &SettingError{Key: KeyMailServers, Field: "", Reason: fmt.Sprintf("host %q is named in the operator file with proxyProtocol", h)}
			}
			seen[h] = s.ProxyProtocol
		}
	}
	return nil
}

func (o Overrides) clone() Overrides {
	if o.MailServers != nil {
		ms := *o.MailServers
		ms.Domains = slices.Clone(ms.Domains)
		o.MailServers = &ms
	}
	if o.AdminHosts != nil {
		hosts := slices.Clone(*o.AdminHosts)
		o.AdminHosts = &hosts
	}
	o.ExternalAccounts = o.ExternalAccounts.clone()
	if o.Access != nil {
		rules := slices.Clone(*o.Access)
		o.Access = &rules
	}
	if o.AccessBlocklist != nil {
		o.AccessBlocklist = slices.Clone(o.AccessBlocklist)
	}
	if o.AccessDomains != nil {
		domains := make([]AccessDomain, len(o.AccessDomains))
		for i, d := range o.AccessDomains {
			d.SignInAt = slices.Clone(d.SignInAt)
			d.Blocklist = slices.Clone(d.Blocklist)
			if d.Add != nil {
				d.Add = slices.Clone(d.Add)
			}
			domains[i] = d
		}
		o.AccessDomains = domains
	}
	return o
}

// SettingError is a value the admin app can't take: which setting, which
// field of it ("" for the whole), and why.
type SettingError struct {
	Key    string
	Field  string
	Reason string
}

func (e *SettingError) Error() string {
	if e.Field == "" {
		return "config: " + e.Key + ": " + e.Reason
	}
	return "config: " + e.Key + "." + e.Field + ": " + e.Reason
}

// FileSets reports whether the operator file sets the setting key.
func (c *Config) FileSets(key string) bool {
	if c == nil {
		return false
	}
	return c.fileKeys[key]
}

// FileSignIn is the operator file's sign-in lists.
func (c *Config) FileSignIn() AccessList { return c.signIn }

// FileAddAccount is the operator file's add-account lists.
func (c *Config) FileAddAccount() AccessList { return c.addAccount }

// FileAssistants is the operator file's assistant switch.
func (c *Config) FileAssistants() AssistantAccess {
	return AssistantAccess{Enabled: c.assistants.Enabled}
}

// FileMailServers is the operator file's servers, one per domain they name,
// and its default.
func (c *Config) FileMailServers() MailServers {
	var ms MailServers
	if c.def != nil {
		d := *c.def
		ms.Default = &d
	}
	for _, e := range c.servers {
		for _, p := range e.domains {
			ms.Domains = append(ms.Domains, DomainServer{Domain: p.text, Server: e.server})
		}
	}
	return ms
}

// FileWebmail is the operator file's webmail address, "" for none.
func (c *Config) FileWebmail() string { return c.webmail }

// FileSystemMail is the operator file's system mailbox, or false.
func (c *Config) FileSystemMail() (SystemMail, bool) {
	if c.systemMail == nil {
		return SystemMail{}, false
	}
	return *c.systemMail, true
}

// FileAdminHosts is the operator file's admin app hosts.
func (c *Config) FileAdminHosts() []string { return slices.Clone(c.adminHosts) }

// NewAccessList builds lists from patterns as the file takes them. The error
// is a *SettingError naming the entry, such as "allow[1]".
func NewAccessList(key string, allow, block []string) (AccessList, error) {
	var l AccessList
	for _, part := range []struct {
		name    string
		entries []string
		into    *[]Pattern
	}{{"allow", allow, &l.allow}, {"block", block, &l.block}} {
		for i, s := range part.entries {
			p, err := ParsePattern(s)
			if err != nil {
				return AccessList{}, &SettingError{Key: key, Field: fmt.Sprintf("%s[%d]", part.name, i), Reason: err.Error()}
			}
			*part.into = append(*part.into, p)
		}
	}
	return l, nil
}

// NewEndpoint checks one server address as the file does.
func NewEndpoint(host string, port int, tls string) (Endpoint, error) {
	host = strings.TrimSpace(host)
	switch {
	case host == "":
		return Endpoint{}, &SettingError{Field: "host", Reason: "required"}
	case strings.IndexFunc(host, unicode.IsSpace) >= 0 || strings.ContainsAny(host, "/@"):
		return Endpoint{}, &SettingError{Field: "host", Reason: fmt.Sprintf("%q is not a host name", host)}
	case port < 1 || port > 65535:
		return Endpoint{}, &SettingError{Field: "port", Reason: "must be between 1 and 65535"}
	}
	mode := TLSMode(tls)
	switch mode {
	case TLS, StartTLS, NoTLS:
	default:
		return Endpoint{}, &SettingError{Field: "tls", Reason: "must be tls, starttls or none"}
	}
	return Endpoint{Host: strings.TrimSuffix(strings.ToLower(host), "."), Port: port, TLS: mode}, nil
}

// NewMailDomain checks a domain a mail server is named for: a domain, or
// *.domain for every subdomain.
func NewMailDomain(domain string) (string, error) {
	p, err := ParsePattern(domain)
	if err != nil {
		return "", err
	}
	if strings.Contains(p.text, "@") || p.text == "*" {
		return "", fmt.Errorf("%q is not a domain", domain)
	}
	return p.text, nil
}

// NewWebmailAddress checks the webmail address the admin app sets: an
// absolute https address, or http for localhost only, with no path.
func NewWebmailAddress(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("must be an address like https://mail.example.com")
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && (host == "localhost" || strings.HasSuffix(host, ".localhost")):
	default:
		return "", errors.New("must be https (http only for localhost)")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// NewAdminHosts checks the admin app's hosts as the file does: names in lower
// case without a trailing dot, or IP addresses, no repeats.
func NewAdminHosts(hosts []string) ([]string, error) {
	out := []string{}
	for i, h := range hosts {
		host, ok := adminHost(h, "/:@ \t*")
		if !ok {
			return nil, &SettingError{Key: KeyAdminHosts, Field: fmt.Sprintf("hosts[%d]", i), Reason: fmt.Sprintf("%q must be a host name such as admin.example.com or an IP address", h)}
		}
		if !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out, nil
}

// NewSystemMail checks the sender of Eigenpost's own mail: the From address
// (a bare address or "Name <address>"), its submission server and the
// username it signs in with ("" sends without signing in).
func NewSystemMail(from string, server Endpoint, username string) (SystemMail, error) {
	from = strings.TrimSpace(from)
	if _, err := mail.ParseAddress(from); err != nil {
		return SystemMail{}, &SettingError{Key: KeySystemMail, Field: "address", Reason: "is not a mail address"}
	}
	return SystemMail{From: from, Server: server, Username: strings.TrimSpace(username)}, nil
}

// NewInvitationMail checks the sender of invitation mail, which goes out
// through the system mail's server: its From address and the username it
// signs in with ("" sends without signing in).
func NewInvitationMail(from, username string) (InvitationMail, error) {
	from = strings.TrimSpace(from)
	if _, err := mail.ParseAddress(from); err != nil {
		return InvitationMail{}, &SettingError{Key: KeySystemMail, Field: "invitations.address", Reason: "is not a mail address"}
	}
	return InvitationMail{From: from, Username: strings.TrimSpace(username)}, nil
}
