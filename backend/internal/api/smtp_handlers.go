package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/imapio/imapio/backend/internal/config"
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
// request had no draftUid. OriginMarked (specs/018) is present only when the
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
		if !decodeComposeBody(w, r, &req) {
			return
		}
		if reason := validateOrigin(req.Origin); reason != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": reason,
			})
			return
		}
		if req.DraftUID == nil && !rejectKeepAttachments(w, &req) {
			return
		}

		msg := toOutgoingMessage(req)
		// Fixed up front so the Sent copy composed after delivery carries
		// the same Message-Id and Date as the delivered message
		// (research.md §7).
		msg.MessageID = smtp.GenerateMessageID()
		msg.Date = time.Now()

		cfg, err := resolveConfig(r.Context(), accountID)
		if errors.Is(err, config.ErrSMTPNotConfigured) {
			// No outgoing server stored: nothing is sent (specs/016 R7).
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "smtp_not_configured",
				"message": "this account has no outgoing server",
			})
			return
		}
		if err != nil {
			// Store or decryption failure: nothing to do with the server.
			writeInternalError(w, r, err)
			return
		}

		// A forward as attachment or kept draft attachments need IMAP
		// before delivery: they are checked (409/404/400) before anything
		// is sent, and streamed into the message as Send composes it.
		var engine imap.Engine
		var engineErr error
		var extras composeExtras
		if needsEngine(req) {
			engine, err = resolveIMAP(r.Context(), accountID)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			defer closeEngine(r.Context(), engine)
			var keepFrom uint32
			if req.DraftUID != nil {
				keepFrom = *req.DraftUID
			}
			if err := extras.check(r.Context(), engine, req, keepFrom); err != nil {
				if !writeKeptPathError(w, err) {
					writeDraftError(w, r, err)
				}
				return
			}
			defer extras.release()
			extras.add(r.Context(), &msg)
		}

		result, err := sender.Send(r.Context(), cfg, msg)
		if err != nil {
			// No recipient accepted (or delivery never started): nothing is
			// written to Sent and any draft is left untouched (FR-012).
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
			Rejected:  result.Rejected,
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

// saveSentCopy stores the sent message in Sent unless the provider does
// that itself (FR-016–FR-019, research.md §9), returning the sentCopy
// outcome and, for "failed", a short reason for the client to show. It
// never fails the send.
//
// extras (an attached original, kept draft attachments) are fetched again
// into the copy: Send consumed their first streams, and composing twice
// keeps one whole message in memory rather than buffered parts next to it.
func saveSentCopy(r *http.Request, engine imap.Engine, engineErr error, req composeRequestBody, sent smtp.OutgoingMessage, extras *composeExtras) (outcome, reason string) {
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
	stored := toOutgoingMessage(req)
	extras.add(r.Context(), &stored)
	raw, err := smtp.ComposeStored(stored, sent.MessageID, sent.Date)
	extras.release()
	if err != nil {
		return sentCopyFailed, "could not compose the Sent copy: " + err.Error()
	}
	if err := engine.SaveSentCopy(r.Context(), raw); err != nil {
		slog.Default().Warn("api: send: message sent but Sent copy not saved", "error", err)
		return sentCopyFailed, sentCopyFailureReason(err)
	}
	return sentCopySaved, ""
}

// originFlags maps origin.action to the flag set on the original
// (specs/018 research.md R2).
var originFlags = map[string]string{
	originActionReply:   `\Answered`,
	originActionForward: "$Forwarded", // IANA IMAP keywords registry
}

// markOrigin sets the flag for origin.Action on the original after a
// successful send, through the same Engine.SetFlags path as PATCH .../flags,
// checked against origin.UIDValidity, then read back. A keyword is skipped
// only when the folder's PERMANENTFLAGS are listed and keep neither it nor
// `\*`; with no list it is attempted and the read-back decides. Best effort: every failure is logged and
// reported as false, never as a failed send.
func markOrigin(ctx context.Context, engine imap.Engine, engineErr error, accountID string, origin composeOrigin) bool {
	log := slog.Default().With("accountID", accountID, "folder", origin.Folder, "uid", origin.UID, "action", origin.Action)
	if engineErr != nil {
		log.Warn("api: send: message sent but original not marked: IMAP unavailable", "error", engineErr)
		return false
	}

	flag := originFlags[origin.Action]
	if !strings.HasPrefix(flag, `\`) {
		permanent, err := engine.PermanentFlags(ctx, origin.Folder)
		if err != nil {
			log.Warn("api: send: message sent but original not marked: permanent flags", "error", err)
			return false
		}
		if !imap.FlagPermitted(permanent, flag) {
			log.Info("api: send: original not marked: folder does not keep the keyword", "flag", flag)
			return false
		}
	}

	if err := engine.SetFlags(ctx, origin.Folder, origin.UID, origin.UIDValidity, []string{flag}, nil); err != nil {
		log.Warn("api: send: message sent but original not marked", "flag", flag, "error", err)
		return false
	}

	// A UID STORE on a UID that no longer exists succeeds (RFC 9051
	// §6.4.6), so read the flag back to tell a marked original from a
	// gone one.
	rows, uidValidity, err := engine.FetchMessagesByUID(ctx, origin.Folder, []uint32{origin.UID}, true)
	if err != nil {
		log.Warn("api: send: original marked but not confirmed", "flag", flag, "error", err)
		return false
	}
	if uidValidity != origin.UIDValidity || len(rows) != 1 || !slices.ContainsFunc(rows[0].Flags, func(f string) bool { return strings.EqualFold(f, flag) }) {
		log.Info("api: send: original not marked: message gone or flag not kept", "flag", flag)
		return false
	}
	return true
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

// writeSmtpError maps the Sender's error taxonomy to the shared error body
// (specs/011 contracts/error-codes.md): reauth 409, unavailable 502, a
// missing extension 404, a refused message 422, an invalid message 400 (413
// when it is over the 35 MiB cap), anything else 500 internal_error.
func writeSmtpError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *smtp.ErrReauthRequired
	var unsupported *smtp.ErrUnsupported
	var rejected *smtp.SendRejected
	var invalid *smtp.ErrInvalidMessage

	switch {
	case errors.As(err, &reauth):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "reauth_required",
			"message": err.Error(),
		})
	case errors.As(err, &unsupported):
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":   "unsupported_extension",
			"message": err.Error(),
		})
	case errors.As(err, &rejected):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    "send_rejected",
			"message":  err.Error(),
			"rejected": rejected.Rejected,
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
