package mcp

import (
	"context"
	"log/slog"
	"time"
)

// Pruner drops old activity entries. *auth.Assistants implements it.
type Pruner interface {
	PruneActivity(ctx context.Context, keep time.Duration) (int64, error)
}

// PruneEvery is how often PruneLoop prunes.
const PruneEvery = time.Hour

// PruneLoop deletes activity older than keep at once and then every
// PruneEvery, until ctx ends. Run it in its own goroutine with the server's
// context; it returns when that context is done.
func PruneLoop(ctx context.Context, p Pruner, keep time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(PruneEvery)
	defer ticker.Stop()
	pruneLoop(ctx, p, keep, logger, ticker.C)
}

func pruneLoop(ctx context.Context, p Pruner, keep time.Duration, logger *slog.Logger, tick <-chan time.Time) {
	if logger == nil {
		logger = slog.Default()
	}
	for {
		n, err := p.PruneActivity(ctx, keep)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logger.WarnContext(ctx, "mcp: pruning assistant activity failed", "error", err)
		case n > 0:
			logger.InfoContext(ctx, "mcp: pruned assistant activity", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
