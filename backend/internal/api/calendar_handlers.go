package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/imapio/webmail/backend/internal/calendar"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/smtp"
)

// maxEventRange is the longest range of events one request may ask for.
const maxEventRange = 62 * 24 * time.Hour

// CalendarOpener opens an account's calendars. ctx carries the account the ownership
// middleware resolved. calendar.ErrNoServer means the account has no calendar server.
type CalendarOpener func(ctx context.Context, accountID string) (*calendar.Client, error)

// CalendarMail is how calendar mail leaves: the account's normal send, the same Sender and
// outgoing server as compose, with the copy in Sent that a sent message gets. IMAP also
// reads the invitations the invitation routes answer.
type CalendarMail struct {
	Sender smtp.Sender
	SMTP   SmtpConfigResolver
	IMAP   ImapResolver
}

// Invitation routes, beside a message's own.
const (
	invitationRoute = "POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/invitation"
	applyRoute      = "POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/invitation/apply"
)

// Where each kind of calendar source's routes start.
const (
	accountSourcePrefix = "/api/v1/accounts/{accountID}"
	linkSourcePrefix    = "/api/v1/calendar-links/{linkID}"
)

// sourceRoutes are the calendar and event routes every kind of source with a CalDAV server
// answers, after its prefix.
var sourceRoutes = []string{
	"GET /calendars", "POST /calendars", "PATCH /calendars/{calendarID}", "DELETE /calendars/{calendarID}",
	"GET /calendar/events", "POST /calendar/events", "PUT /calendar/events/{eventID}", "DELETE /calendar/events/{eventID}",
	"POST /calendars/{calendarID}/import", "GET /calendars/{calendarID}/export",
}

// withPrefix is each route of routes with prefix put before its path.
func withPrefix(prefix string, routes []string) []string {
	out := make([]string, 0, len(routes))
	for _, route := range routes {
		method, p, _ := strings.Cut(route, " ")
		out = append(out, method+" "+prefix+p)
	}
	return out
}

// AppleProfileRoute downloads the profile that sets up a phone's calendar. It is signed in
// by the session cookie (RequireSessionCookie), not the access token: the page links to it,
// and a phone's browser installs a profile only from a navigation.
const AppleProfileRoute = "GET " + accountSourcePrefix + "/calendar/apple-profile"

// CalendarRoutes are the routes NewCalendarHandlers serves, for mounting behind the access
// token. AppleProfileRoute is mounted apart.
var CalendarRoutes = append(withPrefix(accountSourcePrefix, sourceRoutes), invitationRoute, applyRoute)

// NewCalendarHandlers serves an account's calendars and events, and answering the
// invitations its mail carries. Invitations and cancellations for the events it organises
// go out through mail. Mount it behind RequireAccessToken and RequireAccountOwnership.
func NewCalendarHandlers(open CalendarOpener, mailer CalendarMail) http.Handler {
	h := calendarHandlers{param: "accountID", open: open, mail: &mailer}
	mux := http.NewServeMux()
	h.mount(mux, accountSourcePrefix)
	mux.HandleFunc(invitationRoute, h.answerInvitation)
	mux.HandleFunc(applyRoute, h.applyInvitation)
	return mux
}

// NewAppleProfileHandler serves AppleProfileRoute. Mount it behind RequireSessionCookie and
// RequireAccountOwnership.
func NewAppleProfileHandler(open CalendarOpener) http.Handler {
	h := calendarHandlers{param: "accountID", open: open}
	mux := http.NewServeMux()
	mux.HandleFunc(AppleProfileRoute, h.appleProfile)
	return mux
}

// appleProfile implements GET .../calendar/apple-profile: offered only where phoneSetup is.
func (h calendarHandlers) appleProfile(w http.ResponseWriter, r *http.Request) {
	c, err := h.open(r.Context(), r.PathValue(h.param))
	if errors.Is(err, calendar.ErrNoServer) || errors.Is(err, calendar.ErrAccessNeeded) || errors.Is(err, calendar.ErrProviderUnsupported) || err == nil && c.Managed() != "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	profile, err := c.AppleProfile()
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="calendar.mobileconfig"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(profile); err != nil {
		logMailError(r, "profile_write", err)
	}
}

