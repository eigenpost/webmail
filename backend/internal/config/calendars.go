package config

import (
	"net/url"
	"strings"
)

// Calendars says where a mail server keeps people's calendars.
type Calendars struct {
	// URL is the server's CalDAV address, such as https://mail.example.com/dav/cal/.
	URL string
}

type rawCalendars struct {
	Type yString `yaml:"type"`
	URL  yString `yaml:"url"`
}

// CalendarsCalDAV is the only kind of calendar server Eigenpost reads.
const CalendarsCalDAV = "caldav"

func buildCalendars(key string, r *rawCalendars) (*Calendars, error) {
	if r == nil {
		return nil, nil
	}
	if r.Type.val != CalendarsCalDAV {
		return nil, fieldErr(key+".type", r.Type.line, "%q must be %s", r.Type.val, CalendarsCalDAV)
	}
	address, err := parseCalendarsURL(key+".url", r.URL)
	if err != nil {
		return nil, err
	}
	return &Calendars{URL: address}, nil
}

// parseCalendarsURL checks a CalDAV address. The password is sent there, so
// it must be a plain http or https address with no sign-in of its own.
func parseCalendarsURL(key string, v yString) (string, error) {
	address := strings.TrimSpace(v.val)
	u, err := url.Parse(address)
	if !v.set || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fieldErr(key, v.line, "%q must be an address like https://mail.example.com/dav/cal/", v.val)
	}
	return address, nil
}

// CalendarHost reports whether host is the host of a CalDAV address the
// operator file names: a `servers` entry's `calendars` or the bundled
// server's. Like TrustedHost, such a host may be on a private network; any
// other calendar server is reached through the guarded dialer. The
// comparison ignores case, surrounding space and a trailing dot. A nil
// Config names none.
func (c *Config) CalendarHost(host string) bool {
	if c == nil {
		return false
	}
	h := normalHost(host)
	if h == "" {
		return false
	}
	named := func(address string) bool {
		u, err := url.Parse(address)
		return err == nil && normalHost(u.Hostname()) == h
	}
	for _, e := range c.servers {
		if e.server.Calendars != nil && named(e.server.Calendars.URL) {
			return true
		}
	}
	return c.bundled != nil && named(c.bundled.CalendarsURL)
}

// ClientAddressHost reports whether calendar requests to host may name the person they are
// made for: host is a mail host, or the `calendars` address's host, of a server entry with
// proxyProtocol. That setting says the server trusts Eigenpost with its visitors' addresses;
// no other server is told them.
func (c *Config) ClientAddressHost(host string) bool {
	if c == nil {
		return false
	}
	if c.ProxyProtocolHost(host) {
		return true
	}
	h := normalHost(host)
	if h == "" {
		return false
	}
	for _, s := range c.allServers() {
		if !s.ProxyProtocol || s.Calendars == nil {
			continue
		}
		if u, err := url.Parse(s.Calendars.URL); err == nil && normalHost(u.Hostname()) == h {
			return true
		}
	}
	return false
}
