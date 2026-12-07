package calendar

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// vcal wraps VEVENT lines in a calendar object.
func vcal(t *testing.T, events ...string) *ical.Calendar {
	t.Helper()
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\n")
	for _, e := range events {
		b.WriteString("BEGIN:VEVENT\r\nUID:u1\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:Test\r\n")
		for _, line := range strings.Split(strings.TrimSpace(e), "\n") {
			b.WriteString(strings.TrimSpace(line) + "\r\n")
		}
		b.WriteString("END:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	cal, err := ical.NewDecoder(strings.NewReader(b.String())).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return cal
}

func day(s string) time.Time {
	t, err := time.Parse(apiDateLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

// The contract's "repeats expanded" vectors. A range's end date counts as a whole day.
func TestExpandVectors(t *testing.T) {
	tests := []struct {
		name     string
		events   []string
		from, to string
		want     []string
	}{
		{
			name:   "weekly on Monday 09:00 Europe/Paris from 2026-03-23, COUNT=3",
			events: []string{"DTSTART;TZID=Europe/Paris:20260323T090000\nDTEND;TZID=Europe/Paris:20260323T100000\nRRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=3"},
			from:   "2026-03-01", to: "2026-04-30",
			want: []string{"2026-03-23T08:00:00Z", "2026-03-30T07:00:00Z", "2026-04-06T07:00:00Z"},
		},
		{
			name:   "daily 10:00 UTC from 2026-01-01, EXDATE 2026-01-02",
			events: []string{"DTSTART:20260101T100000Z\nDTEND:20260101T110000Z\nRRULE:FREQ=DAILY\nEXDATE:20260102T100000Z"},
			from:   "2026-01-01", to: "2026-01-03",
			want: []string{"2026-01-01T10:00:00Z", "2026-01-03T10:00:00Z"},
		},
		{
			name:   "monthly on the 31st, from 2026-01-31",
			events: []string{"DTSTART;VALUE=DATE:20260131\nDTEND;VALUE=DATE:20260201\nRRULE:FREQ=MONTHLY"},
			from:   "2026-01-01", to: "2026-04-30",
			want: []string{"2026-01-31", "2026-03-31"},
		},
		{
			name:   "yearly all-day 2024-02-29",
			events: []string{"DTSTART;VALUE=DATE:20240229\nRRULE:FREQ=YEARLY"},
			from:   "2025-01-01", to: "2028-12-31",
			want: []string{"2028-02-29"},
		},
		{
			name: "weekly 09:00 UTC from 2026-05-04 with an exception on 2026-05-11 moved to 14:00",
			events: []string{
				"DTSTART:20260504T090000Z\nDTEND:20260504T093000Z\nRRULE:FREQ=WEEKLY",
				"RECURRENCE-ID:20260511T090000Z\nDTSTART:20260511T140000Z\nDTEND:20260511T143000Z",
			},
			from: "2026-05-04", to: "2026-05-17",
			want: []string{"2026-05-04T09:00:00Z", "2026-05-11T14:00:00Z"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := expand(vcal(t, tt.events...), day(tt.from), day(tt.to).AddDate(0, 0, 1))
			if err != nil {
				t.Fatal(err)
			}
			var starts []string
			for _, o := range got {
				starts = append(starts, o.start.apiString())
			}
			if !reflect.DeepEqual(starts, tt.want) {
				t.Errorf("starts = %v, want %v", starts, tt.want)
			}
		})
	}
}

// The contract's "repeat rules" vectors, on an event starting Monday 2026-05-04.
func TestRepeatRuleVectors(t *testing.T) {
	start := eventTime{t: time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)}
	tests := []struct {
		rule string
		want Repeat
	}{
		{"FREQ=DAILY", Repeat{Freq: "daily", Interval: 1}},
		{"FREQ=WEEKLY;INTERVAL=2;COUNT=5", Repeat{Freq: "weekly", Interval: 2, Count: 5}},
		{"FREQ=MONTHLY;UNTIL=20261231T235959Z", Repeat{Freq: "monthly", Interval: 1, Until: "2026-12-31"}},
		{"FREQ=WEEKLY;BYDAY=MO", Repeat{Freq: "weekly", Interval: 1}},
		{"FREQ=WEEKLY;BYDAY=MO,WE", Repeat{Custom: true}},
		{"FREQ=MONTHLY;BYDAY=-1FR", Repeat{Custom: true}},
		{"FREQ=HOURLY", Repeat{Custom: true}},
	}
	for _, tt := range tests {
		t.Run(tt.rule, func(t *testing.T) {
			if got := parseRule(tt.rule, start, nil); *got != tt.want {
				t.Errorf("parseRule = %+v, want %+v", *got, tt.want)
			}
		})
	}
}

// What Eigenpost writes reads back as the same repeat.
func TestRuleStringRoundTrip(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		start  eventTime
		repeat Repeat
		rule   string
	}{
		{eventTime{t: time.Date(2026, 5, 4, 7, 0, 0, 0, time.UTC), zone: paris}, Repeat{Freq: "weekly", Interval: 1, Until: "2026-12-31"}, "FREQ=WEEKLY;UNTIL=20261231T225959Z"},
		{eventTime{t: day("2026-05-04"), allDay: true}, Repeat{Freq: "yearly", Interval: 3, Until: "2030-05-04"}, "FREQ=YEARLY;INTERVAL=3;UNTIL=20300504"},
		{eventTime{t: time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)}, Repeat{Freq: "daily", Interval: 1, Count: 10}, "FREQ=DAILY;COUNT=10"},
	}
	for _, tt := range tests {
		rule, err := ruleString(tt.repeat.Freq, tt.repeat.Interval, tt.repeat.Count, tt.repeat.Until, tt.start)
		if err != nil || rule != tt.rule {
			t.Errorf("ruleString = %q, %v; want %q", rule, err, tt.rule)
			continue
		}
		if got := parseRule(rule, tt.start, nil); *got != tt.repeat {
			t.Errorf("%s reads back as %+v, want %+v", rule, *got, tt.repeat)
		}
	}
}

func TestDraftValidation(t *testing.T) {
	good := func() Draft {
		return Draft{CalendarID: "c", Title: "Team sync", Start: "2026-05-11T09:00:00Z", End: "2026-05-11T09:30:00Z"}
	}
	n := func(i int) *int { return &i }
	s := func(v string) *string { return &v }
	tests := []struct {
		name  string
		edit  func(*Draft)
		field string
	}{
		{"valid", func(*Draft) {}, ""},
		{"no calendar", func(d *Draft) { d.CalendarID = "" }, "calendarId"},
		{"blank title", func(d *Draft) { d.Title = "  " }, "title"},
		{"long title", func(d *Draft) { d.Title = strings.Repeat("a", 501) }, "title"},
		{"bad start", func(d *Draft) { d.Start = "tomorrow" }, "start"},
		{"end before start", func(d *Draft) { d.End = "2026-05-11T08:00:00Z" }, "end"},
		{"end equals start", func(d *Draft) { d.End = d.Start }, "end"},
		{"unknown zone", func(d *Draft) { d.TimeZone = s("Mars/Olympus") }, "timeZone"},
		{"long location", func(d *Draft) { d.Location = strings.Repeat("a", 501) }, "location"},
		{"long notes", func(d *Draft) { d.Notes = strings.Repeat("a", 10001) }, "notes"},
		{"negative reminder", func(d *Draft) { d.ReminderMinutes = n(-1) }, "reminderMinutes"},
		{"reminder over four weeks", func(d *Draft) { d.ReminderMinutes = n(40321) }, "reminderMinutes"},
		{"unknown freq", func(d *Draft) { d.Repeat = &RepeatInput{Freq: "hourly"} }, "repeat"},
		{"interval 0", func(d *Draft) { d.Repeat = &RepeatInput{Freq: "daily", Interval: n(0)} }, "repeat"},
		{"interval 1000", func(d *Draft) { d.Repeat = &RepeatInput{Freq: "daily", Interval: n(1000)} }, "repeat"},
		{"until and count", func(d *Draft) { d.Repeat = &RepeatInput{Freq: "daily", Until: s("2026-12-31"), Count: n(2)} }, "repeat"},
		{"count 0", func(d *Draft) { d.Repeat = &RepeatInput{Freq: "daily", Count: n(0)} }, "repeat"},
		{"too many attendees", func(d *Draft) { d.Attendees = make([]Attendee, 101) }, "attendees"},
		{"bad attendee", func(d *Draft) { d.Attendees = []Attendee{{Address: "bob at example.org"}} }, "attendees"},
		{"all-day dates", func(d *Draft) { d.AllDay, d.Start, d.End = true, "2026-05-04", "2026-05-05" }, ""},
		{"all-day with times", func(d *Draft) { d.AllDay = true }, "start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := good()
			tt.edit(&d)
			_, err := d.check()
			field := ""
			if fe, ok := err.(*FieldError); ok {
				field = fe.Field
			} else if err != nil {
				t.Fatalf("err = %v", err)
			}
			if field != tt.field {
				t.Errorf("field = %q, want %q", field, tt.field)
			}
		})
	}
}