// calendarHandlers serves one kind of calendar source.
type calendarHandlers struct {
	// param is the path parameter naming the source.
	param string
	open  CalendarOpener
	// mail sends what an event's guests are owed; nil for a source without mail.
	mail *CalendarMail
	// refused, when set, is told that the source's server refused its sign-in, and answers
	// the request; otherwise that is answered as the server being unavailable.
	refused func(w http.ResponseWriter, r *http.Request, id string)
}

// mount serves the calendar and event routes under prefix.
func (h calendarHandlers) mount(mux *http.ServeMux, prefix string) {
	handlers := []http.HandlerFunc{
		h.listCalendars, h.createCalendar, h.updateCalendar, h.deleteCalendar,
		h.listEvents, h.createEvent, h.changeEvent, h.deleteEvent,
		h.importCalendar, h.exportCalendar,
	}
	for i, route := range withPrefix(prefix, sourceRoutes) {
		mux.HandleFunc(route, handlers[i])
	}
}

// client opens the source's calendars, having answered the request itself when it can't.
func (h calendarHandlers) client(w http.ResponseWriter, r *http.Request) (*calendar.Client, bool) {
	c, err := h.open(r.Context(), r.PathValue(h.param))
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return c, true
}

// fail answers err. A refused sign-in is the source's to answer when it keeps a password
// of its own.
func (h calendarHandlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	if h.refused != nil && (errors.Is(err, calendar.ErrSignInRefused) || errors.Is(err, calendar.ErrLinkNeedsPassword)) {
		logMailError(r, "link_needs_password", err)
		h.refused(w, r, r.PathValue(h.param))
		return
	}
	writeCalendarError(w, r, err)
}

func writeCalendarError(w http.ResponseWriter, r *http.Request, err error) {
	var field *calendar.FieldError
	var changed *calendar.ChangedError
	switch {
	case errors.As(err, &field):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": field.Field, "message": "invalid " + field.Field + ": " + field.Reason})
	case errors.As(err, &changed):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "event_changed", "message": "The event changed elsewhere", "event": changed.Current})
	case errors.Is(err, calendar.ErrNotFound):
		writeMailError(w, r, http.StatusNotFound, "not_found", msgNotFound, err)
	case errors.Is(err, calendar.ErrCalendarKept):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "calendar_kept", "message": "The mail server keeps this calendar"})
	case errors.Is(err, calendar.ErrLastCalendar):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_calendar", "message": "An account keeps at least one calendar"})
	case errors.Is(err, calendar.ErrReadOnly):
		writeMailError(w, r, http.StatusConflict, "calendar_read_only", "This calendar can't be changed", err)
	case errors.Is(err, calendar.ErrNotACalendar):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_a_calendar", "message": "Not a calendar"})
	case errors.Is(err, calendar.ErrTooManyEvents):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "too_many_events", "message": "The file has over 5,000 events"})
	case errors.Is(err, calendar.ErrManagedElsewhere):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "calendar_managed_elsewhere", "message": "Managed at Google"})
	case errors.Is(err, calendar.ErrNoServer), errors.Is(err, calendar.ErrAccessNeeded), errors.Is(err, calendar.ErrProviderUnsupported):
		// The calendars answer says which; any other route only that there's none to use.
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_calendar_server", "message": "No calendar server for this account"})
	case errors.Is(err, calendar.ErrOutdated):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "invitation_outdated", "message": "The calendar holds a newer version"})
	case errors.Is(err, calendar.ErrInvalidInvitation):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_invitation", "message": "This invitation can't be answered that way"})
	case errors.Is(err, calendar.ErrUnavailable):
		logMailError(r, "calendar_unavailable", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "calendar_unavailable", "message": mailServerUnavailableMessage})
	default:
		slog.Default().ErrorContext(r.Context(), "api: calendar", "accountID", r.PathValue("accountID"), "route", r.Pattern, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": internalErrorMessage})
	}
}

