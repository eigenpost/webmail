package calendar_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
	"github.com/emersion/go-ical"
)

func vcalendar(parts ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Export//EN\r\n" + strings.Join(parts, "") + "END:VCALENDAR\r\n"
}

func vevent(uid, start, summary string, extra ...string) string {
	return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:" + start + "\r\nDURATION:PT1H\r\nSUMMARY:" + summary + "\r\n" +
		strings.Join(extra, "") + "END:VEVENT\r\n"
}

func importFile(t *testing.T, c *calendar.Client, id, file string) calendar.ImportResult {
	t.Helper()
	cal, err := calendar.ReadImport([]byte(file))
	if err != nil {
		t.Fatalf("ReadImport: %v", err)
	}
	result, err := c.Import(context.Background(), id, cal)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	return result
}

// writable opens the fake and returns its one calendar.
func writable(t *testing.T) (*caldavtest.Server, *calendar.Client, calendar.Calendar) {
	t.Helper()
	srv := caldavtest.New(t)
	_, c := open(t, srv)
	list, err := c.Calendars(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("calendars = %+v, %v", list, err)
	}
	return srv, c, list[0]
}

func storedObjects(t *testing.T, srv *caldavtest.Server, cal calendar.Calendar) []string {
	t.Helper()
	var paths []string
	for _, c := range srv.Calendars() {
		paths = append(paths, srv.Objects(c.Path)...)
	}
	return paths
}

// The contract's import vectors.
func TestImportVectors(t *testing.T) {
	three := vcalendar(vevent("a@example.org", "20261207T090000Z", "One"), vevent("b@example.org", "20261208T090000Z", "Two"), vevent("c@example.org", "20261209T090000Z", "Three"))

	t.Run("three events, then the same file", func(t *testing.T) {
		srv, c, cal := writable(t)
		if r := importFile(t, c, cal.ID, three); r.Added != 3 || r.Updated != 0 || len(r.Failed) != 0 {
			t.Fatalf("first import = %+v", r)
		}
		if r := importFile(t, c, cal.ID, three); r.Added != 0 || r.Updated != 3 || len(r.Failed) != 0 {
			t.Fatalf("second import = %+v", r)
		}
		if n := len(storedObjects(t, srv, cal)); n != 3 {
			t.Errorf("%d objects, want 3", n)
		}
	})

	t.Run("a master and its exception", func(t *testing.T) {
		srv, c, cal := writable(t)
		file := vcalendar(
			vevent("w@example.org", "20261207T090000Z", "Weekly", "RRULE:FREQ=WEEKLY;COUNT=4\r\n"),
			vevent("w@example.org", "20261214T140000Z", "Moved", "RECURRENCE-ID:20261214T090000Z\r\n"),
		)
		if r := importFile(t, c, cal.ID, file); r.Added != 1 || len(r.Failed) != 0 {
			t.Fatalf("import = %+v", r)
		}
		paths := storedObjects(t, srv, cal)
		if len(paths) != 1 {
			t.Fatalf("objects %v, want one", paths)
		}
		text, _ := srv.Object(paths[0])
		if strings.Count(text, "BEGIN:VEVENT") != 2 {
			t.Errorf("object holds %d events, want both:\n%s", strings.Count(text, "BEGIN:VEVENT"), text)
		}
	})

	t.Run("an invitation", func(t *testing.T) {
		srv, c, cal := writable(t)
		file := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Mail//EN\r\nMETHOD:REQUEST\r\n" +
			vevent("inv@example.org", "20261207T090000Z", "Review",
				"ORGANIZER;CN=Bob:mailto:bob@example.org\r\n",
				"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:alice@example.com\r\n") + "END:VCALENDAR\r\n"
		if r := importFile(t, c, cal.ID, file); r.Added != 1 || len(r.Failed) != 0 {
			t.Fatalf("import = %+v", r)
		}
		text, _ := srv.Object(storedObjects(t, srv, cal)[0])
		if strings.Contains(text, "METHOD") {
			t.Errorf("stored with METHOD:\n%s", text)
		}
		if !strings.Contains(text, "SCHEDULE-AGENT=CLIENT") {
			t.Errorf("stored without SCHEDULE-AGENT=CLIENT, so the server could mail the guests:\n%s", text)
		}
	})

	t.Run("a task beside an event", func(t *testing.T) {
		_, c, cal := writable(t)
		file := vcalendar(vevent("e@example.org", "20261207T090000Z", "Event"),
			"BEGIN:VTODO\r\nUID:t@example.org\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:Task\r\nEND:VTODO\r\n")
		r := importFile(t, c, cal.ID, file)
		if r.Added != 1 || len(r.Failed) != 1 || r.Failed[0].Reason != calendar.ImportNotAnEvent || r.Failed[0].UID != "t@example.org" || r.Failed[0].Title != "Task" {
			t.Fatalf("import = %+v", r)
		}
	})
}

