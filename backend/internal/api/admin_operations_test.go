package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// waitFor polls cond for up to five seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Nothing but the checks routes waits on a domain's DNS check: with every
// check held at the mail server, the pages still answer at once.
func TestMailAdminChecksNeverBlock(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	release := f.fake.SlowChecks()
	defer release()
	for _, d := range []string{"example.org", "example.net", "example.com", "a.example.org", "b.example.org", "c.example.org"} {
		f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": d}, 201, "")
	}
	waitFor(t, "the background checks to reach the mail server", func() bool { return f.fake.ChecksWaiting() == parallelChecks })

	for _, path := range []string{"/api/v1/admin/domains", "/api/v1/admin/domains/example.org/records", "/api/v1/admin/overview", "/api/v1/admin/mailboxes?domain=example.org"} {
		start := time.Now()
		status, object, _ := f.do(adminID, http.MethodGet, path, nil)
		if took := time.Since(start); status != http.StatusOK || took > time.Second {
			t.Errorf("GET %s = %d %v in %v while checks wait", path, status, object, took)
		}
	}
	if got := f.list("/api/v1/admin/domains"); got[0].(map[string]any)["ready"] != nil {
		t.Errorf("a domain shows ready before its check: %v", got[0])
	}
	if n := f.fake.ChecksWaiting(); n != parallelChecks {
		t.Errorf("%d checks at the mail server at once, want %d", n, parallelChecks)
	}
	release()
	waitFor(t, "every check to finish", func() bool {
		for _, d := range f.list("/api/v1/admin/domains") {
			if d.(map[string]any)["checkedAt"] == nil {
				return false
			}
		}
		return true
	})
	if calls := f.fake.Calls("CheckDomain"); calls != 6 {
		t.Errorf("%d checks for 6 domains", calls)
	}

	// A fresh result is answered without a new check; POST checks again.
	before := f.fake.Calls("CheckDomain")
	f.expect("GET", "/api/v1/admin/domains/example.org/checks", nil, 200, "")
	if f.fake.Calls("CheckDomain") != before {
		t.Error("a fresh result was checked again")
	}
	f.expect("POST", "/api/v1/admin/domains/example.org/checks", nil, 200, "")
	if f.fake.Calls("CheckDomain") != before+1 {
		t.Error("POST didn't check afresh")
	}
}

// Requests for one domain share its check, and so does the listing that
// started it.
func TestMailAdminChecksShared(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	release := f.fake.SlowChecks()
	defer release()
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	// GET answers at once while the check runs, and starts no second one.
	if got := f.expect("GET", "/api/v1/admin/domains/example.org/checks", nil, 200, ""); got["checking"] != true {
		t.Errorf("GET while checking = %v", got)
	}
	var wg sync.WaitGroup
	results := make([]map[string]any, 3)
	for i := range results {
		wg.Go(func() { results[i] = f.expect("POST", "/api/v1/admin/domains/example.org/checks", nil, 200, "") })
	}
	waitFor(t, "the check to reach the mail server", func() bool { return f.fake.ChecksWaiting() == 1 })
	time.Sleep(20 * time.Millisecond)
	if n := f.fake.ChecksWaiting(); n != 1 {
		t.Errorf("%d checks of one domain at once", n)
	}
	release()
	wg.Wait()
	if f.fake.Calls("CheckDomain") != 1 || !reflect.DeepEqual(results[0], results[1]) || !reflect.DeepEqual(results[0], results[2]) {
		t.Errorf("%d checks; answers %v", f.fake.Calls("CheckDomain"), results)
	}
}

