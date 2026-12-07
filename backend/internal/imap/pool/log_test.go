package pool

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// logRecord is one captured log line.
type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// captureHandler records every line at Debug and above, safe for
// concurrent use; handlers made by WithAttrs share its records.
type captureHandler struct {
	mu      *sync.Mutex
	records *[]logRecord
	attrs   []slog.Attr
}

func newCaptureHandler() *captureHandler {
	return &captureHandler{mu: &sync.Mutex{}, records: &[]logRecord{}}
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, msg: r.Message, attrs: make(map[string]string)}
	for _, a := range h.attrs {
		rec.attrs[a.Key] = a.Value.String()
	}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	*h.records = append(*h.records, rec)
	h.mu.Unlock()
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &captureHandler{mu: h.mu, records: h.records, attrs: append(h.attrs[:len(h.attrs):len(h.attrs)], attrs...)}
}

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

// loud returns the lines logged above Debug.
func (h *captureHandler) loud() []logRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []logRecord
	for _, r := range *h.records {
		if r.level > slog.LevelDebug {
			out = append(out, r)
		}
	}
	return out
}

func describe(recs []logRecord) string {
	var b strings.Builder
	for _, r := range recs {
		fmt.Fprintf(&b, "\n  %s %q %v", r.level, r.msg, r.attrs)
	}
	return b.String()
}

// TestHealthLog_OneLineEachWayAndQuietWhileUnreachable:
// going unreachable logs one Warn and recovering one Info, both with the
// account and host; while unreachable, gated leases and failed probes add
// nothing above Debug.
func TestHealthLog_OneLineEachWayAndQuietWhileUnreachable(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	capture := newCaptureHandler()
	p := newTestPool(t, probeConfig(Config{Logger: slog.New(capture)}))
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	p.now = func() time.Time { return time.Unix(0, clock.Load()) }

	makeUnreachable(t, ctx, p, srv, cfg)
	var warns []logRecord
	for _, r := range capture.loud() {
		if r.msg == msgNotAnswering {
			warns = append(warns, r)
		}
	}
	if len(warns) != 1 || warns[0].level != slog.LevelWarn {
		t.Fatalf("transition lines = %s, want one Warn %q", describe(warns), msgNotAnswering)
	}
	if got := warns[0].attrs; got["accountID"] != "acct-1" || got["host"] != cfg.Host {
		t.Fatalf("transition attrs = %v, want accountID acct-1 and host %s", got, cfg.Host)
	}
	before := len(capture.loud())

	for i := 0; i < 20; i++ {
		l, err := p.Lease(ctx, "user-1", cfg)
		if err == nil {
			_ = l.Close(ctx)
		}
		wantNotAnswering(t, "Lease() while unreachable", err)
	}
	// Probes (the live prober's, every round) and, once the prober has
	// stopped (past ProbedRecently), a trial lease that fail against the
	// refusing server.
	for i := 0; i < 3; i++ {
		if err := p.Probe(ctx, "user-1", cfg); err == nil {
			t.Fatal("Probe() against a refusing server = nil")
		}
	}
	clock.Add(int64(max(p.cfg.UnreachableRecheck, p.cfg.ProbedRecently) + time.Second))
	if l, err := p.Lease(ctx, "user-1", cfg); err == nil {
		_ = l.Close(ctx)
		t.Fatal("trial Lease() against a refusing server = nil")
	}
	if loud := capture.loud(); len(loud) != before {
		t.Fatalf("lines above Debug while unreachable:%s", describe(loud[before:]))
	}

	srv.SetRefuseConnections(false)
	if err := p.Probe(ctx, "user-1", cfg); err != nil {
		t.Fatalf("Probe() after the server came back = %v", err)
	}
	loud := capture.loud()[before:]
	if len(loud) != 1 || loud[0].level != slog.LevelInfo || loud[0].msg != msgAnsweringAgain {
		t.Fatalf("lines above Debug on recovery:%s\nwant one Info %q", describe(loud), msgAnsweringAgain)
	}
	if got := loud[0].attrs; got["accountID"] != "acct-1" || got["host"] != cfg.Host {
		t.Fatalf("recovery attrs = %v, want accountID acct-1 and host %s", got, cfg.Host)
	}
	for _, r := range capture.loud() {
		for k, v := range r.attrs {
			if strings.Contains(v, cfg.Username) {
				t.Fatalf("line %q attr %s = %q carries the username", r.msg, k, v)
			}
		}
	}
}

// TestHealthLog_CancelledLeasesStayQuiet: the leases in flight when the
// account goes unreachable are cancelled; that adds no line above Debug
// beyond the transition's one Warn.
func TestHealthLog_CancelledLeasesStayQuiet(t *testing.T) {
	t.Parallel()
	srv := newServer(t, imaptest.WithHangCommand("LIST"))
	capture := newCaptureHandler()
	p := newTestPool(t, Config{Logger: slog.New(capture)})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	const hungLeases = 3
	results := make(chan error, hungLeases)
	for i := 0; i < hungLeases; i++ {
		l := mustLease(t, ctx, p, cfg)
		defer l.Close(ctx)
		go func() {
			_, _, err := l.ListFolders(ctx)
			results <- err
		}()
	}
	if !waitFor(func() bool { return srv.CountCommand("LIST") == hungLeases }) {
		t.Fatal("LIST never reached the server on every lease")
	}
	other := mustLease(t, ctx, p, cfg)
	defer other.Close(ctx)
	before := len(capture.loud())

	srv.SetRefuseConnections(true)
	srv.DropNextCommand("STATUS")
	if _, _, err := other.FolderStatus(ctx, "INBOX"); err == nil {
		t.Fatal("FolderStatus() on a dropped connection = nil")
	}
	for i := 0; i < hungLeases; i++ {
		select {
		case err := <-results:
			wantNotAnswering(t, "ListFolders() in flight on the transition", err)
		case <-time.After(2 * time.Second):
			t.Fatal("an in-flight ListFolders() was not cancelled")
		}
	}

	var after []logRecord
	warns := 0
	for _, r := range capture.loud()[before:] {
		if r.msg == msgNotAnswering {
			warns++
			continue
		}
		after = append(after, r)
	}
	if warns != 1 {
		t.Fatalf("transition Warns = %d, want 1", warns)
	}
	// What failed the transition (the dropped STATUS, the refused
	// reconnect) is logged before it; the cancellations after it are not.
	for _, r := range after {
		if strings.Contains(r.msg, "canceled") {
			t.Fatalf("lines above Debug for the cancelled leases:%s", describe(after))
		}
	}
}
