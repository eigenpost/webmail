package api

import (
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestValidDomain(t *testing.T) {
	t.Parallel()
	for d, want := range map[string]bool{
		"example.com":                            true,
		"mail.example.org":                       true,
		"xn--bcher-kva.example":                  true,
		"bücher.example":                         true,
		"a-b.example.net":                        true,
		"":                                       false,
		"example":                                false,
		"exa mple.com":                           false,
		"exa_mple.com":                           false,
		"example..com":                           false,
		".example.com":                           false,
		"-a.example.com":                         false,
		"a-.example.com":                         false,
		"bob@example.com":                        false,
		"example.com/x":                          false,
		"exa\tmple.com":                          false,
		strings.Repeat("a", 64) + ".example.com": false,
	} {
		if got := validDomain(d); got != want {
			t.Errorf("validDomain(%q) = %v, want %v", d, got, want)
		}
	}
}

func TestValidAddress(t *testing.T) {
	t.Parallel()
	for a, want := range map[string]bool{
		"alice@example.com":         true,
		" Bob@Example.org ":         true,
		"alice+tag@example.net":     true,
		`"alice smith"@example.com`: true,
		"alice@bücher.example":      true,
		"":                          false,
		"alice":                     false,
		"@example.com":              false,
		"alice@":                    false,
		"alice@exa mple.com":        false,
		"ali ce@example.com":        false,
		"alice\r\n@example.com":     false,
		"a@b@example.com":           false,
		"alice@localhost":           false,
	} {
		if got := validAddress(a); got != want {
			t.Errorf("validAddress(%q) = %v, want %v", a, got, want)
		}
	}
}

// A hold rule is checked in Eigenpost, each mistake on its own field, and none
// reaches the mail server.
func TestHoldRuleFieldErrors(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	const path = "/api/v1/admin/queue/hold-rules"
	for _, c := range []struct {
		body  map[string]string
		field any
	}{
		{map[string]string{}, nil},
		{map[string]string{"mailbox": " ", "senderDomain": " ", "recipientDomain": ""}, nil},
		{map[string]string{"senderDomain": "exa mple.com"}, "senderDomain"},
		{map[string]string{"senderDomain": "example"}, "senderDomain"},
		{map[string]string{"recipientDomain": "exa_mple.net"}, "recipientDomain"},
		{map[string]string{"senderDomain": "example.com", "recipientDomain": "bob@example.net"}, "recipientDomain"},
		{map[string]string{"mailbox": "nobody@example.org"}, "mailbox"},
		{map[string]string{"mailbox": "not an address"}, "mailbox"},
		{map[string]string{"mailbox": "bob@example.com"}, "mailbox"},
	} {
		got := f.expect("POST", path, c.body, 400, "invalid_request")
		if got["field"] != c.field {
			t.Errorf("%v: field = %v, want %v", c.body, got["field"], c.field)
		}
		if msg, _ := got["message"].(string); msg == "" || strings.Contains(msg, "idna") {
			t.Errorf("%v: message = %q", c.body, msg)
		}
	}
	if n := f.fake.Calls("QueueHoldRuleAdd"); n != 0 {
		t.Errorf("the mail server was asked %d times", n)
	}
	f.expect("POST", path, map[string]string{"senderDomain": "bücher.example"}, 201, "")
}

func TestSuppressedAddressChecked(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	for _, suppressed := range []string{"carol", "carol@example", "carol@exa%20mple.net", "car%20ol@example.net"} {
		got := f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/suppressed/"+suppressed, nil, 400, "invalid_request")
		if got["field"] != "suppressed" {
			t.Errorf("%s: field = %v", suppressed, got["field"])
		}
	}
	if n := f.fake.Calls("AccountSuppressionRemove"); n != 0 {
		t.Errorf("the mail server was asked %d times", n)
	}
}

func TestReportAddressChecked(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	off := map[string]any{"address": "", "mailbox": ""}
	for _, address := range []string{"dm arc@example.org", "dmarc\n@example.org"} {
		got := f.expect("PUT", "/api/v1/admin/domains/example.org/report-addresses", map[string]any{
			"dmarc": map[string]any{"address": address, "mailbox": "bob@example.org"}, "tls": off,
		}, 400, "invalid_request")
		if got["field"] != "dmarc.address" {
			t.Errorf("%q: field = %v", address, got["field"])
		}
	}
	if n := f.fake.Calls("DomainDMARCAddressSave") + f.fake.Calls("DomainTLSRPTAddressSave"); n != 0 {
		t.Errorf("the mail server was asked %d times", n)
	}
}

// What the mail server still refuses is answered in Eigenpost's words, on the
// field when there is one, never in the server's.
func TestMailServerRefusalHidden(t *testing.T) {
	t.Parallel()
	const moxWords = "parsing domain: idna: disallowed rune U+0020"
	f, year := newDKIMFixture(t)
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	f.fake.Suppress("bob@example.org", moxtest.Suppression{Address: "carol@example.net", Manual: true, Created: time.Now()})
	// The spare is seen published, so rotating asks the server to sign with it.
	f.seedDKIMCheck(time.Now())

	for _, c := range []struct {
		function, method, path string
		body                   any
		field                  any
	}{
		{"QueueHoldRuleAdd", "POST", "/api/v1/admin/queue/hold-rules", map[string]string{"senderDomain": "example.net"}, nil},
		{"AccountSuppressionRemove", "DELETE", "/api/v1/admin/mailboxes/bob@example.org/suppressed/carol@example.net", nil, nil},
		{"DomainDMARCAddressSave", "PUT", "/api/v1/admin/domains/example.org/report-addresses", map[string]any{
			"dmarc": map[string]any{"address": "dmarc@example.org", "mailbox": "bob@example.org"},
			"tls":   map[string]any{"address": "", "mailbox": ""},
		}, "dmarc.address"},
		{"DomainDKIMRemove", "DELETE", "/api/v1/admin/domains/example.org/dkim/" + year + "b", nil, nil},
		{"DomainDKIMSave", "POST", "/api/v1/admin/domains/example.org/dkim/rotate", nil, nil},
		{"DomainAdd", "POST", "/api/v1/admin/domains", map[string]string{"domain": "example.net"}, "domain"},
	} {
		f.fake.RefuseNext(c.function, moxWords)
		got := f.expect(c.method, c.path, c.body, 400, "invalid_request")
		if got["message"] != refusedMessage || got["field"] != c.field {
			t.Errorf("%s refused: answer = %v, want field %v", c.function, got, c.field)
		}
		if n := f.fake.Calls(c.function); n == 0 {
			t.Errorf("%s was never asked", c.function)
		}
	}
}
