package api

import (
	"strings"
	"testing"
	"time"
)

func TestMailAdminAppPasswords(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes/bob@example.org/app-passwords"

	if got := f.list(path); len(got) != 0 {
		t.Fatalf("before = %v", got)
	}
	// The person makes them; mox lists them by name, the dashboard oldest first.
	older := f.fake.AddAppPassword("bob@example.org", "Phone", "calendar", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	f.fake.AddAppPassword("bob@example.org", "Laptop", "both", time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC))

	listed := f.list(path)
	if len(listed) != 2 {
		t.Fatalf("listed = %v", listed)
	}
	first := listed[0].(map[string]any)
	want := map[string]any{"id": "1", "name": "Phone", "scope": "calendar", "createdAt": "2026-12-01T10:00:00Z", "lastUsedAt": nil, "lastAddress": ""}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("first[%s] = %v, want %v", k, first[k], v)
		}
	}
	if len(first) != len(want) {
		t.Errorf("first = %v, want only %v", first, want)
	}
	if listed[1].(map[string]any)["name"] != "Laptop" {
		t.Errorf("not oldest first: %v", listed)
	}

	// Through an extra address, it is still the mailbox's.
	f.expect("DELETE", "/api/v1/admin/mailboxes/hello@example.org/app-passwords/1", nil, 204, "")
	if older != 1 || f.fake.AppPasswordCount("bob@example.org") != 1 {
		t.Errorf("after remove: %d left", f.fake.AppPasswordCount("bob@example.org"))
	}
	f.expect("DELETE", path+"/1", nil, 404, "not_found")
	f.expect("DELETE", path+"/not-a-number", nil, 404, "not_found")
	f.expect("GET", "/api/v1/admin/mailboxes/nobody@example.org/app-passwords", nil, 404, "not_found")
	// No create: only the person makes their own.
	for _, route := range MailAdminRoutes() {
		if strings.HasPrefix(route, "POST ") && strings.Contains(route, "app-passwords") {
			t.Errorf("an administrator route makes app passwords: %s", route)
		}
	}

	entries := strings.Join(f.activity.lines(), "\n")
	if !strings.Contains(entries, adminID+" mailbox.appPassword.remove hello@example.org") {
		t.Errorf("activity = %v", entries)
	}
}

func TestMailAdminAppPasswordsOnUpstreamMox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	f.fake.SetUpstream(true)
	const path = "/api/v1/admin/mailboxes/bob@example.org/app-passwords"
	f.expect("GET", path, nil, 409, "not_supported")
	f.expect("DELETE", path+"/1", nil, 409, "not_supported")
	if got := f.activity.lines(); strings.Contains(strings.Join(got, "\n"), "appPassword") {
		t.Errorf("activity = %v", got)
	}
}
