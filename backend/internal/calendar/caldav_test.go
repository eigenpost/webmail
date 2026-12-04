package calendar_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/imapio/webmail/backend/internal/calendar"
	"github.com/imapio/webmail/backend/internal/calendar/caldavtest"
)

func account(url string) calendar.Account {
	return calendar.Account{ID: "acc1", URL: url, Username: caldavtest.User, Password: caldavtest.Password, Address: caldavtest.User}
}

func open(t *testing.T, srv *caldavtest.Server) (*calendar.Service, *calendar.Client) {
	t.Helper()
	svc := calendar.NewService(nil)
	c, err := svc.Open(context.Background(), account(srv.Endpoint()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return svc, c
}

// A home without calendars gets one named Calendar, in the default colour.
func TestCalendarMadeOnFirstOpen(t *testing.T) {
	srv := caldavtest.New(t)
	_, c := open(t, srv)
	list, err := c.Calendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "Calendar" || list[0].Color != "#3b82f6" || list[0].ReadOnly || list[0].AccountID != "acc1" {
		t.Fatalf("calendars = %+v", list)
	}
	if strings.Contains(list[0].ID, "/") {
		t.Errorf("id %q isn't one path segment", list[0].ID)
	}
}

func TestCalendarLifecycle(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("shared", "Shared", "#FF0000FF", true)
	_, c := open(t, srv)
	ctx := context.Background()

	work, err := c.CreateCalendar(ctx, "Work", "#16A34A")
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.Calendars(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("calendars = %+v, %v", list, err)
	}
	if list[0].Name != "Shared" || list[0].Color != "#ff0000" || !list[0].ReadOnly || list[1].Color != "#16a34a" {
		t.Errorf("calendars = %+v", list)
	}
	if _, err := c.UpdateCalendar(ctx, list[0].ID, "Mine", "#000000"); !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("rename a read-only calendar: %v", err)
	}
	renamed, err := c.UpdateCalendar(ctx, work.ID, "Office", "#123abc")
	if err != nil || renamed.Name != "Office" {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	list, _ = c.Calendars(ctx)
	if list[0].Name != "Office" || list[0].Color != "#123abc" {
		t.Errorf("after rename: %+v", list)
	}
	if err := c.DeleteCalendar(ctx, work.ID); !errors.Is(err, calendar.ErrLastCalendar) {
		t.Errorf("delete the last writable calendar: %v", err)
	}
	if err := c.DeleteCalendar(ctx, "nope"); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("delete an unknown calendar: %v", err)
	}
	home, err := c.CreateCalendar(ctx, "Home", "#00ff00")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteCalendar(ctx, home.ID); err != nil {
		t.Errorf("delete: %v", err)
	}
	if got := len(srv.Calendars()); got != 2 {
		t.Errorf("%d calendars left, want 2", got)
	}
}

func TestEventsWriteAndConflict(t *testing.T) {
	srv := caldavtest.New(t)
	_, c := open(t, srv)
	ctx := context.Background()
	list, err := c.Calendars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cal := list[0]
	zone := "Europe/Paris"
	ten, count := 10, 3
	created, err := c.CreateEvent(ctx, calendar.Draft{
		CalendarID: cal.ID, Title: "Team sync", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z",
		TimeZone: &zone, ReminderMinutes: &ten, Repeat: &calendar.RepeatInput{Freq: "weekly", Count: &count},
		Attendees: []calendar.Attendee{{Address: "bob@example.org", Name: "Bob"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Occurrence == nil || *created.Occurrence != "2026-05-11T07:00:00Z" || created.ETag == "" || !strings.HasPrefix(created.ETag, `"`) {
		t.Errorf("created = %+v", created)
	}
	if created.Organizer == nil || created.Organizer.Address != caldavtest.User || len(created.Attendees) != 1 || created.Attendees[0].Status != calendar.StatusNeedsAction {
		t.Errorf("guests = %+v %+v", created.Organizer, created.Attendees)
	}
	if created.Repeat == nil || *created.Repeat != (calendar.Repeat{Freq: "weekly", Interval: 1, Count: 3}) {
		t.Errorf("repeat = %+v", created.Repeat)
	}

	from, to := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	events, err := c.Events(ctx, nil, from, to)
	if err != nil || len(events) != 3 {
		t.Fatalf("events = %d, %v", len(events), err)
	}

	// One occurrence moves; the others stay.
	occ := time.Date(2026, 5, 18, 7, 0, 0, 0, time.UTC)
	moved, err := c.ChangeEvent(ctx, created.EventID, &occ, calendar.ScopeThis, calendar.Draft{
		CalendarID: cal.ID, Title: "Moved", Start: "2026-05-18T12:00:00Z", End: "2026-05-18T12:30:00Z", TimeZone: &zone, ETag: created.ETag,
	})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Title != "Moved" || moved.Start != "2026-05-18T12:00:00Z" || moved.Occurrence == nil || *moved.Occurrence != "2026-05-18T07:00:00Z" {
		t.Errorf("moved = %+v", moved)
	}
	events, _ = c.Events(ctx, nil, from, to)
	if len(events) != 3 || events[1].Title != "Moved" || events[2].Title != "Team sync" {
		t.Errorf("after the move: %+v", events)
	}

	// A change from the old copy is refused with the server's.
	_, err = c.ChangeEvent(ctx, created.EventID, nil, calendar.ScopeAll, calendar.Draft{
		CalendarID: cal.ID, Title: "Stale", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z", ETag: created.ETag,
	})
	var changed *calendar.ChangedError
	if !errors.As(err, &changed) || changed.Current.ETag != moved.ETag {
		t.Fatalf("stale change: %v", err)
	}

	// Deleting one occurrence leaves an excluded date.
	if err := c.DeleteEvent(ctx, created.EventID, &occ, calendar.ScopeThis, moved.ETag); err != nil {
		t.Fatal(err)
	}
	events, _ = c.Events(ctx, nil, from, to)
	if len(events) != 2 {
		t.Errorf("after deleting one: %d events", len(events))
	}
	if err := c.DeleteEvent(ctx, created.EventID, nil, calendar.ScopeAll, ""); err != nil {
		t.Fatal(err)
	}
	if objects := srv.Objects(srv.Calendars()[0].Path); len(objects) != 0 {
		t.Errorf("objects left: %v", objects)
	}
}

// A change made elsewhere survives Imapio's edit: properties it doesn't show are kept.
func TestForeignPropertiesKept(t *testing.T) {
	srv := caldavtest.New(t)
	p := srv.AddCalendar("work", "Work", "", false)
	srv.Put(t, p, "x.ics", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\nBEGIN:VEVENT\r\nUID:x\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260511T090000Z\r\nDTEND:20260511T100000Z\r\nSUMMARY:Old\r\nX-EXAMPLE-COLOR:teal\r\nCATEGORIES:Work\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	_, c := open(t, srv)
	ctx := context.Background()
	events, err := c.Events(ctx, nil, time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 12, 0, 0, 0, 0, time.UTC))
	if err != nil || len(events) != 1 || events[0].Occurrence != nil {
		t.Fatalf("events = %+v, %v", events, err)
	}
	e := events[0]
	if _, err := c.ChangeEvent(ctx, e.EventID, nil, calendar.ScopeAll, calendar.Draft{CalendarID: e.CalendarID, Title: "New", Start: e.Start, End: e.End, ETag: e.ETag}); err != nil {
		t.Fatal(err)
	}
	text, _ := srv.Object(p + "x.ics")
	if !strings.Contains(text, "SUMMARY:New") || !strings.Contains(text, "X-EXAMPLE-COLOR:teal") || !strings.Contains(text, "CATEGORIES:Work") {
		t.Errorf("object = %s", text)
	}
}

func TestReadOnlyEvents(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("mine", "Mine", "", false)
	srv.AddCalendar("sub", "Holidays", "", true)
	_, c := open(t, srv)
	ctx := context.Background()
	list, _ := c.Calendars(ctx)
	var roID string
	for _, cal := range list {
		if cal.ReadOnly {
			roID = cal.ID
		}
	}
	_, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: roID, Title: "x", Start: "2026-05-11T09:00:00Z", End: "2026-05-11T10:00:00Z"})
	if !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("create in a read-only calendar: %v", err)
	}
}

func TestUnavailableDropsDiscovery(t *testing.T) {
	srv := caldavtest.New(t)
	svc, c := open(t, srv)
	ctx := context.Background()
	srv.SetDown(true)
	if _, err := c.Calendars(ctx); !errors.Is(err, calendar.ErrUnavailable) {
		t.Fatalf("down: %v", err)
	}
	if _, err := svc.Open(ctx, account(srv.Endpoint())); !errors.Is(err, calendar.ErrUnavailable) {
		t.Errorf("open while down: %v", err)
	}
	srv.SetDown(false)
	if _, err := svc.Open(ctx, account(srv.Endpoint())); err != nil {
		t.Errorf("open again: %v", err)
	}
}

// The contract's discovery vectors that reach the network: a well-known address that
// redirects on the same host, and one that answers 404. Results are kept for an hour.
func TestWellKnownDiscovery(t *testing.T) {
	srv := caldavtest.New(t)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/caldav" {
			http.Redirect(w, r, "/dav/", http.StatusPermanentRedirect)
			return
		}
		srv.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(redirecting.Close)
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.Endpoint(), http.StatusPermanentRedirect)
	}))
	t.Cleanup(elsewhere.Close)

	hosts := map[string]string{"imap.example.net": redirecting.URL, "missing.example.net": missing.URL, "elsewhere.example.net": elsewhere.URL}
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	svc := calendar.NewService(nil, calendar.WithClock(func() time.Time { return now }), calendar.WithWellKnown(func(host string) string {
		return hosts[host] + "/.well-known/caldav"
	}))
	ctx := context.Background()
	carol := calendar.Account{ID: "carol", IMAPHost: "imap.example.net", Username: caldavtest.User, Password: caldavtest.Password}
	c, err := svc.Open(ctx, carol)
	if err != nil {
		t.Fatalf("redirect on the same host: %v", err)
	}
	if _, err := c.Calendars(ctx); err != nil {
		t.Errorf("calendars: %v", err)
	}
	for _, host := range []string{"missing.example.net", "elsewhere.example.net"} {
		dave := calendar.Account{ID: host, IMAPHost: host, Username: caldavtest.User, Password: caldavtest.Password}
		if _, err := svc.Open(ctx, dave); !errors.Is(err, calendar.ErrNoServer) {
			t.Errorf("%s: %v, want ErrNoServer", host, err)
		}
	}
	// Finding none is remembered: the 404 server isn't asked again within the hour.
	hosts["missing.example.net"] = redirecting.URL
	dave := calendar.Account{ID: "missing.example.net", IMAPHost: "missing.example.net", Username: caldavtest.User, Password: caldavtest.Password}
	if _, err := svc.Open(ctx, dave); !errors.Is(err, calendar.ErrNoServer) {
		t.Errorf("within the hour: %v", err)
	}
	now = now.Add(time.Hour)
	if _, err := svc.Open(ctx, dave); err != nil {
		t.Errorf("after the hour: %v", err)
	}
}
