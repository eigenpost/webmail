package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var defaultLimits = Limits{
	SignIn:    Limit{Attempts: 5, Window: 15 * time.Minute},
	TwoFactor: Limit{Attempts: 5, Window: 15 * time.Minute},
}

func TestLoadEmptyPathIsOpen(t *testing.T) {
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	if c.SignInRestricted() {
		t.Error("SignInRestricted() = true, want false")
	}
	if !c.SignInAllowed("anyone@example.net") || !c.AddAccountAllowed("anyone@example.net") {
		t.Error("open config refused an address")
	}
	if _, ok := c.ServerFor("example.com"); ok {
		t.Error("ServerFor on an open config returned a server")
	}
	if got := c.Limits(); got != defaultLimits {
		t.Errorf("Limits() = %+v, want %+v", got, defaultLimits)
	}
	if got := c.TrustedProxies(); len(got) != 0 {
		t.Errorf("TrustedProxies() = %v, want none", got)
	}
	if w := c.Warnings(); len(w) != 1 || !strings.Contains(w[0], "sign-in is open") {
		t.Errorf("Warnings() = %q, want the open sign-in warning", w)
	}
}

func TestLoadExampleFile(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "eigenpost.example.yaml"))
	if err != nil {
		t.Fatalf("Load example: %v", err)
	}
	if !c.SignInRestricted() {
		t.Error("example: sign-in should be restricted")
	}
	for addr, want := range map[string]bool{
		"alice@example.com":      true,
		"bob@example.com":        false,
		"erin@sales.example.net": true,
		"alice@example.org":      true,
		"carol@example.org":      false,
	} {
		if got := c.SignInAllowed(addr); got != want {
			t.Errorf("example SignInAllowed(%q) = %v, want %v", addr, got, want)
		}
	}
	if c.AddAccountAllowed("dave@biz.example") || !c.AddAccountAllowed("alice@example.org") {
		t.Error("example add-account lists wrong")
	}
	s, ok := c.ServerFor("Sales.Example.NET")
	want := Server{
		IMAP:     Endpoint{Host: "mail.example.com", Port: 993, TLS: TLS},
		SMTP:     Endpoint{Host: "mail.example.com", Port: 465, TLS: TLS},
		Sieve:    &Endpoint{Host: "mail.example.com", Port: 4190, TLS: StartTLS},
		Username: UsernameEmail,
	}
	if !ok || !reflect.DeepEqual(s, want) {
		t.Errorf("ServerFor(sales.example.net) = %+v, %v; want %+v", s, ok, want)
	}
	s, ok = c.ServerFor("example.org")
	wantDef := Server{
		IMAP:      Endpoint{Host: "mail.example.com", Port: 993, TLS: TLS},
		SMTP:      Endpoint{Host: "mail.example.com", Port: 587, TLS: StartTLS},
		Username:  UsernameEmail,
		IsDefault: true,
	}
	if !ok || !reflect.DeepEqual(s, wantDef) {
		t.Errorf("ServerFor(example.org) = %+v, %v; want default %+v", s, ok, wantDef)
	}
	if got := c.Limits(); got != defaultLimits {
		t.Errorf("Limits() = %+v", got)
	}
	if got := c.TrustedProxies(); !reflect.DeepEqual(got, []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}) {
		t.Errorf("TrustedProxies() = %v", got)
	}
	if w := c.Warnings(); len(w) != 0 {
		t.Errorf("Warnings() = %q, want none", w)
	}
}

func TestLoadDevFile(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "eigenpost.dev.yaml"))
	if err != nil {
		t.Fatalf("Load dev: %v", err)
	}
	if !c.SignInAllowed("test@example.com") || c.SignInAllowed("test@localhost") {
		t.Error("dev: sign-in lists wrong")
	}
	s, ok := c.ServerFor("example.com")
	want := Server{
		IMAP:     Endpoint{Host: "greenmail", Port: 3143, TLS: NoTLS},
		SMTP:     Endpoint{Host: "greenmail", Port: 3025, TLS: NoTLS},
		Sieve:    &Endpoint{Host: "dovecot", Port: 4190, TLS: NoTLS},
		Username: UsernameLocalPart,
	}
	if !ok || !reflect.DeepEqual(s, want) {
		t.Errorf("dev ServerFor(example.com) = %+v, %v; want %+v", s, ok, want)
	}
	if _, ok := c.ServerFor("example.net"); ok {
		t.Error("dev: no default, but example.net got a server")
	}
	// The dev mox is reached over TLS only, as a real install is.
	if b, ok := c.Bundled(); !ok || b.AdminURL != "https://mox:1443/admin/" || b.CalendarsURL != "https://mox:1443/dav/cal/" || b.AdminPassword != "moxadmin" ||
		b.IMAP.TLS != StartTLS || b.SMTP.TLS != StartTLS || b.Sieve == nil || b.Sieve.TLS != StartTLS {
		t.Errorf("dev: bundled = %+v, %v", b, ok)
	}
}