// Time zones go with the events that use them, and come back once each in an export.
func TestImportExportZones(t *testing.T) {
	srv, c, cal := writable(t)
	zone := "BEGIN:VTIMEZONE\r\nTZID:Europe/Paris\r\nBEGIN:STANDARD\r\nDTSTART:19701025T030000\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nRRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\nEND:STANDARD\r\n" +
		"BEGIN:DAYLIGHT\r\nDTSTART:19700329T020000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nRRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\nEND:DAYLIGHT\r\nEND:VTIMEZONE\r\n"
	file := vcalendar(zone,
		"BEGIN:VEVENT\r\nUID:p1@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;TZID=Europe/Paris:20261207T090000\r\nDURATION:PT1H\r\nSUMMARY:Paris one\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nUID:p2@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART;TZID=Europe/Paris:20261208T090000\r\nDURATION:PT1H\r\nSUMMARY:Paris two\r\nEND:VEVENT\r\n",
		vevent("u@example.org", "20261209T090000Z", "UTC"))
	if r := importFile(t, c, cal.ID, file); r.Added != 3 {
		t.Fatalf("import = %+v", r)
	}
	for _, p := range storedObjects(t, srv, cal) {
		text, _ := srv.Object(p)
		if want := strings.Contains(text, "TZID=Europe/Paris"); strings.Contains(text, "BEGIN:VTIMEZONE") != want {
			t.Errorf("object %s carries a zone it doesn't use, or lacks one it does:\n%s", p, text)
		}
	}
	got, exported, err := c.Export(context.Background(), cal.ID)
	if err != nil || got.ID != cal.ID {
		t.Fatalf("Export: %v", err)
	}
	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(exported); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Count(out, "BEGIN:VTIMEZONE") != 1 || strings.Count(out, "BEGIN:VEVENT") != 3 {
		t.Errorf("export:\n%s", out)
	}
	// The export reads back as the same events.
	_, c2, cal2 := writable(t)
	if r := importFile(t, c2, cal2.ID, out); r.Added != 3 || len(r.Failed) != 0 {
		t.Errorf("re-import = %+v", r)
	}
}

func TestImportRefused(t *testing.T) {
	if _, err := calendar.ReadImport([]byte("<html></html>")); !errors.Is(err, calendar.ErrNotACalendar) {
		t.Errorf("a web page: %v", err)
	}
	var many []string
	for i := 0; i <= calendar.MaxImportEvents; i++ {
		many = append(many, vevent(fmt.Sprintf("m%d@example.org", i), "20261207T090000Z", "Many"))
	}
	if _, err := calendar.ReadImport([]byte(vcalendar(many...))); !errors.Is(err, calendar.ErrTooManyEvents) {
		t.Errorf("5,001 events: %v", err)
	}
	srv := caldavtest.New(t)
	srv.AddCalendar("shared", "Shared", "", true)
	_, c := open(t, srv)
	list, err := c.Calendars(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	cal, err := calendar.ReadImport([]byte(vcalendar(vevent("a@example.org", "20261207T090000Z", "One"))))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Import(context.Background(), list[0].ID, cal); !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("into a read-only calendar: %v", err)
	}
}
