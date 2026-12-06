package config

import (
	"strings"
	"testing"
)

const calendarsServers = `
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
`

// The configuration half of the calendar discovery vectors: where a servers
// entry and the bundled server say their CalDAV server is.
func TestCalendarsServersEntry(t *testing.T) {
	c, err := Parse([]byte(calendarsServers + `    calendars: {type: caldav, url: "https://cal.example.com/dav/"}` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	s, ok := c.ServerFor("example.com")
	if !ok || s.Calendars == nil || s.Calendars.URL != "https://cal.example.com/dav/" {
		t.Fatalf("Calendars = %+v", s.Calendars)
	}
	if !c.CalendarHost("Cal.Example.com.") {
		t.Error("the named calendar host isn't trusted")
	}
	if c.CalendarHost("mail.example.net") {
		t.Error("an unnamed host is trusted")
	}

	plain, err := Parse([]byte(calendarsServers))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := plain.ServerFor("example.com"); s.Calendars != nil {
		t.Errorf("an entry without calendars has %+v", s.Calendars)
	}
}

func TestCalendarsInvalid(t *testing.T) {
	for _, bad := range []string{
		`{type: webcal, url: "https://cal.example.com/dav/"}`,
		`{type: caldav, url: "ftp://cal.example.com/dav/"}`,
		`{type: caldav, url: "https://alice:secret@cal.example.com/dav/"}`,
		`{type: caldav}`,
	} {
		_, err := Parse([]byte(calendarsServers + "    calendars: " + bad + "\n"))
		if err == nil || !strings.Contains(err.Error(), "servers[0].calendars") {
			t.Errorf("%s: %v, want an error naming servers[0].calendars", bad, err)
		}
	}
}

func TestCalendarsBundled(t *testing.T) {
	const block = `
bundled:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  admin: "http://mail.example.com:1080/admin/"
  adminPasswordFile: mox-admin
`
	tests := []struct {
		name, extra, want, host string
	}{
		{"admin's origin by default", "", "http://mail.example.com:1080/dav/cal/", "mail.example.com"},
		{"named", "  calendars: \"http://mox:1080/dav/cal/\"\n", "http://mox:1080/dav/cal/", "mox"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Parse([]byte(block + tt.extra))
			if err != nil {
				t.Fatal(err)
			}
			b, _ := c.Bundled()
			if b.CalendarsURL != tt.want {
				t.Errorf("CalendarsURL = %q, want %q", b.CalendarsURL, tt.want)
			}
			if !c.CalendarHost(tt.host) {
				t.Errorf("%s isn't trusted", tt.host)
			}
		})
	}
	if _, err := Parse([]byte(block + "  calendars: \"mox:1080\"\n")); err == nil || !strings.Contains(err.Error(), "bundled.calendars") {
		t.Errorf("a bad bundled.calendars: %v, want an error naming it", err)
	}
}
