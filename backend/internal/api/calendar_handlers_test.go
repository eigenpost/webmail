package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// calendarServer serves the calendar routes over a fake CalDAV server.
func calendarServer(t *testing.T) (*caldavtest.Server, http.Handler) {
	t.Helper()
	srv := caldavtest.New(t)
	svc := calendar.NewService(nil)
	h := NewCalendarHandlers(func(ctx context.Context, accountID string) (*calendar.Client, error) {
		return svc.Open(ctx, calendar.Account{ID: accountID, URL: srv.Endpoint(), Username: caldavtest.User, Password: caldavtest.Password, Address: caldavtest.User})
	}, CalendarMail{})
	return srv, h
}

func calendarCall(t *testing.T, h http.Handler, method, target string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, reader))
	out := map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: body %q: %v", method, target, rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

const calendarsURL = "/api/v1/accounts/acc1/calendars"
const eventsURL = "/api/v1/accounts/acc1/calendar/events"

func TestCalendarNoServer(t *testing.T) {
	t.Parallel()
	h := NewCalendarHandlers(func(context.Context, string) (*calendar.Client, error) { return nil, calendar.ErrNoServer }, CalendarMail{})
	code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	if code != http.StatusOK || body["available"] != false || body["reason"] != "no_calendar_server" {
		t.Errorf("%d %v", code, body)
	}
}

func TestCalendarUnavailable(t *testing.T) {
	t.Parallel()
	srv, h := calendarServer(t)
	srv.SetDown(true)
	code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	if code != http.StatusBadGateway || body["error"] != "calendar_unavailable" || body["message"] != "Mail server not responding." {
		t.Errorf("%d %v", code, body)
	}
	if strings.Contains(body["message"].(string), "127.0.0.1") {
		t.Error("the message names the server")
	}
}

func TestCalendarRoutes(t *testing.T) {
	t.Parallel()
	_, h := calendarServer(t)
	code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	if code != http.StatusOK || body["available"] != true {
		t.Fatalf("%d %v", code, body)
	}
	first := body["calendars"].([]any)[0].(map[string]any)
	if first["name"] != "Calendar" || first["accountId"] != "acc1" || first["color"] != nil {
		t.Errorf("made calendar = %v", first)
	}
	if v, present := first["color"]; !present || v != nil {
		t.Errorf("color = %v (present %v)", v, present)
	}
	sync, _ := body["sync"].(map[string]any)
	if sync["username"] != caldavtest.User || !strings.HasSuffix(sync["url"].(string), "/dav/") {
		t.Errorf("sync = %v", body["sync"])
	}
}

