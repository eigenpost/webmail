package calendar_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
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
	if len(list) != 1 || list[0].Name != "Calendar" || list[0].ReadOnly || list[0].AccountID != "acc1" {
		t.Fatalf("calendars = %+v", list)
	}
	if strings.Contains(list[0].ID, "/") {
		t.Errorf("id %q isn't one path segment", list[0].ID)
	}
}

// Calendars the server already has are listed as they are, read-only ones marked.
func TestCalendarsListed(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("shared", "Shared", "#FF0000FF", true)
	srv.AddCalendar("work", "Work", "#16A34A", false)
	_, c := open(t, srv)
	list, err := c.Calendars(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("calendars = %+v, %v", list, err)
	}
	if list[0].Name != "Shared" || !list[0].ReadOnly || list[1].Name != "Work" || list[1].ReadOnly {
		t.Errorf("calendars = %+v", list)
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
	zone, green := "Europe/Paris", "Green"
	ten, count := 10, 3
	created, invited, err := c.CreateEvent(ctx, calendar.Draft{
		CalendarID: cal.ID, Title: "Team sync", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z",
		TimeZone: &zone, ReminderMinutes: &ten, Color: &green, Repeat: &calendar.RepeatInput{Freq: "weekly", Count: &count},
		Attendees: []calendar.Attendee{{Address: "bob@example.org", Name: "Bob"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The guest is invited, without the organiser's reminder and colour.
	if len(invited) != 1 || invited[0].Method != "REQUEST" || len(invited[0].To) != 1 || invited[0].To[0].Address != "bob@example.org" ||
		!strings.Contains(string(invited[0].Body), "METHOD:REQUEST") || strings.Contains(string(invited[0].Body), "VALARM") || strings.Contains(string(invited[0].Body), "COLOR") {
		t.Errorf("invitations = %+v", invited)
	}
	if created.Occurrence == nil || *created.Occurrence != "2026-05-11T07:00:00Z" || created.ETag == "" || !strings.HasPrefix(created.ETag, `"`) {
		t.Errorf("created = %+v", created)
	}
	if created.Organizer == nil || created.Organizer.Address != caldavtest.User || len(created.Attendees) != 1 || created.Attendees[0].Status != calendar.StatusNeedsAction {
		t.Errorf("guests = %+v %+v", created.Organizer, created.Attendees)
	}
	if created.Color == nil || *created.Color != "green" {
		t.Errorf("color = %v", created.Color)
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
	moved, updated, err := c.ChangeEvent(ctx, created.EventID, &occ, calendar.ScopeThis, calendar.Draft{
		CalendarID: cal.ID, Title: "Moved", Start: "2026-05-18T12:00:00Z", End: "2026-05-18T12:30:00Z", TimeZone: &zone, ETag: created.ETag,
		Attendees: []calendar.Attendee{{Address: "bob@example.org", Name: "Bob"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 1 || updated[0].Method != "REQUEST" || updated[0].Subject != "Updated invitation: Team sync" || !strings.Contains(string(updated[0].Body), "SUMMARY:Moved") {
		t.Errorf("after the move: %+v", updated)
	}
	if moved.Title != "Moved" || moved.Start != "2026-05-18T12:00:00Z" || moved.Occurrence == nil || *moved.Occurrence != "2026-05-18T07:00:00Z" {
		t.Errorf("moved = %+v", moved)
	}
	events, _ = c.Events(ctx, nil, from, to)
	if len(events) != 3 || events[1].Title != "Moved" || events[2].Title != "Team sync" {
		t.Errorf("after the move: %+v", events)
	}

	// A change from the old copy is refused with the server's.
	_, _, err = c.ChangeEvent(ctx, created.EventID, nil, calendar.ScopeAll, calendar.Draft{
		CalendarID: cal.ID, Title: "Stale", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z", ETag: created.ETag,
	})
	var changed *calendar.ChangedError
	if !errors.As(err, &changed) || changed.Current.ETag != moved.ETag {
		t.Fatalf("stale change: %v", err)
	}

	// Deleting one occurrence leaves an excluded date.
	cancelled, err := c.DeleteEvent(ctx, created.EventID, &occ, calendar.ScopeThis, moved.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 1 || cancelled[0].Method != "CANCEL" || !strings.Contains(string(cancelled[0].Body), "RECURRENCE-ID;TZID=Europe/Paris:20260518T090000") {
		t.Errorf("cancel one: %+v", cancelled)
	}
	events, _ = c.Events(ctx, nil, from, to)
	if len(events) != 2 {
		t.Errorf("after deleting one: %d events", len(events))
	}
	cancelled, err = c.DeleteEvent(ctx, created.EventID, nil, calendar.ScopeAll, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 1 || cancelled[0].To[0].Address != "bob@example.org" || !strings.Contains(string(cancelled[0].Body), "STATUS:CANCELLED") || strings.Contains(string(cancelled[0].Body), "RECURRENCE-ID") {
		t.Errorf("cancel all: %+v", cancelled)
	}
	if objects := srv.Objects(srv.Calendars()[0].Path); len(objects) != 0 {
		t.Errorf("objects left: %v", objects)
	}
}

// A change made elsewhere survives Eigenpost's edit: properties it doesn't show are kept.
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
	if _, _, err := c.ChangeEvent(ctx, e.EventID, nil, calendar.ScopeAll, calendar.Draft{CalendarID: e.CalendarID, Title: "New", Start: e.Start, End: e.End, ETag: e.ETag}); err != nil {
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
	_, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: roID, Title: "x", Start: "2026-05-11T09:00:00Z", End: "2026-05-11T10:00:00Z"})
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
