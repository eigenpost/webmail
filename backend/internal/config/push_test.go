package config

import (
	"strings"
	"testing"
)

func TestPushEnabled(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		want       bool
	}{
		{"left out", "", true},
		{"on", "push: true\n", true},
		{"off", "push: false\n", false},
	} {
		if got := mustParse(t, tc.yaml).PushEnabled(); got != tc.want {
			t.Errorf("%s: PushEnabled() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPushMustBeABool(t *testing.T) {
	for _, y := range []string{"push: off-ish\n", "push: 0\n", "push: {}\n"} {
		_, err := Parse([]byte(y))
		if err == nil || !strings.Contains(err.Error(), "true or false") {
			t.Errorf("Parse(%q) error = %v, want one asking for true or false", y, err)
		}
	}
}

func TestWebmailAtHost(t *testing.T) {
	cfg := mustParse(t, `webmail: "https://mail.example.net"
servers:
  - domains: ["example.org"]
    imap: {host: "mail.example.org", port: 993, tls: "tls"}
    smtp: {host: "mail.example.org", port: 465, tls: "tls"}
    webmail: "https://Mail.Example.org"
`)
	for _, tc := range []struct {
		host, want string
		ok         bool
	}{
		{"mail.example.net", "https://mail.example.net", true},
		{"MAIL.example.org", "https://mail.example.org", true},
		{"mail.example.com", "", false},
		{"", "", false},
	} {
		got, ok := cfg.WebmailAtHost(tc.host)
		if got != tc.want || ok != tc.ok {
			t.Errorf("WebmailAtHost(%q) = %q, %v; want %q, %v", tc.host, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := mustParse(t, "").WebmailAtHost(""); ok {
		t.Error("an empty file has a webmail address at the empty host")
	}
}