// A request that gives up waiting leaves the check running for the next.
func TestMailAdminChecksOutliveTheirRequest(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	waitFor(t, "the first check", func() bool { return f.list("/api/v1/admin/domains")[0].(map[string]any)["checkedAt"] != nil })
	release := f.fake.SlowChecks()
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req := httptest.NewRequestWithContext(withUserContext(ctx, auth.User{ID: adminID}), http.MethodPost, "/api/v1/admin/domains/example.org/checks", nil)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Body.Len() != 0 {
		t.Errorf("answered a request that left: %d %s", rec.Code, rec.Body)
	}
	// The check runs on its own goroutine, so under load it may reach the mail server only
	// after the request has gone: wait for it there, then make sure it stays rather than
	// leaving with the request.
	waitFor(t, "the check at the mail server", func() bool { return f.fake.ChecksWaiting() == 1 })
	time.Sleep(100 * time.Millisecond)
	if f.fake.ChecksWaiting() != 1 {
		t.Errorf("the check stopped with its request")
	}
	release()
}

func TestMailAdminCatchAllAndDisabled(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "carol@example.org", "password": "Carol-password-1"}, 201, "")

	if got := f.expect("PUT", "/api/v1/admin/domains/example.org/catch-all", map[string]any{"mailbox": "nobody@example.org"}, 400, "invalid_request"); got["field"] != "mailbox" {
		t.Errorf("unknown mailbox names %v", got["field"])
	}
	f.expect("PUT", "/api/v1/admin/domains/example.com/catch-all", map[string]any{"mailbox": "bob@example.org"}, 404, "not_found")
	f.expect("PUT", "/api/v1/admin/domains/example.org/catch-all", map[string]any{"mailbox": "Bob@example.org"}, 204, "")
	domain := f.list("/api/v1/admin/domains")[0].(map[string]any)
	if domain["catchAll"] != "bob@example.org" || domain["mailboxes"] != float64(2) {
		t.Errorf("domain = %v", domain)
	}
	// The catch-all is the domain's, not one of bob's addresses.
	if got := f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org", nil, 200, ""); len(got["addresses"].([]any)) != 0 {
		t.Errorf("bob = %v", got)
	}
	f.expect("PUT", "/api/v1/admin/domains/example.org/catch-all", map[string]any{"mailbox": "carol@example.org"}, 204, "")
	if got := f.list("/api/v1/admin/domains")[0].(map[string]any); got["catchAll"] != "carol@example.org" {
		t.Errorf("moved catch-all = %v", got["catchAll"])
	}
	// It goes with its mailbox.
	f.expect("DELETE", "/api/v1/admin/mailboxes/carol@example.org", map[string]string{"confirm": "carol@example.org"}, 204, "")
	if got := f.list("/api/v1/admin/domains")[0].(map[string]any); got["catchAll"] != nil {
		t.Errorf("catch-all of a removed mailbox = %v", got["catchAll"])
	}
	f.expect("PUT", "/api/v1/admin/domains/example.org/catch-all", map[string]any{"mailbox": "bob@example.org"}, 204, "")
	f.expect("PUT", "/api/v1/admin/domains/example.org/catch-all", map[string]any{"mailbox": nil}, 204, "")
	if got := f.list("/api/v1/admin/domains")[0].(map[string]any); got["catchAll"] != nil {
		t.Errorf("cleared catch-all = %v", got["catchAll"])
	}

	f.expect("POST", "/api/v1/admin/domains/example.org/disabled", map[string]any{"disabled": true}, 400, "confirm_mismatch")
	f.expect("POST", "/api/v1/admin/domains/example.org/disabled", map[string]any{"disabled": true, "confirm": "example.com"}, 400, "confirm_mismatch")
	f.expect("POST", "/api/v1/admin/domains/example.org/disabled", map[string]any{}, 400, "invalid_request")
	f.expect("POST", "/api/v1/admin/domains/example.org/disabled", map[string]any{"disabled": true, "confirm": "Example.org"}, 204, "")
	if got := f.list("/api/v1/admin/domains")[0].(map[string]any); got["disabled"] != true || !f.fake.DomainDisabled("example.org") {
		t.Errorf("turned off = %v", got)
	}
	f.expect("POST", "/api/v1/admin/domains/example.org/disabled", map[string]any{"disabled": false}, 204, "")
	if f.fake.DomainDisabled("example.org") {
		t.Error("still off")
	}
	f.expect("POST", "/api/v1/admin/domains/example.com/disabled", map[string]any{"disabled": false}, 404, "not_found")

	settings := f.expect("GET", "/api/v1/admin/domains/example.org/client-settings", nil, 200, "")
	want := map[string]any{
		"imap": map[string]any{"host": "mail.example.net", "port": float64(993), "security": "tls"},
		"smtp": map[string]any{"host": "mail.example.net", "port": float64(465), "security": "tls"},
	}
	if !reflect.DeepEqual(settings, want) {
		t.Errorf("client settings = %v", settings)
	}
	f.expect("GET", "/api/v1/admin/domains/example.com/client-settings", nil, 404, "not_found")

	f.activity.expect(t,
		adminID+" domain.add example.org", adminID+" mailbox.add bob@example.org", adminID+" mailbox.add carol@example.org",
		adminID+" domain.catch_all example.org", adminID+" domain.catch_all example.org", adminID+" mailbox.remove carol@example.org",
		adminID+" domain.catch_all example.org", adminID+" domain.catch_all example.org",
		adminID+" domain.disable example.org", adminID+" domain.enable example.org",
	)
}

