package calendar

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
)

// AppleProfile is a configuration profile (.mobileconfig) that sets up the account's
// calendar on an iPhone or a Mac: one CalDAV account with the server and user name, and no
// password, which the device asks for. Its identifiers and UUIDs come from the account id,
// so installing it again replaces it rather than adding a second.
func (c *Client) AppleProfile() ([]byte, error) {
	server, err := url.Parse(c.sync.URL)
	if err != nil || server.Hostname() == "" {
		return nil, fmt.Errorf("calendar: the server address doesn't read: %q", c.sync.URL)
	}
	useSSL := server.Scheme == "https"
	port := 443
	if !useSSL {
		port = 80
	}
	if p := server.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil {
			return nil, fmt.Errorf("calendar: the server's port doesn't read: %q", p)
		}
	}
	// The principal is a path on the server; the phone reaches it where it reaches the
	// calendars, which needn't be where Eigenpost does.
	principal := c.sync.URL
	if c.principal != "" {
		principal = server.ResolveReference(&url.URL{Path: c.principal}).String()
	}
	name := c.me
	if name == "" {
		name = c.sync.Username
	}
	// A stored name kept from before the rename: a phone replaces an installed profile only
	// when the identifier matches.
	identifier := "imapio.calendar." + c.accountID

	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
<key>PayloadContent</key>
<array>
<dict>
`)
	for _, kv := range []struct {
		key   string
		value any
	}{
		{"CalDAVAccountDescription", name},
		{"CalDAVHostName", server.Hostname()},
		{"CalDAVPort", port},
		{"CalDAVPrincipalURL", principal},
		{"CalDAVUseSSL", useSSL},
		{"CalDAVUsername", c.sync.Username},
		{"PayloadDisplayName", name},
		{"PayloadIdentifier", identifier + ".caldav"},
		{"PayloadType", "com.apple.caldav.account"},
		{"PayloadUUID", stableUUID(c.accountID, "caldav")},
		{"PayloadVersion", 1},
	} {
		if err := plistEntry(&b, kv.key, kv.value); err != nil {
			return nil, err
		}
	}
	b.WriteString("</dict>\n</array>\n")
	for _, kv := range []struct {
		key   string
		value any
	}{
		{"PayloadDisplayName", name},
		{"PayloadIdentifier", identifier},
		{"PayloadType", "Configuration"},
		{"PayloadUUID", stableUUID(c.accountID, "profile")},
		{"PayloadVersion", 1},
	} {
		if err := plistEntry(&b, kv.key, kv.value); err != nil {
			return nil, err
		}
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes(), nil
}

// plistEntry writes one key and its value, escaped.
func plistEntry(b *bytes.Buffer, key string, value any) error {
	b.WriteString("<key>")
	if err := xml.EscapeText(b, []byte(key)); err != nil {
		return err
	}
	b.WriteString("</key>\n")
	switch v := value.(type) {
	case string:
		b.WriteString("<string>")
		if err := xml.EscapeText(b, []byte(v)); err != nil {
			return err
		}
		b.WriteString("</string>\n")
	case int:
		fmt.Fprintf(b, "<integer>%d</integer>\n", v)
	case bool:
		if v {
			b.WriteString("<true/>\n")
		} else {
			b.WriteString("<false/>\n")
		}
	default:
		return fmt.Errorf("calendar: a profile value of type %T", value)
	}
	return nil
}

// stableUUID is a UUID made from the account id and what it names: the same every time.
// Its seed is a stored name kept from before the rename, so installed profiles keep their UUIDs.
func stableUUID(accountID, role string) string {
	sum := sha256.Sum256([]byte("imapio calendar profile\x00" + accountID + "\x00" + role))
	b := sum[:16]
	// Marked as a name-based UUID (version 5, RFC 4122 variant).
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// DAVx5Link is the link that opens DAVx5, the Android CalDAV app, at its login with the
// server and user name filled in: davx5://, the escaped user name, @, then the address's
// host and path. The password is left for the person to type.
func (s Sync) DAVx5Link() (string, error) {
	server, err := url.Parse(s.URL)
	if err != nil || server.Host == "" {
		return "", fmt.Errorf("calendar: the server address doesn't read: %q", s.URL)
	}
	// url.User escapes the @ of an address used as the user name, so it can't be read as
	// the end of the user name.
	link := url.URL{Scheme: "davx5", User: url.User(s.Username), Host: server.Host, Path: server.Path, RawPath: server.RawPath}
	return link.String(), nil
}
