package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// The junk filter's thresholds: the spam score above which the bundled
// server refuses mail. Normal is the one the install sets.
const (
	junkNormalThreshold = 0.95
	junkStrictThreshold = 0.8
)

// junkSettings is GET and PUT .../junk's body.
type junkSettings struct {
	Filter string `json:"filter"`
	// KeepRefused: the server keeps copies of the mail it refuses, which it
	// does while the account has a Rejects mailbox.
	KeepRefused bool `json:"keepRefused"`
	// KeepRejects means nothing without copies, so it reads false then.
	KeepRejects bool `json:"keepRejects"`
}

// junkSettingsOf reads the account's junk settings as the API shows them.
func junkSettingsOf(account mailadmin.MoxAccount) junkSettings {
	keepRefused := account.RejectsMailbox != ""
	return junkSettings{
		Filter:      junkFilterOf(account.JunkThreshold),
		KeepRefused: keepRefused,
		KeepRejects: keepRefused && account.KeepRejects,
	}
}

// junkFilterOf names a threshold: 0 is off, and any other reads as the
// nearer of normal and strict, since it may have been set outside Eigenpost.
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
		_, account, ok := junkAccount(w, r, mailboxes)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, junkSettingsOf(account))
	})
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/junk", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filter      *string `json:"filter"`
			KeepRefused *bool   `json:"keepRefused"`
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
		if body.KeepRefused == nil {
			writeInvalid(w, "keepRefused", "keepRefused is required")
			return
		}
		// keepRejects is ignored without copies, so it may be left out then.
		if *body.KeepRefused && body.KeepRejects == nil {
			writeInvalid(w, "keepRejects", "keepRejects is required")
			return
		}
		owner, account, ok := junkAccount(w, r, mailboxes)
		if !ok {
			return
		}
		// The Rejects folder the folder list names may change, even when
		// only part of the settings were saved.
		defer mailboxes.changed(owner)
		ctx := r.Context()
		// Only what changed is saved, so a threshold set outside Eigenpost
		// stays as it was while it still reads as the choice sent.
		if junkFilterOf(account.JunkThreshold) != *body.Filter {
			if err := mailboxes.server.SetJunkThreshold(ctx, account.Name, threshold); err != nil {
				writeJunkError(w, r, err)
				return
			}
		}
		if err := saveKeepRefused(ctx, mailboxes, account, *body.KeepRefused, body.KeepRejects); err != nil {
			writeJunkError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// saveKeepRefused saves whether the server keeps copies of refused mail and,
// with copies, whether they stay; keepRejects is nil only without copies.
// Turning copies on files them in Rejects with the keep choice the account
// had, which is then changed if it differs.
func saveKeepRefused(ctx context.Context, mailboxes *BundledMailboxes, account mailadmin.MoxAccount, keepRefused bool, keepRejects *bool) error {
	hadCopies := account.RejectsMailbox != ""
	if hadCopies != keepRefused {
		if err := mailboxes.server.SetKeepRefused(ctx, account.Name, keepRefused); err != nil {
			return err
		}
		if !keepRefused {
			return nil
		}
	} else if !keepRefused {
		return nil
	}
	if account.KeepRejects != *keepRejects {
		return mailboxes.server.SetKeepRejects(ctx, account.Name, *keepRejects)
	}
	return nil
}

// junkAccount reads the caller's mailbox on the bundled server, answering
// the request itself when it can't.
func junkAccount(w http.ResponseWriter, r *http.Request, mailboxes *BundledMailboxes) (auth.MailAccount, mailadmin.MoxAccount, bool) {
	a, ok := AccountFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "account not found"})
		return auth.MailAccount{}, mailadmin.MoxAccount{}, false
	}
	account, err := mailboxes.account(r.Context(), a)
	if err != nil {
		writeJunkError(w, r, err)
		return auth.MailAccount{}, mailadmin.MoxAccount{}, false
	}
	return a, account, true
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
