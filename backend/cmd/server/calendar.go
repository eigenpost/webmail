package main

import (
	"context"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/provider"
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

// newCalendarService reaches calendar servers as calendarDialPolicy decides, over plain
// connections: they are shared by everyone's requests to a host, so a server that takes the
// PROXY protocol on its mail ports learns the visitor from X-Forwarded-For instead, and only a
// server whose entry has proxyProtocol does.
func newCalendarService(cfg *config.Config, guarded imap.DialFunc, opts ...calendar.Option) *calendar.Service {
	opts = append(opts, calendar.WithClientAddressTo(cfg.ClientAddressHost))
	return calendar.NewService(calendarDialPolicy(cfg, guarded), opts...)
}

// calendarSources is where calendarOpener finds an account's CalDAV address.
type calendarSources struct {
	operator *config.Config
	// servesBundled reports whether the bundled server serves a domain; nil without one.
	servesBundled func(domain string) bool
	// user reads the stored User, for a primary account's address.
	user func(ctx context.Context, userID string) (auth.User, error)
	// token gives a provider account's access token, renewed from its grant; nil
	// without providers.
	token func(kind, userID, accountID string) func(ctx context.Context) (string, error)
}

// googleCalDAV is Google's CalDAV server, signed in with the grant's access token.
const googleCalDAV = "https://apidata.googleusercontent.com/caldav/v2/"

// calendarOpener opens the calendars of the account the ownership middleware put in the
// request context, signing in with its IMAP login and stored password, or for a mailbox
// signing in with tokens, its access token. Its CalDAV server
// is the `servers` entry's `calendars`, else the bundled server's for a domain it serves,
// else whatever the IMAP host's well-known address leads to. A Google account's calendars
// are Google's, reached with its access token once the grant holds calendar access;
// Microsoft's aren't supported.
func calendarOpener(service *calendar.Service, creds mailCredentials, src calendarSources) api.CalendarOpener {
	return func(ctx context.Context, accountID string) (*calendar.Client, error) {
		account, ok := requestAccount(ctx, accountID)
		if !ok {
			return nil, errAccountNotResolved(accountID)
		}
		if account.IsProvider() {
			return openProviderCalendars(ctx, service, src, account)
		}
		address, err := sieveSources{user: src.user}.address(ctx, account)
		if err != nil {
			return nil, err
		}
		url, phoneURL := src.calendarURLs(domainOf(address), account.IMAPHost)
		if !strings.Contains(address, "@") {
			address = ""
		}
		a := calendar.Account{
			ID:       account.ID,
			URL:      url,
			PhoneURL: phoneURL,
			IMAPHost: account.IMAPHost,
			Username: account.IMAPUsername,
			Address:  address,
		}
		// A mailbox on the bundled server signs in to its calendars with the
		// same access token as to its mail.
		if creds.signsInWithTokens(account) {
			a.Bearer = creds.identityToken(account, imapReauth)
			return service.Open(ctx, a)
		}
		secret, err := creds.keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return nil, err
		}
		a.Password = string(secret)
		return service.Open(ctx, a)
	}
}

// calendarURLs picks the CalDAV address of an account at domain on imapHost, "" to look for
// one: the `servers` entry's `calendars`, else the bundled server's for a domain it serves.
// phone is where phones reach that address when Eigenpost's own isn't reachable from outside,
// "" when it's the same: Eigenpost reaches the bundled server on its private listener, while
// phones reach it over HTTPS at its mail host.
func (src calendarSources) calendarURLs(domain, imapHost string) (url, phone string) {
	if s, ok := src.operator.ServerFor(domain); ok && !s.IsDefault && s.Calendars != nil {
		return s.Calendars.URL, ""
	}
	if b, ok := src.operator.Bundled(); ok && ((src.servesBundled != nil && domain != "" && src.servesBundled(domain)) || sameMailHost(imapHost, b.IMAP.Host)) {
		return b.CalendarsURL, calendar.PhoneURL(b.CalendarsURL, b.IMAP.Host)
	}
	return "", ""
}

// deviceCalDAV is where a device reaches account's calendars, typed in beside
// an app password: the address phones reach, "" when the account's server has
// no calendars.
func (src calendarSources) deviceCalDAV(account auth.MailAccount) string {
	url, phone := src.calendarURLs(domainOf(account.IMAPUsername), account.IMAPHost)
	if phone != "" {
		return phone
	}
	return url
}

// openProviderCalendars opens a provider account's calendars: Google's CalDAV with the
// grant's access token, once the grant holds calendar access.
func openProviderCalendars(ctx context.Context, service *calendar.Service, src calendarSources, account auth.MailAccount) (*calendar.Client, error) {
	if account.SignInKind != auth.SignInGoogle {
		return nil, calendar.ErrProviderUnsupported
	}
	if !provider.HasScope(account.ProviderScopes, provider.CalendarScope) {
		return nil, calendar.ErrAccessNeeded
	}
	if src.token == nil {
		return nil, calendar.ErrNoServer
	}
	return service.Open(ctx, calendar.Account{
		ID:       account.ID,
		URL:      googleCalDAV,
		Username: account.IMAPUsername,
		Address:  account.IMAPUsername,
		Bearer:   src.token(auth.SignInGoogle, account.OwnerUserID, account.ID),
		Managed:  provider.Google,
	})
}

// phoneLinkOrigin is the webmail address a phone setup link is on, without a trailing slash:
// the configured one, as for an assistant's links. With no webmail configured, a development
// stack, it is the request's own host, as for a provider's callback; the link only goes back
// to the person who asked for it.
func phoneLinkOrigin(operator *config.Config, secure bool) func(r *http.Request) string {
	configured := webmailForRequest(operator)
	return func(r *http.Request) string {
		if address := configured(r); address != "" {
			return address
		}
		scheme := "http"
		if secure {
			scheme = "https"
		}
		return scheme + "://" + strings.ToLower(r.Host)
	}
}
