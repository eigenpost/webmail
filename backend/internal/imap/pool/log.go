package pool

import (
	"context"
	"log/slog"
)

// quietHandler is the log handler of the sessions the pool opens for one
// account. While the account is unreachable it lowers their lines above
// Debug to Debug: the pool's Warn at the transition says the server is
// not answering, and each failing probe, trial lease or watch restart
// repeating it would only add noise (specs/013 T008). The line that
// caused the transition is logged before it, at its own level.
type quietHandler struct {
	inner     slog.Handler
	p         *Pool
	accountID string
}

// sessionLogger returns the logger for a session of accountID.
func (p *Pool) sessionLogger(accountID string) *slog.Logger {
	return slog.New(&quietHandler{inner: p.cfg.Logger.Handler(), p: p, accountID: accountID})
}

func (h *quietHandler) quiet() bool {
	_, ok := h.p.quiet.Load(h.accountID)
	return ok
}

func (h *quietHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *quietHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level > slog.LevelDebug && h.quiet() {
		if !h.inner.Enabled(ctx, slog.LevelDebug) {
			return nil
		}
		r.Level = slog.LevelDebug
	}
	return h.inner.Handle(ctx, r)
}

func (h *quietHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &quietHandler{inner: h.inner.WithAttrs(attrs), p: h.p, accountID: h.accountID}
}

func (h *quietHandler) WithGroup(name string) slog.Handler {
	return &quietHandler{inner: h.inner.WithGroup(name), p: h.p, accountID: h.accountID}
}
