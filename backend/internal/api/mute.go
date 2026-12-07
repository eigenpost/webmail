package api

import (
	"log/slog"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// WithMuter has the message and conversation lists mute, before they read
// a folder, the replies to muted conversations that arrived while nothing
// watched the account. Share m with the live hub (live.WithMuter), so mail
// one of them checked isn't checked again.
func WithMuter(m *live.Muter) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.muter = m
	}
}

// muteUnwatched runs the mute check on folder's unseen mail newer than
// the last check. A failure only means the mail shows as it came, so it is
// logged and the list goes on.
func muteUnwatched(r *http.Request, muter *live.Muter, engine imap.Engine, folder string) {
	if muter == nil {
		return
	}
	accountID := r.PathValue("accountID")
	if _, err := muter.Check(r.Context(), engine, accountID, folder, 0, 0); err != nil && r.Context().Err() == nil {
		slog.Default().Warn("api: mute check before a list failed", "accountID", accountID, "folder", folder, "error", err)
	}
}
