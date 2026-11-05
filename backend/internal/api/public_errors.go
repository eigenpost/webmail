package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/sieve"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// Messages for errors the mail server caused (specs/023 contracts/essentials.md
// §6). The server's own text and Go's dial errors can name its host or
// address, so a response carries one of these and the error goes to the log.
const (
	msgMailUnavailable = "Mail server did not respond"
	msgMailSignIn      = "Sign-in to the mail server failed"
	msgMailUnsupported = "Not supported by the mail server"
	msgMailRefused     = "Refused by the mail server"
	msgNotFound        = "Not found"
	msgSentNotSaved    = "Sent, but not saved to Sent"
)

// publicMailMessage is the message a response gives for err, an error from a
// mail server or the connection to it.
func publicMailMessage(err error) string {
	var imapReauth *imap.ErrReauthRequired
	var smtpReauth *smtp.ErrReauthRequired
	var sieveReauth *sieve.ErrReauthRequired
	var imapUnsupported *imap.ErrUnsupported
	var smtpUnsupported *smtp.ErrUnsupported
	var sieveUnsupported *sieve.ErrUnsupported
	switch {
	case isUnavailable(err):
		return msgMailUnavailable
	case errors.As(err, &imapReauth), errors.As(err, &smtpReauth), errors.As(err, &sieveReauth):
		return msgMailSignIn
	case errors.As(err, &imapUnsupported), errors.As(err, &smtpUnsupported), errors.As(err, &sieveUnsupported):
		return msgMailUnsupported
	default:
		return msgMailRefused
	}
}

// logMailError logs err, whose text a response leaves out, with the request.
func logMailError(r *http.Request, code string, err error) {
	slog.Default().InfoContext(r.Context(), "api: mail server error", "code", code, "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
}

// writeMailError writes status and code with the fixed message, logging err.
func writeMailError(w http.ResponseWriter, r *http.Request, status int, code, message string, err error) {
	logMailError(r, code, err)
	writeJSON(w, status, map[string]any{"error": code, "message": message})
}

// publicRejected keeps a refused send's recipients and drops the server's
// reasons, which can name it.
func publicRejected(rejected map[string]string) map[string]string {
	out := make(map[string]string, len(rejected))
	for address := range rejected {
		out[address] = msgMailRefused
	}
	return out
}

// scriptRejectedMessage is a refused script's message: the server's reason
// about the script, which the filter editor shows so the person can fix it.
// Only the reason is kept, never the error it was wrapped in.
func scriptRejectedMessage(rejected *sieve.ScriptRejected) string {
	return rejected.Error()
}
