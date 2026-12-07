package api

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

func TestRefresher(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	var fail atomic.Bool
	var ahead atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	r := newRefresher(t.Context(), 2, time.Minute, now, func(_ context.Context, key string) (string, error) {
		n := calls.Add(1)
		if fail.Load() {
			return "", errors.New("unreachable")
		}
		return key + string(rune('0'+n)), nil
	})
	ctx := context.Background()

	if _, ok := r.last("a"); ok {
		t.Fatal("a result before any lookup")
	}
	got, err := r.get(ctx, "a", false)
	if err != nil || got.value != "a1" {
		t.Fatalf("get = %v, %v", got, err)
	}
	if got, err := r.get(ctx, "a", false); err != nil || got.value != "a1" || calls.Load() != 1 {
		t.Errorf("a fresh result was looked up again: %v, %v, %d calls", got, err, calls.Load())
	}
	if got, _ := r.get(ctx, "a", true); got.value != "a2" {
		t.Errorf("forced = %v", got)
	}

	// A failure keeps the last result.
	fail.Store(true)
	ahead.Store(int64(time.Minute))
	if _, err := r.get(ctx, "a", false); err == nil {
		t.Error("no error from a failed lookup")
	}
	if last, ok := r.last("a"); !ok || last.value != "a2" {
		t.Errorf("last after a failure = %v, %v", last, ok)
	}
	if err := r.forget(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.last("a"); ok {
		t.Error("forgotten result still there")
	}
}

// Lookups end with the background context, and waiting callers with theirs.
func TestRefresherStops(t *testing.T) {
	t.Parallel()
	background, stop := context.WithCancel(context.Background())
	r := newRefresher(background, 1, time.Minute, time.Now, func(ctx context.Context, _ string) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.get(ctx, "a", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting caller: %v", err)
	}
	r.refreshStale("b")
	stop()
	if _, err := r.get(context.Background(), "a", false); !errors.Is(err, context.Canceled) {
		t.Errorf("after the background ended: %v", err)
	}
}

// memoryChecks is a DomainCheckStore in memory.
type memoryChecks struct {
	mu   sync.Mutex
	rows map[string]mailadmin.StoredCheck
}

func (m *memoryChecks) LoadDomainChecks(context.Context) ([]mailadmin.StoredCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []mailadmin.StoredCheck{}
	for _, c := range m.rows {
		out = append(out, c)
	}
	return out, nil
}

func (m *memoryChecks) SaveDomainChecks(_ context.Context, domain string, checks []mailadmin.MoxCheck, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[domain] = mailadmin.StoredCheck{Domain: domain, Checks: checks, At: at}
	return nil
}

func (m *memoryChecks) DeleteDomainChecks(_ context.Context, domain string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, domain)
	return nil
}

func (m *memoryChecks) has(domain string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[domain]
	return ok
}

// The last check of each domain outlives the handlers that made it: new ones,
// as after a restart, answer it at once without checking again, and a removed
// domain's goes with it.
func TestMailAdminChecksKeptAcrossRestart(t *testing.T) {
	t.Parallel()
	f := newMailAdminFixture(t)
	kept := &memoryChecks{rows: map[string]mailadmin.StoredCheck{}}
	restart := func() {
		clock := func() time.Time { return time.Now().Add(time.Duration(f.ahead.Load())) }
		f.h, f.handler = newMailAdminHandlers(MailAdmin{
			Auth: f.auth, Server: f.h.Server, Activity: f.activity, Background: t.Context(), Checks: kept,
		}, clock)
	}
	restart()
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	waitFor(t, "the check to be kept", func() bool { return kept.has("example.org") })
	calls := f.fake.Calls("CheckDomain")

	restart()
	got := f.expect("GET", "/api/v1/admin/domains/example.org/checks", nil, 200, "")
	if checks, _ := got["checks"].([]any); len(checks) != 14 || got["ready"] != false || got["checkedAt"] == nil || got["checking"] != false {
		t.Errorf("checks after a restart = %v", got)
	}
	if listed := f.list("/api/v1/admin/domains")[0].(map[string]any); listed["checkedAt"] == nil || listed["checking"] != false {
		t.Errorf("domain after a restart = %v", listed)
	}
	if f.fake.Calls("CheckDomain") != calls {
		t.Error("a kept check under five minutes old was checked again")
	}

	f.expect("DELETE", "/api/v1/admin/domains/example.org", nil, 204, "")
	if kept.has("example.org") {
		t.Error("the removed domain's check is still kept")
	}
}
