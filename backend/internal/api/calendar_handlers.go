package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imapio/webmail/backend/internal/calendar"
)

// maxEventRange is the longest range of events one request may ask for.
const maxEventRange = 62 * 24 * time.Hour

const maxCalendarName = 100

// CalendarOpener opens an account's calendars. ctx carries the account the ownership
// middleware resolved. calendar.ErrNoServer means the account has no calendar server.
type CalendarOpener func(ctx context.Context, accountID string) (*calendar.Client, error)

// NewCalendarHandlers serves an account's calendars and events. Mount it behind
// RequireAccessToken and RequireAccountOwnership.
func NewCalendarHandlers(open CalendarOpener) http.Handler {
	h := calendarHandlers{open: open}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/calendars", h.listCalendars)
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/calendars", h.createCalendar)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/calendars/{calendarID}", h.updateCalendar)
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/calendars/{calendarID}", h.deleteCalendar)
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/calendar/events", h.listEvents)
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/calendar/events", h.createEvent)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/calendar/events/{eventID}", h.changeEvent)
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/calendar/events/{eventID}", h.deleteEvent)
	return mux
}

type calendarHandlers struct {
	open CalendarOpener
}

// client opens the account's calendars, having answered the request itself when it can't.
func (h calendarHandlers) client(w http.ResponseWriter, r *http.Request) (*calendar.Client, bool) {
	c, err := h.open(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeCalendarError(w, r, err)
		return nil, false
	}
	return c, true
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
	case errors.Is(err, calendar.ErrReadOnly):
		writeMailError(w, r, http.StatusConflict, "calendar_read_only", "This calendar can't be changed", err)
	case errors.Is(err, calendar.ErrLastCalendar):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_calendar", "message": "An account keeps at least one calendar"})
	case errors.Is(err, calendar.ErrNoServer):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_calendar_server", "message": "No calendar server for this account"})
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
	c, err := h.open(r.Context(), r.PathValue("accountID"))
	if errors.Is(err, calendar.ErrNoServer) {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": "no_calendar_server"})
		return
	}
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
	list, err := c.Calendars(r.Context())
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "calendars": list})
}

type calendarBody struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// check validates a calendar body, answering the request itself when it fails.
func (b *calendarBody) check(w http.ResponseWriter) bool {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || utf8.RuneCountInString(b.Name) > maxCalendarName {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "name", "message": "name must be 1 to 100 characters"})
		return false
	}
	if !calendar.ValidColor(b.Color) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "color", "message": "color must be #rrggbb"})
		return false
	}
	b.Color = strings.ToLower(b.Color)
	return true
}

func (h calendarHandlers) createCalendar(w http.ResponseWriter, r *http.Request) {
	var body calendarBody
	if !decodeJSON(w, r, &body, invalidRequestBody) || !body.check(w) {
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	cal, err := c.CreateCalendar(r.Context(), body.Name, body.Color)
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, cal)
}

func (h calendarHandlers) updateCalendar(w http.ResponseWriter, r *http.Request) {
	var body calendarBody
	if !decodeJSON(w, r, &body, invalidRequestBody) || !body.check(w) {
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	cal, err := c.UpdateCalendar(r.Context(), r.PathValue("calendarID"), body.Name, body.Color)
	if err != nil {
		writeCalendarError(w, r, err)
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
		writeCalendarError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h calendarHandlers) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, q.Get("from"))
	to, errTo := time.Parse(time.RFC3339, q.Get("to"))
	if errFrom != nil || errTo != nil {
		calendarBadRequest(w, "from and to must be RFC 3339 times")
		return
	}
	if !from.Before(to) || to.Sub(from) > maxEventRange {
		calendarBadRequest(w, "from must be before to, at most 62 days apart")
		return
	}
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
		writeCalendarError(w, r, err)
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
	e, err := c.CreateEvent(r.Context(), d)
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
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
	e, err := c.ChangeEvent(r.Context(), r.PathValue("eventID"), occ, scope, d)
	if err != nil {
		writeCalendarError(w, r, err)
		return
	}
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
	if err := c.DeleteEvent(r.Context(), r.PathValue("eventID"), occ, scope, r.URL.Query().Get("etag")); err != nil {
		writeCalendarError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
