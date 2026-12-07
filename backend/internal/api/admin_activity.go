package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// ActivityLog keeps the admin app's activity log.
type ActivityLog interface {
	RecordAdminActivity(ctx context.Context, userID, action, target string) error
	ListAdminActivity(ctx context.Context, filter auth.ActivityFilter, before int64, limit int) ([]auth.AdminActivity, error)
}

// audit records a change the admin app made: who made it, the action (one of
// the contract's, such as "domain.add") and what it was made to, in the
// activity log and the server log. attrs add detail for the server log
// only. No caller passes a password or secret. The change is already made, so
// an entry that can't be written is logged as an error rather than failing
// the request.
func audit(r *http.Request, log ActivityLog, adminID, action, target string, attrs ...any) {
	ctx := r.Context()
	slog.Default().InfoContext(ctx, "admin: "+action,
		append([]any{"event", "admin." + action, "adminUserID", adminID, "target", target}, attrs...)...)
	if log == nil {
		return
	}
	// The entry is written even when the person has gone meanwhile.
	if err := log.RecordAdminActivity(context.WithoutCancel(ctx), adminID, action, target); err != nil {
		slog.Default().ErrorContext(ctx, "admin: writing the activity log failed", "action", action, "adminUserID", adminID, "error", err)
	}
}

// activityPage is how many entries one page of the activity log holds.
const activityPage = 100

func listActivity(log ActivityLog) adminHandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		if log == nil {
			writeJSON(w, http.StatusOK, map[string]any{"entries": []any{}, "next": nil})
			return
		}
		query := r.URL.Query()
		var before int64
		if v := query.Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				writeInvalid(w, "before", "before must be an entry's id")
				return
			}
			before = n
		}
		// One more than a page tells whether there is a next one.
		filter := auth.ActivityFilter{UserID: query.Get("user"), Domain: normalDomain(query.Get("domain"))}
		entries, err := log.ListAdminActivity(r.Context(), filter, before, activityPage+1)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		var next any
		if len(entries) > activityPage {
			entries = entries[:activityPage]
			next = strconv.FormatInt(entries[len(entries)-1].ID, 10)
		}
		out := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			out = append(out, map[string]any{
				"id": strconv.FormatInt(e.ID, 10), "at": e.At.UTC().Format(time.RFC3339),
				"user":   map[string]any{"id": e.UserID, "address": e.UserAddress},
				"action": e.Action, "target": e.Target,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": out, "next": next})
	}
}