func TestClientSecurity(t *testing.T) {
	t.Parallel()
	for note, want := range map[string]string{
		"with TLS": "tls", "STARTTLS optional": "starttls", "STARTTLS required": "starttls",
		"plain text, no STARTTLS configured": "", "": "",
	} {
		if got := clientSecurity(note); got != want {
			t.Errorf("clientSecurity(%q) = %q, want %q", note, got, want)
		}
	}
}

func TestMailAdminMailboxDetail(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "alice@example.org", "password": "Alice-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/addresses", map[string]string{"address": "Hello@example.org"}, 201, "")
	f.fake.SetUsage("bob@example.org", 5000)

	want := map[string]any{
		"address": "bob@example.org", "addresses": []any{"hello@example.org"}, "disabled": false, "system": false,
		"setPasswordLinks": true, "name": "",
		"storageUsed": float64(5000), "storageLimit": float64(0), "sendLimit": float64(0), "newRecipientLimit": float64(0),
	}
	if got := f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org", nil, 200, ""); !reflect.DeepEqual(got, want) {
		t.Errorf("mailbox = %v", got)
	}
	f.expect("GET", "/api/v1/admin/mailboxes/nobody@example.org", nil, 404, "not_found")

	got := f.expect("PATCH", "/api/v1/admin/mailboxes/bob@example.org", map[string]any{"storageLimit": 1 << 30, "sendLimit": 100}, 200, "")
	if got["storageLimit"] != float64(1<<30) || got["sendLimit"] != float64(100) || got["newRecipientLimit"] != float64(0) {
		t.Errorf("after the change = %v", got)
	}
	f.expect("PATCH", "/api/v1/admin/mailboxes/bob@example.org", map[string]any{"newRecipientLimit": 20}, 200, "")
	if limits, delay := f.fake.AccountLimits("bob@example.org"); limits != (moxtest.Limits{Storage: 1 << 30, Send: 100, NewRecipients: 20}) || !delay {
		t.Errorf("saved %+v, first-time delay %v", limits, delay)
	}
	if !f.fake.OwnPassword("bob@example.org") {
		t.Error("setting limits took away bob's own password")
	}
	if got := f.expect("PATCH", "/api/v1/admin/mailboxes/bob@example.org", map[string]any{"sendLimit": -1}, 400, "invalid_request"); got["field"] != "sendLimit" {
		t.Errorf("negative limit names %v", got["field"])
	}

	// The search finds a mailbox by any of its addresses.
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org&q=HELLO"); len(got) != 1 || got[0].(map[string]any)["address"] != "bob@example.org" {
		t.Errorf("search = %v", got)
	}
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org&q=example"); len(got) != 2 {
		t.Errorf("search for all = %v", got)
	}
	if got := f.list("/api/v1/admin/mailboxes?domain=example.org&q=zzz"); len(got) != 0 {
		t.Errorf("search for none = %v", got)
	}

	now := time.Now().UTC().Truncate(time.Second)
	f.fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "ok", RemoteIP: "192.0.2.1", Protocol: "imap", Mechanism: "plain", Last: now.Add(-time.Hour)})
	f.fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "badcreds", RemoteIP: "198.51.100.7", Protocol: "submission", Mechanism: "plain", Count: 3, First: now.Add(-time.Minute), Last: now})
	f.fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "ok", Protocol: "webmail", Mechanism: "websession", Last: now})
	f.fake.RecordSignIn(moxtest.SignIn{Account: "alice@example.org", Address: "alice@example.org", Result: "ok", Last: now})
	signIns := f.list("/api/v1/admin/mailboxes/bob@example.org/sign-ins")
	wantFirst := map[string]any{
		"address": "bob@example.org", "result": "badcreds", "at": now.Format(time.RFC3339), "firstAt": now.Add(-time.Minute).Format(time.RFC3339),
		"count": float64(3), "remoteIp": "198.51.100.7", "protocol": "submission", "mechanism": "plain", "userAgent": "",
	}
	if len(signIns) != 2 || !reflect.DeepEqual(signIns[0], wantFirst) {
		t.Errorf("bob's sign-ins = %v", signIns)
	}

	all := f.list("/api/v1/admin/sign-ins")
	if len(all) != 3 || all[0].(map[string]any)["result"] != "badcreds" || all[1].(map[string]any)["address"] != "alice@example.org" {
		t.Errorf("sign-ins, failed first then newest = %v", all)
	}
	if failed := f.list("/api/v1/admin/sign-ins?result=failed"); len(failed) != 1 {
		t.Errorf("failed sign-ins = %v", failed)
	}
	f.expect("GET", "/api/v1/admin/sign-ins?result=some", nil, 400, "invalid_request")
	f.fake.RecordSignIn(moxtest.SignIn{Account: "carol@example.net", Address: "carol@example.net", Result: "badpassword", Last: now})
	byDomain := f.list("/api/v1/admin/sign-ins?domain=example.net")
	if len(byDomain) != 1 || byDomain[0].(map[string]any)["address"] != "carol@example.net" {
		t.Errorf("example.net's sign-ins = %v", byDomain)
	}
	if got := f.list("/api/v1/admin/sign-ins?domain=example.org&result=failed"); len(got) != 1 || got[0].(map[string]any)["address"] != "bob@example.org" {
		t.Errorf("example.org's failed sign-ins = %v", got)
	}

	f.activity.expect(t,
		adminID+" domain.add example.org", adminID+" mailbox.add alice@example.org", adminID+" mailbox.add bob@example.org",
		adminID+" address.add hello@example.org", adminID+" mailbox.limits bob@example.org", adminID+" mailbox.limits bob@example.org",
	)
}

