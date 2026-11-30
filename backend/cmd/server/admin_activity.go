package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
)

// pruneAdminActivityEvery is how often the admin app's activity log is pruned.
const pruneAdminActivityEvery = 24 * time.Hour

// activityPruner deletes activity older than keep and says how many entries.
type activityPruner interface {
	PruneActivity(ctx context.Context, keep time.Duration) (int64, error)
}

// pruneAdminActivity keeps the admin app's activity log to its 90 days: once
// at start, then daily, until ctx ends.
func pruneAdminActivity(ctx context.Context, log activityPruner, logger *slog.Logger) {
	ticker := time.NewTicker(pruneAdminActivityEvery)
	defer ticker.Stop()
	pruneAdminActivityLoop(ctx, log, logger, ticker.C)
}

func pruneAdminActivityLoop(ctx context.Context, log activityPruner, logger *slog.Logger, tick <-chan time.Time) {
	for {
		n, err := log.PruneActivity(ctx, auth.AdminActivityKeep)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logger.WarnContext(ctx, "pruning the admin activity log failed", "error", err)
		case n > 0:
			logger.InfoContext(ctx, "pruned the admin activity log", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
