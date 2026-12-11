package config

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Bundled is the mail server installed beside Eigenpost: where its mailboxes are
// read and sent from, and where its administration interface answers on the
// private network.
type Bundled struct {
	IMAP Endpoint
	SMTP Endpoint
	// Sieve is its ManageSieve server, nil when it offers none: its accounts
	// then have no filters or auto-reply.
	Sieve *Endpoint
	// AdminURL is the administration interface's address, such as
	// http://mox:1080/admin/, always ending in a slash.
	AdminURL          string
	AdminPasswordFile string
	// CalendarsURL is its CalDAV listener, such as http://mox:1080/dav/cal/:
	// the file's `calendars`, else the administration interface's scheme and
	// host with /dav/cal/, where mox serves it.
	CalendarsURL string
	// AdminPassword is read from AdminPasswordFile when the file is loaded
	// (Load); empty in a configuration from Parse, which reads no files.
	AdminPassword Secret
	// Identity is its identity service, nil without one: mailboxes on it then
	// keep their stored password.
	Identity *Identity
}

// Identity is the bundled server's identity service, where Eigenpost trades a
// mailbox's password for tokens as the client ClientID. Its secret comes from
// the environment, never the file.
type Identity struct {
	// URL is the service's address, such as
	// https://mail.example.com:1443/identity/, always ending in a slash.
	URL      string
	ClientID string
}

// identityClientID is what the mail server accepts as a client id.
var identityClientID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// Secret is a value that must never reach a log: printed with any verb it
// shows a placeholder. Convert it to a string only where it is used.
type Secret string

func (Secret) String() string { return "[secret]" }

// GoString hides the value from %#v too.
func (Secret) GoString() string { return "[secret]" }

// Bundled returns the bundled mail server, or false when there is none.
func (c *Config) Bundled() (Bundled, bool) {
	if c == nil || c.bundled == nil {
		return Bundled{}, false
	}
	return *c.bundled, true
}

type rawBundled struct {
	IMAP              *rawEndpoint `yaml:"imap"`
	SMTP              *rawEndpoint `yaml:"smtp"`
	Sieve             *rawEndpoint `yaml:"sieve"`
	Admin             yString      `yaml:"admin"`
	AdminPasswordFile yString      `yaml:"adminPasswordFile"`
	Calendars         yString      `yaml:"calendars"`
	Identity          *rawIdentity `yaml:"identity"`
}

type rawIdentity struct {
	URL      yString `yaml:"url"`
	ClientID yString `yaml:"clientId"`
}

// buildBundled requires every key once the block is there: a server Eigenpost can
// read mail from but not administer, or the reverse, would only fail later, in
// front of someone.
func buildBundled(r *rawBundled) (*Bundled, error) {
	if r == nil {
		return nil, nil
	}
	imap, err := buildEndpoint("bundled.imap", r.IMAP)
	if err != nil {
		return nil, err
	}
	smtp, err := buildEndpoint("bundled.smtp", r.SMTP)
	if err != nil {
		return nil, err
	}
	sieve, err := buildOptionalEndpoint("bundled.sieve", r.Sieve)
	if err != nil {
		return nil, err
	}
	admin := strings.TrimSpace(r.Admin.val)
	if admin == "" {
		return nil, fieldErr("bundled.admin", r.Admin.line, "required")
	}
	u, err := url.Parse(admin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fieldErr("bundled.admin", r.Admin.line, "%q must be an address like http://mox:1080/admin/", admin)
	}
	if !strings.HasSuffix(admin, "/") {
		admin += "/"
	}
	file := strings.TrimSpace(r.AdminPasswordFile.val)
	if file == "" {
		return nil, fieldErr("bundled.adminPasswordFile", r.AdminPasswordFile.line, "required")
	}
	calendars := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/dav/cal/"}).String()
	if r.Calendars.set {
		if calendars, err = parseCalendarsURL("bundled.calendars", r.Calendars); err != nil {
			return nil, err
		}
	}
	identity, err := buildIdentity(r.Identity)
	if err != nil {
		return nil, err
	}
	return &Bundled{IMAP: imap, SMTP: smtp, Sieve: sieve, AdminURL: admin, AdminPasswordFile: file, CalendarsURL: calendars, Identity: identity}, nil
}

// buildIdentity checks the identity service's address as the administration
// interface's is checked, and the client id as the mail server takes it.
func buildIdentity(r *rawIdentity) (*Identity, error) {
	if r == nil {
		return nil, nil
	}
	address := strings.TrimSpace(r.URL.val)
	if address == "" {
		return nil, fieldErr("bundled.identity.url", r.URL.line, "required")
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fieldErr("bundled.identity.url", r.URL.line, "%q must be an address like https://mail.example.com:1443/identity/", address)
	}
	if !strings.HasSuffix(address, "/") {
		address += "/"
	}
	id := strings.TrimSpace(r.ClientID.val)
	if id == "" {
		return nil, fieldErr("bundled.identity.clientId", r.ClientID.line, "required")
	}
	if !identityClientID.MatchString(id) {
		return nil, fieldErr("bundled.identity.clientId", r.ClientID.line, "%q must be lower-case letters, digits and dashes, at most 64", id)
	}
	return &Identity{URL: address, ClientID: id}, nil
}

// loadBundledPassword reads the administration password, relative to dir, so a
// missing or empty file stops the start rather than the first dashboard call.
// Errors name the setting and the file, never what is in it.
func (c *Config) loadBundledPassword(dir string) error {
	if c.bundled == nil {
		return nil
	}
	path := c.bundled.AdminPasswordFile
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fieldErr("bundled.adminPasswordFile", 0, "can't be read: %v", err)
	}
	password := bytes.TrimSpace(data)
	if len(password) == 0 {
		return fieldErr("bundled.adminPasswordFile", 0, "%s is empty", path)
	}
	c.bundled.AdminPassword = Secret(password)
	return nil
}

// bundledHost reports whether h, already normalised, is the bundled server's
// IMAP, SMTP, ManageSieve or identity service host: it sits on the private
// network, so TrustedHost must let connections to it through.
func (c *Config) bundledHost(h string) bool {
	if c.bundled == nil {
		return false
	}
	if c.bundled.Sieve != nil && normalHost(c.bundled.Sieve.Host) == h {
		return true
	}
	if c.bundled.Identity != nil {
		if u, err := url.Parse(c.bundled.Identity.URL); err == nil && normalHost(u.Hostname()) == h {
			return true
		}
	}
	return normalHost(c.bundled.IMAP.Host) == h || normalHost(c.bundled.SMTP.Host) == h
}
