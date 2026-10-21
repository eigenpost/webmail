package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/imapio/imapio/backend/internal/smtp"
)

// maxComposeRequestBytes caps the JSON body of the send and draft endpoints
// (specs/009-drafts-backend research.md §8): 35 MiB of JSON is roughly
// 25 MiB of base64-decoded attachments, in line with what mainstream
// providers accept at SMTP. It is what makes holding one composed message in
// memory (APPEND needs the literal's length up front) a bounded cost.
const maxComposeRequestBytes = 35 << 20

// composeRequestBody is the JSON shape shared by POST /messages and the
// draft endpoints (contracts/rest-api.md send amendment; specs/009
// contracts/drafts-api.md), so a compose form saves and sends one shape
// (FR-001). DraftUID is only meaningful to POST /messages.
type composeRequestBody struct {
	From        string                     `json:"from"`
	To          []string                   `json:"to,omitempty"`
	Cc          []string                   `json:"cc,omitempty"`
	Bcc         []string                   `json:"bcc,omitempty"`
	Subject     string                     `json:"subject"`
	TextBody    string                     `json:"textBody,omitempty"`
	HTMLBody    *string                    `json:"htmlBody,omitempty"`
	Attachments []composeAttachmentRequest `json:"attachments,omitempty"`
	DraftUID    *uint32                    `json:"draftUid,omitempty"`

	// Threading headers (specs/018 contracts/reply-forward.md), checked
	// and trimmed by validateThreading.
	InReplyTo  *string  `json:"inReplyTo,omitempty"`
	References []string `json:"references,omitempty"`
}

type composeAttachmentRequest struct {
	Filename      string `json:"filename"`
	MIMEType      string `json:"mimeType"`
	ContentBase64 string `json:"contentBase64"`
}

// decodeComposeBody decodes r's JSON body into dst, enforcing
// maxComposeRequestBytes, and checks the threading fields (validateThreading,
// which also trims references). On failure it writes the error response
// itself -- 413 payload_too_large or 400 invalid_request -- and returns false.
func decodeComposeBody(w http.ResponseWriter, r *http.Request, dst *composeRequestBody) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxComposeRequestBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":   "payload_too_large",
				"message": "request body exceeds the 35 MiB limit",
			})
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "malformed JSON request body: " + err.Error(),
		})
		return false
	}
	if reason := validateThreading(dst); reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": reason,
		})
		return false
	}
	return true
}

// toOutgoingMessage maps the request body onto smtp.OutgoingMessage. Each
// attachment's base64 content is wrapped in a streaming decoder rather than
// decoded up front; an invalid encoding surfaces when the content is read.
func toOutgoingMessage(req composeRequestBody) smtp.OutgoingMessage {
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
	if req.InReplyTo != nil {
		msg.InReplyTo = *req.InReplyTo
	}
	msg.References = req.References
	for _, a := range req.Attachments {
		msg.Attachments = append(msg.Attachments, smtp.Attachment{
			Filename: a.Filename,
			MIMEType: a.MIMEType,
			Content:  base64.NewDecoder(base64.StdEncoding, strings.NewReader(a.ContentBase64)),
		})
	}
	return msg
}
