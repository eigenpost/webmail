package api

import (
	"errors"
	"net/http"

	"github.com/imapio/webmail/backend/internal/mailadmin"
)

// The junk filter's thresholds: the spam score above which the bundled
// server refuses mail. Normal is the one the install sets.
const (
	junkNormalThreshold = 0.95
	junkStrictThreshold = 0.8
)

// junkSettings is GET and PUT .../junk's body.
type junkSettings struct {
	Filter      string `json:"filter"`
	KeepRejects bool   `json:"keepRejects"`
}

// junkFilterOf names a threshold: 0 is off, and any other reads as the
// nearer of normal and strict, since it may have been set outside Imapio.
func junkFilterOf(threshold float64) string {
	switch {
	case threshold <= 0:
		return "off"
	case threshold < (junkNormalThreshold+junkStrictThreshold)/2:
		return "strict"
	default:
		return "normal"
	}
}

// junkThresholds are the thresholds each filter choice saves.
var junkThresholds = map[string]float64{"off": 0, "normal": junkNormalThreshold, "strict": junkStrictThreshold}

// NewJunkHandlers serves GET and PUT /api/v1/accounts/{accountID}/junk: the
// person's own junk handling on the bundled mail server. It runs behind
// RequireAccountOwnership, which puts the caller's account in the context.
func NewJunkHandlers(mailboxes *BundledMailboxes) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/junk", func(w http.ResponseWriter, r *http.Request) {
		account, ok := junkAccount(w, r, mailboxes)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, junkSettings{Filter: junkFilterOf(account.JunkThreshold), KeepRejects: account.KeepRejects})
	})
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/junk", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filter      *string `json:"filter"`
			KeepRejects *bool   `json:"keepRejects"`
		}
		if !decodeJSON(w, r, &body, invalidRequestBody) {
			return
		}
		if body.Filter == nil {
			writeInvalid(w, "filter", "filter is required")
			return
		}
		threshold, known := junkThresholds[*body.Filter]
		if !known {
			writeInvalid(w, "filter", "filter must be off, normal or strict")
			return
		}
		if body.KeepRejects == nil {
			writeInvalid(w, "keepRejects", "keepRejects is required")
			return
		}
		account, ok := junkAccount(w, r, mailboxes)
		if !ok {
			return
		}
		ctx := r.Context()
		// Only what changed is saved, so a threshold set outside Imapio
		// stays as it was while it still reads as the choice sent.
		if junkFilterOf(account.JunkThreshold) != *body.Filter {
			if err := mailboxes.server.SetJunkThreshold(ctx, account.Name, threshold); err != nil {
				writeJunkError(w, r, err)
				return
			}
		}
		if account.KeepRejects != *body.KeepRejects {
			if err := mailboxes.server.SetKeepRejects(ctx, account.Name, *body.KeepRejects); err != nil {
				writeJunkError(w, r, err)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// junkAccount reads the caller's mailbox on the bundled server, answering
// the request itself when it can't.
func junkAccount(w http.ResponseWriter, r *http.Request, mailboxes *BundledMailboxes) (mailadmin.MoxAccount, bool) {
	a, ok := AccountFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "account not found"})
		return mailadmin.MoxAccount{}, false
	}
	account, err := mailboxes.account(r.Context(), a)
	if err != nil {
		writeJunkError(w, r, err)
		return mailadmin.MoxAccount{}, false
	}
	return account, true
}

// writeJunkError answers a junk settings call that failed: an account the
// bundled server has no mailbox for is on another server.
func writeJunkError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, mailadmin.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "needs_bundled_server", "message": "Junk settings are only for mailboxes on this server."})
		return
	}
	writeMailAdminError(w, r, err)
}
