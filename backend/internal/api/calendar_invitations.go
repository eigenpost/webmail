package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// WithInvitations lets message structures carry the invitation a message holds, placed in
// the account's calendars as open finds them.
func WithInvitations(open CalendarOpener) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.calendars = open
	}
}

// calendarPart is the path of the message's first text/calendar part, "" for none.
func calendarPart(st imap.MessageStructure) string {
	for _, p := range st.Parts {
		if p.Type == "text/calendar" {
			return p.Path
		}
	}
	return ""
}

// readInvitation reads the invitation in the message's calendar part, nil when it has none
// Eigenpost acts on. Only a message with a text/calendar part costs a fetch.
func readInvitation(ctx context.Context, engine imap.Engine, folder string, uid, uidValidity uint32, st imap.MessageStructure) (*calendar.IMIP, error) {
	path := calendarPart(st)
	if path == "" {
		return nil, nil
	}
	body, _, err := engine.FetchBodyPart(ctx, folder, uid, uidValidity, path)
	if err != nil {
		return nil, err
	}
	m, parseErr := calendar.ParseIMIP(body, senderAddress(st.Headers.From))
	if err := body.Close(); err != nil {
		slog.Default().WarnContext(ctx, "api: closing a calendar part failed", "folder", folder, "uid", uid, "error", err)
	}
	if parseErr != nil {
		// A calendar part that doesn't read is the sender's problem: the message shows
		// without an invitation.
		slog.Default().InfoContext(ctx, "api: a calendar part can't be read", "folder", folder, "uid", uid, "error", parseErr)
		return nil, nil
	}
	return m, nil
}

// senderAddress is the bare address of a From header, "" when it doesn't parse.
func senderAddress(from string) string {
	a, err := mail.ParseAddress(strings.TrimSpace(from))
	if err != nil {
		return ""
	}
	return a.Address
}

// structureInvitation is the invitation for the structure of a message, nil without one.
// Neither a missing calendar server nor one that can't be reached keeps the message from
// showing: the invitation then says only what the message does.
func structureInvitation(r *http.Request, engine imap.Engine, open CalendarOpener, folder string, uid, uidValidity uint32, st imap.MessageStructure) (*calendar.Invitation, error) {
	if open == nil {
		return nil, nil
	}
	m, err := readInvitation(r.Context(), engine, folder, uid, uidValidity, st)
	if err != nil || m == nil {
		return nil, err
	}
	accountID := r.PathValue("accountID")
	c, err := open(r.Context(), accountID)
	if err != nil {
		if !errors.Is(err, calendar.ErrNoServer) {
			slog.Default().WarnContext(r.Context(), "api: the invitation shows without the calendar", "accountID", accountID, "error", err)
		}
		c = nil
	}
	inv, err := m.Describe(r.Context(), c)
	if err != nil {
		slog.Default().WarnContext(r.Context(), "api: the invitation shows without the calendar", "accountID", accountID, "error", err)
	}
	return &inv, nil
}
