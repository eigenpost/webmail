package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/live"
)

// NotificationEvents opens notification streams (live.Hub).
type NotificationEvents interface {
	Notifications(ctx context.Context, userID string) (*live.Subscription, error)
}

type notificationsHandler struct {
	events    NotificationEvents
	heartbeat time.Duration
	now       func() time.Time
}

// NewNotificationsHandler serves GET /api/v1/notifications/events: a
// text/event-stream of new mail and unread counts across every account of
// the signed-in user. Mount it behind RequireAccessToken. events is nil when
// live updates are off (EIGENPOST_IMAP_POOL=off); the endpoint then answers
// 404 unsupported_extension, as the folder event stream does.
func NewNotificationsHandler(events NotificationEvents) http.Handler {
	return &notificationsHandler{events: events, heartbeat: 25 * time.Second, now: time.Now}
}

func (h *notificationsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.events == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "unsupported_extension",
			"message": "live updates are turned off on this server",
		})
		return
	}
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeInternalError(w, r, errors.New("api: notifications: response writer cannot stream"))
		return
	}

	sub, err := h.events.Notifications(r.Context(), user.ID)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeInternalError(w, r, fmt.Errorf("api: notifications: open stream: %w", err))
		return
	}
	defer sub.Close()

	// The stream ends when the access token does; the client refreshes it
	// and reconnects.
	var expired <-chan time.Time
	if exp, ok := TokenExpiryFromContext(r.Context()); ok {
		t := time.NewTimer(max(exp.Sub(h.now()), 0))
		defer t.Stop()
		expired = t.C
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()

	heartbeat := time.NewTicker(h.heartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-expired:
			if _, err := fmt.Fprint(w, "event: token-expired\ndata: {}\n\n"); err != nil {
				slog.Default().Warn("api: notifications: writing token-expired event failed", "error", err)
				return
			}
			flusher.Flush()
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, ok := <-sub.Events:
			if !ok {
				return // the notifier ended; the client reconnects
			}
			block, err := encodeEvent(ev)
			if err != nil {
				slog.Default().Error("api: notifications: event not encodable; skipped", "type", ev.Type, "error", err)
				continue
			}
			if _, err := w.Write(block); err != nil {
				return
			}
			flusher.Flush()
			if ev.Type == live.EventOff {
				return
			}
		}
	}
}

// AfterChange calls changed with the signed-in user's id after a request
// that changes something (not GET or HEAD) succeeds. Mount it inside
// RequireAccessToken. It tells the user's notification stream that their
// preferences or accounts changed.
func AfterChange(changed func(userID string)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if rec.status < 200 || rec.status >= 300 {
				return
			}
			if user, ok := UserFromContext(r.Context()); ok {
				changed(user.ID)
			}
		})
	}
}
