package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

type countingPruner struct {
	mu      sync.Mutex
	keeps   []time.Duration
	cutoffs []time.Time
	dkimAt  []time.Time
	err     error
}

func (p *countingPruner) PruneActivity(_ context.Context, keep time.Duration) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keeps = append(p.keeps, keep)
	return 1, p.err
}

func (p *countingPruner) PruneSignIns(_ context.Context, cutoff time.Time) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cutoffs = append(p.cutoffs, cutoff)
	return 1, p.err
}

func (p *countingPruner) RemoveDueKeys(_ context.Context, now time.Time) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dkimAt = append(p.dkimAt, now)
	return 1, p.err
}

func (p *countingPruner) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.keeps), len(p.cutoffs)
}

// The activity log is pruned to 90 days and the sign-ins to 30 at start and
// at every tick, through failures, until the server stops.
func TestPruneDailyLoop(t *testing.T) {
	p := &countingPruner{err: errors.New("database away")}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pruneDailyLoop(ctx, p, p, p, slog.New(slog.NewTextHandler(io.Discard, nil)), tick, func() time.Time { return now })
	}()
	tick <- time.Now()
	tick <- time.Now()
	cancel()
	<-done
	activity, signIns := p.counts()
	if activity < 2 || activity > 3 || signIns != activity {
		t.Errorf("pruned activity %d and sign-ins %d times, want both once at start and once per tick", activity, signIns)
	}
	if p.keeps[0] != auth.AdminActivityKeep || auth.AdminActivityKeep != 90*24*time.Hour {
		t.Errorf("kept %v", p.keeps[0])
	}
	if len(p.dkimAt) != activity || !p.dkimAt[0].Equal(now) {
		t.Errorf("retired DKIM keys removed at %v, want %v each time", p.dkimAt, now)
	}
	if !p.cutoffs[0].Equal(now.Add(-30 * 24 * time.Hour)) {
		t.Errorf("sign-ins cut off at %v", p.cutoffs[0])
	}
}
