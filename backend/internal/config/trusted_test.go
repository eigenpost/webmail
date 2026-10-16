package config

import "testing"

func TestTrustedHost(t *testing.T) {
	c := mustParse(t, `
servers:
  - domains: ["example.com"]
    imap: {host: imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
default:
  imap: {host: mail.example.net, port: 993, tls: tls}
  smtp: {host: out.example.net, port: 587, tls: starttls}
`)
	noDefault := mustParse(t, `
servers:
  - domains: ["example.com"]
    imap: {host: greenmail, port: 3143, tls: none}
    smtp: {host: greenmail, port: 3025, tls: none}
`)
	tests := []struct {
		name string
		cfg  *Config
		host string
		want bool
	}{
		{"servers imap host", c, "imap.example.com", true},
		{"servers smtp host", c, "smtp.example.com", true},
		{"default imap host", c, "mail.example.net", true},
		{"default smtp host", c, "out.example.net", true},
		{"case, space and trailing dot ignored", c, " IMAP.Example.COM. ", true},
		{"a domain is not a host", c, "example.com", false},
		{"subdomain of a named host", c, "x.imap.example.com", false},
		{"unnamed host", c, "imap.example.org", false},
		{"empty", c, "", false},
		{"servers entry without default", noDefault, "greenmail", true},
		{"no default: other host", noDefault, "mail.example.net", false},
		{"open configuration trusts nothing", mustParse(t, ""), "imap.example.com", false},
		{"nil configuration trusts nothing", nil, "imap.example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.TrustedHost(tt.host); got != tt.want {
				t.Errorf("TrustedHost(%q) = %v, want %v", tt.host, got, tt.want)
			}
		})
	}
}
