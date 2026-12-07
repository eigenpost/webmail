package api

import (
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestReportLists(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	older := f.fake.DMARCReport("example.org", "example.net", at.Add(-48*time.Hour), 40, 2)
	newer := f.fake.DMARCReport("example.org", "example.com", at, 5, 0)
	f.fake.DMARCReport("example.net", "example.com", at, 7, 7)
	tls := f.fake.TLSReport("example.org", "example.net", at, 12, 1)

	got := f.list("/api/v1/admin/deliverability/reports/dmarc?domain=example.org")
	want := []any{
		map[string]any{
			"id": strconv.FormatInt(newer, 10), "domain": "example.org", "reporter": "example.com",
			"start": rfc3339(at.Add(-24 * time.Hour)), "end": rfc3339(at), "passed": float64(5), "failed": float64(0),
		},
		map[string]any{
			"id": strconv.FormatInt(older, 10), "domain": "example.org", "reporter": "example.net",
			"start": rfc3339(at.Add(-72 * time.Hour)), "end": rfc3339(at.Add(-48 * time.Hour)), "passed": float64(40), "failed": float64(2),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dmarc reports = %v", got)
	}
	if got := f.list("/api/v1/admin/deliverability/reports/dmarc"); len(got) != 3 {
		t.Errorf("every domain's dmarc reports = %v", got)
	}
	if got := f.list("/api/v1/admin/deliverability/reports/dmarc?domain=example.org&days=1"); len(got) != 1 {
		t.Errorf("one day's dmarc reports = %v", got)
	}
	gotTLS := f.list("/api/v1/admin/deliverability/reports/tls?domain=example.org")
	if len(gotTLS) != 1 || gotTLS[0].(map[string]any)["id"] != strconv.FormatInt(tls, 10) || gotTLS[0].(map[string]any)["passed"] != float64(12) {
		t.Errorf("tls reports = %v", gotTLS)
	}

	f.expect("GET", "/api/v1/admin/deliverability/reports/dmarc?days=91", nil, 400, "invalid_request")
	f.expect("GET", "/api/v1/admin/deliverability/reports/dmarc?days=0", nil, 400, "invalid_request")
	f.expect("GET", "/api/v1/admin/deliverability/reports/arc", nil, 404, "not_found")
}

func TestReportDetail(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	dmarc := strconv.FormatInt(f.fake.DMARCReport("example.org", "example.net", at, 40, 2), 10)
	tls := strconv.FormatInt(f.fake.TLSReport("example.org", "example.net", at, 12, 1), 10)

	got := f.expect("GET", "/api/v1/admin/deliverability/reports/dmarc/example.org/"+dmarc, nil, 200, "")
	row := func(ip string, count float64, result, disposition string) any {
		return map[string]any{
			"sourceIp": ip, "count": count, "disposition": disposition,
			"dkim": []any{map[string]any{"domain": "example.org", "selector": "fake", "result": result}},
			"spf":  []any{map[string]any{"domain": "example.org", "result": result}},
		}
	}
	want := map[string]any{
		"reporter": "example.net", "start": rfc3339(at.Add(-24 * time.Hour)), "end": rfc3339(at),
		"policy": map[string]any{"domain": "example.org", "p": "reject", "sp": "", "pct": float64(100)},
		"rows":   []any{row("192.0.2.1", 40, "pass", "none"), row("198.51.100.7", 2, "fail", "reject")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dmarc report = %v", got)
	}

	got = f.expect("GET", "/api/v1/admin/deliverability/reports/tls/example.org/"+tls, nil, 200, "")
	want = map[string]any{
		"reporter": "example.net", "start": rfc3339(at.Add(-24 * time.Hour)), "end": rfc3339(at),
		"policies": []any{map[string]any{
			"policy": "sts", "successes": float64(12),
			"failures": []any{map[string]any{
				"type": "certificate-expired", "sendingMta": "192.0.2.1", "receivingHost": "mail.example.org",
				"count": float64(1), "reason": "certificate expired",
			}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tls report = %v", got)
	}

	// Another domain's report, a report of the other kind, an id that isn't
	// one and a kind that isn't one are all not found.
	f.expect("GET", "/api/v1/admin/deliverability/reports/dmarc/example.net/"+dmarc, nil, 404, "not_found")
	f.expect("GET", "/api/v1/admin/deliverability/reports/dmarc/example.org/"+tls, nil, 404, "not_found")
	f.expect("GET", "/api/v1/admin/deliverability/reports/tls/example.org/abc", nil, 404, "not_found")
	f.expect("GET", "/api/v1/admin/deliverability/reports/arc/example.org/"+dmarc, nil, 404, "not_found")
}

func TestReportAddresses(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	path := "/api/v1/admin/domains/example.org/report-addresses"

	// A new domain's reports go to its postmaster, which a PUT of the same
	// body takes back unchanged.
	initial := map[string]any{
		"dmarc": map[string]any{"address": "dmarcreports@example.org", "mailbox": "postmaster@example.org"},
		"tls":   map[string]any{"address": "tlsreports@example.org", "mailbox": "postmaster@example.org"},
	}
	if got := f.expect("GET", path, nil, 200, ""); !reflect.DeepEqual(got, initial) {
		t.Fatalf("report addresses = %v", got)
	}
	f.expect("PUT", path, initial, 204, "")

	next := map[string]any{
		"dmarc": map[string]any{"address": "dmarc@example.org", "mailbox": "bob@example.org"},
		"tls":   map[string]any{"address": "", "mailbox": ""},
	}
	f.expect("PUT", path, next, 204, "")
	if got := f.expect("GET", path, nil, 200, ""); !reflect.DeepEqual(got, next) {
		t.Errorf("report addresses after the change = %v", got)
	}

	for _, c := range []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{"dmarc": map[string]any{"address": "dmarc@example.org", "mailbox": "carol@example.org"}, "tls": next["tls"]}, "dmarc.mailbox"},
		{map[string]any{"dmarc": map[string]any{"address": "dmarc@example.org", "mailbox": "bob@example.com"}, "tls": next["tls"]}, "dmarc.mailbox"},
		{map[string]any{"dmarc": next["dmarc"], "tls": map[string]any{"address": "tls@example.com", "mailbox": "bob@example.org"}}, "tls.address"},
		{map[string]any{"dmarc": next["dmarc"], "tls": map[string]any{"address": "tls@example.org", "mailbox": ""}}, "tls.mailbox"},
		{map[string]any{"dmarc": next["dmarc"], "tls": map[string]any{"address": "", "mailbox": "bob@example.org"}}, "tls.address"},
		{map[string]any{"dmarc": next["dmarc"]}, "tls"},
	} {
		got := f.expect("PUT", path, c.body, 400, "invalid_request")
		if got["field"] != c.field {
			t.Errorf("PUT %v: field = %v, want %s", c.body, got["field"], c.field)
		}
	}
	// A refused body changes nothing, the other kind included.
	refused := map[string]any{
		"dmarc": map[string]any{"address": "other@example.org", "mailbox": "bob@example.org"},
		"tls":   map[string]any{"address": "tls@example.org", "mailbox": "carol@example.org"},
	}
	f.expect("PUT", path, refused, 400, "invalid_request")
	if got := f.expect("GET", path, nil, 200, ""); !reflect.DeepEqual(got, next) {
		t.Errorf("report addresses after a refused change = %v", got)
	}

	f.expect("GET", "/api/v1/admin/domains/example.com/report-addresses", nil, 404, "not_found")
	f.expect("PUT", "/api/v1/admin/domains/example.com/report-addresses", next, 404, "not_found")

	f.activity.expect(t,
		adminID+" domain.add example.org", adminID+" mailbox.add bob@example.org",
		adminID+" domain.report_addresses example.org",
	)
}