func TestMailAdminQueue(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	queued := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	failing := f.fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "bob@example.net", Subject: "Hello", Size: 900, Queued: queued, Attempts: 2, LastError: "450 4.2.0 try again later"})
	waiting := f.fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "carol@example.net", Subject: "Hi", Size: 400, Queued: queued, NextAttempt: queued.Add(time.Minute)})

	list := f.list("/api/v1/admin/queue")
	want := map[string]any{
		"id": "2", "from": "alice@example.org", "to": "carol@example.net", "subject": "Hi", "size": float64(400),
		"queuedAt": "2026-11-30T10:00:00Z", "attempts": float64(0), "maxAttempts": float64(8), "nextAttemptAt": "2026-11-30T10:01:00Z",
		"lastAttemptAt": nil, "lastError": nil, "held": false,
	}
	if len(list) != 2 || !reflect.DeepEqual(list[1], want) || list[0].(map[string]any)["lastError"] != "450 4.2.0 try again later" {
		t.Errorf("queue = %v", list)
	}

	f.expect("POST", "/api/v1/admin/queue/1/held", map[string]bool{"held": true}, 204, "")
	if m, _ := f.fake.Message(failing); !m.Held {
		t.Error("not held")
	}
	f.expect("POST", "/api/v1/admin/queue/1/held", map[string]bool{"held": false}, 204, "")
	f.expect("POST", "/api/v1/admin/queue/1/held", map[string]any{}, 400, "invalid_request")
	f.expect("POST", "/api/v1/admin/queue/1/retry", nil, 204, "")
	if m, _ := f.fake.Message(failing); m.Held || m.NextAttempt.After(time.Now()) {
		t.Errorf("after release and retry: %+v", m)
	}
	f.expect("DELETE", "/api/v1/admin/queue/2", nil, 204, "")
	if _, ok := f.fake.Message(waiting); ok {
		t.Error("still queued")
	}
	for _, method := range []string{"retry", "held"} {
		f.expect("POST", "/api/v1/admin/queue/2/"+method, map[string]bool{"held": true}, 404, "not_found")
	}
	f.expect("DELETE", "/api/v1/admin/queue/2", nil, 404, "not_found")
	f.expect("DELETE", "/api/v1/admin/queue/x", nil, 404, "not_found")

	now := time.Now().UTC().Truncate(time.Second)
	f.fake.Retire(moxtest.Retired{From: "alice@example.org", To: "dave@example.net", Subject: "Old", Finished: now.Add(-time.Hour), Delivered: true, Attempts: 1})
	f.fake.Retire(moxtest.Retired{From: "alice@example.org", To: "erin@example.net", Subject: "Bounced", Finished: now.Add(-48 * time.Hour), Attempts: 8, LastError: "550 5.1.1 no such user"})
	f.fake.Retire(moxtest.Retired{From: "alice@example.org", To: "frank@example.net", Finished: now.Add(-10 * 24 * time.Hour), Delivered: true, Attempts: 1})
	history := f.list("/api/v1/admin/queue/history")
	wantFailed := map[string]any{
		"id": "4", "from": "alice@example.org", "to": "erin@example.net", "subject": "Bounced", "finishedAt": now.Add(-48 * time.Hour).Format(time.RFC3339),
		"delivered": false, "attempts": float64(8), "lastError": "550 5.1.1 no such user",
	}
	if len(history) != 2 || !reflect.DeepEqual(history[0], wantFailed) || history[1].(map[string]any)["lastError"] != nil {
		t.Errorf("history = %v", history)
	}
	if got := f.list("/api/v1/admin/queue/history?days=30"); len(got) != 3 {
		t.Errorf("30 days = %v", got)
	}
	for _, d := range []string{"0", "31", "x"} {
		f.expect("GET", "/api/v1/admin/queue/history?days="+d, nil, 400, "invalid_request")
	}
	if got := f.list("/api/v1/admin/queue/history?domain=example.net&days=30"); len(got) != 3 {
		t.Errorf("history to example.net = %v", got)
	}
	if got := f.list("/api/v1/admin/queue/history?domain=example.com"); len(got) != 0 {
		t.Errorf("history at example.com = %v", got)
	}
	f.activity.expect(t, adminID+" queue.hold 1", adminID+" queue.release 1", adminID+" queue.retry 1", adminID+" queue.remove 2")
}

