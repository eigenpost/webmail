package main

import (
	"context"
	"errors"
	"testing"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/calendar"
	"github.com/imapio/webmail/backend/internal/provider"
)

// A provider account's calendars: Microsoft's aren't supported, Google's need calendar access.
func TestProviderCalendarReasons(t *testing.T) {
	svc := calendar.NewService(nil)
	src := calendarSources{token: func(string, string, string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return "", errors.New("no Google in tests") }
	}}
	for _, tc := range []struct {
		account auth.MailAccount
		want    error
	}{
		{auth.MailAccount{ID: "m", SignInKind: auth.SignInMicrosoft, ProviderScopes: "https://outlook.office.com/IMAP.AccessAsUser.All"}, calendar.ErrProviderUnsupported},
		{auth.MailAccount{ID: "g", SignInKind: auth.SignInGoogle}, calendar.ErrAccessNeeded},
		{auth.MailAccount{ID: "g", SignInKind: auth.SignInGoogle, ProviderScopes: "openid https://mail.google.com/"}, calendar.ErrAccessNeeded},
	} {
		if _, err := openProviderCalendars(context.Background(), svc, src, tc.account); !errors.Is(err, tc.want) {
			t.Errorf("%s %q: %v, want %v", tc.account.SignInKind, tc.account.ProviderScopes, err, tc.want)
		}
	}
	// With calendar access, Google's server is asked, here through a token that can't be had.
	granted := auth.MailAccount{ID: "g", SignInKind: auth.SignInGoogle, ProviderScopes: "openid https://mail.google.com/ " + provider.CalendarScope}
	if _, err := openProviderCalendars(context.Background(), svc, src, granted); !errors.Is(err, calendar.ErrUnavailable) {
		t.Errorf("granted: %v, want ErrUnavailable from the missing token", err)
	}
}
