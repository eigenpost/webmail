package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jimmy-yazji/imapio/backend/internal/smtp"
)

// NewSmtpHandlers builds an http.Handler serving the send endpoint from
// contracts/rest-api.md's "Amendment (2026-07-25): send endpoint", backed by
// the given Sender. resolveConfig maps the {accountID} path value to the
// smtp.SMTPConfig Sender.Send should use, mirroring how NewImapHandlers
// takes a live Engine (S019 wires a real per-account resolver in
// cmd/server/main.go; at the handler layer this is just a closure).
func NewSmtpHandlers(sender smtp.Sender, resolveConfig func(accountID string) (smtp.SMTPConfig, error)) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/accounts/{accountID}/messages", handleSendMessage(sender, resolveConfig))

	return mux
}

// sendMessageRequestBody / sendMessageAttachmentRequest mirror the JSON
// request shape documented in contracts/rest-api.md's send-endpoint
// amendment. (Named distinctly from smtp_handlers_test.go's own
// sendMessageRequest/sendMessageAttachmentJSON — those are the test's
// independent JSON-shape fixtures used to marshal requests and unmarshal
// responses, not types this handler shares/imports; both are unexported and
// live in the same package, so they must not collide by name.)
type sendMessageRequestBody struct {
	From        string                         `json:"from"`
	To          []string                       `json:"to,omitempty"`
	Cc          []string                       `json:"cc,omitempty"`
	Bcc         []string                       `json:"bcc,omitempty"`
	Subject     string                         `json:"subject"`
	TextBody    string                         `json:"textBody,omitempty"`
	HTMLBody    *string                        `json:"htmlBody,omitempty"`
	Attachments []sendMessageAttachmentRequest `json:"attachments,omitempty"`
}

type sendMessageAttachmentRequest struct {
	Filename      string `json:"filename"`
	MIMEType      string `json:"mimeType"`
	ContentBase64 string `json:"contentBase64"`
}

// sendMessageResponseBody mirrors the 200 OK JSON response shape
// (SendResult).
type sendMessageResponseBody struct {
	Accepted  []string          `json:"accepted"`
	Rejected  map[string]string `json:"rejected"`
	MessageID string            `json:"messageId"`
}

func handleSendMessage(sender smtp.Sender, resolveConfig func(accountID string) (smtp.SMTPConfig, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")

		var req sendMessageRequestBody
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "malformed JSON request body: " + err.Error(),
			})
			return
		}

		msg := smtp.OutgoingMessage{
			From:     req.From,
			To:       req.To,
			Cc:       req.Cc,
			Bcc:      req.Bcc,
			Subject:  req.Subject,
			TextBody: req.TextBody,
		}
		if req.HTMLBody != nil {
			msg.HTMLBody = *req.HTMLBody
		}
		if len(req.Attachments) > 0 {
			msg.Attachments = make([]smtp.Attachment, 0, len(req.Attachments))
			for _, a := range req.Attachments {
				msg.Attachments = append(msg.Attachments, smtp.Attachment{
					Filename: a.Filename,
					MIMEType: a.MIMEType,
					Content:  base64.NewDecoder(base64.StdEncoding, strings.NewReader(a.ContentBase64)),
				})
			}
		}

		cfg, err := resolveConfig(accountID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":   "imap_unavailable",
				"message": err.Error(),
			})
			return
		}

		result, err := sender.Send(r.Context(), cfg, msg)
		if err != nil {
			writeSmtpError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, sendMessageResponseBody{
			Accepted:  result.Accepted,
			Rejected:  result.Rejected,
			MessageID: result.MessageID,
		})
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
