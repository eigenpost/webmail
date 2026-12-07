package calendar_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// plistValue is a property list value as the test reads it: a string, an int, a bool, a
// dict or an array.
type plistValue any

// readPlist parses a property list with encoding/xml, as a device would read its values.
func readPlist(t *testing.T, data []byte) map[string]plistValue {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	var parse func(start xml.StartElement) plistValue
	parse = func(start xml.StartElement) plistValue {
		switch start.Name.Local {
		case "dict":
			out := map[string]plistValue{}
			key := ""
			for {
				tok, err := dec.Token()
				if err != nil {
					t.Fatalf("dict: %v", err)
				}
				switch el := tok.(type) {
				case xml.StartElement:
					if el.Name.Local == "key" {
						var k string
						if err := dec.DecodeElement(&k, &el); err != nil {
							t.Fatal(err)
						}
						key = k
						continue
					}
					out[key] = parse(el)
				case xml.EndElement:
					return out
				}
			}
		case "array":
			var out []plistValue
			for {
				tok, err := dec.Token()
				if err != nil {
					t.Fatalf("array: %v", err)
				}
				switch el := tok.(type) {
				case xml.StartElement:
					out = append(out, parse(el))
				case xml.EndElement:
					return out
				}
			}
		case "true", "false":
			if err := dec.Skip(); err != nil {
				t.Fatal(err)
			}
			return start.Name.Local == "true"
		default:
			var s string
			if err := dec.DecodeElement(&s, &start); err != nil {
				t.Fatal(err)
			}
			if start.Name.Local == "integer" {
				n := 0
				for _, r := range s {
					n = n*10 + int(r-'0')
				}
				return n
			}
			return s
		}
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			t.Fatal("no dict in the property list")
		}
		if err != nil {
			t.Fatal(err)
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "dict" {
			return parse(el).(map[string]plistValue)
		}
	}
}

func TestAppleProfile(t *testing.T) {
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	a := account(srv.Endpoint())
	a.Address = `alice+<cal>&co@example.com`
	c, err := svc.Open(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	data, err := c.AppleProfile()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(caldavtest.Password)) {
		t.Fatal("the profile holds the password")
	}
	top := readPlist(t, data)
	payloads := top["PayloadContent"].([]plistValue)
	if len(payloads) != 1 {
		t.Fatalf("%d payloads, want one", len(payloads))
	}
	p := payloads[0].(map[string]plistValue)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]plistValue{
		"PayloadType":              "com.apple.caldav.account",
		"CalDAVHostName":           "127.0.0.1",
		"CalDAVPort":               mustPort(t, u.Port()),
		"CalDAVUseSSL":             false,
		"CalDAVPrincipalURL":       srv.URL + caldavtest.Principal,
		"CalDAVUsername":           caldavtest.User,
		"CalDAVAccountDescription": `alice+<cal>&co@example.com`,
		"PayloadVersion":           1,
	}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s = %#v, want %#v", k, p[k], v)
		}
	}
	if _, ok := p["CalDAVPassword"]; ok {
		t.Error("the profile sets a password")
	}
	if top["PayloadType"] != "Configuration" || top["PayloadVersion"] != 1 {
		t.Errorf("profile = %v", top)
	}
	// The identifiers are stored names kept from before the rename: a phone replaces an
	// installed profile only when they match.
	if top["PayloadIdentifier"] != "imapio.calendar.acc1" || p["PayloadIdentifier"] != "imapio.calendar.acc1.caldav" {
		t.Errorf("identifiers %q and %q, want imapio.calendar.acc1 and imapio.calendar.acc1.caldav", top["PayloadIdentifier"], p["PayloadIdentifier"])
	}
	// The UUIDs come from a stored seed too, so a reinstalled profile replaces the old one.
	if top["PayloadUUID"] != "F711CC3A-BE8A-5442-B84A-DEB05FAF89EE" {
		t.Errorf("profile UUID %q changed", top["PayloadUUID"])
	}
	uuid := strings.ToUpper(p["PayloadUUID"].(string))
	if len(uuid) != 36 || uuid == top["PayloadUUID"] {
		t.Errorf("payload UUID %q, profile UUID %q", uuid, top["PayloadUUID"])
	}

	// Made again, the profile is the same, so installing it again replaces it.
	again, err := c.AppleProfile()
	if err != nil || !bytes.Equal(again, data) {
		t.Error("the profile changed between two downloads")
	}
	a.ID = "acc2"
	other, err := svc.Open(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	otherData, err := other.AppleProfile()
	if err != nil {
		t.Fatal(err)
	}
	if readPlist(t, otherData)["PayloadUUID"] == top["PayloadUUID"] {
		t.Error("two accounts' profiles share a UUID")
	}
}

