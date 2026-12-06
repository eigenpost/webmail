package config

import "testing"

// A configured server names a Sieve server for the accounts at its IMAP host;
// one without a sieve block names none.
func TestSieveAtIMAPHost(t *testing.T) {
	c, err := Parse([]byte(`
servers:
  - domains: [example.com]
    imap: {host: imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
    sieve: {host: imap.example.com, port: 4190, tls: starttls}
  - domains: [example.net]
    imap: {host: imap.example.net, port: 993, tls: tls}
    smtp: {host: smtp.example.net, port: 465, tls: tls}
`))
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"imap.example.com":   true,
		" IMAP.Example.COM.": true,
		"imap.example.net":   false,
		"imap.example.org":   false,
		"":                   false,
	} {
		if got := c.SieveAtIMAPHost(host); got != want {
			t.Errorf("SieveAtIMAPHost(%q) = %v, want %v", host, got, want)
		}
	}
	var none *Config
	if none.SieveAtIMAPHost("imap.example.com") {
		t.Error("a nil Config named a Sieve server")
	}
}
