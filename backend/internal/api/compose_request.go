package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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

	// Threading headers, checked
	// and trimmed by validateThreading.
	InReplyTo  *string  `json:"inReplyTo,omitempty"`
	References []string `json:"references,omitempty"`

	// Origin is the message being replied to or forwarded, marked after
	// delivery. Send only: the
	// draft endpoints reject it (rejectSendOnlyFields).
	Origin *composeOrigin `json:"origin,omitempty"`

	// AttachOriginal is a message to attach whole as message/rfc822
	// (forward as attachment, specs/018 contracts/reply-forward.md).
	// Accepted by send and drafts; checked by validateAttachOriginal.
	AttachOriginal *composeAttachOriginal `json:"attachOriginal,omitempty"`

	// KeepAttachments names parts of the draft being replaced (PUT) or
	// sent (draftUid) to carry into the new message, streamed from IMAP
	// (specs/021 contracts/compose-api.md). Checked by checkKept.
	KeepAttachments []string `json:"keepAttachments,omitempty"`
}

// composeAttachOriginal identifies the message to attach by the 012
// message identity {folder, uid, uidValidity}.
type composeAttachOriginal struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
}

// validateAttachOriginal returns why a is invalid, or "" when it is absent
// or valid: a folder and a positive uid and uidValidity, as validateOrigin.
func validateAttachOriginal(a *composeAttachOriginal) string {
	switch {
	case a == nil:
		return ""
	case a.Folder == "":
		return "attachOriginal.folder is required"
	case a.UID == 0:
		return "attachOriginal.uid must be positive"
	case a.UIDValidity == 0:
		return "attachOriginal.uidValidity must be positive"
	}
	return ""
}

// Origin actions (specs/018 contracts/reply-forward.md "origin").
const (
	originActionReply   = "reply"
	originActionForward = "forward"
)

// composeOrigin identifies the original of a reply or forward by the
// 012 message identity {folder, uid, uidValidity}.
type composeOrigin struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
	Action      string `json:"action"`
}

// validateOrigin returns why o is invalid, or "" when it is absent or
// valid: a folder, a positive uid and uidValidity, and a known action.
func validateOrigin(o *composeOrigin) string {
	switch {
	case o == nil:
		return ""
	case o.Folder == "":
		return "origin.folder is required"
	case o.UID == 0:
		return "origin.uid must be positive"
	case o.UIDValidity == 0:
		return "origin.uidValidity must be positive"
	case o.Action != originActionReply && o.Action != originActionForward:
		return `origin.action must be "reply" or "forward"`
	}
	return ""
}

// rejectSendOnlyFields writes 400 invalid_request and returns false when a
// draft request carries a field only send accepts (origin).
func rejectSendOnlyFields(w http.ResponseWriter, req *composeRequestBody) bool {
	if req.Origin != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "origin is accepted by send only",
		})
		return false
	}
	return true
}

type composeAttachmentRequest struct {
	Filename      string `json:"filename"`
	MIMEType      string `json:"mimeType"`
	ContentBase64 string `json:"contentBase64"`
	// ContentID makes the attachment an inline part,
	// checked by validateContentIDs.
	ContentID *string `json:"contentId,omitempty"`
}

// maxContentIDLength bounds an inline attachment's Content-ID.
const maxContentIDLength = 250

// validateContentIDs returns the field and reason of the first invalid
// contentId, or "" when all are absent or valid: 1-250 printable ASCII
// characters without "<", ">" or a space.
func validateContentIDs(attachments []composeAttachmentRequest) (field, reason string) {
	for i, a := range attachments {
		if a.ContentID == nil {
			continue
		}
		field = fmt.Sprintf("attachments[%d].contentId", i)
		id := *a.ContentID
		if id == "" || len(id) > maxContentIDLength {
			return field, field + " must be 1-250 characters"
		}
		for _, c := range []byte(id) {
			if c <= ' ' || c > '~' || c == '<' || c == '>' {
				return field, field + " must be printable ASCII without <, > or spaces"
			}
		}
	}
	return "", ""
}

// validateRecipients returns the field and reason of the first to, cc or
// bcc entry that is not one address, bare or with a display name, or ""
// when all are. Refused before anything is composed or saved, so a draft
// is never stored with a recipient it cannot read back.
func validateRecipients(req *composeRequestBody) (field, reason string) {
	for _, list := range []struct {
		name  string
		items []string
	}{{"to", req.To}, {"cc", req.Cc}, {"bcc", req.Bcc}} {
		for i, s := range list.items {
			if _, err := smtp.ParseRecipient(s); err != nil {
				field = fmt.Sprintf("%s[%d]", list.name, i)
				return field, field + " is not a valid address"
			}
		}
	}
	return "", ""
}

// decodeComposeBody decodes r's JSON body into dst, enforcing
// maxComposeRequestBytes, and checks the threading fields (validateThreading,
// which also trims references), attachOriginal and the recipients. On failure it writes the error response
// itself -- 413 payload_too_large or 400 invalid_request -- and returns false.
func decodeComposeBody(w http.ResponseWriter, r *http.Request, dst *composeRequestBody) bool {
	return decodeComposeInto(w, r, dst, dst)
}

// decodeComposeInto is decodeComposeBody for a body that carries more than
// the compose fields: it decodes into dst, whose compose fields are req,
// and checks req.
func decodeComposeInto(w http.ResponseWriter, r *http.Request, dst any, req *composeRequestBody) bool {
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
	reason := validateThreading(req)
	if reason == "" {
		reason = validateAttachOriginal(req.AttachOriginal)
	}
	if reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": reason,
		})
		return false
	}
	if field, reason := validateRecipients(req); reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": reason,
			"field":   field,
		})
		return false
	}
	if field, reason := validateContentIDs(req.Attachments); reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": reason,
			"field":   field,
		})
		return false
	}
	return true
}

// rejectKeepAttachments writes 400 naming keepAttachments and returns
// false when a request that has no draft to keep from carries it.
func rejectKeepAttachments(w http.ResponseWriter, req *composeRequestBody) bool {
	if len(req.KeepAttachments) == 0 {
		return true
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":   "invalid_request",
		"message": "keepAttachments needs a draft to keep from (PUT /drafts/{uid}, or send with draftUid)",
		"field":   "keepAttachments",
	})
	return false
}

// toOutgoingMessage maps the request body onto smtp.OutgoingMessage. Each
// attachment's base64 content is wrapped in a streaming decoder rather than
// decoded up front; an invalid encoding surfaces when the content is read.
// attachOriginal is not included: the handlers add it (attach_original.go)
// once the original is checked.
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
		att := smtp.Attachment{
			Filename: a.Filename,
			MIMEType: a.MIMEType,
			Content:  base64.NewDecoder(base64.StdEncoding, strings.NewReader(a.ContentBase64)),
			Size:     int64(base64.StdEncoding.DecodedLen(len(a.ContentBase64))),
		}
		if a.ContentID != nil {
			att.ContentID = *a.ContentID
		}
		msg.Attachments = append(msg.Attachments, att)
	}
	return msg
}