func TestMailAdminQueueByDomain(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "bob@example.net"})
	f.fake.Enqueue(moxtest.Queued{From: "carol@Example.com", To: "alice@example.org"})
	f.fake.Enqueue(moxtest.Queued{From: "dave@example.com", To: "erin@notexample.org"})
	ids := func(list []any) []string {
		out := []string{}
		for _, q := range list {
			out = append(out, q.(map[string]any)["id"].(string))
		}
		return out
	}
	for domain, want := range map[string][]string{
		"": {"1", "2", "3"}, "example.org": {"1", "2"}, "EXAMPLE.COM": {"2", "3"}, "example.net": {"1"}, "example.edu": {},
	} {
		if got := ids(f.list("/api/v1/admin/queue?domain=" + domain)); !reflect.DeepEqual(got, want) {
			t.Errorf("queue at %q = %v, want %v", domain, got, want)
		}
	}

	now := time.Now()
	f.fake.Retire(moxtest.Retired{From: "alice@example.org", To: "bob@example.net", Finished: now.Add(-time.Hour), Delivered: true})
	f.fake.Retire(moxtest.Retired{From: "dave@example.com", To: "alice@example.org", Finished: now.Add(-2 * time.Hour), Delivered: true})
	if got := ids(f.list("/api/v1/admin/queue/history?domain=example.com")); !reflect.DeepEqual(got, []string{"5"}) {
		t.Errorf("history at example.com = %v", got)
	}
}

