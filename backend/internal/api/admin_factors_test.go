package api

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMailAdminFactors(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes/bob@example.org/factors"

	if got := f.list(path); len(got) != 0 {
		t.Fatalf("before = %v", got)
	}
	f.fake.AddFactor("bob@example.org", "totp", "Phone", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	f.fake.AddFactor("bob@example.org", "passkey", "Laptop", time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC))
	f.fake.AddAppPassword("bob@example.org", "Phone", "mail", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))

	listed := f.list(path)
	if len(listed) != 2 {
		t.Fatalf("listed = %v", listed)
	}
	want := map[string]any{"id": "1", "type": "totp", "name": "Phone", "createdAt": "2026-12-01T10:00:00Z", "lastUsedAt": nil}
	if first := listed[0].(map[string]any); !reflect.DeepEqual(first, want) {
		t.Errorf("first = %v, want %v", first, want)
	}

	reset := "/api/v1/admin/mailboxes/hello@example.org/factors/reset"
	f.expect("POST", reset, map[string]string{"confirm": "bob@example.org"}, 400, "confirm_mismatch")
	if f.fake.FactorCount("bob@example.org") != 2 {
		t.Fatal("a mismatched confirmation reset the factors")
	}
	f.expect("POST", reset, map[string]string{"confirm": " Hello@Example.org "}, 204, "")
	if f.fake.FactorCount("bob@example.org") != 0 || f.fake.AppPasswordCount("bob@example.org") != 0 {
		t.Errorf("after reset: %d factors, %d app passwords", f.fake.FactorCount("bob@example.org"), f.fake.AppPasswordCount("bob@example.org"))
	}
	if !reflect.DeepEqual(f.auth.signedOut, []string{"hello@example.org"}) {
		t.Errorf("signed out %v", f.auth.signedOut)
	}
	if entries := strings.Join(f.activity.lines(), "\n"); !strings.Contains(entries, adminID+" mailbox.factors.reset hello@example.org") {
		t.Errorf("activity = %v", entries)
	}
	f.expect("GET", "/api/v1/admin/mailboxes/nobody@example.org/factors", nil, 404, "not_found")
	f.expect("POST", "/api/v1/admin/mailboxes/nobody@example.org/factors/reset", map[string]string{"confirm": "nobody@example.org"}, 404, "not_found")
}

func TestMailAdminDomainSecondFactor(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/domains/example.org/second-factor"

	if got := f.expect("GET", path, nil, 200, ""); got["required"] != false || len(got) != 1 {
		t.Fatalf("before = %v", got)
	}
	f.expect("PUT", path, map[string]bool{"required": true}, 204, "")
	if f.fake.SecondFactor("example.org") != "required" {
		t.Fatalf("mox has %q", f.fake.SecondFactor("example.org"))
	}
	if got := f.expect("GET", "/api/v1/admin/domains/Example.org/second-factor", nil, 200, ""); got["required"] != true {
		t.Fatalf("after = %v", got)
	}
	f.expect("PUT", path, map[string]bool{"required": false}, 204, "")
	if f.fake.SecondFactor("example.org") != "optional" {
		t.Fatalf("mox has %q", f.fake.SecondFactor("example.org"))
	}
	f.expect("PUT", path, map[string]any{}, 400, "invalid_request")
	f.expect("GET", "/api/v1/admin/domains/example.net/second-factor", nil, 404, "not_found")
	f.expect("PUT", "/api/v1/admin/domains/example.net/second-factor", map[string]bool{"required": true}, 404, "not_found")

	entries := strings.Join(f.activity.lines(), "\n")
	if strings.Count(entries, adminID+" domain.second_factor example.org") != 2 {
		t.Errorf("activity = %v", entries)
	}
}

func TestMailAdminSecondFactorOnUpstreamMox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	f.fake.SetUpstream(true)
	f.expect("GET", "/api/v1/admin/domains/example.org/second-factor", nil, 409, "not_supported")
	f.expect("PUT", "/api/v1/admin/domains/example.org/second-factor", map[string]bool{"required": true}, 409, "not_supported")
	f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org/factors", nil, 409, "not_supported")
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/factors/reset", map[string]string{"confirm": "bob@example.org"}, 409, "not_supported")
	if len(f.auth.signedOut) != 0 {
		t.Errorf("signed out %v though nothing was reset", f.auth.signedOut)
	}
	if got := strings.Join(f.activity.lines(), "\n"); strings.Contains(got, "second_factor") || strings.Contains(got, "factors.reset") {
		t.Errorf("activity = %v", got)
	}
}