func mustCheck(t *testing.T, d Draft) checked {
	t.Helper()
	c, err := d.check()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// "This event" writes an exception; "all events" moves the whole series by as much as the
// occurrence moved, its exceptions with it.
func TestScopes(t *testing.T) {
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	weekly := "DTSTART;TZID=Europe/Paris:20260504T090000\nDTEND;TZID=Europe/Paris:20260504T093000\nRRULE:FREQ=WEEKLY\nEXDATE;TZID=Europe/Paris:20260518T090000"
	zone := "Europe/Paris"
	from, to := day("2026-05-04"), day("2026-05-31")

	t.Run("this", func(t *testing.T) {
		cal := vcal(t, weekly)
		s, _ := readSeries(cal)
		occ := time.Date(2026, 5, 11, 7, 0, 0, 0, time.UTC)
		c := mustCheck(t, Draft{CalendarID: "c", Title: "Moved", Start: "2026-05-11T12:00:00Z", End: "2026-05-11T12:30:00Z", TimeZone: &zone})
		if err := changeThis(s, c, occ, "", now); err != nil {
			t.Fatal(err)
		}
		got := starts(t, cal, from, to)
		want := []string{"2026-05-04T07:00:00Z", "2026-05-11T12:00:00Z", "2026-05-25T07:00:00Z"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("starts = %v, want %v", got, want)
		}
		if err := changeThis(s, c, time.Date(2026, 5, 12, 7, 0, 0, 0, time.UTC), "", now); err != ErrNotFound {
			t.Errorf("an occurrence that isn't one: %v, want ErrNotFound", err)
		}
	})

	t.Run("all moves the series", func(t *testing.T) {
		cal := vcal(t, weekly, "RECURRENCE-ID;TZID=Europe/Paris:20260525T090000\nDTSTART;TZID=Europe/Paris:20260525T150000\nDTEND;TZID=Europe/Paris:20260525T153000")
		s, _ := readSeries(cal)
		ref := eventTime{t: time.Date(2026, 5, 11, 7, 0, 0, 0, time.UTC), zone: paris(t)}
		// The 11 May occurrence moves a day later, to 10:00 Paris.
		c := mustCheck(t, Draft{CalendarID: "c", Title: "Moved", Start: "2026-05-12T08:00:00Z", End: "2026-05-12T08:30:00Z", TimeZone: &zone, Repeat: &RepeatInput{Custom: true}})
		if err := changeAll(s, c, &ref, "", now); err != nil {
			t.Fatal(err)
		}
		got := starts(t, cal, from, to)
		want := []string{"2026-05-05T08:00:00Z", "2026-05-12T08:00:00Z", "2026-05-25T13:00:00Z"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("starts = %v, want %v", got, want)
		}
	})

	t.Run("delete this", func(t *testing.T) {
		cal := vcal(t, weekly)
		s, _ := readSeries(cal)
		if err := deleteThis(s, time.Date(2026, 5, 11, 7, 0, 0, 0, time.UTC), now); err != nil {
			t.Fatal(err)
		}
		got := starts(t, cal, from, to)
		want := []string{"2026-05-04T07:00:00Z", "2026-05-25T07:00:00Z"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("starts = %v, want %v", got, want)
		}
	})
}

func paris(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func starts(t *testing.T, cal *ical.Calendar, from, to time.Time) []string {
	t.Helper()
	got, err := expand(cal, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, o := range got {
		out = append(out, o.start.apiString())
	}
	return out
}

func TestReadEvent(t *testing.T) {
	cal := vcal(t, `DTSTART;TZID=Europe/Paris:20260511T090000
DTEND;TZID=Europe/Paris:20260511T093000
LOCATION:Room 2
ORGANIZER;CN=Bob:mailto:bob@example.org
ATTENDEE;CN=Alice;PARTSTAT=ACCEPTED:mailto:alice@example.com
ATTENDEE;CN=Bob;PARTSTAT=TENTATIVE:mailto:bob@example.org
BEGIN:VALARM
ACTION:DISPLAY
TRIGGER:-PT10M
DESCRIPTION:Reminder
END:VALARM`)
	got, err := expand(cal, day("2026-05-11"), day("2026-05-12"))
	if err != nil || len(got) != 1 {
		t.Fatalf("expand = %v, %v", got, err)
	}
	s, _ := readSeries(cal)
	e := toEvent("c", "e", `"x"`, s, got[0], "Alice@Example.com")
	if e.Start != "2026-05-11T07:00:00Z" || e.End != "2026-05-11T07:30:00Z" || e.TimeZone == nil || *e.TimeZone != "Europe/Paris" {
		t.Errorf("times = %s %s %v", e.Start, e.End, e.TimeZone)
	}
	if e.ReminderMinutes == nil || *e.ReminderMinutes != 10 || e.Location != "Room 2" || e.Occurrence != nil || e.Repeat != nil {
		t.Errorf("event = %+v", e)
	}
	if e.Organizer == nil || e.Organizer.Address != "bob@example.org" || e.MyStatus == nil || *e.MyStatus != StatusAccepted {
		t.Errorf("organizer %+v, myStatus %v", e.Organizer, e.MyStatus)
	}
	if len(e.Attendees) != 2 || e.Attendees[1].Status != StatusTentative {
		t.Errorf("attendees = %+v", e.Attendees)
	}
}
