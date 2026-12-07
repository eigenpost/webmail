package api

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// memActivity is an activity log in memory.
type memActivity struct {
	mu      sync.Mutex
	entries []auth.AdminActivity
}

func (m *memActivity) RecordAdminActivity(_ context.Context, userID, action, target string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries = append(m.entries, auth.AdminActivity{
		ID: int64(len(m.entries) + 1), At: time.Date(2026, 11, 30, 12, 0, len(m.entries), 0, time.UTC),
		UserID: userID, UserAddress: userID + "@example.org", Action: action, Target: target,
	})
	return nil
}

func (m *memActivity) ListAdminActivity(_ context.Context, filter auth.ActivityFilter, before int64, limit int) ([]auth.AdminActivity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []auth.AdminActivity{}
	for i := len(m.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := m.entries[i]
		target := strings.ToLower(e.Target)
		atDomain := filter.Domain == "" || target == filter.Domain || strings.HasSuffix(target, "@"+filter.Domain)
		if (filter.UserID == "" || e.UserID == filter.UserID) && (before == 0 || e.ID < before) && atDomain {
			out = append(out, e)
		}
	}
	return out, nil
}

// lines is every entry as "user action target", oldest first.
func (m *memActivity) lines() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for _, e := range m.entries {
		out = append(out, e.UserID+" "+e.Action+" "+e.Target)
	}
	return out
}

func (m *memActivity) expect(t *testing.T, want ...string) {
	t.Helper()
	if got := m.lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("activity = %q, want %q", got, want)
	}
}

func TestActivityPages(t *testing.T) {
	t.Parallel()
	activity := &memActivity{}
	for i := range 150 {
		who := adminID
		if i%3 == 0 {
			who = "user-2"
		}
		if err := activity.RecordAdminActivity(context.Background(), who, "mailbox.add", "m"+strconv.Itoa(i)+"@example.org"); err != nil {
			t.Fatal(err)
		}
	}
	f := newPeopleFixture(t)
	f.activity = activity
	f.handler = NewPeopleAdminHandlers(PeopleAdmin{Auth: f.auth, Activity: activity})

	page := f.expect(http.MethodGet, "/api/v1/admin/activity", nil, 200, "")
	entries := page["entries"].([]any)
	first := entries[0].(map[string]any)
	if len(entries) != 100 || first["id"] != "150" || first["action"] != "mailbox.add" || first["target"] != "m149@example.org" ||
		first["at"] != "2026-11-30T12:02:29Z" || first["user"].(map[string]any)["id"] != adminID || page["next"] != "51" {
		t.Fatalf("first page: %d entries, first %v, next %v", len(entries), first, page["next"])
	}
	page = f.expect(http.MethodGet, "/api/v1/admin/activity?before=51", nil, 200, "")
	if entries := page["entries"].([]any); len(entries) != 50 || page["next"] != nil {
		t.Errorf("second page: %d entries, next %v", len(entries), page["next"])
	}
	page = f.expect(http.MethodGet, "/api/v1/admin/activity?user=user-2", nil, 200, "")
	if entries := page["entries"].([]any); len(entries) != 50 || entries[0].(map[string]any)["user"].(map[string]any)["id"] != "user-2" {
		t.Errorf("one person's: %d entries", len(entries))
	}
	f.expect(http.MethodGet, "/api/v1/admin/activity?before=x", nil, 400, "invalid_request")
}

func TestActivityByDomain(t *testing.T) {
	t.Parallel()
	activity := &memActivity{}
	for _, target := range []string{"example.net", "alice@example.org", "Bob@Example.net", "carol@notexample.net", "7", "dave@example.net"} {
		if err := activity.RecordAdminActivity(context.Background(), adminID, "mailbox.add", target); err != nil {
			t.Fatal(err)
		}
	}
	f := newPeopleFixture(t)
	f.activity = activity
	f.handler = NewPeopleAdminHandlers(PeopleAdmin{Auth: f.auth, Activity: activity})

	page := f.expect(http.MethodGet, "/api/v1/admin/activity?domain=Example.NET", nil, 200, "")
	var targets []string
	for _, e := range page["entries"].([]any) {
		targets = append(targets, e.(map[string]any)["target"].(string))
	}
	if want := []string{"dave@example.net", "Bob@Example.net", "example.net"}; !reflect.DeepEqual(targets, want) || page["next"] != nil {
		t.Errorf("example.net's = %q, next %v", targets, page["next"])
	}
}
