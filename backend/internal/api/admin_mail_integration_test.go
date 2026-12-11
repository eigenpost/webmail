//go:build integration

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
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
	f.handler = NewMailAdminHandlers(MailAdmin{Auth: f.auth, Server: server, Background: t.Context()})
	signsIn := func(address, password string) bool {
		t.Helper()
		c, err := live.DialIMAP()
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
	// A new domain requires a second factor; the mailbox here signs in with
	// its password, which only an optional domain allows.
	if got := f.expect("GET", "/api/v1/admin/domains/"+domain+"/second-factor", nil, 200, ""); got["required"] != true {
		t.Errorf("a new domain's second factor = %v, want required", got)
	}
	f.expect("PUT", "/api/v1/admin/domains/"+domain+"/second-factor", map[string]bool{"required": false}, 204, "")
	records := f.expect("GET", "/api/v1/admin/domains/"+domain+"/records", nil, 200, "")
	if lines, _ := records["records"].([]any); len(lines) == 0 {
		t.Errorf("records = %v", records)
	}
	checks := f.expect("POST", "/api/v1/admin/domains/"+domain+"/checks", nil, 200, "")
	if list, _ := checks["checks"].([]any); len(list) != 14 || checks["ready"] != false {
		t.Errorf("checks = %v", checks)
	}
	for _, c := range checks["checks"].([]any) {
		if c.(map[string]any)["area"] == "" {
			t.Errorf("a check without its area: %v", c)
		}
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

// sendThroughMox submits a message as from through mox's web API, as a mail
// app would, and returns its queue id.
func sendThroughMox(t *testing.T, live *moxtest.Mox, from, password, to string) string {
	t.Helper()
	request, err := json.Marshal(map[string]any{"To": []map[string]string{{"Address": to}}, "Subject": "Queue test", "Text": "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	endpoint := live.URL("/webapi/v0/Send")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(url.Values{"request": {string(request)}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(from, password)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Errorf("send: close: %v", err)
		}
	}()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Submissions []struct{ QueueMsgID int64 }
	}
	if err := json.Unmarshal(body, &answer); err != nil || res.StatusCode != http.StatusOK || len(answer.Submissions) != 1 {
		t.Fatalf("send = %d %s", res.StatusCode, body)
	}
	return strconv.FormatInt(answer.Submissions[0].QueueMsgID, 10)
}

// A mailbox's limits and the outgoing queue on a real mox: limits saved
// without touching the mailbox's own password, and a message to a server
// that isn't there held, released, retried and removed.
func TestMailAdminQueueAndLimits_Integration(t *testing.T) {
	live := moxtest.Real(t)
	server, err := mailadmin.NewMox(live.AdminURL, live.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	f := &mailAdminFixture{t: t, auth: &mailAdminAuth{}, activity: &memActivity{}}
	f.handler = NewMailAdminHandlers(MailAdmin{Auth: f.auth, Server: server, Activity: f.activity, Background: t.Context()})

	domain := moxtest.Unique("q") + ".example.org"
	bob := "bob@" + domain
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": domain}, 201, "")
	// A new domain requires a second factor; bob signs in with his password.
	f.expect("PUT", "/api/v1/admin/domains/"+domain+"/second-factor", map[string]bool{"required": false}, 204, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": bob, "password": "Bob-password-1"}, 201, "")
	defer func() {
		f.expect("DELETE", "/api/v1/admin/mailboxes/"+bob, map[string]string{"confirm": bob}, 204, "")
		f.expect("DELETE", "/api/v1/admin/domains/"+domain, nil, 204, "")
	}()

	got := f.expect("PATCH", "/api/v1/admin/mailboxes/"+bob, map[string]any{"storageLimit": 1 << 30, "sendLimit": 500, "newRecipientLimit": 100}, 200, "")
	if got["storageLimit"] != float64(1<<30) || got["sendLimit"] != float64(500) || got["newRecipientLimit"] != float64(100) {
		t.Errorf("limits = %v", got)
	}
	if got := f.expect("GET", "/api/v1/admin/mailboxes/"+bob, nil, 200, ""); got["sendLimit"] != float64(500) || got["storageUsed"] == nil {
		t.Errorf("mailbox = %v", got)
	}
	f.expect("PATCH", "/api/v1/admin/mailboxes/"+bob, map[string]any{"sendLimit": 0}, 200, "")
	if err := server.ChangePassword(context.Background(), bob, "Bob-password-1", "Bob-password-2"); err != nil {
		t.Errorf("bob can't choose his own password after the limits changed: %v", err)
	}

	// mox tries a message the moment it's queued, and a domain that doesn't
	// exist fails it for good, so it can leave the queue at any step. A hold
	// rule for the domain queues the messages held, never tried, until the
	// test releases one.
	nowhere := moxtest.Unique("nowhere") + ".example.net"
	rule := f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"recipientDomain": nowhere}, 201, "")
	defer f.expect("DELETE", "/api/v1/admin/queue/hold-rules/"+rule["id"].(string), nil, 204, "")

	// state reports whether a message is queued and whether it's held.
	state := func(id string) (queued, held bool) {
		for _, m := range f.list("/api/v1/admin/queue") {
			if m.(map[string]any)["id"] == id {
				return true, m.(map[string]any)["held"] == true
			}
		}
		return false, false
	}
	id := sendThroughMox(t, live, bob, "Bob-password-2", "carol@"+nowhere)
	var found map[string]any
	for _, m := range f.list("/api/v1/admin/queue") {
		if m.(map[string]any)["id"] == id {
			found = m.(map[string]any)
		}
	}
	if found == nil || found["from"] != bob || found["subject"] != "Queue test" || found["held"] != true {
		t.Fatalf("queued message %s = %v", id, found)
	}
	f.expect("POST", "/api/v1/admin/queue/"+id+"/held", map[string]bool{"held": true}, 204, "")
	f.expect("POST", "/api/v1/admin/queue/"+id+"/retry", nil, 204, "")
	if queued, held := state(id); !queued || !held {
		t.Errorf("after the retry: queued %v, held %v", queued, held)
	}
	f.expect("DELETE", "/api/v1/admin/queue/"+id, nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/queue/"+id, nil, 404, "not_found")

	// Released, a message is tried and can fail for good straight away, so
	// either it's queued and no longer held, or it has already gone.
	second := sendThroughMox(t, live, bob, "Bob-password-2", "dave@"+nowhere)
	f.expect("POST", "/api/v1/admin/queue/"+second+"/held", map[string]bool{"held": false}, 204, "")
	if queued, held := state(second); queued && held {
		t.Error("still held after release")
	}
	if status, object, _ := f.do(adminID, http.MethodDelete, "/api/v1/admin/queue/"+second, nil); status != http.StatusNoContent && status != http.StatusNotFound {
		t.Errorf("DELETE the released message = %d %v", status, object)
	}
	f.list("/api/v1/admin/queue/history?days=1")
	if signIns := f.list("/api/v1/admin/mailboxes/" + bob + "/sign-ins"); len(signIns) == 0 {
		t.Error("bob's sign-in to send isn't listed")
	}
}
