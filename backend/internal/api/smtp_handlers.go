package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/schedule"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// SmtpConfigResolver maps an {accountID} to the smtp.SMTPConfig to send
// with. ctx is the request's context, which carries the account the
// ownership middleware resolved (AccountFromContext).
type SmtpConfigResolver func(ctx context.Context, accountID string) (smtp.SMTPConfig, error)

// NewSmtpHandlers builds an http.Handler serving the send endpoint from
// docs/api/compose-and-drafts.md#send, backed by
// the given Sender. resolveConfig maps the {accountID} path value to the
// smtp.SMTPConfig Sender.Send should use, mirroring how NewImapHandlers
// takes a live Engine (cmd/server/main.go wires a real per-account
// resolver; at the handler layer this is just a closure).
//
// resolveIMAP and locks serve the steps after a
// successful send: saving a copy to Sent and removing a resumed draft
// (docs/api/compose-and-drafts.md#send). locks must be the instance NewDraftHandlers
// uses.
func NewSmtpHandlers(sender smtp.Sender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/accounts/{accountID}/messages", handleSendMessage(sender, resolveConfig, resolveIMAP, locks))

	return mux
}

// Sent-copy outcomes reported as sendMessageResponseBody.SentCopy
// (docs/api/compose-and-drafts.md#send).
const (
	sentCopySaved  = "saved"
	sentCopyServer = "server"
	sentCopyFailed = "failed"
)

// sendMessageResponseBody mirrors the 200 OK JSON response shape
// (SendResult), extended with the Sent-copy and draft-removal
// outcomes. DraftRemoved is a pointer so it encodes as null when the
// request had no draftUid. OriginMarked is present only when the
// request had an origin.
type sendMessageResponseBody struct {
	Accepted      []string          `json:"accepted"`
	Rejected      map[string]string `json:"rejected"`
	MessageID     string            `json:"messageId"`
	SentCopy      string            `json:"sentCopy"`
	SentCopyError string            `json:"sentCopyError,omitempty"`
	DraftRemoved  *bool             `json:"draftRemoved"`
	OriginMarked  *bool             `json:"originMarked,omitempty"`
}

func handleSendMessage(sender smtp.Sender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		var req composeRequestBody
		if !decodeComposeBody(w, r, &req) || !checkSendFields(w, &req) {
			return
		}

		msg := toOutgoingMessage(req)
		// Fixed up front so the Sent copy composed after delivery carries
		// the same Message-Id and Date as the delivered message, so the
		// two are one message to every client.
		msg.MessageID = smtp.GenerateMessageID(msg.From)
		msg.Date = time.Now()

		cfg, ok := resolveSendConfig(w, r, resolveConfig, accountID)
		if !ok {
			return
		}

		// A forward as attachment or kept draft attachments need IMAP
		// before delivery: they are checked (409/404/400) before anything
		// is sent, and streamed into the message as Send composes it.
		var engine imap.Engine
		var engineErr error
		var extras composeExtras
		if needsEngine(req) {
			var err error
			engine, err = resolveIMAP(r.Context(), accountID)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			defer closeEngine(r.Context(), engine)
			if !extras.attach(w, r, engine, req, &msg) {
				return
			}
			defer extras.release()
		}

		result, err := sender.Send(r.Context(), cfg, msg)
		if err != nil {
			// No recipient accepted (or delivery never started): nothing is
			// written to Sent and any draft is left untouched.
			if extras.err() != nil {
				// A streamed part failed while composing, before any SMTP
				// command: answer with that failure.
				writeImapError(w, r, extras.err())
				return
			}
			writeSmtpError(w, r, err)
			return
		}
		// Send has composed the message: free the session now.
		extras.release()

		resp := sendMessageResponseBody{
			Accepted:  result.Accepted,
			Rejected:  publicRejected(result.Rejected),
			MessageID: result.MessageID,
		}

		if engine == nil {
			engine, engineErr = resolveIMAP(r.Context(), accountID)
			if engineErr != nil {
				slog.Default().Warn("api: send: message sent but IMAP unavailable for Sent copy/draft removal", "accountID", accountID, "error", engineErr)
			} else {
				defer closeEngine(r.Context(), engine)
			}
		}

		// The Sent copy comes first, so a resumed draft is only removed
		// after its content is safely in Sent (or the provider files it).
		resp.SentCopy, resp.SentCopyError = saveSentCopy(r, engine, engineErr, req, msg, &extras)

		if req.DraftUID != nil {
			removed := false
			if engineErr == nil {
				unlock := locks.Lock(accountID)
				err := engine.DeleteDraft(r.Context(), *req.DraftUID)
				unlock()
				if err != nil {
					slog.Default().Warn("api: send: message sent but draft not removed", "accountID", accountID, "draftUid", *req.DraftUID, "error", err)
				} else {
					removed = true
				}
			}
			resp.DraftRemoved = &removed
		}

		if req.Origin != nil {
			marked := markOrigin(r.Context(), engine, engineErr, accountID, *req.Origin)
			resp.OriginMarked = &marked
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

// checkSendFields checks what only a message on its way out may carry: a
// valid origin, and keepAttachments only with the draft they come from. On
// failure it writes 400 invalid_request and returns false.
func checkSendFields(w http.ResponseWriter, req *composeRequestBody) bool {
	if reason := validateOrigin(req.Origin); reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": reason,
		})
		return false
	}
	return req.DraftUID != nil || rejectKeepAttachments(w, req)
}

