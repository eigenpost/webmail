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

func TestProxyProtocolHost(t *testing.T) {
	c := mustParse(t, `
servers:
  - domains: ["example.com"]
    imap: {host: Imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
    sieve: {host: sieve.example.com, port: 4190, tls: starttls}
    proxyProtocol: true
  - domains: ["example.org"]
    imap: {host: mail.example.org, port: 993, tls: tls}
    smtp: {host: mail.example.org, port: 465, tls: tls}
`)
	tests := []struct {
		host string
		want bool
	}{
		{"imap.example.com", true},
		{"SMTP.example.com.", true},
		{"sieve.example.com", true},
		{"mail.example.org", false},
		{"unnamed.example.net", false},
	}
	for _, tt := range tests {
		if got := c.ProxyProtocolHost(tt.host); got != tt.want {
			t.Errorf("ProxyProtocolHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
	var none *Config
	if none.ProxyProtocolHost("imap.example.com") {
		t.Error("a nil config marks nothing")
	}
}

func TestProxyProtocolRefusesMixedHost(t *testing.T) {
	_, err := Parse([]byte(`
servers:
  - domains: ["example.com"]
    imap: {host: mail.example.com, port: 993, tls: tls}
    smtp: {host: mail.example.com, port: 465, tls: tls}
    proxyProtocol: true
  - domains: ["example.org"]
    imap: {host: mail.example.com, port: 993, tls: tls}
    smtp: {host: mail.example.com, port: 465, tls: tls}
`))
	if err == nil {
		t.Fatal("no error for a host named with and without proxyProtocol")
	}
}

func TestProxyProtocolMustBeABoolean(t *testing.T) {
	_, err := Parse([]byte(`
servers:
  - domains: ["example.com"]
    imap: {host: mail.example.com, port: 993, tls: tls}
    smtp: {host: mail.example.com, port: 465, tls: tls}
    proxyProtocol: "yes please"
`))
	if err == nil {
		t.Fatal("no error for a value that isn't true or false")
	}
}

func TestClientAddressHost(t *testing.T) {
	c := mustParse(t, `
servers:
  - domains: ["example.com"]
    imap: {host: imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
    calendars: {type: caldav, url: "https://Cal.example.com/dav/cal/"}
    proxyProtocol: true
  - domains: ["example.org"]
    imap: {host: mail.example.org, port: 993, tls: tls}
    smtp: {host: mail.example.org, port: 465, tls: tls}
    calendars: {type: caldav, url: "https://cal.example.org/dav/cal/"}
`)
	tests := []struct {
		host string
		want bool
	}{
		{"imap.example.com", true},
		{"cal.example.com.", true},
		{"mail.example.org", false},
		{"cal.example.org", false},
		{"", false},
		{"unnamed.example.net", false},
	}
	for _, tt := range tests {
		if got := c.ClientAddressHost(tt.host); got != tt.want {
			t.Errorf("ClientAddressHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
	var none *Config
	if none.ClientAddressHost("imap.example.com") {
		t.Error("a nil config marks nothing")
	}
}