func TestMailAdminQueueActions(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	var ids []int64
	for _, to := range []string{"bob@example.net", "carol@example.net", "dave@example.net"} {
		ids = append(ids, f.fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: to, Attempts: 1, LastError: "421 try later"}))
	}
	act := func(action string, ids ...string) map[string]any {
		f.t.Helper()
		return f.expect("POST", "/api/v1/admin/queue/actions", map[string]any{"action": action, "ids": ids}, 200, "")
	}

	// One call to the mail server makes the change to all of them; the
	// unknown, malformed and repeated ids are answered as gone, once.
	before := f.fake.Calls("QueueHoldSet")
	got := act("hold", "1", "2", "9", "x", "2")
	if want := map[string]any{"done": []any{"1", "2"}, "gone": []any{"x", "9"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("hold = %v", got)
	}
	if calls := f.fake.Calls("QueueHoldSet") - before; calls != 1 {
		t.Errorf("hold made %d calls", calls)
	}
	for i, want := range []bool{true, true, false} {
		if m, _ := f.fake.Message(ids[i]); m.Held != want {
			t.Errorf("message %d held %v", ids[i], m.Held)
		}
	}

	act("release", "1")
	if m, _ := f.fake.Message(ids[0]); m.Held {
		t.Error("still held after release")
	}
	act("retry", "3")
	if m, _ := f.fake.Message(ids[2]); m.NextAttempt.After(time.Now()) {
		t.Errorf("not retried: %+v", m)
	}
	if got := act("remove", "2", "3"); !reflect.DeepEqual(got["done"], []any{"2", "3"}) {
		t.Errorf("remove = %v", got)
	}
	if _, ok := f.fake.Message(ids[1]); ok {
		t.Error("2 still queued")
	}
	if _, ok := f.fake.Message(ids[0]); !ok {
		t.Error("1 removed too")
	}

	// None still queued changes nothing: mox would read an empty filter as
	// the whole queue.
	before = f.fake.Calls("QueueDrop")
	if got := act("remove", "2", "3"); !reflect.DeepEqual(got, map[string]any{"done": []any{}, "gone": []any{"2", "3"}}) {
		t.Errorf("remove again = %v", got)
	}
	if got := act("remove"); !reflect.DeepEqual(got, map[string]any{"done": []any{}, "gone": []any{}}) {
		t.Errorf("remove none = %v", got)
	}
	if calls := f.fake.Calls("QueueDrop") - before; calls != 0 {
		t.Errorf("removing nothing made %d calls", calls)
	}
	if _, ok := f.fake.Message(ids[0]); !ok {
		t.Error("removing nothing removed 1")
	}

	if got := f.expect("POST", "/api/v1/admin/queue/actions", map[string]any{"action": "bounce", "ids": []string{"1"}}, 400, "invalid_request"); got["field"] != "action" {
		t.Errorf("unknown action names %v", got["field"])
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = strconv.Itoa(i + 1)
	}
	if got := f.expect("POST", "/api/v1/admin/queue/actions", map[string]any{"action": "retry", "ids": many}, 400, "invalid_request"); got["field"] != "ids" {
		t.Errorf("too many ids names %v", got["field"])
	}
	if got := f.expect("POST", "/api/v1/admin/queue/actions", map[string]any{"action": "retry", "ids": many[:500]}, 200, ""); len(got["done"].([]any)) != 1 || len(got["gone"].([]any)) != 499 {
		t.Errorf("500 ids: %d done, %d gone", len(got["done"].([]any)), len(got["gone"].([]any)))
	}

	f.activity.expect(t,
		adminID+" queue.hold 1", adminID+" queue.hold 2", adminID+" queue.release 1", adminID+" queue.retry 3",
		adminID+" queue.remove 2", adminID+" queue.remove 3", adminID+" queue.retry 1",
	)
}