func TestServerForOrder(t *testing.T) {
	c := mustParse(t, `
servers:
  - domains: ["*.example.com"]
    imap: {host: imap-a.example.com, port: 993, tls: tls}
    smtp: {host: smtp-a.example.com, port: 465, tls: tls}
  - domains: ["mail.example.com", "example.com"]
    imap: {host: imap-b.example.com, port: 143, tls: starttls}
    smtp: {host: smtp-b.example.com, port: 587, tls: starttls}
    username: localpart
`)
	tests := []struct {
		domain string
		host   string
		ok     bool
	}{
		{"mail.example.com", "imap-a.example.com", true}, // first match wins
		{"example.com", "imap-b.example.com", true},
		{" EXAMPLE.com ", "imap-b.example.com", true},
		{"example.org", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		s, ok := c.ServerFor(tt.domain)
		if ok != tt.ok || s.IMAP.Host != tt.host {
			t.Errorf("ServerFor(%q) = %q, %v; want %q, %v", tt.domain, s.IMAP.Host, ok, tt.host, tt.ok)
		}
	}
}

func TestLimitsAndWarnings(t *testing.T) {
	c := mustParse(t, `
signin: {allow: ["example.com"]}
limits:
  signin: {attempts: 0}
  twoFactor: {window: 1h}
`)
	want := Limits{
		SignIn:    Limit{Attempts: 0, Window: 15 * time.Minute},
		TwoFactor: Limit{Attempts: 5, Window: time.Hour},
	}
	if got := c.Limits(); got != want {
		t.Errorf("Limits() = %+v, want %+v", got, want)
	}
	if c.Limits().SignIn.Enabled() || !c.Limits().TwoFactor.Enabled() {
		t.Error("Enabled() wrong")
	}
	w := c.Warnings()
	if len(w) != 1 || !strings.Contains(w[0], "limits.signin") {
		t.Errorf("Warnings() = %q, want only limits.signin", w)
	}

	c = mustParse(t, "limits: {signin: {attempts: 0}, twoFactor: {attempts: 0}}\n")
	if got := len(c.Warnings()); got != 3 {
		t.Errorf("Warnings() = %q, want 3 (open, both limits)", c.Warnings())
	}
}

func TestTrustProxy(t *testing.T) {
	c := mustParse(t, `trustProxy: ["10.1.2.3/8", "192.0.2.7", "2001:db8::/32"]`)
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.0.2.7/32"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
	got := c.TrustedProxies()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TrustedProxies() = %v, want %v", got, want)
	}
	got[0] = netip.Prefix{}
	if c.TrustedProxies()[0] != want[0] {
		t.Error("TrustedProxies() exposes internal state")
	}
}

func TestAccessorsReturnCopies(t *testing.T) {
	c := mustParse(t, `signin: {allow: ["example.com"], block: ["bob@example.com"]}`)
	a := c.SignIn().Allow()
	a[0] = "*"
	if !reflect.DeepEqual(c.SignIn().Allow(), []string{"example.com"}) {
		t.Error("Allow() exposes internal state")
	}
	if c.SignInAllowed("carol@example.org") {
		t.Error("list changed through a returned slice")
	}
	if !reflect.DeepEqual(c.SignIn().Block(), []string{"bob@example.com"}) {
		t.Errorf("Block() = %v", c.SignIn().Block())
	}
}

func TestParseCommentsOnlyIsOpen(t *testing.T) {
	c := mustParse(t, "# nothing yet\n")
	if c.SignInRestricted() {
		t.Error("comment-only file restricted sign-in")
	}
}

