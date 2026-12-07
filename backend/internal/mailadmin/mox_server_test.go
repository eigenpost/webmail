package mailadmin_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMoxAccountLimits(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	fake.SetUsage("alice@example.org", 4096)

	limits := mailadmin.MoxLimits{Storage: 1 << 30, Send: 200, NewRecipients: 50}
	must(t, "set limits", m.SetLimits(ctx, "alice@example.org", limits))
	account, err := m.Account(ctx, "alice@example.org")
	must(t, "account", err)
	if account.Limits != limits || account.StorageUsed != 4096 {
		t.Errorf("account = %+v", account)
	}
	saved, delay := fake.AccountLimits("alice@example.org")
	if saved != (moxtest.Limits{Storage: 1 << 30, Send: 200, NewRecipients: 50}) || !delay {
		t.Errorf("saved %+v, first-time delay %v", saved, delay)
	}
	if !fake.OwnPassword("alice@example.org") {
		t.Error("setting limits took away choosing one's own password")
	}
	if err := m.SetLimits(ctx, "alice@example.org", mailadmin.MoxLimits{Send: -1}); !isRejectedErr(err) {
		t.Errorf("negative limit: %v", err)
	}
}

func TestMoxQueue(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	id := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "bob@example.net", Subject: "Hello", Size: 900, Attempts: 2, LastError: "450 try later\nmore"})

	queue, err := m.Queue(ctx)
	must(t, "queue", err)
	if len(queue) != 1 {
		t.Fatalf("queue = %+v", queue)
	}
	q := queue[0]
	if q.ID != id || q.From != "alice@example.org" || q.To != "bob@example.net" || q.Attempts != 2 || q.MaxAttempts != 8 || q.LastError != "450 try later" || q.LastAttempt == nil {
		t.Errorf("queued = %+v", q)
	}

	must(t, "hold", m.QueueHold(ctx, id, true))
	if got, _ := fake.Message(id); !got.Held {
		t.Error("not held")
	}
	must(t, "release", m.QueueHold(ctx, id, false))
	must(t, "retry", m.QueueRetry(ctx, id))
	if got, _ := fake.Message(id); got.Held || got.NextAttempt.After(time.Now()) {
		t.Errorf("after release and retry: %+v", got)
	}
	must(t, "drop", m.QueueDrop(ctx, id))
	if _, ok := fake.Message(id); ok {
		t.Error("still queued")
	}
	for name, err := range map[string]error{
		"retry": m.QueueRetry(ctx, id), "hold": m.QueueHold(ctx, id, true), "drop": m.QueueDrop(ctx, id),
	} {
		if !errors.Is(err, mailadmin.ErrNotFound) {
			t.Errorf("%s of a message gone: %v", name, err)
		}
	}
}

func TestMoxQueueApply(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	a := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "bob@example.net"})
	b := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "carol@example.net"})
	c := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "dave@example.net"})

	done, err := m.QueueApply(ctx, mailadmin.QueueHoldBack, []int64{a, c, 99})
	must(t, "hold", err)
	if !reflect.DeepEqual(done, []int64{a, c}) || fake.Calls("QueueHoldSet") != 1 {
		t.Errorf("held %v in %d calls", done, fake.Calls("QueueHoldSet"))
	}
	if got, _ := fake.Message(b); got.Held {
		t.Error("held one not asked for")
	}
	done, err = m.QueueApply(ctx, mailadmin.QueueRemove, []int64{a, b})
	must(t, "remove", err)
	if !reflect.DeepEqual(done, []int64{a, b}) {
		t.Errorf("removed %v", done)
	}
	// Ids none of which are queued, or none at all, leave the queue alone.
	for _, ids := range [][]int64{{a, b}, nil} {
		done, err = m.QueueApply(ctx, mailadmin.QueueRemove, ids)
		must(t, "remove nothing", err)
		if len(done) != 0 {
			t.Errorf("removed %v", done)
		}
	}
	if _, ok := fake.Message(c); !ok || fake.Calls("QueueDrop") != 1 {
		t.Errorf("removing nothing reached mox: %d calls", fake.Calls("QueueDrop"))
	}
	if _, err := m.QueueApply(ctx, "bounce", []int64{c}); err == nil {
		t.Error("an unknown action was made")
	}
}

