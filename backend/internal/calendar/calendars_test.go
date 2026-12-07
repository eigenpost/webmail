package calendar_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

func ptr(s string) *string { return &s }

func colorName(c *string) string {
	if c == nil {
		return "<nil>"
	}
	return *c
}

// The colours as written, and Apple's own read back, as the contract's vectors give them.
func TestColorOf(t *testing.T) {
	for stored, want := range map[string]string{
		// Written.
		"#3B82F6": "blue", "#16A34A": "green", "#DC2626": "red", "#EA580C": "orange",
		"#CA8A04": "yellow", "#9333EA": "purple", "#DB2777": "pink", "#0D9488": "teal",
		// Read back.
		"#1E90FFFF": "blue", "#5AC8FAFF": "blue", "#FF2968FF": "pink", "#F64F59FF": "pink",
		"#FF9500FF": "yellow", "#63DA38FF": "green", "#CC73E1FF": "purple",
		// Not a colour.
		"": "<nil>", "blue": "<nil>", "#12345": "<nil>", "#GG0000": "<nil>", "#3B82F6ZZ": "<nil>",
	} {
		if got := colorName(calendar.ColorOf(stored)); got != want {
			t.Errorf("ColorOf(%q) = %s, want %s", stored, got, want)
		}
	}
}

// A calendar is made for events only, in the written colour, and renamed, recoloured and
// uncoloured in place.
func TestCalendarCreateUpdate(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("home", "Home", "", false)
	_, c := open(t, srv)
	ctx := context.Background()

	work, err := c.CreateCalendar(ctx, "  Work ", ptr("Green"))
	if err != nil {
		t.Fatal(err)
	}
	if work.Name != "Work" || colorName(work.Color) != "green" || work.ReadOnly || work.AccountID != "acc1" {
		t.Errorf("created = %+v", work)
	}
	var stored []string
	for _, cal := range srv.Calendars() {
		if cal.Name == "Work" {
			stored = append(stored, cal.Color)
			if !slices.Equal(cal.SupportedComponentSet, []string{"VEVENT"}) {
				t.Errorf("components = %v", cal.SupportedComponentSet)
			}
		}
	}
	if !slices.Equal(stored, []string{"#16A34A"}) {
		t.Errorf("stored colours = %v", stored)
	}

	renamed, err := c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{Name: ptr("Office")})
	if err != nil || renamed.Name != "Office" || colorName(renamed.Color) != "green" {
		t.Fatalf("renamed = %+v, %v", renamed, err)
	}
	recoloured, err := c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{Color: ptr("purple"), ColorSet: true})
	if err != nil || recoloured.Name != "Office" || colorName(recoloured.Color) != "purple" {
		t.Fatalf("recoloured = %+v, %v", recoloured, err)
	}
	cleared, err := c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{ColorSet: true})
	if err != nil || cleared.Color != nil {
		t.Fatalf("cleared = %+v, %v", cleared, err)
	}

	var field *calendar.FieldError
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"empty name", errOf(c.CreateCalendar(ctx, "  ", nil)), "name"},
		{"long name", errOf(c.CreateCalendar(ctx, strings.Repeat("é", 101), nil)), "name"},
		{"bad colour", errOf(c.CreateCalendar(ctx, "X", ptr("#16A34A"))), "color"},
		{"nothing to change", errOf(c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{})), "name"},
	} {
		if !errors.As(tc.err, &field) || field.Field != tc.want {
			t.Errorf("%s: %v", tc.name, tc.err)
		}
	}
	if _, err := c.CreateCalendar(ctx, strings.Repeat("é", 100), nil); err != nil {
		t.Errorf("100 characters: %v", err)
	}
	if _, err := c.UpdateCalendar(ctx, "nope", calendar.CalendarChange{Name: ptr("X")}); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("unknown calendar: %v", err)
	}
}

func errOf(_ calendar.Calendar, err error) error { return err }

// Deleting takes the calendar and its events, but never a read-only one or the account's
// last writable one; a task list doesn't count as one.
func TestCalendarDelete(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("shared", "Shared", "", true)
	srv.AddCalendar("home", "Home", "", false)
	srv.AddTaskList("tasks", "Tasks")
	_, c := open(t, srv)
	ctx := context.Background()
	list, err := c.Calendars(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("calendars = %+v, %v", list, err)
	}
	shared, home := list[1], list[0]

	if err := c.DeleteCalendar(ctx, shared.ID); !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("read-only: %v", err)
	}
	if _, err := c.UpdateCalendar(ctx, shared.ID, calendar.CalendarChange{Name: ptr("Mine")}); !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("rename read-only: %v", err)
	}
	if err := c.DeleteCalendar(ctx, home.ID); !errors.Is(err, calendar.ErrLastCalendar) {
		t.Errorf("last calendar: %v", err)
	}

	work, err := c.CreateCalendar(ctx, "Work", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: work.ID, Title: "Review", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteCalendar(ctx, work.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.Calendars(ctx); len(list) != 2 {
		t.Errorf("after the delete: %+v", list)
	}
	if err := c.DeleteCalendar(ctx, work.ID); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("delete again: %v", err)
	}
}

// The sync address is the CalDAV address discovery found, with the sign-in name.
func TestCalendarSync(t *testing.T) {
	srv := caldavtest.New(t)
	_, c := open(t, srv)
	if got := c.Sync(); got.URL != srv.Endpoint() || got.Username != caldavtest.User {
		t.Errorf("sync = %+v", got)
	}
}

// An answered invitation not yet in a calendar goes to the one asked for.
func TestAnswerIntoCalendar(t *testing.T) {
	srv := caldavtest.New(t)
	srv.AddCalendar("home", "Home", "", false)
	work := srv.AddCalendar("work", "Work", "", false)
	srv.AddCalendar("shared", "Shared", "", true)
	_, c := open(t, srv)
	ctx := context.Background()
	list, err := c.Calendars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, cal := range list {
		id[cal.Name] = cal.ID
	}
	m := parse(t, invite("REQUEST", "0", ""), "bob@example.org")

	if _, err := c.Answer(ctx, m, calendar.StatusAccepted, "nope"); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("unknown calendar: %v", err)
	}
	if _, err := c.Answer(ctx, m, calendar.StatusAccepted, id["Shared"]); !errors.Is(err, calendar.ErrReadOnly) {
		t.Errorf("read-only calendar: %v", err)
	}
	if _, err := c.Answer(ctx, m, calendar.StatusAccepted, id["Work"]); err != nil {
		t.Fatal(err)
	}
	if objects := srv.Objects(work); len(objects) != 1 {
		t.Errorf("work holds %v", objects)
	}
	// Once stored, answering again changes it where it is, whatever calendar is asked for.
	if _, err := c.Answer(ctx, m, calendar.StatusDeclined, id["Home"]); err != nil {
		t.Fatal(err)
	}
	if objects := srv.Objects(work); len(objects) != 1 {
		t.Errorf("work holds %v after answering again", objects)
	}
}
