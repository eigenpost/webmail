package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// pruneDailyEvery is how often the kept histories are pruned.
const pruneDailyEvery = 24 * time.Hour

// activityPruner deletes activity older than keep and says how many entries.
type activityPruner interface {
	PruneActivity(ctx context.Context, keep time.Duration) (int64, error)
}

// signInPruner deletes sign-ins from before cutoff and says how many.
type signInPruner interface {
	PruneSignIns(ctx context.Context, cutoff time.Time) (int64, error)
}

// dkimRemover removes the DKIM keys whose time to go has come by now and
// says how many.
type dkimRemover interface {
	RemoveDueKeys(ctx context.Context, now time.Time) (int64, error)
}

// pruneDaily keeps the admin app's activity log to its 90 days and the
// people's sign-ins to their 30, and removes DKIM keys a week after they
// stopped signing (dkim nil without a bundled server): once at start, then
// daily, until ctx ends.
func pruneDaily(ctx context.Context, activity activityPruner, signIns signInPruner, dkim dkimRemover, logger *slog.Logger) {
	ticker := time.NewTicker(pruneDailyEvery)
	defer ticker.Stop()
	pruneDailyLoop(ctx, activity, signIns, dkim, logger, ticker.C, time.Now)
}

func pruneDailyLoop(ctx context.Context, activity activityPruner, signIns signInPruner, dkim dkimRemover, logger *slog.Logger, tick <-chan time.Time, now func() time.Time) {
	for {
		prune(ctx, logger, "the admin activity log", func() (int64, error) {
			return activity.PruneActivity(ctx, auth.AdminActivityKeep)
		})
		prune(ctx, logger, "the sign-ins", func() (int64, error) {
			return signIns.PruneSignIns(ctx, now().Add(-auth.SignInsKeep))
		})
		if dkim != nil {
			prune(ctx, logger, "the retired DKIM keys", func() (int64, error) {
				return dkim.RemoveDueKeys(ctx, now())
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}

// prune runs one prune and logs its outcome; a failure waits for the next
// day, as nothing is lost by keeping entries a little longer.
func prune(ctx context.Context, logger *slog.Logger, what string, do func() (int64, error)) {
	n, err := do()
	switch {
	case ctx.Err() != nil:
	case err != nil:
		logger.WarnContext(ctx, "pruning "+what+" failed", "error", err)
	case n > 0:
		logger.InfoContext(ctx, "pruned "+what, "entries", n)
	}
}