func TestParseErrors(t *testing.T) {
	const okServer = `
servers:
  - domains: ["example.com"]
    imap: {host: mail.example.com, port: 993, tls: tls}
    smtp: {host: mail.example.com, port: 465, tls: tls}
`
	tests := []struct {
		name string
		yaml string
		want []string // substrings of the error
	}{
		{"unknown top-level key", "signin: {allow: []}\nsignon: {}\n", []string{"line 2", "field signon not found"}},
		{"unknown nested key", "signin:\n  allow: []\n  deny: []\n", []string{"line 3", "deny"}},
		{"unknown key in servers entry", okServer + "    sieve: {host: x}\n", []string{"sieve"}},
		{"unknown key in default", "default:\n  imap: {host: a, port: 1, tls: tls}\n  smtp: {host: a, port: 1, tls: tls}\n  username: email\n", []string{"username"}},
		{"bad allow entry", "signin:\n  allow: [\"example.com\", \"@example.com\"]\n", []string{"signin.allow[1]", "line 2"}},
		{"bad block entry", "addAccount:\n  block:\n    - \"alice@\"\n", []string{"addAccount.block[0]", "line 3"}},
		{"list entry not a scalar", "signin:\n  allow: [[a]]\n", []string{"line 2"}},
		{"servers no domains", "servers:\n  - imap: {host: a, port: 1, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].domains"}},
		{"servers address in domains", "servers:\n  - domains: [\"alice@example.com\"]\n    imap: {host: a, port: 1, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].domains[0]", "line 2"}},
		{"servers missing smtp", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: 1, tls: tls}\n", []string{"servers[0].smtp", "required"}},
		{"bad tls", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: 1, tls: ssl}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.tls", "line 3", "ssl"}},
		{"missing tls", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: 1}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.tls", "required"}},
		{"missing host", "servers:\n  - domains: [example.com]\n    imap: {port: 1, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.host", "required"}},
		{"bad host", "servers:\n  - domains: [example.com]\n    imap: {host: \"imaps://a\", port: 1, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.host"}},
		{"port zero", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: 0, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.port", "line 3"}},
		{"port too big", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: 1, tls: tls}\n    smtp: {host: a, port: 70000, tls: tls}\n", []string{"servers[0].smtp.port", "line 4"}},
		{"port not a number", "servers:\n  - domains: [example.com]\n    imap: {host: a, port: \"993\", tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"line 3", "whole number"}},
		{"missing port", "servers:\n  - domains: [example.com]\n    imap: {host: a, tls: tls}\n    smtp: {host: a, port: 1, tls: tls}\n", []string{"servers[0].imap.port", "required"}},
		{"bad username", okServer + "    username: address\n", []string{"servers[0].username", "line 6"}},
		{"empty username", okServer + "    username: \"\"\n", []string{"servers[0].username"}},
		{"default missing imap", "default:\n  smtp: {host: a, port: 1, tls: tls}\n", []string{"default.imap", "required"}},
		{"negative attempts", "limits:\n  signin: {attempts: -1}\n", []string{"limits.signin.attempts", "line 2"}},
		{"attempts not a number", "limits:\n  twoFactor: {attempts: many}\n", []string{"line 2", "whole number"}},
		{"bad window", "limits:\n  twoFactor: {window: 15 minutes}\n", []string{"limits.twoFactor.window", "line 2"}},
		{"zero window", "limits:\n  signin: {window: 0s}\n", []string{"limits.signin.window"}},
		{"negative window", "limits:\n  signin: {window: -5m}\n", []string{"limits.signin.window"}},
		{"unknown limit", "limits:\n  login: {attempts: 1}\n", []string{"line 2", "login"}},
		{"bad cidr", "trustProxy: [\"10.0.0.0/33\"]\n", []string{"trustProxy[0]", "line 1"}},
		{"bad proxy", "trustProxy:\n  - proxy.example.com\n", []string{"trustProxy[0]", "line 2"}},
		{"duplicate key", "signin: {allow: []}\nsignin: {block: []}\n", []string{"signin"}},
		{"two documents", "signin: {allow: []}\n---\nsignin: {allow: []}\n", []string{"one YAML document"}},
		{"not a mapping", "- example.com\n", []string{"line 1", "mapping"}},
		{"list instead of a mapping", "signin: [example.com]\n", []string{"line 1", "mapping"}},
		{"syntax error", "signin: {allow: [\n", []string{"yaml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil {
				t.Fatal("Parse: want an error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

func TestLoadErrorsNameTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eigenpost.yaml")
	if err := os.WriteFile(path, []byte("signon: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("Load error = %v, want it to name %s", err, path)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("Load of a missing file: want an error")
	}
}

func mustParse(t *testing.T, y string) *Config {
	t.Helper()
	c, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func TestParseErrorsHideInternalTypes(t *testing.T) {
	for _, y := range []string{"signon: {}\n", "- a\n", "signin: [a]\n", "limits: {signin: [1]}\n"} {
		_, err := Parse([]byte(y))
		if err == nil || strings.Contains(err.Error(), "raw") {
			t.Errorf("Parse(%q) error = %v, want one without internal type names", y, err)
		}
	}
}

func TestAssistantsDefaults(t *testing.T) {
	for _, y := range []string{"", "assistants: {}\n"} {
		c := mustParse(t, y)
		got := c.Assistants()
		if !got.Enabled || got.CallsPerMinute != 60 || got.KeepActivity != 720*time.Hour {
			t.Errorf("Parse(%q).Assistants() = %+v, want on, 60 a minute, 720h", y, got)
		}
		if !c.AssistantsAllowed("alice@example.com") {
			t.Errorf("Parse(%q): assistants refused with no lists", y)
		}
	}
}

func TestAssistantsRateAndActivity(t *testing.T) {
	c := mustParse(t, "assistants:\n  callsPerMinute: 10\n  keepActivity: 48h\n")
	if got := c.Assistants(); got.CallsPerMinute != 10 || got.KeepActivity != 48*time.Hour {
		t.Errorf("Assistants() = %+v, want 10 a minute, 48h", got)
	}
}

// Empty lists, as the example file had them, keep no one out and still load.
func TestAssistantsEmptyListsLoad(t *testing.T) {
	c := mustParse(t, "assistants: {enabled: true, allow: [], block: []}\n")
	if !c.AssistantsAllowed("alice@example.com") {
		t.Error("assistants refused with empty lists")
	}
}

func TestAssistantsOffRefusesEveryone(t *testing.T) {
	c := mustParse(t, "assistants: {enabled: false}\n")
	if c.AssistantsAllowed("alice@example.com") {
		t.Error("assistants allowed with enabled: false")
	}
	if c.Assistants().Enabled {
		t.Error("Assistants().Enabled = true with enabled: false")
	}
}

// The lists of earlier releases are refused with what to do once they name
// anyone, never ignored: ignoring one would let in everyone it kept out.
func TestAssistantsListsRefused(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"assistants:\n  allow:\n    - example.com\n", "assistants.allow (line 3): is no longer read"},
		{"assistants: {block: [\"example.org\"]}\n", "assistants.block (line 1): is no longer read"},
		{"assistants: {allow: [a], block: [b]}\n", "assistants.allow (line 1)"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "assistants.enabled") {
			t.Errorf("Parse(%q) error = %v, want one containing %q and naming assistants.enabled", tc.yaml, err, tc.want)
		}
	}
}

func TestAssistantsInvalid(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"assistants: {enabled: maybe}\n", "true or false"},
		{"assistants: {callsPerMinute: 0}\n", "assistants.callsPerMinute (line 1): 0 must be at least 1"},
		{"assistants: {callsPerMinute: many}\n", "whole number"},
		{"assistants: {keepActivity: 30d}\n", "assistants.keepActivity (line 1): \"30d\" is not a duration"},
		{"assistants: {keepActivity: -1h}\n", "must be longer than zero"},
		{"assistants: {deny: []}\n", "field deny not found"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) error = %v, want one containing %q", tc.yaml, err, tc.want)
		}
	}
}

func TestLoadExampleFileAssistants(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "eigenpost.example.yaml"))
	if err != nil {
		t.Fatalf("Load example: %v", err)
	}
	want := Assistants{Enabled: true, CallsPerMinute: 60, KeepActivity: 720 * time.Hour}
	if got := c.Assistants(); got.Enabled != want.Enabled || got.CallsPerMinute != want.CallsPerMinute || got.KeepActivity != want.KeepActivity {
		t.Errorf("example Assistants() = %+v, want %+v", got, want)
	}
}
