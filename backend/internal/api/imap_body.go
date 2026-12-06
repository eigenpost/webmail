package api

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// handleFetchBodyPart implements GET .../messages/{uid}/parts/{partPath}:
// "-" (or nothing) streams the whole message as stored; any other path
// streams that part with its transfer encoding removed. A part's bytes are
// the sender's, so they are served so a browser never runs them as Eigenpost:
// nosniff, a sandboxing CSP, and an inline disposition carrying the file
// name. The optional uidValidity query parameter is checked like
// structure's (409 uid_validity_changed).
func handleFetchBodyPart(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		partPath := r.PathValue("partPath")

		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		uidValidity, ok := parseUIDValidityQuery(w, r)
		if !ok {
			return
		}

		// "-" or empty denotes the whole body (docs/api/messages.md#whole-message); the
		// Engine's convention is an empty string.
		if partPath == "-" {
			partPath = ""
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			body, meta, err := engine.FetchBodyPart(r.Context(), folder, uid, uidValidity, partPath)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			// Deferred inside withEngine's fn, so it runs before the engine is
			// closed: the streamed literal needs the connection until fully
			// read, and a pooled session can
			// only be returned once it is free.
			defer func() {
				if err := body.Close(); err != nil {
					slog.Default().Warn("api: closing body part stream failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "error", err)
				}
			}()

			h := w.Header()
			h.Set("Content-Type", meta.MIMEType)
			h.Set("X-Content-Type-Options", "nosniff")
			if partPath != "" {
				h.Set("Content-Security-Policy", "sandbox")
				if meta.Filename != "" {
					h.Set("Content-Disposition", inlineDisposition(meta.Filename))
				}
			}
			if meta.Size >= 0 {
				h.Set("Content-Length", strconv.FormatInt(meta.Size, 10))
			}
			w.WriteHeader(http.StatusOK)

			// The status is already sent, so a failed copy (client gone,
			// server dropped mid-literal, a corrupt encoding) can only be
			// logged.
			if _, err := io.Copy(w, body); err != nil {
				slog.Default().Warn("api: streaming body part failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "part", partPath, "error", err)
			}
		})
	}
}

// inlineDisposition is a Content-Disposition naming filename, RFC 5987
// encoded (UTF-8, every byte outside attr-char percent-encoded), so any
// name, including control characters, fits in the header safely.
func inlineDisposition(filename string) string {
	var b strings.Builder
	b.WriteString("inline; filename*=UTF-8''")
	for _, c := range []byte(strings.ToValidUTF8(filename, "\uFFFD")) {
		if isAttrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// isAttrChar reports whether c is an RFC 5987 attr-char.
func isAttrChar(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

// parseUIDValidityQuery reads the optional uidValidity query parameter (0
// when absent). An invalid value is answered 400 bad_request here and ok
// is false.
func parseUIDValidityQuery(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	v := r.URL.Query().Get("uidValidity")
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid uidValidity query parameter: " + strconv.Quote(v),
		})
		return 0, false
	}
	return uint32(n), true
}

// structureResponse is GET .../messages/{uid}/structure's body: absent
// headers and bodies are omitted.
type structureResponse struct {
	Headers structureHeaders        `json:"headers"`
	Size    int64                   `json:"size"`
	Text    string                  `json:"text,omitempty"`
	HTML    string                  `json:"html,omitempty"`
	Parts   []structurePartResponse `json:"parts"`
	// SenderVerified: the receiving server confirmed the sender's domain.
	SenderVerified bool `json:"senderVerified,omitempty"`
	// MadeBy is the assistant connection that wrote this draft; absent
	// for every other message.
	MadeBy *madeByResponse `json:"madeBy,omitempty"`
	// Invitation is the calendar invitation, reply or cancellation the
	// message carries; null for none.
	Invitation *calendar.Invitation `json:"invitation"`
}

type structureHeaders struct {
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Cc         string `json:"cc,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Date       string `json:"date,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	InReplyTo  string `json:"inReplyTo,omitempty"`
	References string `json:"references,omitempty"`
	ReplyTo    string `json:"replyTo,omitempty"`
	Bcc        string `json:"bcc,omitempty"`
}

type structurePartResponse struct {
	Path        string `json:"path"`
	Type        string `json:"type"`
	Charset     string `json:"charset,omitempty"`
	Size        uint32 `json:"size"`
	Disposition string `json:"disposition,omitempty"`
	Filename    string `json:"filename,omitempty"`
	ContentID   string `json:"contentId,omitempty"`
	Role        string `json:"role"`
}

func newStructureResponse(st imap.MessageStructure) structureResponse {
	h := st.Headers
	out := structureResponse{
		Headers: structureHeaders{
			From: h.From, To: h.To, Cc: h.Cc, Subject: h.Subject, Date: h.Date,
			MessageID: h.MessageID, InReplyTo: h.InReplyTo, References: h.References, ReplyTo: h.ReplyTo,
			Bcc: h.Bcc,
		},
		Size:  st.Size,
		Text:  st.Text,
		HTML:  st.HTML,
		Parts: make([]structurePartResponse, 0, len(st.Parts)),
	}
	for _, p := range st.Parts {
		out.Parts = append(out.Parts, structurePartResponse{
			Path: p.Path, Type: p.Type, Charset: p.Charset, Size: p.Size,
			Disposition: p.Disposition, Filename: p.Filename, ContentID: p.ContentID,
			Role: string(p.Role),
		})
	}
	return out
}

// handleFetchStructure implements GET .../messages/{uid}/structure.
// The optional uidValidity query
// parameter is checked like the action routes' body field:
// a mismatch is 409 uid_validity_changed.
func handleFetchStructure(resolve ImapResolver, authservFor func(*http.Request, string) string, authors DraftAuthors, calendars CalendarOpener) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		uidValidity, ok := parseUIDValidityQuery(w, r)
		if !ok {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			st, err := engine.FetchStructure(r.Context(), folder, uid, uidValidity)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			out := newStructureResponse(st)
			if authservFor != nil {
				out.SenderVerified = SenderVerified(st.ServerVerdict, authservFor(r, r.PathValue("accountID")), st.Headers.From)
			}
			// The structure carries no flags, so whether this is a draft is
			// known only from the rows.
			out.MadeBy = loadDraftMarks(r, authors, true).madeByMessage(folder, uidValidity, uid, st.Headers.MessageID)
			if out.Invitation, err = structureInvitation(r, engine, calendars, folder, uid, uidValidity, st); err != nil {
				writeImapError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}
