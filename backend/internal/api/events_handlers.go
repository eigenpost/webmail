package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/live"
)

// LiveEvents opens live-update subscriptions (live.Hub).
type LiveEvents interface {
	Subscribe(ctx context.Context, userID string, cfg imap.SessionConfig, folder, lastEventID string) (*live.Subscription, error)
	// Reachable reports whether the account's mail server answers, which
	// every stream is told when it opens (specs/013).
	Reachable(accountID string) bool
}

// LiveConfigResolver resolves accountID to the IMAP settings and owning
// user a watch needs. It runs behind the ownership middleware, like
// ImapResolver.
type LiveConfigResolver func(ctx context.Context, accountID string) (userID string, cfg imap.SessionConfig, err error)

// EventsOption configures NewEventsHandler.
type EventsOption func(*eventsHandler)

// WithHeartbeat sets the interval of the stream's keep-alive comment
// (default 25 s).
func WithHeartbeat(d time.Duration) EventsOption {
	return func(h *eventsHandler) { h.heartbeat = d }
}

type eventsHandler struct {
	events    LiveEvents
	resolve   LiveConfigResolver
	heartbeat time.Duration
	now       func() time.Time
}

// NewEventsHandler serves GET /api/v1/accounts/{accountID}/events?folder=
// (specs/010 contracts/live-events.md): a text/event-stream of the open
// folder's changes. events is nil when live updates are off
// (IMAPIO_IMAP_POOL=off); the endpoint then answers 404
// unsupported_extension and the client refreshes by hand.
func NewEventsHandler(events LiveEvents, resolve LiveConfigResolver, opts ...EventsOption) http.Handler {
	h := &eventsHandler{events: events, resolve: resolve, heartbeat: 25 * time.Second, now: time.Now}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func (h *eventsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.events == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "unsupported_extension",
			"message": "live updates are turned off on this server",
		})
		return
	}
	folder := r.URL.Query().Get("folder")
	if folder == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "folder query parameter is required"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeInternalError(w, r, errors.New("api: events: response writer cannot stream"))
		return
	}

	userID, cfg, err := h.resolve(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeImapError(w, r, err)
		return
	}
	sub, err := h.events.Subscribe(r.Context(), userID, cfg, folder, r.Header.Get("Last-Event-ID"))
	if err != nil {
		if errors.Is(err, imap.ErrFolderGone) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "folder not found"})
			return
		}
		writeImapError(w, r, err)
		return
	}
	defer sub.Close()

	// The stream ends when the access token does; the client refreshes it
	// and reconnects with Last-Event-ID (research.md §11).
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
	// Every stream starts with the account's server state; the hub then
	// sends only its changes (specs/013 contracts/server-state.md). The
	// subscription is already open, so no change falls between the two.
	block, err := encodeEvent(live.Event{Type: live.EventServer, Data: live.ServerData{Reachable: h.events.Reachable(cfg.AccountID)}})
	if err != nil {
		slog.Default().Error("api: events: server state not encodable", "accountID", r.PathValue("accountID"), "folder", folder, "error", err)
		return
	}
	if _, err := w.Write(block); err != nil {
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
				slog.Default().Warn("api: events: writing token-expired event failed", "accountID", r.PathValue("accountID"), "folder", folder, "error", err)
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
				return // the watch ended; the client reconnects
			}
			block, err := encodeEvent(ev)
			if err != nil {
				slog.Default().Error("api: events: event not encodable; skipped", "accountID", r.PathValue("accountID"), "folder", folder, "type", ev.Type, "error", err)
				continue
			}
			if _, err := w.Write(block); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// encodeEvent renders one SSE event block. An event with ID 0
// (live.EventServer) is not part of the replayable sequence and gets no id
// line, so the client's Last-Event-ID stays on the last replayable event.
func encodeEvent(ev live.Event) ([]byte, error) {
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return nil, fmt.Errorf("api: events: encode %s: %w", ev.Type, err)
	}
	if ev.ID == 0 {
		return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", ev.Type, data), nil
	}
	return fmt.Appendf(nil, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, data), nil
}
