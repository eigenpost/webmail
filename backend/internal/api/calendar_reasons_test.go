package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// Each kind of account without calendars here says why; a Google account's calendars are
// managed there, and a phone isn't set up for them.
func TestCalendarReasons(t *testing.T) {
	t.Parallel()
	for err, reason := range map[error]string{
		calendar.ErrNoServer:            "no_calendar_server",
		calendar.ErrAccessNeeded:        "calendar_access_needed",
		calendar.ErrProviderUnsupported: "provider_unsupported",
	} {
		h := NewCalendarHandlers(func(context.Context, string) (*calendar.Client, error) { return nil, err }, CalendarMail{})
		code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
		if code != http.StatusOK || body["available"] != false || body["reason"] != reason {
			t.Errorf("%v: %d %v", err, code, body)
		}
		if code, body := calendarCall(t, h, http.MethodGet, eventsURL+"?from=2026-12-01T00:00:00Z&to=2026-12-31T00:00:00Z", nil); code != http.StatusConflict || body["error"] != "no_calendar_server" {
			t.Errorf("%v events: %d %v", err, code, body)
		}
	}

	srv := caldavtest.New(t)
	srv.SetBearer("access-1")
	srv.AddCalendar("primary", "alice@example.com", "", false)
	svc := calendar.NewService(nil)
	h := NewCalendarHandlers(func(ctx context.Context, id string) (*calendar.Client, error) {
		return svc.Open(ctx, calendar.Account{ID: id, URL: srv.Endpoint(), Username: caldavtest.User, Address: caldavtest.User, Managed: "google",
			Bearer: func(context.Context) (string, error) { return "access-1", nil }})
	}, CalendarMail{})
	code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	if code != http.StatusOK || body["available"] != true || body["managed"] != "google" || body["phoneSetup"] != false {
		t.Fatalf("google: %d %v", code, body)
	}
	if code, body := calendarCall(t, h, http.MethodPost, calendarsURL, map[string]any{"name": "Work"}); code != http.StatusConflict || body["error"] != "calendar_managed_elsewhere" || body["message"] != "Managed at Google" {
		t.Errorf("create: %d %v", code, body)
	}
}