func TestCalendarCreateChangeDelete(t *testing.T) {
	t.Parallel()
	srv, h := calendarServer(t)
	srv.AddCalendar("home", "Home", "#5AC8FAFF", false)
	srv.AddCalendar("shared", "Shared", "", true)
	_, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	home := body["calendars"].([]any)[0].(map[string]any)
	shared := body["calendars"].([]any)[1].(map[string]any)
	if home["name"] != "Home" || home["color"] != "blue" || shared["readOnly"] != true {
		t.Fatalf("calendars = %v", body["calendars"])
	}

	for _, tc := range []struct {
		body  any
		field string
	}{
		{map[string]any{"name": " "}, "name"},
		{map[string]any{"name": strings.Repeat("x", 101)}, "name"},
		{map[string]any{"color": "green"}, "name"},
		{map[string]any{"name": 1}, "name"},
		{map[string]any{"name": "Work", "color": "mauve"}, "color"},
		{map[string]any{"name": "Work", "color": 3}, "color"},
	} {
		if code, body := calendarCall(t, h, http.MethodPost, calendarsURL, tc.body); code != http.StatusBadRequest || body["error"] != "invalid_request" || body["field"] != tc.field {
			t.Errorf("create %v: %d %v", tc.body, code, body)
		}
	}
	code, work := calendarCall(t, h, http.MethodPost, calendarsURL, map[string]any{"name": "Work", "color": "GREEN"})
	if code != http.StatusCreated || work["name"] != "Work" || work["color"] != "green" || work["readOnly"] != false {
		t.Fatalf("create: %d %v", code, work)
	}
	workURL := calendarsURL + "/" + work["id"].(string)

	if code, body := calendarCall(t, h, http.MethodPatch, workURL, map[string]any{"name": "Office", "color": "teal"}); code != http.StatusOK || body["name"] != "Office" || body["color"] != "teal" {
		t.Errorf("change: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodPatch, workURL, map[string]any{"color": nil}); code != http.StatusOK || body["name"] != "Office" || body["color"] != nil {
		t.Errorf("colour removed: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodPatch, calendarsURL+"/"+shared["id"].(string), map[string]any{"name": "Mine"}); code != http.StatusConflict || body["error"] != "calendar_read_only" {
		t.Errorf("rename read-only: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodPatch, calendarsURL+"/nope", map[string]any{"name": "X"}); code != http.StatusNotFound || body["error"] != "not_found" {
		t.Errorf("rename unknown: %d %v", code, body)
	}

	if code, _ := calendarCall(t, h, http.MethodDelete, workURL, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code, body := calendarCall(t, h, http.MethodDelete, calendarsURL+"/"+home["id"].(string), nil); code != http.StatusConflict || body["error"] != "last_calendar" {
		t.Errorf("delete the last: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodDelete, calendarsURL+"/"+shared["id"].(string), nil); code != http.StatusConflict || body["error"] != "calendar_read_only" {
		t.Errorf("delete read-only: %d %v", code, body)
	}
	srv.SetDown(true)
	if code, body := calendarCall(t, h, http.MethodPost, calendarsURL, map[string]any{"name": "Work"}); code != http.StatusBadGateway || body["error"] != "calendar_unavailable" {
		t.Errorf("server down: %d %v", code, body)
	}
}

func TestEventRoutes(t *testing.T) {
	t.Parallel()
	_, h := calendarServer(t)
	_, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	calID := body["calendars"].([]any)[0].(map[string]any)["id"].(string)

	for _, q := range []string{"", "?from=2026-05-01T00:00:00Z", "?from=2026-05-02T00:00:00Z&to=2026-05-01T00:00:00Z", "?from=2026-05-01T00:00:00Z&to=2026-07-03T00:00:00Z"} {
		if code, body := calendarCall(t, h, http.MethodGet, eventsURL+q, nil); code != http.StatusBadRequest || body["error"] != "bad_request" {
			t.Errorf("range %q: %d %v", q, code, body)
		}
	}
	if code, _ := calendarCall(t, h, http.MethodGet, eventsURL+"?from=2026-05-01T00:00:00Z&to=2026-05-02T00:00:00Z&calendars=nope", nil); code != http.StatusNotFound {
		t.Errorf("unknown calendar: %d", code)
	}

	draft := map[string]any{"calendarId": calID, "title": "Team sync", "start": "2026-05-11T07:00:00Z", "end": "2026-05-11T07:30:00Z",
		"allDay": false, "timeZone": "Europe/Paris", "location": "", "notes": "", "reminderMinutes": 10,
		"repeat": map[string]any{"freq": "weekly", "interval": 1, "count": 10}, "attendees": []any{}}
	bad := map[string]any{}
	for k, v := range draft {
		bad[k] = v
	}
	bad["timeZone"] = "Mars/Olympus"
	if code, body := calendarCall(t, h, http.MethodPost, eventsURL, bad); code != http.StatusBadRequest || body["field"] != "timeZone" {
		t.Errorf("bad zone: %d %v", code, body)
	}
	bad["timeZone"], bad["color"] = "Europe/Paris", "#16a34a"
	if code, body := calendarCall(t, h, http.MethodPost, eventsURL, bad); code != http.StatusBadRequest || body["field"] != "color" {
		t.Errorf("bad colour: %d %v", code, body)
	}
	code, created := calendarCall(t, h, http.MethodPost, eventsURL, draft)
	if code != http.StatusCreated || created["occurrence"] != "2026-05-11T07:00:00Z" || created["timeZone"] != "Europe/Paris" {
		t.Fatalf("create: %d %v", code, created)
	}
	eventURL := eventsURL + "/" + created["eventId"].(string)

	code, body = calendarCall(t, h, http.MethodGet, eventsURL+"?from=2026-05-01T00:00:00Z&to=2026-06-01T00:00:00Z", nil)
	if code != http.StatusOK || len(body["events"].([]any)) != 3 {
		t.Fatalf("list: %d %v", code, body)
	}

	if code, _ := calendarCall(t, h, http.MethodPut, eventURL+"?scope=this", draft); code != http.StatusBadRequest {
		t.Errorf("scope=this without occurrence: %d", code)
	}
	if code, _ := calendarCall(t, h, http.MethodPut, eventURL+"?scope=some", draft); code != http.StatusBadRequest {
		t.Errorf("unknown scope: %d", code)
	}

	change := map[string]any{}
	for k, v := range draft {
		change[k] = v
	}
	change["title"], change["etag"] = "Renamed", created["etag"]
	code, changed := calendarCall(t, h, http.MethodPut, eventURL+"?scope=all", change)
	if code != http.StatusOK || changed["title"] != "Renamed" {
		t.Fatalf("change: %d %v", code, changed)
	}
	// The old etag again: the server's copy comes back.
	code, body = calendarCall(t, h, http.MethodPut, eventURL, change)
	if code != http.StatusConflict || body["error"] != "event_changed" || body["event"].(map[string]any)["title"] != "Renamed" {
		t.Errorf("stale change: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodDelete, eventURL+"?etag="+created["etag"].(string), nil); code != http.StatusConflict || body["error"] != "event_changed" {
		t.Errorf("stale delete: %d %v", code, body)
	}
	if code, _ := calendarCall(t, h, http.MethodDelete, eventURL+"?scope=this&occurrence=2026-05-18T07:00:00Z", nil); code != http.StatusNoContent {
		t.Errorf("delete one: %d", code)
	}
	if code, _ := calendarCall(t, h, http.MethodDelete, eventURL, nil); code != http.StatusNoContent {
		t.Errorf("delete all: %d", code)
	}
	if code, _ := calendarCall(t, h, http.MethodDelete, eventURL, nil); code != http.StatusNotFound {
		t.Errorf("delete again: %d", code)
	}
}
