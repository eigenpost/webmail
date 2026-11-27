package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// NewDraftHandlers builds the http.Handler serving the draft endpoints from
// specs/009-drafts-backend contracts/drafts-api.md. locks must be the same
// AccountLocks instance passed to NewSmtpHandlers, so a send's draft
// removal and a concurrent autosave of the same draft are ordered
// (research.md §5, §11).
//
// Loading a draft has no endpoint here: it uses the existing whole-message
// body-part route plus the \Draft flag already in message summaries
// (research.md §6).
func NewDraftHandlers(resolve ImapResolver, locks *AccountLocks) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/accounts/{accountID}/drafts", handleSaveDraft(resolve))
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/drafts/{uid}", handleReplaceDraft(resolve, locks))
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", handleDeleteDraft(resolve, locks))

	return mux
}

// savedDraftResponse mirrors data-model.md's SavedDraft.
type savedDraftResponse struct {
	UID             uint32 `json:"uid"`
	Folder          string `json:"folder"`
	PreviousRemoved *bool  `json:"previousRemoved,omitempty"`
	// Attachments lists the saved draft's attachment and inline parts for
	// the next save's keepAttachments.
	Attachments []draftAttachment `json:"attachments"`
}

func handleSaveDraft(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeDraftBody(w, r)
		if !ok || !rejectKeepAttachments(w, &req) {
			return
		}

		withEngine(w, r, resolve, writeDraftError, func(engine imap.Engine) {
			messageID, raw, ok := composeDraft(w, r, engine, req, 0)
			if !ok {
				return
			}
			folder, uid, err := engine.SaveDraft(r.Context(), raw, messageID)
			if err != nil {
				writeDraftError(w, r, err)
				return
			}

			writeJSON(w, http.StatusCreated, savedDraftResponse{UID: uid, Folder: folder, Attachments: listDraftAttachments(r.Context(), engine, folder, uid)})
		})
	}
}

func handleReplaceDraft(resolve ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		oldUID, ok := parseDraftUID(w, r)
		if !ok {
			return
		}

		req, ok := decodeDraftBody(w, r)
		if !ok {
			return
		}

		withEngine(w, r, resolve, writeDraftError, func(engine imap.Engine) {
			messageID, raw, ok := composeDraft(w, r, engine, req, oldUID)
			if !ok {
				return
			}
			// Held from ReplaceDraft's "is oldUID still a draft?" check until
			// oldUID is removed, so two tabs replacing the same draft run one
			// after the other and the second gets draft_gone.
			unlock := locks.Lock(accountID)
			folder, newUID, oldRemoved, err := engine.ReplaceDraft(r.Context(), oldUID, raw, messageID)
			unlock()
			if err != nil {
				writeDraftError(w, r, err)
				return
			}

			writeJSON(w, http.StatusOK, savedDraftResponse{UID: newUID, Folder: folder, PreviousRemoved: &oldRemoved, Attachments: listDraftAttachments(r.Context(), engine, folder, newUID)})
		})
	}
}

func handleDeleteDraft(resolve ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		uid, ok := parseDraftUID(w, r)
		if !ok {
			return
		}

		withEngine(w, r, resolve, writeDraftError, func(engine imap.Engine) {
			unlock := locks.Lock(accountID)
			err := engine.DeleteDraft(r.Context(), uid)
			unlock()
			if err != nil {
				writeDraftError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// decodeDraftBody decodes and checks a draft request body, refusing the
// send-only fields. On failure it has already written the response.
func decodeDraftBody(w http.ResponseWriter, r *http.Request) (composeRequestBody, bool) {
	var req composeRequestBody
	if !decodeComposeBody(w, r, &req) || !rejectSendOnlyFields(w, &req) {
		return composeRequestBody{}, false
	}
	return req, true
}

// composeDraft composes req as a stored message (with Bcc) under a fresh
// Message-ID. An attachOriginal and the keepAttachments of draft keepFrom
// (the one being replaced; 0 for a new draft) are checked on engine first
// (409/404/400, nothing saved) and streamed from it into the draft. On
// failure it has already written the response.
func composeDraft(w http.ResponseWriter, r *http.Request, engine imap.Engine, req composeRequestBody, keepFrom uint32) (messageID string, raw []byte, ok bool) {
	msg := toOutgoingMessage(req)
	var extras composeExtras
	if err := extras.check(r.Context(), engine, req, keepFrom); err != nil {
		if !writeKeptPathError(w, err) {
			writeDraftError(w, r, err)
		}
		return "", nil, false
	}
	defer extras.release()
	extras.add(r.Context(), &msg)

	messageID = smtp.GenerateMessageID(msg.From)
	raw, err := smtp.ComposeStored(msg, messageID, time.Now())
	if err != nil {
		writeComposeError(w, r, &extras, "draft", err)
		return "", nil, false
	}
	return messageID, raw, true
}

// writeComposeError answers a failed smtp.ComposeStored of what ("draft",
// "message"): the IMAP failure behind a streamed part, 413 past the size
// limit, else 400.
func writeComposeError(w http.ResponseWriter, r *http.Request, extras *composeExtras, what string, err error) {
	if extras.err() != nil {
		writeDraftError(w, r, extras.err())
		return
	}
	if errors.Is(err, smtp.ErrMessageTooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error":   "payload_too_large",
			"message": "could not compose " + what + ": " + err.Error(),
		})
		return
	}
	// The other input-dependent failure is invalid attachment base64.
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":   "invalid_request",
		"message": "could not compose " + what + ": " + err.Error(),
	})
}

// parseDraftUID is parseUID that also rejects 0, which is never a stored
// draft's UID.
func parseDraftUID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	uid, ok := parseUID(w, r)
	if !ok {
		return 0, false
	}
	if uid == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid uid path parameter: uid must not be 0",
		})
		return 0, false
	}
	return uid, true
}

// writeDraftError adds the draft-specific errors
// in front of writeImapError's shared mapping.
func writeDraftError(w http.ResponseWriter, r *http.Request, err error) {
	var gone *imap.ErrDraftGone
	var uidUnknown *imap.ErrUIDUnknown

	switch {
	case errors.As(err, &gone):
		writeMailError(w, r, http.StatusConflict, "draft_gone", "Draft no longer exists", err)
	case errors.As(err, &uidUnknown):
		// The draft WAS saved; only its UID is unknown. 502 so the client
		// re-lists Drafts instead of trusting a guessed identifier.
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	default:
		writeImapError(w, r, err)
	}
}
