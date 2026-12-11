package devicesetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

var start = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// memoryLinks keeps due links by their hash, as one byte each.
type memoryLinks struct {
	mu    sync.Mutex
	links []Due
	// failDue fails listing when set.
	failDue error
}

func (m *memoryLinks) Due(_ context.Context, before time.Time) ([]Due, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDue != nil {
		return nil, m.failDue
	}
	var out []Due
	for _, d := range m.links {
		if !d.CreatedAt.After(before) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memoryLinks) Delete(_ context.Context, hash []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links = slices.DeleteFunc(m.links, func(d Due) bool { return bytes.Equal(d.TokenHash, hash) })
	return nil
}

func (m *memoryLinks) left() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []int64
	for _, d := range m.links {
		out = append(out, d.AppPasswordID)
	}
	return out
}

// fakeAppPasswords holds app passwords per account; errs answers an account's
// calls with an error instead.
type fakeAppPasswords struct {
	mu       sync.Mutex
	accounts map[string][]identity.AppPassword
	errs     map[string]error
	removed  []string
}

func (f *fakeAppPasswords) ListAppPasswords(_ context.Context, _, accountID string) ([]identity.AppPassword, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[accountID]; err != nil {
		return nil, err
	}
	return slices.Clone(f.accounts[accountID]), nil
}

func (f *fakeAppPasswords) RemoveAppPassword(_ context.Context, userID, accountID string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.accounts[accountID]
	for i, p := range list {
		if p.ID == id {
			f.accounts[accountID] = slices.Delete(list, i, i+1)
			f.removed = append(f.removed, fmt.Sprintf("%s %s %d", userID, accountID, id))
			return nil
		}
	}
	return identity.ErrNotFound
}

func due(id int64, account string, created time.Time) Due {
	return Due{TokenHash: []byte{byte(id)}, UserID: "user-1", AccountID: account, AppPasswordID: id, CreatedAt: created}
}

func TestCloseRemovesUnusedAppPasswords(t *testing.T) {
	t.Parallel()
	var logged bytes.Buffer
	links := &memoryLinks{links: []Due{
		due(1, "acct-1", start.Add(-11*time.Minute)),            // unused: removed
		due(2, "acct-1", start.Add(-10*time.Minute)),            // used: stays
		due(3, "acct-1", start.Add(-20*time.Minute)),            // removed in Settings meanwhile
		due(4, "acct-1", start.Add(-9*time.Minute)),             // still open
		due(5, "acct-gone", start.Add(-11*time.Minute)),         // account must sign in again
		due(6, "acct-down", start.Add(-11*time.Minute)),         // service down: next round
		due(7, "acct-down", start.Add(-25*time.Hour)),           // down for a day: given up
		due(8, "acct-deleted", start.Add(-11*time.Minute)),      // account deleted
		due(9, "acct-needs-factor", start.Add(-11*time.Minute)), // needs a second factor
	}}
	service := &fakeAppPasswords{
		accounts: map[string][]identity.AppPassword{"acct-1": {
			{ID: 1, Name: "iPhone"},
			{ID: 2, Name: "Mac", LastUsed: start.Add(-5 * time.Minute)},
			{ID: 4, Name: "iPad"},
			{ID: 10, Name: "Laptop"},
		}},
		errs: map[string]error{
			"acct-gone":         fmt.Errorf("%w: %w", identity.ErrInvalidGrant, identity.ErrInvalidToken),
			"acct-down":         fmt.Errorf("identity: listing: %w", identity.ErrUnavailable),
			"acct-deleted":      fmt.Errorf("account: %w", auth.ErrMailAccountNotFound),
			"acct-needs-factor": identity.ErrFactorNeeded,
		},
	}
	c := Closer{Links: links, AppPasswords: service, Logger: slog.New(slog.NewTextHandler(&logged, nil)), Now: func() time.Time { return start }}
	c.Close(context.Background())

	if want := []string{"user-1 acct-1 1"}; !slices.Equal(service.removed, want) {
		t.Errorf("removed = %v, want %v", service.removed, want)
	}
	if got, want := links.left(), []int64{4, 6}; !slices.Equal(got, want) {
		t.Errorf("links left = %v, want %v", got, want)
	}
	var ids []int64
	for _, p := range service.accounts["acct-1"] {
		ids = append(ids, p.ID)
	}
	if want := []int64{2, 4, 10}; !slices.Equal(ids, want) {
		t.Errorf("app passwords left = %v, want %v", ids, want)
	}
	if !bytes.Contains(logged.Bytes(), []byte("trying again next round")) {
		t.Errorf("the failure wasn't logged:\n%s", logged.String())
	}

	// The service is back: the link left for the next round closes.
	service.mu.Lock()
	delete(service.errs, "acct-down")
	service.accounts["acct-down"] = []identity.AppPassword{{ID: 6, Name: "iPhone"}}
	service.mu.Unlock()
	c.Close(context.Background())
	if got, want := links.left(), []int64{4}; !slices.Equal(got, want) {
		t.Errorf("links left = %v, want %v", got, want)
	}
	if len(service.accounts["acct-down"]) != 0 {
		t.Errorf("acct-down still has %v", service.accounts["acct-down"])
	}
}

func TestCloseWithoutTheIdentityService(t *testing.T) {
	t.Parallel()
	links := &memoryLinks{links: []Due{due(1, "acct-1", start.Add(-11*time.Minute)), due(2, "acct-1", start)}}
	Closer{Links: links, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return start }}.Close(context.Background())
	if got, want := links.left(), []int64{2}; !slices.Equal(got, want) {
		t.Errorf("links left = %v, want %v", got, want)
	}
}

func TestCloseListingFails(t *testing.T) {
	t.Parallel()
	var logged bytes.Buffer
	links := &memoryLinks{failDue: errors.New("database down")}
	Closer{Links: links, AppPasswords: &fakeAppPasswords{}, Logger: slog.New(slog.NewTextHandler(&logged, nil))}.Close(context.Background())
	if !bytes.Contains(logged.Bytes(), []byte("database down")) {
		t.Errorf("the failure wasn't logged:\n%s", logged.String())
	}
}

// Run stops with its context.
func TestRunStops(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Closer{Links: &memoryLinks{}, Logger: slog.New(slog.DiscardHandler)}.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't stop")
	}
}

func TestLinkOpenAt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		first time.Duration
		at    time.Duration
		want  bool
	}{
		{"new", 0, 0, true},
		{"before ten minutes", 0, 10*time.Minute - time.Nanosecond, true},
		{"at ten minutes", 0, 10 * time.Minute, false},
		{"retry", time.Minute, 2 * time.Minute, true},
		{"two minutes after the first download", time.Minute, 3 * time.Minute, false},
		{"retry past ten minutes", 9 * time.Minute, 10 * time.Minute, false},
	} {
		l := Link{CreatedAt: start}
		if tc.first > 0 {
			l.FirstDownloadAt = start.Add(tc.first)
		}
		if got := l.OpenAt(start.Add(tc.at)); got != tc.want {
			t.Errorf("%s: OpenAt = %v, want %v", tc.name, got, tc.want)
		}
	}
}
