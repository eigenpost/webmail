package api

import (
	"reflect"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMailAdminHoldRules(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")

	if got := f.list("/api/v1/admin/queue/hold-rules"); len(got) != 0 {
		t.Fatalf("rules before any = %v", got)
	}
	byMailbox := f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"mailbox": "Bob@Example.org"}, 201, "")
	want := map[string]any{"id": "1", "mailbox": "bob@example.org", "senderDomain": "", "recipientDomain": ""}
	if !reflect.DeepEqual(byMailbox, want) {
		t.Errorf("rule by mailbox = %v, want %v", byMailbox, want)
	}
	f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"recipientDomain": "Example.NET."}, 201, "")
	if rules := f.fake.HoldRules(); len(rules) != 2 || rules[0].Account != "bob@example.org" || rules[1].RecipientDomain != "example.net" {
		t.Errorf("rules at the server = %+v", rules)
	}
	got := f.list("/api/v1/admin/queue/hold-rules")
	if len(got) != 2 || !reflect.DeepEqual(got[0], want) || got[1].(map[string]any)["recipientDomain"] != "example.net" || got[1].(map[string]any)["mailbox"] != "" {
		t.Errorf("rules = %v", got)
	}

	f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{}, 400, "invalid_request")
	f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"mailbox": " ", "senderDomain": " "}, 400, "invalid_request")
	if object := f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"mailbox": "nobody@example.org"}, 400, "invalid_request"); object["field"] != "mailbox" {
		t.Errorf("unknown mailbox answered %v", object)
	}
	f.expect("POST", "/api/v1/admin/queue/hold-rules", map[string]string{"senderDomain": "not a domain"}, 400, "invalid_request")

	f.expect("DELETE", "/api/v1/admin/queue/hold-rules/1", nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/queue/hold-rules/1", nil, 404, "not_found")
	f.expect("DELETE", "/api/v1/admin/queue/hold-rules/x", nil, 404, "not_found")
	if rules := f.fake.HoldRules(); len(rules) != 1 || rules[0].RecipientDomain != "example.net" {
		t.Errorf("rules left at the server = %+v", rules)
	}

	f.activity.expect(t,
		adminID+" domain.add example.org",
		adminID+" mailbox.add bob@example.org",
		adminID+" hold_rule.add bob@example.org",
		adminID+" hold_rule.add example.net",
		adminID+" hold_rule.remove bob@example.org",
	)
}

func TestMailAdminHistoryFilters(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "alice@example.org", "password": "Alice-password-1"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	now := time.Now().UTC().Truncate(time.Second)
	f.fake.Retire(moxtest.Retired{Account: "alice@example.org", From: "alice@example.org", To: "carol@example.net", Subject: "Sent", Finished: now.Add(-time.Hour), Delivered: true, Attempts: 1})
	f.fake.Retire(moxtest.Retired{Account: "alice@example.org", From: "alice@example.org", To: "dave@example.net", Subject: "Bounced", Finished: now.Add(-2 * time.Hour), Attempts: 3, LastError: "550 no such user"})
	f.fake.Retire(moxtest.Retired{Account: "bob@example.org", From: "bob@example.org", To: "erin@example.net", Subject: "Bob's", Finished: now.Add(-3 * time.Hour), Delivered: true, Attempts: 1})

	subjects := func(path string) []string {
		t.Helper()
		out := []string{}
		for _, m := range f.list(path) {
			out = append(out, m.(map[string]any)["subject"].(string))
		}
		return out
	}
	for path, want := range map[string][]string{
		"/api/v1/admin/queue/history":                                                   {"Bounced", "Sent", "Bob's"},
		"/api/v1/admin/queue/history?result=all":                                        {"Bounced", "Sent", "Bob's"},
		"/api/v1/admin/queue/history?result=failed":                                     {"Bounced"},
		"/api/v1/admin/queue/history?result=delivered":                                  {"Sent", "Bob's"},
		"/api/v1/admin/queue/history?mailbox=Alice@example.org":                         {"Bounced", "Sent"},
		"/api/v1/admin/queue/history?mailbox=bob@example.org&result=failed":             {},
		"/api/v1/admin/queue/history?mailbox=alice@example.org&result=delivered&days=1": {"Sent"},
	} {
		if got := subjects(path); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	for _, query := range []string{"result=bounced", "mailbox=nobody@example.org", "mailbox=not-an-address"} {
		if object := f.expect("GET", "/api/v1/admin/queue/history?"+query, nil, 400, "invalid_request"); object["field"] == nil {
			t.Errorf("%s answered without a field: %v", query, object)
		}
	}
}

func TestMailAdminNewMailboxKeepsHistory(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	if settings, _ := f.fake.Settings("bob@example.org"); settings.KeepRetiredMessages != mailadmin.HistoryKept {
		t.Errorf("a mailbox made in the dashboard keeps its history %v, want %v", settings.KeepRetiredMessages, mailadmin.HistoryKept)
	}
}

func TestMailAdminSuppressed(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	at := time.Now().UTC().Truncate(time.Second)
	f.fake.Suppress("bob@example.org", moxtest.Suppression{Address: "carol@example.net", Reason: "550 5.1.1 no such user\nfull bounce", Created: at})
	f.fake.Suppress("bob@example.org", moxtest.Suppression{Address: "dave@example.net", Manual: true, Created: at})

	got := f.list("/api/v1/admin/mailboxes/Bob@example.org/suppressed")
	want := []any{
		map[string]any{"address": "carol@example.net", "reason": "550 5.1.1 no such user", "at": at.Format(time.RFC3339), "manual": false},
		map[string]any{"address": "dave@example.net", "reason": "", "at": at.Format(time.RFC3339), "manual": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("suppressed = %v, want %v", got, want)
	}

	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/suppressed/carol@example.net", nil, 204, "")
	// Gone already: answered the same.
	f.expect("DELETE", "/api/v1/admin/mailboxes/bob@example.org/suppressed/carol@example.net", nil, 204, "")
	if got := f.list("/api/v1/admin/mailboxes/bob@example.org/suppressed"); len(got) != 1 {
		t.Errorf("after the remove = %v", got)
	}
	f.expect("GET", "/api/v1/admin/mailboxes/nobody@example.org/suppressed", nil, 404, "not_found")
	f.expect("DELETE", "/api/v1/admin/mailboxes/nobody@example.org/suppressed/carol@example.net", nil, 404, "not_found")

	f.activity.expect(t,
		adminID+" domain.add example.org",
		adminID+" mailbox.add bob@example.org",
		adminID+" suppressed.remove bob@example.org",
		adminID+" suppressed.remove bob@example.org",
	)
}
