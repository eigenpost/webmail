package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
)

// The phone setup routes. The link is made for a signed-in person; it is opened on a phone
// that isn't signed in, so it carries its own short-lived proof and lives outside /api, on
// the webmail's own address.
const (
	PhoneLinkRoute     = "POST " + accountSourcePrefix + "/calendar/phone-link"
	CalendarSetupRoute = "GET /calendar-setup/{token}"
)

// phoneLinkTTL is how long a setup link opens: long enough to scan it and install, short
// enough that a photographed QR code is soon worthless.
const phoneLinkTTL = 15 * time.Minute

// calendarSetupAD binds a sealed setup token to its use, so no other value sealed with the
// install's keys passes for one, nor one for another.
var calendarSetupAD = []byte("calendar_setup:token")

// calendarSetupGone is the whole answer to a link that doesn't open: it says nothing of why.
const calendarSetupGone = "This link has expired\n"

// CalendarPhoneSetup serves the phone setup link and what it opens.
type CalendarPhoneSetup struct {
	// Sealer seals and opens the token. *secrets.Keyring implements it; a token sealed
	// before the keys rotate opens while its key is still in the keyring.
	Sealer Sealer
	Open   CalendarOpener
	// Lookup checks, when the link is opened, that the account is still the user's.
	Lookup AccountLookup
	// Origin is the webmail's public address the request came to, without a trailing slash.
	Origin func(r *http.Request) string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// setupToken is what a setup link carries, sealed.
type setupToken struct {
	Account string `json:"a"`
	User    string `json:"u"`
	Expires int64  `json:"e"`
}

func (s CalendarPhoneSetup) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NewPhoneLinkHandler serves PhoneLinkRoute. Mount it behind RequireAccessToken and
// RequireAccountOwnership.
func NewPhoneLinkHandler(s CalendarPhoneSetup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(PhoneLinkRoute, s.phoneLink)
	return mux
}

// NewCalendarSetupHandler serves CalendarSetupRoute, with no sign-in: the token is the proof.
func NewCalendarSetupHandler(s CalendarPhoneSetup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(CalendarSetupRoute, s.setup)
	return mux
}

// phoneLink implements POST .../calendar/phone-link: offered only where phoneSetup is.
func (s CalendarPhoneSetup) phoneLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	accountID := r.PathValue("accountID")
	if _, err := s.phoneClient(r.Context(), accountID); err != nil {
		if errors.Is(err, errNoPhoneSetup) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
			return
		}
		writeCalendarError(w, r, err)
		return
	}
	expires := s.now().Add(phoneLinkTTL).Truncate(time.Second).UTC()
	plain, err := json.Marshal(setupToken{Account: accountID, User: user.ID, Expires: expires.Unix()})
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	sealed, err := s.Sealer.Seal(plain, calendarSetupAD)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	link := s.Origin(r) + "/calendar-setup/" + base64.RawURLEncoding.EncodeToString(sealed)
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "expiresAt": expires})
}

// errNoPhoneSetup means the account offers no phone setup: no calendar server, or one a
// provider's own phone app reaches.
var errNoPhoneSetup = errors.New("api: no phone setup for this account")

// phoneClient opens the account's calendars where it offers phone setup, as the calendars
// answer's phoneSetup says. ctx carries the account RequireAccountOwnership resolved.
func (s CalendarPhoneSetup) phoneClient(ctx context.Context, accountID string) (*calendar.Client, error) {
	c, err := s.Open(ctx, accountID)
	switch {
	case errors.Is(err, calendar.ErrNoServer), errors.Is(err, calendar.ErrAccessNeeded), errors.Is(err, calendar.ErrProviderUnsupported):
		return nil, errNoPhoneSetup
	case err != nil:
		return nil, err
	case c.Managed() != "":
		return nil, errNoPhoneSetup
	}
	return c, nil
}

// openToken reads a setup token, false when it is altered, sealed for something else, or
// expired.
func (s CalendarPhoneSetup) openToken(raw string) (setupToken, bool) {
	sealed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return setupToken{}, false
	}
	plain, err := s.Sealer.Open(sealed, calendarSetupAD)
	if err != nil {
		return setupToken{}, false
	}
	var t setupToken
	if err := json.Unmarshal(plain, &t); err != nil || t.Account == "" || t.User == "" {
		return setupToken{}, false
	}
	if !s.now().Before(time.Unix(t.Expires, 0)) {
		return setupToken{}, false
	}
	return t, true
}

// setup implements GET /calendar-setup/{token}: Android goes on to DAVx5, which fills in its
// login from the link; every other device gets the configuration profile, which Apple's
// devices install and anything else can at least download.
func (s CalendarPhoneSetup) setup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	t, ok := s.openToken(r.PathValue("token"))
	if !ok {
		writeSetupGone(w, r)
		return
	}
	account, err := s.Lookup(r.Context(), t.User, t.Account)
	if err != nil {
		slog.Default().InfoContext(r.Context(), "api: a calendar setup link for an account that isn't the user's", "accountID", t.Account, "error", err)
		writeSetupGone(w, r)
		return
	}
	ctx := withAccountContext(withUserContext(r.Context(), auth.User{ID: t.User}), account)
	c, err := s.phoneClient(ctx, t.Account)
	if errors.Is(err, errNoPhoneSetup) {
		writeSetupGone(w, r)
		return
	}
	if err != nil {
		writeSetupFailure(w, r, err)
		return
	}
	if strings.Contains(r.UserAgent(), "Android") {
		link, err := c.Sync().DAVx5Link()
		if err != nil {
			writeSetupFailure(w, r, err)
			return
		}
		w.Header().Set("Location", link)
		w.WriteHeader(http.StatusFound)
		return
	}
	profile, err := c.AppleProfile()
	if err != nil {
		writeSetupFailure(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="calendar.mobileconfig"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(profile); err != nil {
		logMailError(r, "profile_write", err)
	}
}

// writeSetupGone answers a link that doesn't open with a plain page, the same whatever the
// reason, so the link tells nothing about the account.
func writeSetupGone(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if _, err := w.Write([]byte(calendarSetupGone)); err != nil {
		logMailError(r, "setup_write", err)
	}
}

// writeSetupFailure answers a link that opened but whose calendars can't be read now, as a
// plain page: the person is on a phone's browser, not in the app.
func writeSetupFailure(w http.ResponseWriter, r *http.Request, err error) {
	status, text := http.StatusInternalServerError, internalErrorMessage
	if errors.Is(err, calendar.ErrUnavailable) {
		status, text = http.StatusBadGateway, mailServerUnavailableMessage
	}
	slog.Default().ErrorContext(r.Context(), "api: calendar setup", "route", r.Pattern, "error", err)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write([]byte(text + "\n")); err != nil {
		logMailError(r, "setup_write", err)
	}
}
