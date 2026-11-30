//go:build integration

package api

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
)

// The dashboard on a real mox: a domain and its records, a mailbox that signs
// in over IMAP, an extra address, an alias, and removing it all again in the
// order mox allows.
func TestMailAdmin_Integration(t *testing.T) {
	live := moxtest.Real(t)
	server, err := mailadmin.NewMox(live.AdminURL, live.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	f := &mailAdminFixture{t: t, auth: &mailAdminAuth{}}
	f.handler = NewMailAdminHandlers(MailAdmin{Auth: f.auth, Server: server})
	signsIn := func(address, password string) bool {
		t.Helper()
		c, err := imapclient.DialInsecure(net.JoinHostPort(live.Host, strconv.Itoa(live.IMAPPort)), nil)
		if err != nil {
			t.Fatalf("dial IMAP: %v", err)
		}
		defer func() {
			if err := c.Close(); err != nil {
				t.Errorf("close IMAP: %v", err)
			}
		}()
		return c.Login(address, password).Wait() == nil
	}

	domain := moxtest.Unique("a") + ".example.org"
	bob, hello, team := "bob@"+domain, "hello@"+domain, "team@"+domain
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": domain}, 201, "")
	records := f.expect("GET", "/api/v1/admin/domains/"+domain+"/records", nil, 200, "")
	if lines, _ := records["records"].([]any); len(lines) == 0 {
		t.Errorf("records = %v", records)
	}
	if checks, _ := records["checks"].([]any); len(checks) != 14 {
		t.Errorf("checks = %v", records["checks"])
	}

	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": bob, "password": "Bob-password-1"}, 201, "")
	if !signsIn(bob, "Bob-password-1") {
		t.Fatal("the new mailbox doesn't sign in")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/"+bob+"/password", map[string]string{"password": "Bob-password-2"}, 204, "")
	if signsIn(bob, "Bob-password-1") || !signsIn(bob, "Bob-password-2") {
		t.Error("the reset didn't replace the password")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/"+bob+"/disabled", map[string]bool{"disabled": true}, 204, "")
	if signsIn(bob, "Bob-password-2") {
		t.Error("a disabled mailbox signs in")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/"+bob+"/disabled", map[string]bool{"disabled": false}, 204, "")
	f.expect("POST", "/api/v1/admin/mailboxes/"+bob+"/addresses", map[string]string{"address": hello}, 201, "")
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": team, "members": []string{bob}}, 201, "")
	if got := f.list("/api/v1/admin/aliases?domain=" + domain); len(got) != 1 {
		t.Errorf("aliases = %v", got)
	}
	f.expect("DELETE", "/api/v1/admin/domains/"+domain, nil, 409, "domain_not_empty")

	f.expect("DELETE", "/api/v1/admin/aliases/"+team, nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/mailboxes/"+bob+"/addresses/"+hello, nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/mailboxes/"+bob, map[string]string{"confirm": bob}, 204, "")
	f.expect("DELETE", "/api/v1/admin/domains/"+domain, nil, 204, "")
	if _, err := server.Account(context.Background(), postmaster(domain)); err == nil {
		t.Error("the domain's postmaster mailbox is still there")
	}
	if status, _, _ := f.do(adminID, http.MethodGet, "/api/v1/admin/domains/"+domain+"/records", nil); status != http.StatusNotFound {
		t.Errorf("records of the removed domain = %d", status)
	}
}