func mustPort(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			t.Fatalf("port %q", s)
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// A phone can't reach a server's private listener: it is given the same path over HTTPS at
// the mail host, and the profile names that origin, the principal included.
func TestPhoneURL(t *testing.T) {
	for _, tc := range []struct{ private, host, want string }{
		{"http://mox:1080/dav/cal/", "mail.example.com", "https://mail.example.com/dav/cal/"},
		{"http://mail.example.test:1080/dav/cal/", "mail.example.test", "https://mail.example.test/dav/cal/"},
		{"https://mox:8443", "mail.example.com", "https://mail.example.com/"},
		{"http://mox:1080/dav/cal/", "", ""},
	} {
		if got := calendar.PhoneURL(tc.private, tc.host); got != tc.want {
			t.Errorf("PhoneURL(%q, %q) = %q, want %q", tc.private, tc.host, got, tc.want)
		}
	}
}

func TestAppleProfilePhoneURL(t *testing.T) {
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	a := account(srv.Endpoint())
	a.PhoneURL = calendar.PhoneURL(srv.Endpoint(), "mail.example.com")
	c, err := svc.Open(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := c.Sync().URL, "https://mail.example.com"+caldavtest.Prefix+"/"; got != want {
		t.Errorf("sync URL %q, want %q", got, want)
	}
	data, err := c.AppleProfile()
	if err != nil {
		t.Fatal(err)
	}
	p := readPlist(t, data)["PayloadContent"].([]plistValue)[0].(map[string]plistValue)
	want := map[string]plistValue{
		"CalDAVHostName":     "mail.example.com",
		"CalDAVPort":         443,
		"CalDAVUseSSL":       true,
		"CalDAVPrincipalURL": "https://mail.example.com" + caldavtest.Principal,
	}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s = %#v, want %#v", k, p[k], v)
		}
	}

	// Without a phone address, phones get the address Eigenpost uses.
	plain, err := svc.Open(context.Background(), account(srv.Endpoint()))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.Sync().URL; got != srv.Endpoint() {
		t.Errorf("sync URL %q, want %q", got, srv.Endpoint())
	}
}

// The contract's vectors for the DAVx5 link.
func TestDAVx5Link(t *testing.T) {
	for _, tc := range []struct {
		sync calendar.Sync
		want string
	}{
		{calendar.Sync{URL: "https://mail.example.com/dav/cal/", Username: "alice@example.com"}, "davx5://alice%40example.com@mail.example.com/dav/cal/"},
		{calendar.Sync{URL: "https://cal.example.org:8443/dav/", Username: "bob"}, "davx5://bob@cal.example.org:8443/dav/"},
	} {
		got, err := tc.sync.DAVx5Link()
		if err != nil || got != tc.want {
			t.Errorf("%+v: %q, %v, want %q", tc.sync, got, err, tc.want)
		}
	}
	if _, err := (calendar.Sync{URL: "not an address", Username: "bob"}).DAVx5Link(); err == nil {
		t.Error("an address without a host made a link")
	}
}