func TestMailAdminDeliverability(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	if got := f.list("/api/v1/admin/deliverability/blocklists"); len(got) != 0 {
		t.Errorf("blocklists without any = %v", got)
	}
	f.fake.SetBlocklists(map[string]map[string]string{"192.0.2.1": {"bl.example.net": "fail: 127.0.0.2"}})
	// The last status is kept a while; a new one comes after.
	if got := f.list("/api/v1/admin/deliverability/blocklists"); len(got) != 0 {
		t.Errorf("blocklists before they are read again = %v", got)
	}
	f.later(checkFresh)
	want := []any{map[string]any{"ip": "192.0.2.1", "list": "bl.example.net", "listed": true, "detail": "fail: 127.0.0.2"}}
	if got := f.list("/api/v1/admin/deliverability/blocklists"); !reflect.DeepEqual(got, want) {
		t.Errorf("blocklists = %v", got)
	}

	now := time.Now()
	f.fake.DMARCReport("example.org", "example.net", now.Add(-24*time.Hour), 40, 2)
	f.fake.DMARCReport("example.org", "example.com", now.Add(-24*time.Hour), 5, 0)
	f.fake.DMARCReport("example.net", "example.com", now.Add(-24*time.Hour), 7, 7)
	f.fake.TLSReport("example.org", "example.net", now.Add(-2*24*time.Hour), 12, 1)
	got := f.expect("GET", "/api/v1/admin/deliverability/reports?domain=example.org", nil, 200, "")
	wantReports := map[string]any{
		"dmarc": []any{
			map[string]any{"reporter": "example.com", "messages": float64(5), "passed": float64(5), "failed": float64(0)},
			map[string]any{"reporter": "example.net", "messages": float64(42), "passed": float64(40), "failed": float64(2)},
		},
		"tls": []any{map[string]any{"reporter": "example.net", "succeeded": float64(12), "failed": float64(1)}},
	}
	if !reflect.DeepEqual(got, wantReports) {
		t.Errorf("reports = %v", got)
	}
	if got := f.expect("GET", "/api/v1/admin/deliverability/reports?domain=example.org&days=1", nil, 200, ""); len(got["tls"].([]any)) != 0 {
		t.Errorf("one day's reports = %v", got)
	}
	f.expect("GET", "/api/v1/admin/deliverability/reports?days=0", nil, 400, "invalid_request")
}

