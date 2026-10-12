package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// SmtpConfigResolver maps an {accountID} to the smtp.SMTPConfig to send
// with. ctx is the request's context, which carries the account the
// ownership middleware resolved (AccountFromContext).
type SmtpConfigResolver func(ctx context.Context, accountID string) (smtp.SMTPConfig, error)

// NewSmtpHandlers builds an http.Handler serving the send endpoint from
// contracts/rest-api.md's "Amendment (2026-07-25): send endpoint", backed by
// the given Sender. resolveConfig maps the {accountID} path value to the
// smtp.SMTPConfig Sender.Send should use, mirroring how NewImapHandlers
// takes a live Engine (S019 wires a real per-account resolver in
// cmd/server/main.go; at the handler layer this is just a closure).
//
// resolveIMAP and locks serve specs/009-drafts-backend's additions to a
// successful send: saving a copy to Sent and removing a resumed draft
// (contracts/drafts-api.md). locks must be the instance NewDraftHandlers
// uses.
func NewSmtpHandlers(sender smtp.Sender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/accounts/{accountID}/messages", handleSendMessage(sender, resolveConfig, resolveIMAP, locks))

	return mux
}

// Sent-copy outcomes reported as sendMessageResponseBody.SentCopy
// (contracts/drafts-api.md).
const (
	sentCopySaved  = "saved"
	sentCopyServer = "server"
	sentCopyFailed = "failed"
)

// sendMessageResponseBody mirrors the 200 OK JSON response shape
// (SendResult), extended by specs/009 with the Sent-copy and draft-removal
// outcomes. DraftRemoved is a pointer so it encodes as null when the
// request had no draftUid.
type sendMessageResponseBody struct {
	Accepted      []string          `json:"accepted"`
	Rejected      map[string]string `json:"rejected"`
	MessageID     string            `json:"messageId"`
	SentCopy      string            `json:"sentCopy"`
	SentCopyError string            `json:"sentCopyError,omitempty"`
	DraftRemoved  *bool             `json:"draftRemoved"`
}

func handleSendMessage(sender smtp.Sender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		var req composeRequestBody
		if !decodeComposeBody(w, r, &req) {
			return
		}

		msg := toOutgoingMessage(req)
		// Fixed up front so the Sent copy composed after delivery carries
		// the same Message-Id and Date as the delivered message
		// (research.md §7).
		msg.MessageID = smtp.GenerateMessageID()
		msg.Date = time.Now()

		cfg, err := resolveConfig(r.Context(), accountID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":   "imap_unavailable",
				"message": err.Error(),
			})
			return
		}

		result, err := sender.Send(r.Context(), cfg, msg)
		if err != nil {
			// No recipient accepted (or delivery never started): nothing is
			// written to Sent and any draft is left untouched (FR-012).
			writeSmtpError(w, err)
			return
		}

		resp := sendMessageResponseBody{
			Accepted:  result.Accepted,
			Rejected:  result.Rejected,
			MessageID: result.MessageID,
		}

		engine, engineErr := resolveIMAP(r.Context(), accountID)
		if engineErr != nil {
			slog.Default().Warn("api: send: message sent but IMAP unavailable for Sent copy/draft removal", "accountID", accountID, "error", engineErr)
		} else {
			defer closeEngine(r.Context(), engine)
		}

		// The Sent copy comes first, so a resumed draft is only removed
		// after its content is safely in Sent (or the provider files it).
		resp.SentCopy, resp.SentCopyError = saveSentCopy(r, engine, engineErr, req, msg)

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

		writeJSON(w, http.StatusOK, resp)
	}
}

// saveSentCopy stores the sent message in Sent unless the provider does
// that itself (FR-016–FR-019, research.md §9), returning the sentCopy
// outcome and, for "failed", a short reason for the client to show. It
// never fails the send.
func saveSentCopy(r *http.Request, engine imap.Engine, engineErr error, req composeRequestBody, sent smtp.OutgoingMessage) (outcome, reason string) {
	if engineErr != nil {
		return sentCopyFailed, "mail server unavailable: " + engineErr.Error()
	}

	filesItself, err := engine.ServerFilesSentMail(r.Context())
	if err != nil {
		return sentCopyFailed, "mail server unavailable: " + err.Error()
	}
	if filesItself {
		return sentCopyServer, ""
	}

	// Send consumed sent's attachment readers; toOutgoingMessage builds
	// fresh ones from the same request strings.
	raw, err := smtp.ComposeStored(toOutgoingMessage(req), sent.MessageID, sent.Date)
	if err != nil {
		return sentCopyFailed, "could not compose the Sent copy: " + err.Error()
	}
	if err := engine.SaveSentCopy(r.Context(), raw); err != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not saved", "error", err)
		return sentCopyFailed, sentCopyFailureReason(err)
	}
	return sentCopySaved, ""
}

// sentCopyFailureReason turns a SaveSentCopy error into the short
// sentCopyError text (contracts/drafts-api.md). err.Error() carries the
// server's own response text, never config or credentials -- the same
// rule writeImapError applies to "message".
func sentCopyFailureReason(err error) string {
	var unavailable *imap.ErrUnavailable
	var reauth *imap.ErrReauthRequired
	switch {
	case errors.As(err, &unavailable), errors.As(err, &reauth):
		return "mail server unavailable: " + err.Error()
	case strings.Contains(err.Error(), "ensure special folder"):
		return "Sent folder could not be created: " + err.Error()
	default:
		return err.Error()
	}
}

// writeSmtpError maps the Sender's error taxonomy (contracts/smtp-engine.go.md,
// data-model.md's "Error types (SMTP addition)") to the shared HTTP error
// body shape from contracts/rest-api.md's send-endpoint amendment.
func writeSmtpError(w http.ResponseWriter, err error) {
	var unavailable *smtp.ErrUnavailable
	var reauth *smtp.ErrReauthRequired
	var rejected *smtp.SendRejected
	var invalid *smtp.ErrInvalidMessage

	switch {
	case errors.As(err, &unavailable):
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	case errors.As(err, &reauth):
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":   "reauth_required",
			"message": err.Error(),
		})
	case errors.As(err, &rejected):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    "send_rejected",
			"message":  err.Error(),
			"rejected": rejected.Rejected,
		})
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": err.Error(),
		})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "imap_unavailable",
			"message": err.Error(),
		})
	}
}
