package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// newMailboxFixture is the dashboard with example.org and bob@example.org,
// who also takes mail at hello@example.org.
func newMailboxFixture(t *testing.T) *mailAdminFixture {
	t.Helper()
	f := newMailAdminFixture(t)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	added := f.expect("POST", "/api/v1/admin/mailboxes", map[string]string{"address": "bob@example.org", "password": "Bob-password-1"}, 201, "")
	if added["system"] != false {
		t.Errorf("new mailbox = %v, want system false", added)
	}
	f.expect("POST", "/api/v1/admin/mailboxes/bob@example.org/addresses", map[string]string{"address": "hello@example.org"}, 201, "")
	return f
}

func TestMailAdminSetPasswordLink(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes/bob@example.org/set-password-link"

	detail := f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org", nil, 200, "")
	if detail["setPasswordLinks"] != true {
		t.Errorf("setPasswordLinks = %v", detail["setPasswordLinks"])
	}
	f.expect("POST", path, map[string]string{"sendTo": " Bob@Example.net "}, 202, "")
	// Reached through an extra address, the link is still for the mailbox.
	f.expect("POST", "/api/v1/admin/mailboxes/hello@example.org/set-password-link", map[string]string{"sendTo": "bob@example.net"}, 202, "")
	if want := []string{"bob@example.org bob@example.net", "bob@example.org bob@example.net"}; !reflect.DeepEqual(f.auth.linked, want) {
		t.Errorf("links sent = %v", f.auth.linked)
	}
	if got := f.activity.lines(); !strings.Contains(strings.Join(got, "\n"), adminID+" mailbox.setPasswordLink bob@example.org") {
		t.Errorf("activity = %v", got)
	}

	for _, sendTo := range []string{"", "not an address", "BOB@example.org", "hello@example.org"} {
		f.expect("POST", path, map[string]string{"sendTo": sendTo}, 422, "invalid_address")
	}
	f.expect("POST", "/api/v1/admin/mailboxes/nobody@example.org/set-password-link", map[string]string{"sendTo": "bob@example.net"}, 404, "not_found")

	f.auth.mu.Lock()
	f.auth.linkErr, f.auth.noLinks = auth.ErrSystemMailOff, true
	f.auth.mu.Unlock()
	f.expect("POST", path, map[string]string{"sendTo": "bob@example.net"}, 404, "unsupported")
	if got := f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org", nil, 200, ""); got["setPasswordLinks"] != false {
		t.Errorf("without system mail setPasswordLinks = %v", got["setPasswordLinks"])
	}
	f.auth.mu.Lock()
	f.auth.linkErr, f.auth.noLinks = nil, false
	f.auth.mu.Unlock()

	f.expect("PUT", "/api/v1/admin/mailboxes/bob@example.org/system", map[string]bool{"system": true}, 204, "")
	f.expect("POST", path, map[string]string{"sendTo": "bob@example.net"}, 409, "system_mailbox")
	if got := f.expect("GET", "/api/v1/admin/mailboxes/bob@example.org", nil, 200, ""); got["setPasswordLinks"] != false || got["system"] != true {
		t.Errorf("system mailbox = %v", got)
	}
}

func TestMailAdminSystemMailbox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes/bob@example.org/system"

	f.expect("PUT", path, map[string]bool{"system": true}, 204, "")
	if !f.fake.System("bob@example.org") || f.fake.SignsIn("bob@example.org", "Bob-password-1") {
		t.Error("system on didn't stop the password")
	}
	listed := f.list("/api/v1/admin/mailboxes?domain=example.org")
	if len(listed) != 1 || listed[0].(map[string]any)["system"] != true {
		t.Errorf("list = %v", listed)
	}
	f.expect("PUT", path, map[string]bool{"system": false}, 204, "")
	if f.fake.System("bob@example.org") || !f.fake.SignsIn("bob@example.org", "Bob-password-1") {
		t.Error("system off didn't bring the password back")
	}
	if got := f.expect("PUT", path, map[string]any{}, 400, "invalid_request"); got["field"] != "system" {
		t.Errorf("missing system names %v", got["field"])
	}
	f.expect("PUT", "/api/v1/admin/mailboxes/nobody@example.org/system", map[string]bool{"system": true}, 404, "not_found")
	got := strings.Join(f.activity.lines(), "\n")
	for _, want := range []string{adminID + " mailbox.system.on bob@example.org", adminID + " mailbox.system.off bob@example.org"} {
		if !strings.Contains(got, want) {
			t.Errorf("activity = %v, want %q", got, want)
		}
	}
}