func TestMailAdminOverview(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	// Nothing to report: counts only.
	got := f.expect("GET", "/api/v1/admin/overview", nil, 200, "")
	wantCounts := map[string]any{"domains": float64(0), "mailboxes": float64(0), "aliases": float64(0), "administrators": float64(1), "queued": float64(0)}
	if !reflect.DeepEqual(got["counts"], wantCounts) || len(got["attention"].([]any)) != 0 || got["version"] != "v0.0.15" {
		t.Errorf("overview = %v", got)
	}
	waitFor(t, "the blocklists to be read", func() bool {
		_, ok := f.h.blocklists.last("")
		return ok
	})

	release := f.fake.SlowChecks()
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/aliases", map[string]any{"address": "team@example.org", "members": []string{"bob@example.org"}}, 201, "")
	f.fake.Enqueue(moxtest.Queued{From: "bob@example.org", To: "carol@example.net", Attempts: 3, LastError: "421 try later"})
	f.fake.Enqueue(moxtest.Queued{From: "bob@example.org", To: "dave@example.net"})
	f.fake.SetBlocklists(map[string]map[string]string{"192.0.2.1": {"bl.example.net": "fail: listed", "ok.example.org": "pass"}})
	f.fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "badcreds", Count: 25, Last: time.Now()})
	f.fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "badcreds", Count: 99, Last: time.Now().Add(-2 * time.Hour)})

	// With the domain's check still waiting, it is unchecked; the blocklist
	// status read before isn't old yet.
	got = f.expect("GET", "/api/v1/admin/overview", nil, 200, "")
	wantCounts = map[string]any{"domains": float64(1), "mailboxes": float64(1), "aliases": float64(1), "administrators": float64(1), "queued": float64(2)}
	wantAttention := []any{
		map[string]any{"kind": "domain_unchecked", "target": "example.org", "count": nil},
		map[string]any{"kind": "queue_failing", "target": nil, "count": float64(1)},
		map[string]any{"kind": "sign_in_failures", "target": nil, "count": float64(25)},
	}
	if !reflect.DeepEqual(got["counts"], wantCounts) || !reflect.DeepEqual(got["attention"], wantAttention) {
		t.Errorf("overview = %v", got)
	}

	release()
	f.later(checkFresh)
	f.expect("GET", "/api/v1/admin/deliverability/blocklists", nil, 200, "")
	waitFor(t, "the domain's check", func() bool {
		_, ok := f.h.checks.last("example.org")
		return ok
	})
	got = f.expect("GET", "/api/v1/admin/overview", nil, 200, "")
	wantAttention = []any{
		map[string]any{"kind": "domain_not_ready", "target": "example.org", "count": float64(1)},
		map[string]any{"kind": "queue_failing", "target": nil, "count": float64(1)},
		map[string]any{"kind": "blocklisted", "target": "bl.example.net", "count": nil},
		map[string]any{"kind": "sign_in_failures", "target": nil, "count": float64(25)},
	}
	if !reflect.DeepEqual(got["attention"], wantAttention) {
		t.Errorf("attention = %v", got["attention"])
	}

	f.fake.SetDown(true)
	f.expect("GET", "/api/v1/admin/overview", nil, 503, "mail_server_unavailable")
}

// Only what makes other servers distrust a domain's mail holds its noreply back.
func TestSendsTrusted(t *testing.T) {
	t.Parallel()
	for area, want := range map[string]bool{"SPF": false, "DKIM": false, "DMARC": false, "MX": true, "IPRev": true, "DANE": true} {
		if got := SendsTrusted([]mailadmin.MoxCheck{{Area: area, Errors: []string{"wrong"}}}); got != want {
			t.Errorf("%s wrong: trusted %v, want %v", area, got, want)
		}
	}
	if !SendsTrusted([]mailadmin.MoxCheck{{Area: "SPF"}, {Area: "DMARC", Errors: []string{dmarcReportsElsewhere}}}) {
		t.Error("a passing domain isn't trusted")
	}
}

func TestFailingAreas(t *testing.T) {
	t.Parallel()
	fail := func(area string) mailadmin.MoxCheck { return mailadmin.MoxCheck{Area: area, Errors: []string{"wrong"}} }
	for _, tc := range []struct {
		name   string
		checks []mailadmin.MoxCheck
		want   int
	}{
		{"none", nil, 0},
		{"passing", []mailadmin.MoxCheck{{Area: "MX"}, {Area: "SPF"}}, 0},
		{"optional only", []mailadmin.MoxCheck{fail("DANE"), fail("MTASTS")}, 0},
		{"required and optional", []mailadmin.MoxCheck{fail("MX"), fail("SPF"), fail("DANE"), {Area: "DKIM"}}, 2},
		{"an area twice", []mailadmin.MoxCheck{fail("DMARC"), fail("DMARC")}, 1},
		{"DMARC reports elsewhere", []mailadmin.MoxCheck{{Area: "DMARC", Errors: []string{dmarcReportsElsewhere}}}, 0},
		{"DMARC reports elsewhere and broken", []mailadmin.MoxCheck{{Area: "DMARC", Errors: []string{dmarcReportsElsewhere, "no DMARC record"}}}, 1},
		{"that text on another area", []mailadmin.MoxCheck{{Area: "SPF", Errors: []string{dmarcReportsElsewhere}}}, 1},
	} {
		if got := failingAreas(tc.checks); got != tc.want {
			t.Errorf("%s: %d failing, want %d", tc.name, got, tc.want)
		}
	}
}
