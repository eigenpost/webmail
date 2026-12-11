package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// SystemMailTester sends the system mail test: a short message through a
// sender to the administrator's own address. auth.Service is one.
type SystemMailTester interface {
	TestSystemMail(ctx context.Context, adminID string, mailer auth.SystemMailer) error
}

// SystemMailSenderFor makes a sender of Eigenpost's own mail from one to try.
type SystemMailSenderFor func(trial settings.SystemMailTrial) auth.SystemMailer

// systemMailTestLimit is how many tests one administrator may run: each one
// sends a real message, and a failed one may cost the sender's server a
// sign-in attempt.
var systemMailTestLimit = config.Limit{Attempts: 5, Window: time.Minute}

// systemMailTestTimeout bounds one test, the connection and the message.
const systemMailTestTimeout = 30 * time.Second

// What each stage of a failed test tells the administrator. The server's own
// reply goes to the log, never here: it may say anything.
var systemMailStageMessages = map[string]string{
	"connect": "Couldn't reach the server.",
	"tls":     "Couldn't set up a secure connection with the server.",
	"auth":    "The server refused the username or password.",
	"send":    "The server refused the message.",
}

// testSystemMail sends a test message through the sender the body names,
// what it leaves out taken from the sender in force. Nothing is kept.
func (d SettingsAdmin) testSystemMail(w http.ResponseWriter, r *http.Request, adminID string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return
		}
		writeInvalid(w, config.KeySystemMail, "The value couldn't be read.")
		return
	}
	if sent, picked := onSystemMailbox(body); picked {
		d.testFromSystemMailbox(w, r, adminID, sent)
		return
	}
	trial, err := d.Settings.TrySystemMail(body)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	if d.MailTest == nil || d.SenderFor == nil {
		writeInternalError(w, r, errors.New("api: no system mail tester"))
		return
	}
	// Every test counts, a working one too: each sends real mail.
	if _, wait, ok := d.mailTests.Acquire("systemMailTest:" + adminID); !ok {
		writeTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), systemMailTestTimeout)
	defer cancel()
	d.sendSystemMailTest(ctx, w, r, adminID, trial)
}

// sendSystemMailTest sends the test through trial's sender within ctx and
// answers how it went.
func (d SettingsAdmin) sendSystemMailTest(ctx context.Context, w http.ResponseWriter, r *http.Request, adminID string, trial settings.SystemMailTrial) {
	err := d.MailTest.TestSystemMail(ctx, adminID, d.SenderFor(trial))
	if errors.Is(err, auth.ErrNotAdministrator) {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings.systemMail.test", "")
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	stage := systemMailStage(err)
	if stage == "" || r.Context().Err() != nil {
		writeInternalError(w, r, err)
		return
	}
	slog.Default().InfoContext(r.Context(), "admin: system mail test failed", "stage", stage,
		"host", trial.Mailbox.Server.Host, "port", trial.Mailbox.Server.Port, "error", err)
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"error": "system_mail_failed", "stage": stage, "message": systemMailStageMessages[stage],
	})
}

// systemMailStage names where a test failed: "connect", "tls", "auth" or
// "send"; "" for a failure that isn't the server's.
func systemMailStage(err error) string {
	var rejected *smtp.SendRejected
	var reauth *smtp.ErrReauthRequired
	var tlsErr *smtp.TLSError
	var unavailable *smtp.ErrUnavailable
	switch {
	case errors.As(err, &rejected):
		return "send"
	case errors.As(err, &reauth):
		return "auth"
	case errors.As(err, &tlsErr):
		return "tls"
	case errors.As(err, &unavailable), errors.Is(err, context.DeadlineExceeded):
		// A server that stops answering mid-message is one that can't be
		// reached, as far as the administrator can tell.
		return "connect"
	}
	return ""
}