func TestMoxRetired(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	now := time.Now()
	fake.Retire(moxtest.Retired{From: "alice@example.org", To: "bob@example.net", Finished: now.Add(-time.Hour), Delivered: true, Attempts: 1})
	fake.Retire(moxtest.Retired{From: "alice@example.org", To: "carol@example.net", Finished: now.Add(-2 * time.Hour), Attempts: 8, LastError: "550 no such user"})
	fake.Retire(moxtest.Retired{From: "alice@example.org", To: "dave@example.net", Finished: now.Add(-10 * 24 * time.Hour), Delivered: true, Attempts: 1})

	got, err := m.Retired(context.Background(), now.Add(-7*24*time.Hour))
	must(t, "retired", err)
	if len(got) != 2 || got[0].To != "bob@example.net" || !got[0].Delivered || got[0].LastError != "" ||
		got[1].Delivered || got[1].LastError != "550 no such user" {
		t.Errorf("retired = %+v", got)
	}
}

func TestMoxSignIns(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	now := time.Now().UTC().Truncate(time.Second)
	fake.RecordSignIn(moxtest.SignIn{Account: "alice@example.org", Address: "alice@example.org", Result: "ok", RemoteIP: "192.0.2.1", Protocol: "imap", Mechanism: "plain", Last: now.Add(-time.Hour)})
	fake.RecordSignIn(moxtest.SignIn{Account: "alice@example.org", Address: "alice@example.org", Result: "badcreds", RemoteIP: "198.51.100.7", Protocol: "submission", Mechanism: "plain", Count: 5, Last: now})
	fake.RecordSignIn(moxtest.SignIn{Account: "bob@example.org", Address: "bob@example.org", Result: "ok", Last: now})

	got, err := m.SignIns(context.Background(), "alice@example.org", 50)
	must(t, "sign-ins", err)
	if len(got) != 2 || got[0].Result != "badcreds" || got[0].Count != 5 || !got[0].Last.Equal(now) || got[0].RemoteIP != "198.51.100.7" || got[1].Protocol != "imap" {
		t.Errorf("sign-ins = %+v", got)
	}
	all, err := m.SignIns(context.Background(), "", 50)
	must(t, "all sign-ins", err)
	if len(all) != 3 {
		t.Errorf("all sign-ins = %+v", all)
	}
}

func TestMoxDeliverability(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	lists, err := m.Blocklists(ctx)
	must(t, "no blocklists", err)
	if len(lists) != 0 {
		t.Errorf("blocklists without any = %+v", lists)
	}
	fake.SetBlocklists(map[string]map[string]string{"192.0.2.1": {"bl.example.net": "fail: listed for spam", "dnsbl.example.org": "pass"}})
	lists, err = m.Blocklists(ctx)
	must(t, "blocklists", err)
	want := []mailadmin.MoxBlocklist{
		{IP: "192.0.2.1", List: "bl.example.net", Listed: true, Detail: "fail: listed for spam"},
		{IP: "192.0.2.1", List: "dnsbl.example.org"},
	}
	if !reflect.DeepEqual(lists, want) {
		t.Errorf("blocklists = %+v", lists)
	}

	now := time.Now()
	fake.DMARCReport("example.org", "example.net", now.Add(-24*time.Hour), 10, 2)
	fake.DMARCReport("example.org", "example.net", now.Add(-48*time.Hour), 5, 0)
	fake.DMARCReport("example.org", "example.com", now.Add(-40*24*time.Hour), 1, 1)
	fake.TLSReport("example.org", "example.net", now.Add(-24*time.Hour), 30, 1)
	dmarc, err := m.DMARCReports(ctx, "example.org", now.Add(-30*24*time.Hour), now)
	must(t, "dmarc", err)
	if !reflect.DeepEqual(dmarc, []mailadmin.MoxDMARCReporter{{Reporter: "example.net", Messages: 17, Passed: 15, Failed: 2}}) {
		t.Errorf("dmarc = %+v", dmarc)
	}
	tls, err := m.TLSReports(ctx, "example.org", now.Add(-30*24*time.Hour), now)
	must(t, "tls", err)
	if !reflect.DeepEqual(tls, []mailadmin.MoxTLSReporter{{Reporter: "example.net", Succeeded: 30, Failed: 1}}) {
		t.Errorf("tls = %+v", tls)
	}
}