func TestMailAdminSendKeys(t *testing.T) {
	// Not parallel: it reads the default logger to show the key never reaches it.
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes/bob@example.org/send-keys"
	f.expect("PUT", "/api/v1/admin/mailboxes/bob@example.org/system", map[string]bool{"system": true}, 204, "")

	if got := f.list(path); len(got) != 0 {
		t.Fatalf("keys before = %v", got)
	}
	created := f.expect("POST", path, map[string]string{"name": " website "}, 201, "")
	key, _ := created["key"].(string)
	if !regexp.MustCompile(`^epsk_[A-Za-z0-9_-]{43}$`).MatchString(key) {
		t.Errorf("key = %q", key)
	}
	if created["name"] != "website" || created["lastUsedAt"] != nil || created["id"] == "" || created["createdAt"] == "" {
		t.Errorf("created = %v", created)
	}
	if !f.fake.SendsWith("bob@example.org", key) {
		t.Error("the key doesn't send")
	}
	second := f.expect("POST", path, map[string]string{"name": "alerts"}, 201, "")

	listed := f.list(path)
	if len(listed) != 2 {
		t.Fatalf("keys = %v", listed)
	}
	first := listed[0].(map[string]any)
	if first["id"] != created["id"] || first["name"] != "website" || first["lastUsedAt"] != nil || first["key"] != nil {
		t.Errorf("first listed = %v", first)
	}
	if listed[1].(map[string]any)["id"] != second["id"] {
		t.Errorf("not oldest first: %v", listed)
	}

	f.expect("POST", path, map[string]string{"name": "website"}, 409, "exists")
	for _, name := range []string{"", "   ", strings.Repeat("x", 65), "tab\there"} {
		if got := f.expect("POST", path, map[string]string{"name": name}, 400, "invalid_request"); got["field"] != "name" {
			t.Errorf("name %q names %v", name, got["field"])
		}
	}

	f.expect("DELETE", path+"/"+created["id"].(string), nil, 204, "")
	if f.fake.SendsWith("bob@example.org", key) {
		t.Error("a removed key still sends")
	}
	f.expect("DELETE", path+"/"+created["id"].(string), nil, 404, "not_found")
	f.expect("DELETE", path+"/not-a-number", nil, 404, "not_found")
	f.expect("GET", "/api/v1/admin/mailboxes/nobody@example.org/send-keys", nil, 404, "not_found")

	if strings.Contains(logged.String(), key) {
		t.Error("the key was logged")
	}
	entries := strings.Join(f.activity.lines(), "\n")
	if strings.Contains(entries, key) || !strings.Contains(entries, adminID+" mailbox.sendKey.add bob@example.org") ||
		!strings.Contains(entries, adminID+" mailbox.sendKey.remove bob@example.org") {
		t.Errorf("activity = %v", entries)
	}
}

// On an upstream mox the four routes answer not_supported, and mailboxes
// read as not system ones.
func TestMailAdminSystemOnUpstreamMox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	f.fake.SetUpstream(true)
	const base = "/api/v1/admin/mailboxes/bob@example.org"
	f.expect("PUT", base+"/system", map[string]bool{"system": true}, 409, "not_supported")
	f.expect("GET", base+"/send-keys", nil, 409, "not_supported")
	f.expect("POST", base+"/send-keys", map[string]string{"name": "website"}, 409, "not_supported")
	f.expect("DELETE", base+"/send-keys/1", nil, 409, "not_supported")
	if got := f.expect("GET", base, nil, 200, ""); got["system"] != false || got["setPasswordLinks"] != true {
		t.Errorf("mailbox = %v", got)
	}
	if status, _, _ := f.do(adminID, http.MethodGet, "/api/v1/admin/mailboxes?domain=example.org", nil); status != 200 {
		t.Errorf("list = %d", status)
	}
}

func TestMailAdminCreateSystemMailbox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	const path = "/api/v1/admin/mailboxes"

	got := f.expect("POST", path, map[string]any{"address": "alerts@example.org", "system": true}, 201, "")
	if got["system"] != true || got["address"] != "alerts@example.org" {
		t.Errorf("created = %v", got)
	}
	if !f.fake.System("alerts@example.org") {
		t.Error("the new mailbox isn't a system mailbox")
	}
	if got := f.expect("POST", path, map[string]any{"address": "news@example.org", "system": true, "password": "News-password-1"}, 400, "invalid_request"); got["field"] != "system" {
		t.Errorf("system with a password names %v", got["field"])
	}
	lines := strings.Join(f.activity.lines(), "\n")
	for _, want := range []string{adminID + " mailbox.add alerts@example.org", adminID + " mailbox.system.on alerts@example.org"} {
		if !strings.Contains(lines, want) {
			t.Errorf("activity = %v, want %q", lines, want)
		}
	}
}

func TestMailAdminCreateSystemMailboxOnUpstreamMox(t *testing.T) {
	t.Parallel()
	f := newMailboxFixture(t)
	f.fake.SetUpstream(true)
	f.expect("POST", "/api/v1/admin/mailboxes", map[string]any{"address": "alerts@example.org", "system": true}, 409, "not_supported")
	// The account added before mox said no is removed again, so the address stays free.
	for _, m := range f.list("/api/v1/admin/mailboxes?domain=example.org") {
		if m.(map[string]any)["address"] == "alerts@example.org" {
			t.Error("the unfinished mailbox was left behind")
		}
	}
}
