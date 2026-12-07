package calendar_test

import (
	"context"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// A source without mail (a linked account) keeps its events' guests as the server holds
// them and owes no one mail, whatever the draft says.
func TestNoMailKeepsGuests(t *testing.T) {
	srv := caldavtest.New(t)
	a := account(srv.Endpoint())
	a.NoMail = true
	c, err := calendar.NewService(nil).Open(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	list, err := c.Calendars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cal := list[0]
	guests := []calendar.Attendee{{Address: "bob@example.org", Name: "Bob"}}

	e, notices, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: cal.ID, Title: "Lunch", Start: "2026-12-07T12:00:00Z", End: "2026-12-07T13:00:00Z", Attendees: guests})
	if err != nil || len(notices) != 0 || len(e.Attendees) != 0 {
		t.Fatalf("create: %+v, %d notices, %v", e, len(notices), err)
	}

	srv.Put(t, calPath(t, srv), "meet.ics", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//EN\r\n"+
		"BEGIN:VEVENT\r\nUID:meet@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20261208T090000Z\r\nDTEND:20261208T100000Z\r\nSUMMARY:Meeting\r\n"+
		"ORGANIZER:mailto:carol@example.net\r\nATTENDEE;PARTSTAT=ACCEPTED:mailto:alice@example.com\r\nATTENDEE;PARTSTAT=TENTATIVE:mailto:dave@example.net\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	events, err := c.Events(ctx, nil, feedTime("2026-12-08T00:00:00Z"), feedTime("2026-12-09T00:00:00Z"))
	if err != nil || len(events) != 1 {
		t.Fatalf("events: %+v, %v", events, err)
	}
	m := events[0]
	changed, notices, err := c.ChangeEvent(ctx, m.EventID, nil, calendar.ScopeAll, calendar.Draft{CalendarID: cal.ID, Title: "Meeting, moved", Start: "2026-12-08T10:00:00Z", End: "2026-12-08T11:00:00Z", Attendees: guests, ETag: m.ETag})
	if err != nil || len(notices) != 0 {
		t.Fatalf("change: %d notices, %v", len(notices), err)
	}
	if changed.Title != "Meeting, moved" || len(changed.Attendees) != 2 || changed.Organizer == nil || changed.Organizer.Address != "carol@example.net" {
		t.Errorf("changed = %+v", changed)
	}
	for _, g := range changed.Attendees {
		if g.Address == "bob@example.org" {
			t.Error("the draft's guest was added")
		}
	}
}

// calPath is the fake's one calendar's path.
func calPath(t *testing.T, srv *caldavtest.Server) string {
	t.Helper()
	cals := srv.Calendars()
	if len(cals) != 1 {
		t.Fatalf("%d calendars", len(cals))
	}
	return cals[0].Path
}
