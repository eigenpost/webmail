package main

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/provider"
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

// Eigenpost reaches the bundled server's calendars on its private listener; phones are given
// the same path over HTTPS at its mail host. Other accounts' phones get Eigenpost's address.
func TestCalendarURLs(t *testing.T) {
	cfg, err := config.Parse([]byte(`
servers:
  - domains: ["example.org"]
    imap: {host: "imap.example.org", port: 993, tls: "tls"}
    smtp: {host: "imap.example.org", port: 465, tls: "tls"}
    calendars: {type: caldav, url: "https://cal.example.org/dav/"}
bundled:
  imap: {host: mail.example.com, port: 1143, tls: none}
  smtp: {host: mail.example.com, port: 1587, tls: none}
  admin: "http://mox:1080/admin/"
  adminPasswordFile: mox-admin
`))
	if err != nil {
		t.Fatal(err)
	}
	src := calendarSources{operator: cfg, servesBundled: func(domain string) bool { return domain == "example.com" }}
	for _, tc := range []struct {
		name, domain, imapHost, url, phone string
	}{
		{"bundled domain", "example.com", "", "http://mox:1080/dav/cal/", "https://mail.example.com/dav/cal/"},
		{"bundled mail host", "example.net", "mail.example.com", "http://mox:1080/dav/cal/", "https://mail.example.com/dav/cal/"},
		{"servers entry", "example.org", "imap.example.org", "https://cal.example.org/dav/", ""},
		{"elsewhere", "example.net", "imap.example.net", "", ""},
	} {
		url, phone := src.calendarURLs(tc.domain, tc.imapHost)
		if url != tc.url || phone != tc.phone {
			t.Errorf("%s: %q, %q; want %q, %q", tc.name, url, phone, tc.url, tc.phone)
		}
	}
}
