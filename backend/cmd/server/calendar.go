package main

import (
	"context"
	"strings"

	"github.com/imapio/webmail/backend/internal/api"
	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/calendar"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/imap"
	"github.com/imapio/webmail/backend/internal/secrets"
)

// calendarDialPolicy dials calendar servers: a host the configuration names (a mail host, or
// a configured CalDAV address's host) directly, every other host through guarded, so a
// well-known address found from a typed-in IMAP host can't reach a private network.
func calendarDialPolicy(cfg *config.Config, guarded imap.DialFunc) func(host string) calendar.DialFunc {
	return func(host string) calendar.DialFunc {
		if cfg.TrustedHost(host) || cfg.CalendarHost(host) {
			return nil
		}
		return calendar.DialFunc(guarded)
	}
}

// calendarSources is where calendarOpener finds an account's CalDAV address.
type calendarSources struct {
	operator *config.Config
	// servesBundled reports whether the bundled server serves a domain; nil without one.
	servesBundled func(domain string) bool
	// user reads the stored User, for a primary account's address.
	user func(ctx context.Context, userID string) (auth.User, error)
}

// calendarOpener opens the calendars of the account the ownership middleware put in the
// request context, signing in with its IMAP login and stored password. Its CalDAV server
// is the `servers` entry's `calendars`, else the bundled server's for a domain it serves,
// else whatever the IMAP host's well-known address leads to. Google and Microsoft accounts
// have none here.
func calendarOpener(service *calendar.Service, keyring *secrets.Keyring, src calendarSources) api.CalendarOpener {
	return func(ctx context.Context, accountID string) (*calendar.Client, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return nil, errAccountNotResolved(accountID)
		}
		if account.IsProvider() {
			return nil, calendar.ErrNoServer
		}
		address, err := sieveSources{user: src.user}.address(ctx, account)
		if err != nil {
			return nil, err
		}
		domain := domainOf(address)
		url := ""
		if s, ok := src.operator.ServerFor(domain); ok && !s.IsDefault && s.Calendars != nil {
			url = s.Calendars.URL
		} else if b, ok := src.operator.Bundled(); ok && ((src.servesBundled != nil && domain != "" && src.servesBundled(domain)) || sameMailHost(account.IMAPHost, b.IMAP.Host)) {
			url = b.CalendarsURL
		}
		secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return nil, err
		}
		if !strings.Contains(address, "@") {
			address = ""
		}
		return service.Open(ctx, calendar.Account{
			ID:       account.ID,
			URL:      url,
			IMAPHost: account.IMAPHost,
			Username: account.IMAPUsername,
			Password: string(secret),
			Address:  address,
		})
	}
}