func TestMoxDomainSettings(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "disable", m.SetDomainDisabled(ctx, "example.org", true))
	domains, err := m.Domains(ctx)
	must(t, "domains", err)
	if !fake.DomainDisabled("example.org") || !domains[0].Disabled {
		t.Errorf("not disabled: %+v", domains)
	}
	if err := m.SetDomainDisabled(ctx, "example.com", true); err == nil {
		t.Error("disabled a domain the server doesn't have")
	}
	configs, err := m.ClientConfigs(ctx, "example.org")
	must(t, "client configs", err)
	if len(configs) != 3 || configs[1] != (mailadmin.MoxClientConfig{Protocol: "IMAP", Host: "mail.example.net", Port: 993, Note: "with TLS"}) {
		t.Errorf("client configs = %+v", configs)
	}
	version, err := m.Version(ctx)
	must(t, "version", err)
	if version != "v0.0.15" {
		t.Errorf("version = %q", version)
	}
}

func TestMoxRetiredMatching(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	now := time.Now()
	fake.Retire(moxtest.Retired{Account: "alice@example.org", From: "alice@example.org", To: "bob@example.net", Finished: now.Add(-time.Hour), Delivered: true, Attempts: 1})
	fake.Retire(moxtest.Retired{Account: "alice@example.org", From: "alice@example.org", To: "carol@example.net", Finished: now.Add(-2 * time.Hour), Attempts: 8, LastError: "550 no such user"})
	fake.Retire(moxtest.Retired{Account: "bob@example.org", From: "bob@example.org", To: "dave@example.net", Finished: now.Add(-3 * time.Hour), Attempts: 8, LastError: "550 no such user"})

	failed := false
	for _, tc := range []struct {
		name   string
		filter mailadmin.MoxRetiredFilter
		want   []string
	}{
		{"all", mailadmin.MoxRetiredFilter{}, []string{"bob@example.net", "carol@example.net", "dave@example.net"}},
		{"one mailbox", mailadmin.MoxRetiredFilter{Account: "alice@example.org"}, []string{"bob@example.net", "carol@example.net"}},
		{"failed", mailadmin.MoxRetiredFilter{Delivered: &failed}, []string{"carol@example.net", "dave@example.net"}},
		{"one mailbox's failed", mailadmin.MoxRetiredFilter{Account: "bob@example.org", Delivered: &failed}, []string{"dave@example.net"}},
	} {
		got, err := m.RetiredMatching(context.Background(), now.Add(-24*time.Hour), tc.filter)
		must(t, tc.name, err)
		to := []string{}
		for _, r := range got {
			to = append(to, r.To)
		}
		if !reflect.DeepEqual(to, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, to, tc.want)
		}
	}
}

func TestMoxHoldRules(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	queued := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "bob@example.net"})
	other := fake.Enqueue(moxtest.Queued{From: "alice@example.org", To: "carol@example.com"})

	rule, err := m.HoldRuleAdd(ctx, mailadmin.MoxHoldRule{RecipientDomain: "example.net"})
	must(t, "add", err)
	if rule.ID == 0 || rule.RecipientDomain != "example.net" || rule.Account != "" || rule.SenderDomain != "" {
		t.Errorf("rule = %+v", rule)
	}
	if q, _ := fake.Message(queued); !q.Held {
		t.Error("queued mail the rule matches isn't held")
	}
	if q, _ := fake.Message(other); q.Held {
		t.Error("held mail the rule doesn't match")
	}
	byAccount, err := m.HoldRuleAdd(ctx, mailadmin.MoxHoldRule{Account: "alice@example.org"})
	must(t, "add by mailbox", err)

	rules, err := m.HoldRules(ctx)
	must(t, "list", err)
	if !reflect.DeepEqual(rules, []mailadmin.MoxHoldRule{rule, byAccount}) {
		t.Errorf("rules = %+v", rules)
	}
	must(t, "remove", m.HoldRuleRemove(ctx, rule.ID))
	if q, _ := fake.Message(queued); !q.Held {
		t.Error("removing the rule released its mail")
	}
	if err := m.HoldRuleRemove(ctx, rule.ID); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("removing it again: %v", err)
	}
	if _, err := m.HoldRuleAdd(ctx, mailadmin.MoxHoldRule{SenderDomain: "not a domain"}); !isRejectedErr(err) {
		t.Errorf("a bad domain: %v", err)
	}
}

