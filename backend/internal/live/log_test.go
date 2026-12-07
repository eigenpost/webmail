package live

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// loudLines records the messages of lines logged above Debug, and counts
// watch restarts at any level.
type loudLines struct {
	mu       sync.Mutex
	msgs     []string
	restarts int
}

func (h *loudLines) Enabled(context.Context, slog.Level) bool { return true }

func (h *loudLines) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Level > slog.LevelDebug {
		h.msgs = append(h.msgs, r.Level.String()+" "+r.Message)
	}
	if r.Message == watchRestartLine {
		h.restarts++
	}
	return nil
}

const watchRestartLine = "live: watch interrupted; restarting"

func (h *loudLines) restartCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.restarts
}

func (h *loudLines) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *loudLines) WithGroup(string) slog.Handler      { return h }

func (h *loudLines) since(n int) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.msgs[n:]...)
}

func (h *loudLines) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.msgs)
}

// TestWatchRestartsQuietWhileUnreachable: a watch that
// keeps failing to restart while its account is unreachable logs its
// retries at Debug; the pool's one Warn already says why.
func TestWatchRestartsQuietWhileUnreachable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	lines := &loudLines{}
	e.hub.logger = slog.New(lines)
	e.hub.minBackoff = 20 * time.Millisecond
	sub := e.subscribe(t, "INBOX", "")
	e.waitIdle(t)

	e.srv.SetRefuseConnections(true)
	e.srv.DropConnections()
	if serverEvent(t, sub) {
		t.Fatal("first server event says reachable, want not")
	}
	before, restarts := lines.count(), lines.restartCount()
	// Several restarts at 20-100 ms backoff.
	if !waitUntil(func() bool { return lines.restartCount() >= restarts+3 }) {
		t.Fatalf("%d watch restarts while unreachable, want several", lines.restartCount()-restarts)
	}
	if e.hub.Reachable("acct-1") {
		t.Fatal("hub.Reachable(acct-1) = true while the server refuses connections")
	}
	for _, l := range lines.since(before) {
		if strings.Contains(l, watchRestartLine) {
			t.Fatalf("lines above Debug while unreachable: %v", lines.since(before))
		}
	}
}
