package calendar_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// invite is a calendar message about the event "planning", organised by bob, with alice (the
// fake's user) invited.
func invite(method, sequence, extra string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\nMETHOD:" + method + "\r\n" +
		"BEGIN:VEVENT\r\nUID:planning@example.org\r\nDTSTAMP:20260501T000000Z\r\nSEQUENCE:" + sequence + "\r\n" +
		"DTSTART:20260512T130000Z\r\nDTEND:20260512T140000Z\r\nSUMMARY:Planning\r\n" +
		"ORGANIZER;CN=Bob:mailto:bob@example.org\r\n" +
		"ATTENDEE;CN=Alice;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:alice@example.com\r\n" + extra +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func parse(t *testing.T, text, from string) *calendar.IMIP {
	t.Helper()
	m, err := calendar.ParseIMIP(strings.NewReader(text), from)
	if err != nil {
		t.Fatalf("ParseIMIP: %v", err)
	}
	return m
}

func TestParseIMIP(t *testing.T) {
	for _, tc := range []struct{ method, want string }{
		{"REQUEST", calendar.MethodRequest},
		{"REPLY", calendar.MethodReply},
		{"CANCEL", calendar.MethodCancel},
		{"PUBLISH", ""},
		{"COUNTER", ""},
	} {
		m := parse(t, invite(tc.method, "0", ""), "bob@example.org")
		if (m == nil) != (tc.want == "") || (m != nil && m.Method != tc.want) {
			t.Errorf("%s: %+v", tc.method, m)
		}
	}
	noMethod := strings.Replace(invite("REQUEST", "0", ""), "METHOD:REQUEST\r\n", "", 1)
	if m := parse(t, noMethod, "bob@example.org"); m != nil {
		t.Errorf("without METHOD: %+v", m)
	}

	inv, err := parse(t, invite("REQUEST", "0", ""), "bob@example.org").Describe(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Method != "request" || inv.UID != "planning@example.org" || inv.Title != "Planning" || inv.Start != "2026-05-12T13:00:00Z" ||
		inv.End != "2026-05-12T14:00:00Z" || inv.Occurrence != nil || inv.Organizer == nil || inv.Organizer.Address != "bob@example.org" ||
		inv.From != "bob@example.org" || inv.Status == nil || *inv.Status != "needs_action" || inv.InCalendar || inv.CalendarID != nil || inv.Outdated {
		t.Errorf("request = %+v", inv)
	}

	reply := strings.Replace(invite("REPLY", "0", ""), "PARTSTAT=NEEDS-ACTION;RSVP=TRUE", "PARTSTAT=TENTATIVE", 1)
	if inv, _ := parse(t, reply, "alice@example.com").Describe(context.Background(), nil); inv.Status == nil || *inv.Status != "tentative" {
		t.Errorf("reply status = %v", inv.Status)
	}
	cancel := strings.Replace(invite("CANCEL", "1", ""), "DTSTART:20260512T130000Z", "RECURRENCE-ID:20260512T130000Z\r\nDTSTART:20260512T130000Z", 1)
	if inv, _ := parse(t, cancel, "bob@example.org").Describe(context.Background(), nil); inv.Status != nil || inv.Occurrence == nil || *inv.Occurrence != "2026-05-12T13:00:00Z" {
		t.Errorf("cancel = %+v", inv)
	}
}

// Answering writes the event with the answer into the account's own calendar and gives the
// organiser a REPLY; answering again changes the answer where the event is.
func TestAnswer(t *testing.T) {
	srv := caldavtest.New(t)
	_, c := open(t, srv)
	ctx := context.Background()
	m := parse(t, invite("REQUEST", "0", ""), "bob@example.org")

	reply, err := c.Answer(ctx, m, calendar.StatusAccepted, "")
	if err != nil {
		t.Fatal(err)
	}
	body := string(reply.Body)
	if reply.Method != "REPLY" || len(reply.To) != 1 || reply.To[0].Address != "bob@example.org" || reply.Subject != "Accepted: Planning" ||
		!strings.Contains(body, "METHOD:REPLY") || !strings.Contains(body, "PARTSTAT=ACCEPTED") || !strings.Contains(body, "mailto:alice@example.com") ||
		!strings.Contains(body, "UID:planning@example.org") || !strings.Contains(body, "SEQUENCE:0") || strings.Contains(body, "SCHEDULE-AGENT") {
		t.Errorf("reply = %+v\n%s", reply, body)
	}
	cal := srv.Calendars()[0].Path
	objects := srv.Objects(cal)
	if len(objects) != 1 {
		t.Fatalf("objects = %v", objects)
	}
	stored, _ := srv.Object(objects[0])
	// A server that schedules by itself (Stalwart) would mail the answer a second time.
	if strings.Contains(stored, "METHOD") || !strings.Contains(stored, "PARTSTAT=ACCEPTED") || strings.Contains(stored, "RSVP") ||
		strings.Count(stored, "SCHEDULE-AGENT=CLIENT") != 2 {
		t.Errorf("stored = %s", stored)
	}
	inv, err := m.Describe(ctx, c)
	if err != nil || !inv.InCalendar || inv.CalendarID == nil || inv.EventID == nil || *inv.Status != "accepted" || inv.Outdated {
		t.Errorf("after answering: %+v, %v", inv, err)
	}

	if _, err := c.Answer(ctx, m, calendar.StatusDeclined, ""); err != nil {
		t.Fatal(err)
	}
	if objects := srv.Objects(cal); len(objects) != 1 {
		t.Fatalf("answering again made another event: %v", objects)
	}
	if inv, _ := m.Describe(ctx, c); *inv.Status != "declined" || !inv.InCalendar {
		t.Errorf("declined = %+v", inv)
	}

	if _, err := c.Answer(ctx, m, "maybe", ""); !errors.Is(err, calendar.ErrInvalidInvitation) {
		t.Errorf("unknown answer: %v", err)
	}
	if _, err := c.Answer(ctx, parse(t, invite("CANCEL", "0", ""), "bob@example.org"), calendar.StatusAccepted, ""); !errors.Is(err, calendar.ErrInvalidInvitation) {
		t.Errorf("answering a cancel: %v", err)
	}
}

// The event is found by UID in any of the account's calendars, and a message older than the
// calendar's copy is outdated and can't be answered.
func TestOutdated(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("mine", "Mine", "", false)
	other := srv.AddCalendar("work", "Work", "", false)
	srv.Put(t, other, "x.ics", strings.Replace(invite("REQUEST", "2", ""), "METHOD:REQUEST\r\n", "", 1))
	_, c := open(t, srv)
	ctx := context.Background()
	m := parse(t, invite("REQUEST", "1", ""), "bob@example.org")
	inv, err := m.Describe(ctx, c)
	if err != nil || !inv.InCalendar || !inv.Outdated {
		t.Fatalf("describe = %+v, %v", inv, err)
	}
	if _, err := c.Answer(ctx, m, calendar.StatusAccepted, ""); !errors.Is(err, calendar.ErrOutdated) {
		t.Errorf("answer: %v", err)
	}
	if err := c.Apply(ctx, m); !errors.Is(err, calendar.ErrOutdated) {
		t.Errorf("apply: %v", err)
	}
}

// organised is the event alice organises with bob invited, as the server holds it.
const organised = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:planning@example.org\r\nDTSTAMP:20260501T000000Z\r\nSEQUENCE:0\r\n" +
	"DTSTART:20260512T130000Z\r\nDTEND:20260512T140000Z\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nSUMMARY:Planning\r\n" +
	"ORGANIZER:mailto:alice@example.com\r\n" +
	"ATTENDEE;CN=Bob;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:bob@example.org\r\n" +
	"END:VEVENT\r\nEND:VCALENDAR\r\n"

func TestApplyReply(t *testing.T) {
	srv := caldavtest.New(t)
	cal := srv.AddCalendar("mine", "Mine", "", false)
	p := srv.Put(t, cal, "planning.ics", organised)
	_, c := open(t, srv)
	ctx := context.Background()
	reply := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\nMETHOD:REPLY\r\n" +
		"BEGIN:VEVENT\r\nUID:planning@example.org\r\nDTSTAMP:20260502T000000Z\r\nSEQUENCE:0\r\n" +
		"ORGANIZER:mailto:alice@example.com\r\nATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.org\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
	m := parse(t, reply, "bob@example.org")
	if err := c.Apply(ctx, m); err != nil {
		t.Fatal(err)
	}
	stored, _ := srv.Object(p)
	if !strings.Contains(stored, "PARTSTAT=ACCEPTED") || strings.Contains(stored, "NEEDS-ACTION") {
		t.Errorf("stored = %s", stored)
	}
	// A reply carries no times; they come from the calendar.
	if inv, err := m.Describe(ctx, c); err != nil || inv.Start != "2026-05-12T13:00:00Z" || *inv.Status != "accepted" || !inv.InCalendar {
		t.Errorf("describe = %+v, %v", inv, err)
	}
}

func TestApplyCancel(t *testing.T) {
	srv := caldavtest.New(t)
	cal := srv.AddCalendar("mine", "Mine", "", false)
	p := srv.Put(t, cal, "planning.ics", strings.Replace(organised, "ORGANIZER:mailto:alice@example.com", "ORGANIZER:mailto:bob@example.org", 1))
	_, c := open(t, srv)
	ctx := context.Background()

	// One occurrence: an excluded date.
	one := strings.Replace(invite("CANCEL", "0", ""), "DTSTART:20260512T130000Z", "RECURRENCE-ID:20260519T130000Z\r\nDTSTART:20260519T130000Z", 1)
	if err := c.Apply(ctx, parse(t, one, "bob@example.org")); err != nil {
		t.Fatal(err)
	}
	if stored, _ := srv.Object(p); !strings.Contains(stored, "EXDATE:20260519T130000Z") {
		t.Errorf("stored = %s", stored)
	}
	// The whole event: gone.
	whole := parse(t, invite("CANCEL", "0", ""), "bob@example.org")
	if err := c.Apply(ctx, whole); err != nil {
		t.Fatal(err)
	}
	if objects := srv.Objects(cal); len(objects) != 0 {
		t.Errorf("objects = %v", objects)
	}
	if inv, _ := whole.Describe(ctx, c); inv.InCalendar {
		t.Errorf("still in the calendar: %+v", inv)
	}
	if err := c.Apply(ctx, whole); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("applying to an event in no calendar: %v", err)
	}
}

// An update from the organiser is written over the event, keeping the person's answer and
// reminder.
func TestApplyRequestUpdate(t *testing.T) {
	srv := caldavtest.New(t)
	cal := srv.AddCalendar("mine", "Mine", "", false)
	accepted := strings.Replace(invite("REQUEST", "0", "BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:Reminder\r\nTRIGGER:-PT10M\r\nEND:VALARM\r\n"),
		"PARTSTAT=NEEDS-ACTION;RSVP=TRUE", "PARTSTAT=ACCEPTED", 1)
	p := srv.Put(t, cal, "planning.ics", strings.Replace(accepted, "METHOD:REQUEST\r\n", "", 1))
	_, c := open(t, srv)
	moved := strings.Replace(strings.Replace(invite("REQUEST", "1", ""), "DTSTART:20260512T130000Z", "DTSTART:20260512T150000Z", 1), "DTEND:20260512T140000Z", "DTEND:20260512T160000Z", 1)
	if err := c.Apply(context.Background(), parse(t, moved, "bob@example.org")); err != nil {
		t.Fatal(err)
	}
	stored, _ := srv.Object(p)
	if !strings.Contains(stored, "DTSTART:20260512T150000Z") || !strings.Contains(stored, "PARTSTAT=ACCEPTED") || !strings.Contains(stored, "TRIGGER:-PT10M") || !strings.Contains(stored, "SEQUENCE:1") {
		t.Errorf("stored = %s", stored)
	}
}

// UIDs travel to every guest, so a message only changes an event when it comes from the
// person entitled to change it: updates and cancellations from the stored organiser, replies
// to the account's own event from a guest answering for themselves.
func TestApplyRefusesOthers(t *testing.T) {
	bobs := strings.Replace(organised, "ORGANIZER:mailto:alice@example.com", "ORGANIZER:mailto:bob@example.org", 1)
	reply := func(attendee string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\nMETHOD:REPLY\r\n" +
			"BEGIN:VEVENT\r\nUID:planning@example.org\r\nDTSTAMP:20260502T000000Z\r\nSEQUENCE:0\r\n" +
			"ORGANIZER:mailto:alice@example.com\r\nATTENDEE;PARTSTAT=DECLINED:mailto:" + attendee + "\r\n" +
			"END:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	cases := []struct {
		name, stored, message, from string
	}{
		{"cancel from someone else", bobs, invite("CANCEL", "0", ""), "carol@example.net"},
		{"cancel claiming another organiser", bobs, strings.Replace(invite("CANCEL", "0", ""), "bob@example.org", "carol@example.net", 1), "carol@example.net"},
		{"cancel of the account's own event", organised, strings.Replace(invite("CANCEL", "0", ""), "bob@example.org", "alice@example.com", 1), "alice@example.com"},
		{"update from someone else", bobs, invite("REQUEST", "1", ""), "carol@example.net"},
		{"reply for another guest", organised, reply("bob@example.org"), "carol@example.net"},
		{"reply from a stranger", organised, reply("carol@example.net"), "carol@example.net"},
		{"reply to an event the account doesn't organise", bobs, reply("bob@example.org"), "bob@example.org"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := caldavtest.New(t)
			cal := srv.AddCalendar("mine", "Mine", "", false)
			p := srv.Put(t, cal, "planning.ics", tc.stored)
			before, _ := srv.Object(p)
			_, c := open(t, srv)
			if err := c.Apply(context.Background(), parse(t, tc.message, tc.from)); !errors.Is(err, calendar.ErrInvalidInvitation) {
				t.Errorf("apply: %v", err)
			}
			if stored, ok := srv.Object(p); !ok || stored != before {
				t.Errorf("stored changed: %s", stored)
			}
		})
	}
}

// Answering an invitation to an event already in the calendar writes over it, so the message
// must come from that event's organiser.
func TestAnswerRefusesOthers(t *testing.T) {
	srv := caldavtest.New(t)
	cal := srv.AddCalendar("mine", "Mine", "", false)
	stored := strings.Replace(invite("REQUEST", "0", ""), "METHOD:REQUEST\r\n", "", 1)
	p := srv.Put(t, cal, "planning.ics", stored)
	before, _ := srv.Object(p)
	_, c := open(t, srv)
	forged := strings.Replace(invite("REQUEST", "1", ""), "bob@example.org", "carol@example.net", 1)
	if _, err := c.Answer(context.Background(), parse(t, forged, "carol@example.net"), calendar.StatusAccepted, ""); !errors.Is(err, calendar.ErrInvalidInvitation) {
		t.Errorf("answer: %v", err)
	}
	if now, _ := srv.Object(p); now != before {
		t.Errorf("stored changed: %s", now)
	}
}