func TestMoxReportsOneByOne(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	older := fake.DMARCReport("example.org", "example.net", now.Add(-48*time.Hour), 5, 0)
	newer := fake.DMARCReport("example.org", "example.com", now.Add(-24*time.Hour), 10, 2)
	fake.DMARCReport("example.com", "example.net", now.Add(-24*time.Hour), 1, 1)
	tlsID := fake.TLSReport("example.org", "example.net", now.Add(-24*time.Hour), 30, 1)

	dmarc, err := m.DMARCReportList(ctx, "example.org", now.Add(-30*24*time.Hour), now)
	must(t, "dmarc list", err)
	want := []mailadmin.MoxReport{
		{ID: newer, Domain: "example.org", Reporter: "example.com", Start: now.Add(-48 * time.Hour), End: now.Add(-24 * time.Hour), Passed: 10, Failed: 2},
		{ID: older, Domain: "example.org", Reporter: "example.net", Start: now.Add(-72 * time.Hour), End: now.Add(-48 * time.Hour), Passed: 5},
	}
	if !reflect.DeepEqual(dmarc, want) {
		t.Errorf("dmarc list = %+v\nwant %+v", dmarc, want)
	}
	report, err := m.DMARCReport(ctx, "example.org", newer)
	must(t, "dmarc report", err)
	if report.Reporter != "example.com" || report.Policy != (mailadmin.MoxDMARCPolicy{Domain: "example.org", P: "reject", Pct: 100}) ||
		len(report.Rows) != 2 || report.Rows[1].Count != 2 || report.Rows[1].Disposition != "reject" ||
		report.Rows[1].DKIM[0] != (mailadmin.MoxDKIMResult{Domain: "example.org", Selector: "fake", Result: "fail"}) ||
		report.Rows[0].SPF[0] != (mailadmin.MoxSPFResult{Domain: "example.org", Result: "pass"}) {
		t.Errorf("dmarc report = %+v", report)
	}

	tls, err := m.TLSReportList(ctx, "", now.Add(-30*24*time.Hour), now)
	must(t, "tls list", err)
	if len(tls) != 1 || tls[0].ID != tlsID || tls[0].Passed != 30 || tls[0].Failed != 1 || !tls[0].End.Equal(now.Add(-24*time.Hour)) {
		t.Errorf("tls list = %+v", tls)
	}
	tlsReport, err := m.TLSReport(ctx, "example.org", tlsID)
	must(t, "tls report", err)
	if len(tlsReport.Policies) != 1 || tlsReport.Policies[0].Successes != 30 || len(tlsReport.Policies[0].Failures) != 1 ||
		tlsReport.Policies[0].Failures[0] != (mailadmin.MoxTLSFailure{Type: "certificate-expired", SendingMTA: "192.0.2.1", ReceivingHost: "mail.example.org", Count: 1, Reason: "certificate expired"}) {
		t.Errorf("tls report = %+v", tlsReport)
	}

	// A report is found only under its own domain.
	for name, err := range map[string]error{
		"dmarc under another domain": func() error { _, err := m.DMARCReport(ctx, "example.com", newer); return err }(),
		"missing dmarc":              func() error { _, err := m.DMARCReport(ctx, "example.org", 999); return err }(),
		"tls under another domain":   func() error { _, err := m.TLSReport(ctx, "example.com", tlsID); return err }(),
	} {
		if !errors.Is(err, mailadmin.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
