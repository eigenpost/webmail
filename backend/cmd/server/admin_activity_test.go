package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
)

type countingPruner struct {
	mu    sync.Mutex
	keeps []time.Duration
	err   error
}

func (p *countingPruner) PruneActivity(_ context.Context, keep time.Duration) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keeps = append(p.keeps, keep)
	return 1, p.err
}

func (p *countingPruner) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.keeps)
}

// The activity log is pruned to 90 days at start and at every tick, through
// failures, until the server stops.
func TestPruneAdminActivityLoop(t *testing.T) {
	p := &countingPruner{err: errors.New("database away")}
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pruneAdminActivityLoop(ctx, p, slog.New(slog.NewTextHandler(io.Discard, nil)), tick)
	}()
	tick <- time.Now()
	tick <- time.Now()
	cancel()
	<-done
	if n := p.count(); n < 2 || n > 3 {
		t.Errorf("pruned %d times, want once at start and once per tick", n)
	}
	if p.keeps[0] != auth.AdminActivityKeep || auth.AdminActivityKeep != 90*24*time.Hour {
		t.Errorf("kept %v", p.keeps[0])
	}
}
