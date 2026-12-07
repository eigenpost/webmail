package calendar_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// A provider's calendars sign in with the grant's access token, and are managed there.
func TestBearerManagedCalendars(t *testing.T) {
	srv := caldavtest.New(t)
	srv.SetBearer("access-1")
	srv.AddCalendar("primary", "alice@example.com", "#1E90FFFF", false)
	token := "access-1"
	a := calendar.Account{ID: "g1", URL: srv.Endpoint(), Username: caldavtest.User, Address: caldavtest.User, Managed: "google",
		Bearer: func(context.Context) (string, error) { return token, nil }}
	svc := calendar.NewService(nil)
	ctx := context.Background()
	c, err := svc.Open(ctx, a)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	list, err := c.Calendars(ctx)
	if err != nil || len(list) != 1 || c.Managed() != "google" {
		t.Fatalf("calendars = %+v, %v", list, err)
	}
	if _, err := c.CreateCalendar(ctx, "Work", nil); !errors.Is(err, calendar.ErrManagedElsewhere) {
		t.Errorf("create: %v", err)
	}
	name := "Renamed"
	if _, err := c.UpdateCalendar(ctx, list[0].ID, calendar.CalendarChange{Name: &name}); !errors.Is(err, calendar.ErrManagedElsewhere) {
		t.Errorf("rename: %v", err)
	}
	if err := c.DeleteCalendar(ctx, list[0].ID); !errors.Is(err, calendar.ErrManagedElsewhere) {
		t.Errorf("delete: %v", err)
	}
	// Events are the person's to change.
	if _, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: list[0].ID, Title: "Lunch", Start: "2026-12-07T12:00:00Z", End: "2026-12-07T13:00:00Z"}); err != nil {
		t.Errorf("create event: %v", err)
	}

	// A token the server no longer takes is a refused sign-in; none at all is unavailable.
	token = "expired"
	svc.Forget("g1")
	if _, err := svc.Open(ctx, a); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("an expired token: %v", err)
	}
	a.Bearer = func(context.Context) (string, error) { return "", errors.New("the grant was refused") }
	if _, err := svc.Open(ctx, a); !errors.Is(err, calendar.ErrUnavailable) {
		t.Errorf("no token: %v", err)
	}
}

// A managed account with no calendars gets none made: the provider makes its own.
func TestManagedMakesNoCalendar(t *testing.T) {
	srv := caldavtest.New(t)
	srv.SetBearer("access-1")
	c, err := calendar.NewService(nil).Open(context.Background(), calendar.Account{ID: "g1", URL: srv.Endpoint(), Managed: "google",
		Bearer: func(context.Context) (string, error) { return "access-1", nil }})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := c.Calendars(context.Background()); err != nil || len(list) != 0 || len(srv.Calendars()) != 0 {
		t.Errorf("calendars = %+v, %v", list, err)
	}
}