// resolveSendConfig is the account's outgoing server. Without one it writes
// 409 smtp_not_configured, and a store or decryption failure 500; both
// return false.
func resolveSendConfig(w http.ResponseWriter, r *http.Request, resolveConfig SmtpConfigResolver, accountID string) (smtp.SMTPConfig, bool) {
	cfg, err := resolveConfig(r.Context(), accountID)
	if errors.Is(err, config.ErrSMTPNotConfigured) {
		// No outgoing server stored: nothing is sent.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "smtp_not_configured",
			"message": "this account has no outgoing server",
		})
		return smtp.SMTPConfig{}, false
	}
	if err != nil {
		// Store or decryption failure: nothing to do with the server.
		writeInternalError(w, r, err)
		return smtp.SMTPConfig{}, false
	}
	return cfg, true
}

// saveSentCopy stores the sent message in Sent unless the provider does
// that itself, returning the sentCopy
// outcome and, for "failed", a short reason for the client to show. It
// never fails the send.
//
// extras (an attached original, kept draft attachments) are fetched again
// into the copy: Send consumed their first streams, and composing twice
// keeps one whole message in memory rather than buffered parts next to it.
func saveSentCopy(r *http.Request, engine imap.Engine, engineErr error, req composeRequestBody, sent smtp.OutgoingMessage, extras *composeExtras) (outcome, reason string) {
	if engineErr != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not saved", "error", engineErr)
		return sentCopyFailed, msgSentNotSaved
	}
	return keepSentCopy(r.Context(), engine, func() ([]byte, error) {
		// Send consumed sent's attachment readers; toOutgoingMessage builds
		// fresh ones from the same request strings.
		stored := toOutgoingMessage(req)
		extras.add(r.Context(), &stored)
		defer extras.release()
		return smtp.ComposeStored(stored, sent.MessageID, sent.Date)
	})
}

// keepSentCopy is the step after every successful send: the message
// compose gives is stored in Sent, unless the server files sent mail
// itself. It returns the sentCopy outcome and, for "failed", the reason to
// show; it never fails the send.
func keepSentCopy(ctx context.Context, engine imap.Engine, compose func() ([]byte, error)) (outcome, reason string) {
	filesItself, err := engine.ServerFilesSentMail(ctx)
	if err != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not saved", "error", err)
		return sentCopyFailed, msgSentNotSaved
	}
	if filesItself {
		return sentCopyServer, ""
	}
	raw, err := compose()
	if err != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not composed", "error", err)
		return sentCopyFailed, msgSentNotSaved
	}
	if err := engine.SaveSentCopy(ctx, raw); err != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not saved", "error", err)
		return sentCopyFailed, msgSentNotSaved
	}
	return sentCopySaved, ""
}

// markOrigin sets the flag for origin.Action on the original after a
// successful send (schedule.MarkOrigin: checked against origin.UIDValidity,
// then read back). Best effort: every failure is logged and reported as
// false, never as a failed send.
func markOrigin(ctx context.Context, engine imap.Engine, engineErr error, accountID string, origin composeOrigin) bool {
	log := slog.Default().With("accountID", accountID, "folder", origin.Folder, "uid", origin.UID, "action", origin.Action)
	if engineErr != nil {
		log.Warn("api: send: message sent but original not marked: IMAP unavailable", "error", engineErr)
		return false
	}
	err := schedule.MarkOrigin(ctx, engine, schedule.Origin{
		Folder:      origin.Folder,
		UID:         origin.UID,
		UIDValidity: origin.UIDValidity,
		Kind:        origin.Action,
	})
	switch {
	case err == nil:
		return true
	case errors.Is(err, schedule.ErrKeywordNotKept), errors.Is(err, schedule.ErrOriginGone):
		log.Info("api: send: original not marked", "error", err)
	default:
		log.Warn("api: send: message sent but original not marked", "error", err)
	}
	return false
}

// writeSmtpError maps the Sender's error taxonomy to the shared error body:
// reauth 409, unavailable 502, a
// missing extension 404, a refused message 422, an invalid message 400 (413
// when it is over the 35 MiB cap), anything else 500 internal_error.
func writeSmtpError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *smtp.ErrReauthRequired
	var unsupported *smtp.ErrUnsupported
	var rejected *smtp.SendRejected
	var invalid *smtp.ErrInvalidMessage

	switch {
	case errors.As(err, &reauth):
		writeMailError(w, r, http.StatusConflict, "reauth_required", msgMailSignIn, err)
	case errors.As(err, &unsupported):
		writeMailError(w, r, http.StatusNotFound, "unsupported_extension", msgMailUnsupported, err)
	case errors.As(err, &rejected):
		logMailError(r, "send_rejected", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    "send_rejected",
			"message":  msgMailRefused,
			"rejected": publicRejected(rejected.Rejected),
		})
	case errors.As(err, &invalid) && errors.Is(err, smtp.ErrMessageTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error":   "payload_too_large",
			"message": err.Error(),
		})
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": err.Error(),
		})
	case isUnavailable(err):
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	default:
		writeInternalError(w, r, err)
	}
}
