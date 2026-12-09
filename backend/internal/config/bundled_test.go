package config

import (
	"fmt"
	"strings"
	"testing"
)

const bundledYAML = `
bundled:
  imap: {host: "Mox", port: 1143, tls: "none"}
  smtp: {host: "mox", port: 1587, tls: "none"}
  admin: "http://mox:1080/admin"
  adminPasswordFile: mox-admin
`

func TestBundledLoad(t *testing.T) {
	path := writeProviderConfig(t, bundledYAML, map[string]string{"mox-admin": "  admin-secret-1\n"})
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	b, ok := c.Bundled()
	if !ok {
		t.Fatal("no bundled server")
	}
	want := Bundled{
		IMAP:              Endpoint{Host: "mox", Port: 1143, TLS: NoTLS},
		SMTP:              Endpoint{Host: "mox", Port: 1587, TLS: NoTLS},
		AdminURL:          "http://mox:1080/admin/",
		AdminPasswordFile: "mox-admin",
		AdminPassword:     "admin-secret-1",
		CalendarsURL:      "http://mox:1080/dav/cal/",
	}
	if b != want {
		t.Errorf("Bundled() = %+v, want %+v", b, want)
	}
	if !c.TrustedHost("mox") || !c.TrustedHost("MOX.") {
		t.Error("the bundled host isn't trusted")
	}
	if c.TrustedHost("mail.example.com") {
		t.Error("an unnamed host is trusted")
	}
}

// A bundled server that names its ManageSieve endpoint offers it, and its host
// is trusted like the others.
func TestBundledSieve(t *testing.T) {
	c, err := Parse([]byte(bundledYAML + "  sieve: {host: \"sieve.mox\", port: 4190, tls: \"none\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := c.Bundled()
	if b.Sieve == nil || *b.Sieve != (Endpoint{Host: "sieve.mox", Port: 4190, TLS: NoTLS}) {
		t.Errorf("Sieve = %+v", b.Sieve)
	}
	if !c.TrustedHost("sieve.mox") {
		t.Error("the bundled sieve host isn't trusted")
	}
	if _, err := Parse([]byte(bundledYAML + "  sieve: {host: mox, port: 4190}\n")); err == nil || !strings.Contains(err.Error(), "bundled.sieve.tls") {
		t.Errorf("sieve without tls: %v, want an error naming bundled.sieve.tls", err)
	}
}

func TestBundledAbsent(t *testing.T) {
	c, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Bundled(); ok {
		t.Error("a bundled server in an empty file")
	}
	var nilConfig *Config
	if _, ok := nilConfig.Bundled(); ok {
		t.Error("a nil config has a bundled server")
	}
}

// Parse reads no files, so the password stays empty until Load.
func TestBundledParseReadsNoFile(t *testing.T) {
	c, err := Parse([]byte(bundledYAML))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := c.Bundled(); b.AdminPassword != "" {
		t.Error("Parse read the password file")
	}
}

func TestBundledHalfSet(t *testing.T) {
	full := map[string]string{
		"imap":              `imap: {host: "mox", port: 1143, tls: "none"}`,
		"smtp":              `smtp: {host: "mox", port: 1587, tls: "none"}`,
		"admin":             `admin: "http://mox:1080/admin/"`,
		"adminPasswordFile": `adminPasswordFile: mox-admin`,
	}
	for missing := range full {
		t.Run(missing, func(t *testing.T) {
			var lines []string
			for key, line := range full {
				if key != missing {
					lines = append(lines, "  "+line)
				}
			}
			_, err := Parse([]byte("bundled:\n" + strings.Join(lines, "\n") + "\n"))
			if err == nil || !strings.Contains(err.Error(), "bundled."+missing) {
				t.Errorf("without %s: %v, want an error naming bundled.%s", missing, err, missing)
			}
		})
	}
}

func TestBundledInvalid(t *testing.T) {
	for _, tc := range []struct{ admin, key string }{
		{"mox:1080", "bundled.admin"},
		{"ftp://mox/admin/", "bundled.admin"},
		{"http://user:pass@mox:1080/admin/", "bundled.admin"},
		{"http://mox:1080/admin/?x=1", "bundled.admin"},
	} {
		yaml := fmt.Sprintf("bundled:\n  imap: {host: mox, port: 1143, tls: none}\n  smtp: {host: mox, port: 1587, tls: none}\n  admin: %q\n  adminPasswordFile: f\n", tc.admin)
		if _, err := Parse([]byte(yaml)); err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Errorf("admin %q: %v, want an error naming %s", tc.admin, err, tc.key)
		}
	}
	if _, err := Parse([]byte("bundled:\n  unknown: 1\n")); err == nil {
		t.Error("an unknown key was accepted")
	}
}

func TestBundledPasswordFile(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"missing": nil,
		"empty":   {"mox-admin": " \n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeProviderConfig(t, bundledYAML, files))
			if err == nil || !strings.Contains(err.Error(), "bundled.adminPasswordFile") {
				t.Errorf("Load: %v, want an error naming bundled.adminPasswordFile", err)
			}
		})
	}
}

// However the bundled settings are printed, the password stays out.
func TestBundledPasswordNeverPrinted(t *testing.T) {
	c, err := Load(writeProviderConfig(t, bundledYAML, map[string]string{"mox-admin": "admin-secret-1"}))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := c.Bundled()
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if out := fmt.Sprintf(verb, b); strings.Contains(out, "admin-secret-1") || strings.Contains(out, fmt.Sprintf("%x", "admin-secret-1")) {
			t.Errorf("%s shows the password: %s", verb, out)
		}
	}
	if string(b.AdminPassword) != "admin-secret-1" {
		t.Error("the password isn't there to use")
	}
}

// The identity service is optional; its address is checked like the
// administration interface's, its client id as the mail server takes it, and
// its host is trusted like the mail hosts.
func TestBundledIdentity(t *testing.T) {
	c, err := Parse([]byte(bundledYAML + "  identity: {url: \"https://id.mox:1443/identity\", clientId: \"eigenpost-webmail\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := c.Bundled()
	if b.Identity == nil || *b.Identity != (Identity{URL: "https://id.mox:1443/identity/", ClientID: "eigenpost-webmail"}) {
		t.Errorf("Identity = %+v", b.Identity)
	}
	if !c.TrustedHost("id.mox") {
		t.Error("the identity service's host isn't trusted")
	}

	without, err := Parse([]byte(bundledYAML))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := without.Bundled(); b.Identity != nil {
		t.Errorf("Identity without the key = %+v", b.Identity)
	}

	for _, tc := range []struct{ block, key string }{
		{`{clientId: "eigenpost-webmail"}`, "bundled.identity.url"},
		{`{url: "mox:1443/identity/", clientId: "eigenpost-webmail"}`, "bundled.identity.url"},
		{`{url: "https://user@mox/identity/", clientId: "eigenpost-webmail"}`, "bundled.identity.url"},
		{`{url: "https://mox/identity/"}`, "bundled.identity.clientId"},
		{`{url: "https://mox/identity/", clientId: "Eigenpost Webmail"}`, "bundled.identity.clientId"},
	} {
		_, err := Parse([]byte(bundledYAML + "  identity: " + tc.block + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Errorf("identity %s: err = %v, want one naming %s", tc.block, err, tc.key)
		}
	}
}