func calendarBadRequest(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": message})
}

func (h calendarHandlers) listCalendars(w http.ResponseWriter, r *http.Request) {
	c, err := h.open(r.Context(), r.PathValue(h.param))
	for _, reason := range []struct {
		err  error
		name string
	}{
		{calendar.ErrNoServer, "no_calendar_server"},
		{calendar.ErrAccessNeeded, "calendar_access_needed"},
		{calendar.ErrProviderUnsupported, "provider_unsupported"},
	} {
		if errors.Is(err, reason.err) {
			writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason.name})
			return
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := c.Calendars(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	body := map[string]any{"available": true, "sync": c.Sync(), "calendars": list,
		// A phone is set up only for a mail account's own server: a provider's phone app
		// reaches its calendars itself, and a linked account was set up elsewhere.
		"phoneSetup": h.param == "accountID" && c.Managed() == ""}
	if m := c.Managed(); m != "" {
		body["managed"] = m
	}
	writeJSON(w, http.StatusOK, body)
}

// calendarBody is a create or change body. Its fields are read raw so that a value of the
// wrong type is answered as that field's error, and a null colour told from a missing one.
type calendarBody struct {
	Name  json.RawMessage `json:"name"`
	Color json.RawMessage `json:"color"`
}

// name reads the body's name, nil when absent.
func (b calendarBody) name() (*string, error) {
	if b.Name == nil {
		return nil, nil
	}
	var name string
	if err := json.Unmarshal(b.Name, &name); err != nil || bytes.Equal(bytes.TrimSpace(b.Name), []byte("null")) {
		return nil, &calendar.FieldError{Field: "name", Reason: "must be a string"}
	}
	return &name, nil
}

// color reads the body's colour: set reports it is present, color nil for null.
func (b calendarBody) color() (color *string, set bool, err error) {
	if b.Color == nil {
		return nil, false, nil
	}
	if bytes.Equal(bytes.TrimSpace(b.Color), []byte("null")) {
		return nil, true, nil
	}
	var name string
	if err := json.Unmarshal(b.Color, &name); err != nil {
		return nil, true, &calendar.FieldError{Field: "color", Reason: "must be null or a colour name"}
	}
	return &name, true, nil
}

func (h calendarHandlers) createCalendar(w http.ResponseWriter, r *http.Request) {
	var body calendarBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	name, err := body.name()
	if err == nil && name == nil {
		err = &calendar.FieldError{Field: "name", Reason: "is required"}
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	color, _, err := body.color()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	cal, err := c.CreateCalendar(r.Context(), *name, color)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, cal)
}

func (h calendarHandlers) updateCalendar(w http.ResponseWriter, r *http.Request) {
	var body calendarBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	var change calendar.CalendarChange
	var err error
	if change.Name, err = body.name(); err != nil {
		h.fail(w, r, err)
		return
	}
	if change.Color, change.ColorSet, err = body.color(); err != nil {
		h.fail(w, r, err)
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	cal, err := c.UpdateCalendar(r.Context(), r.PathValue("calendarID"), change)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cal)
}

func (h calendarHandlers) deleteCalendar(w http.ResponseWriter, r *http.Request) {
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	if err := c.DeleteCalendar(r.Context(), r.PathValue("calendarID")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// eventRange reads from and to, answering the request itself when they are wrong.
func eventRange(w http.ResponseWriter, r *http.Request) (time.Time, time.Time, bool) {
	q := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, q.Get("from"))
	to, errTo := time.Parse(time.RFC3339, q.Get("to"))
	if errFrom != nil || errTo != nil {
		calendarBadRequest(w, "from and to must be RFC 3339 times")
		return time.Time{}, time.Time{}, false
	}
	if !from.Before(to) || to.Sub(from) > maxEventRange {
		calendarBadRequest(w, "from must be before to, at most 62 days apart")
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func (h calendarHandlers) listEvents(w http.ResponseWriter, r *http.Request) {
	from, to, ok := eventRange(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var ids []string
	for _, id := range strings.Split(q.Get("calendars"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	events, err := c.Events(r.Context(), ids, from, to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (h calendarHandlers) createEvent(w http.ResponseWriter, r *http.Request) {
	var d calendar.Draft
	if !decodeJSON(w, r, &d, invalidRequestBody) {
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	e, notices, err := c.CreateEvent(r.Context(), d)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.mailSaved(r, c, notices)
	writeJSON(w, http.StatusCreated, e)
}

// scopeParams reads occurrence and scope, answering the request itself when they are wrong.
func scopeParams(w http.ResponseWriter, r *http.Request) (*time.Time, string, bool) {
	q := r.URL.Query()
	scope := q.Get("scope")
	switch scope {
	case "":
		scope = calendar.ScopeAll
	case calendar.ScopeAll, calendar.ScopeThis:
	default:
		calendarBadRequest(w, "scope must be this or all")
		return nil, "", false
	}
	var occ *time.Time
	if v := q.Get("occurrence"); v != "" {
		t, err := calendar.ParseOccurrence(v)
		if err != nil {
			calendarBadRequest(w, "occurrence must be a date or an RFC 3339 time")
			return nil, "", false
		}
		occ = &t
	}
	if scope == calendar.ScopeThis && occ == nil {
		calendarBadRequest(w, "scope=this needs occurrence")
		return nil, "", false
	}
	return occ, scope, true
}

func (h calendarHandlers) changeEvent(w http.ResponseWriter, r *http.Request) {
	occ, scope, ok := scopeParams(w, r)
	if !ok {
		return
	}
	var d calendar.Draft
	if !decodeJSON(w, r, &d, invalidRequestBody) {
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	e, notices, err := c.ChangeEvent(r.Context(), r.PathValue("eventID"), occ, scope, d)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.mailSaved(r, c, notices)
	writeJSON(w, http.StatusOK, e)
}

func (h calendarHandlers) deleteEvent(w http.ResponseWriter, r *http.Request) {
	occ, scope, ok := scopeParams(w, r)
	if !ok {
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	notices, err := c.DeleteEvent(r.Context(), r.PathValue("eventID"), occ, scope, r.URL.Query().Get("etag"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.mailSaved(r, c, notices)
	w.WriteHeader(http.StatusNoContent)
}

// mailSaved mails the guests what a save owes them. The event is saved by then and the
// contract's answer is the event, so a mail that can't go is logged, not answered.
func (h calendarHandlers) mailSaved(r *http.Request, c *calendar.Client, notices []calendar.Notice) {
	if h.mail == nil {
		if len(notices) > 0 {
			slog.Default().InfoContext(r.Context(), "api: calendar: the event was saved; its source has no mail to tell the guests",
				"source", r.PathValue(h.param), "notices", len(notices))
		}
		return
	}
	for _, n := range notices {
		if err := h.mail.send(r.Context(), r.PathValue("accountID"), nil, c.Address(), n); err != nil {
			slog.Default().WarnContext(r.Context(), "api: calendar: the event was saved but its mail wasn't sent",
				"accountID", r.PathValue("accountID"), "method", n.Method, "recipients", len(n.To), "error", err)
		}
	}
}

// send mails n from the account through its normal send and keeps the copy in Sent. engine,
// when not nil, is an open session to store the copy with; otherwise one is opened.
func (m CalendarMail) send(ctx context.Context, accountID string, engine imap.Engine, from string, n calendar.Notice) error {
	if m.Sender == nil || m.SMTP == nil {
		return errors.New("api: calendar mail isn't wired")
	}
	if from == "" || len(n.To) == 0 {
		return errors.New("api: calendar mail without a sender or recipients")
	}
	cfg, err := m.SMTP(ctx, accountID)
	if err != nil {
		return err
	}
	msg := smtp.OutgoingMessage{
		From:     from,
		Subject:  n.Subject,
		TextBody: n.Text,
		Calendar: &smtp.CalendarPart{Method: n.Method, Body: n.Body},
		// Fixed up front, as compose's send does, so the Sent copy is the
		// delivered message.
		MessageID: smtp.GenerateMessageID(from),
		Date:      time.Now(),
	}
	for _, p := range n.To {
		msg.To = append(msg.To, (&mail.Address{Name: p.Name, Address: p.Address}).String())
	}
	result, err := m.Sender.Send(ctx, cfg, msg)
	if err != nil {
		return err
	}
	if len(result.Rejected) > 0 {
		slog.Default().WarnContext(ctx, "api: calendar: some recipients were refused", "accountID", accountID, "refused", len(result.Rejected))
	}
	if engine == nil {
		if m.IMAP == nil {
			return errors.New("api: calendar mail sent, but there is no IMAP for the Sent copy")
		}
		opened, err := m.IMAP(ctx, accountID)
		if err != nil {
			slog.Default().WarnContext(ctx, "api: calendar: mail sent but IMAP unavailable for the Sent copy", "accountID", accountID, "error", err)
			return nil
		}
		defer closeEngine(ctx, opened)
		engine = opened
	}
	// keepSentCopy logs a copy that can't be kept; the mail is sent either way.
	keepSentCopy(ctx, engine, func() ([]byte, error) {
		return smtp.ComposeStored(msg, msg.MessageID, msg.Date)
	})
	return nil
}

// writeCalendarSendError answers a REPLY that couldn't be sent, as the send route does.
func writeCalendarSendError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, config.ErrSMTPNotConfigured) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "smtp_not_configured", "message": "this account has no outgoing server"})
		return
	}
	writeSmtpError(w, r, err)
}

// invitationOf reads the invitation the message carries, nil for none, with the session
// that read it, which the caller closes.
func (h calendarHandlers) invitationOf(w http.ResponseWriter, r *http.Request) (*calendar.IMIP, imap.Engine, bool) {
	uid, ok := parseUID(w, r)
	if !ok {
		return nil, nil, false
	}
	engine, err := h.mail.IMAP(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeImapError(w, r, err)
		return nil, nil, false
	}
	folder := r.PathValue("folder")
	st, err := engine.FetchStructure(r.Context(), folder, uid, 0)
	if err != nil {
		closeEngine(r.Context(), engine)
		writeImapError(w, r, err)
		return nil, nil, false
	}
	m, err := readInvitation(r.Context(), engine, folder, uid, 0, st)
	if err != nil {
		closeEngine(r.Context(), engine)
		writeImapError(w, r, err)
		return nil, nil, false
	}
	if m == nil {
		closeEngine(r.Context(), engine)
		writeCalendarError(w, r, calendar.ErrInvalidInvitation)
		return nil, nil, false
	}
	return m, engine, true
}

// answerInvitation implements POST .../messages/{uid}/invitation.
func (h calendarHandlers) answerInvitation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Answer     string `json:"answer"`
		CalendarID string `json:"calendarId"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	m, engine, ok := h.invitationOf(w, r)
	if !ok {
		return
	}
	defer closeEngine(r.Context(), engine)
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	reply, err := c.Answer(r.Context(), m, body.Answer, body.CalendarID)
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
	if err := h.mail.send(r.Context(), r.PathValue("accountID"), engine, c.Address(), reply); err != nil {
		writeCalendarSendError(w, r, err)
		return
	}
	h.writeInvitation(w, r, m, c)
}

// applyInvitation implements POST .../messages/{uid}/invitation/apply.
func (h calendarHandlers) applyInvitation(w http.ResponseWriter, r *http.Request) {
	m, engine, ok := h.invitationOf(w, r)
	if !ok {
		return
	}
	defer closeEngine(r.Context(), engine)
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	if err := c.Apply(r.Context(), m); err != nil {
		writeCalendarError(w, r, err)
		return
	}
	h.writeInvitation(w, r, m, c)
}

func (h calendarHandlers) writeInvitation(w http.ResponseWriter, r *http.Request, m *calendar.IMIP, c *calendar.Client) {
	inv, err := m.Describe(r.Context(), c)
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitation": inv})
}
