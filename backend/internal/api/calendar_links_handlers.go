package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/calendar"
)

// Longest values a linked account takes, in characters.
const (
	maxLinkAddress = 320
	maxLinkURL     = 2048
)

// CalendarLinkStore keeps each person's linked calendar accounts. *calendar.Store
// implements it; every call is scoped to the user, another's link reads as
// calendar.ErrNotFound.
type CalendarLinkStore interface {
	Links(ctx context.Context, userID string) ([]calendar.Link, error)
	Link(ctx context.Context, userID, id string) (calendar.Link, string, error)
	AddLink(ctx context.Context, userID string, l calendar.Link, password string) (calendar.Link, error)
	SetLinkPassword(ctx context.Context, userID, id, password string) (calendar.Link, error)
	SetLinkStatus(ctx context.Context, userID, id, status string) error
	DeleteLink(ctx context.Context, userID, id string) error
}

// CalendarLinkService finds and opens linked calendar servers. *calendar.Service
// implements it.
type CalendarLinkService interface {
	Open(ctx context.Context, a calendar.Account) (*calendar.Client, error)
	FindLink(ctx context.Context, address, username, password, typed string) (string, error)
	Forget(id string)
}

// CalendarLinks is what the linked-account routes need.
type CalendarLinks struct {
	Store   CalendarLinkStore
	Service CalendarLinkService
	// AllowHTTP reports a host a typed address may reach over plain HTTP: a test server the
	// configuration names. Nil allows none.
	AllowHTTP func(host string) bool
}

// calendarLinksRoute is where the list of links answers.
const calendarLinksRoute = "/api/v1/calendar-links"

// CalendarLinkRoutes are the routes NewCalendarLinkHandlers serves, for mounting.
var CalendarLinkRoutes = append([]string{
	"GET " + calendarLinksRoute, "POST " + calendarLinksRoute,
	"PATCH " + linkSourcePrefix, "DELETE " + linkSourcePrefix,
}, withPrefix(linkSourcePrefix, sourceRoutes)...)

// NewCalendarLinkHandlers serves the caller's linked calendar accounts and, under each,
// the same calendar and event routes as a mail account's. Mount it behind
// RequireAccessToken: each link is looked up for the signed-in user only.
func NewCalendarLinkHandlers(l CalendarLinks) http.Handler {
	h := calendarHandlers{param: "linkID", open: l.open, refused: l.refused}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+calendarLinksRoute, l.list)
	mux.HandleFunc("POST "+calendarLinksRoute, l.add)
	mux.HandleFunc("PATCH "+linkSourcePrefix, l.setPassword)
	mux.HandleFunc("DELETE "+linkSourcePrefix, l.remove)
	h.mount(mux, linkSourcePrefix)
	return mux
}

// userID is the signed-in user's id, having answered the request itself when there's none.
func userID(w http.ResponseWriter, r *http.Request) (string, bool) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return "", false
	}
	return user.ID, true
}

// open opens the calendars of the caller's link id. A link whose password was refused
// isn't tried again until a new one is entered.
func (l CalendarLinks) open(ctx context.Context, id string) (*calendar.Client, error) {
	user, ok := UserFromContext(ctx)
	if !ok {
		return nil, errors.New("api: calendar link opened without a signed-in user")
	}
	link, password, err := l.Store.Link(ctx, user.ID, id)
	if err != nil {
		return nil, err
	}
	if link.Status == calendar.LinkNeedsPassword {
		return nil, calendar.ErrLinkNeedsPassword
	}
	return l.Service.Open(ctx, calendar.Account{ID: link.ID, URL: link.URL, Username: link.Username, Password: password, Address: link.Address, NoMail: true})
}

// refused marks the link as needing its password and says so.
func (l CalendarLinks) refused(w http.ResponseWriter, r *http.Request, id string) {
	if user, ok := UserFromContext(r.Context()); ok {
		if err := l.Store.SetLinkStatus(r.Context(), user.ID, id, calendar.LinkNeedsPassword); err != nil && !errors.Is(err, calendar.ErrNotFound) {
			slog.Default().ErrorContext(r.Context(), "api: calendar link: marking the password refused failed", "linkID", id, "error", err)
		}
	}
	l.Service.Forget(id)
	writeJSON(w, http.StatusConflict, map[string]any{"error": "link_needs_password", "message": "Enter the password again"})
}

func (l CalendarLinks) list(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	links, err := l.Store.Links(r.Context(), uid)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if links == nil {
		links = []calendar.Link{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": links})
}

// calendarLinkBody is a new link, or a new password for one.
type calendarLinkBody struct {
	Address  string `json:"address"`
	Username string `json:"username"`
	Password string `json:"password"`
	URL      string `json:"url"`
}

func linkFieldError(w http.ResponseWriter, field, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": field, "message": message})
}

// checkLinkURL reads a typed CalDAV address: HTTPS, or plain HTTP to a host allowHTTP names.
func (l CalendarLinks) checkLinkURL(raw string) (string, bool) {
	if utf8.RuneCountInString(raw) > maxLinkURL {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", false
	}
	switch u.Scheme {
	case "https":
	case "http":
		if l.AllowHTTP == nil || !l.AllowHTTP(u.Hostname()) {
			return "", false
		}
	default:
		return "", false
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), true
}

// writeFindError answers a server that couldn't be found or signed in to.
func writeFindError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, calendar.ErrSignInRefused):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "sign_in_failed", "message": "Wrong address or password"})
	case errors.Is(err, calendar.ErrNoServer):
		logMailError(r, "calendar_server_not_found", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "calendar_server_not_found", "field": "url", "message": "No calendar server found"})
	default:
		writeCalendarError(w, r, err)
	}
}

func (l CalendarLinks) add(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body calendarLinkBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	address := strings.TrimSpace(body.Address)
	if parsed, err := mail.ParseAddress(address); err != nil || parsed.Name != "" || parsed.Address != address || utf8.RuneCountInString(address) > maxLinkAddress {
		linkFieldError(w, "address", "address must be an address of at most 320 characters")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		username = address
	}
	if utf8.RuneCountInString(username) > maxLinkAddress {
		linkFieldError(w, "username", "username must be at most 320 characters")
		return
	}
	if body.Password == "" {
		linkFieldError(w, "password", "password is required")
		return
	}
	typed := strings.TrimSpace(body.URL)
	if typed != "" {
		var ok bool
		if typed, ok = l.checkLinkURL(typed); !ok {
			linkFieldError(w, "url", "url must be an https address of at most 2,048 characters")
			return
		}
	}
	// The limit is checked before any server is asked; the store checks it again.
	existing, err := l.Store.Links(r.Context(), uid)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if len(existing) >= calendar.MaxLinks {
		writeLinkStoreError(w, r, calendar.ErrTooManyLinks)
		return
	}
	found, err := l.Service.FindLink(r.Context(), address, username, body.Password, typed)
	if err != nil {
		writeFindError(w, r, err)
		return
	}
	link, err := l.Store.AddLink(r.Context(), uid, calendar.Link{Address: address, URL: found, Username: username}, body.Password)
	if err != nil {
		writeLinkStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, link)
}

func writeLinkStoreError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, calendar.ErrLinkExists):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "link_exists", "message": "Already linked"})
	case errors.Is(err, calendar.ErrTooManyLinks):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "too_many_links", "message": "At most 10 linked calendars"})
	case errors.Is(err, calendar.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
	default:
		writeInternalError(w, r, err)
	}
}

func (l CalendarLinks) setPassword(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body struct {
		Password json.RawMessage `json:"password"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	var password string
	if err := json.Unmarshal(body.Password, &password); err != nil || password == "" {
		linkFieldError(w, "password", "password is required")
		return
	}
	id := r.PathValue("linkID")
	link, _, err := l.Store.Link(r.Context(), uid, id)
	if err != nil {
		writeLinkStoreError(w, r, err)
		return
	}
	if _, err := l.Service.FindLink(r.Context(), link.Address, link.Username, password, link.URL); err != nil {
		writeFindError(w, r, err)
		return
	}
	updated, err := l.Store.SetLinkPassword(r.Context(), uid, id, password)
	if err != nil {
		writeLinkStoreError(w, r, err)
		return
	}
	l.Service.Forget(id)
	writeJSON(w, http.StatusOK, updated)
}

func (l CalendarLinks) remove(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	id := r.PathValue("linkID")
	if err := l.Store.DeleteLink(r.Context(), uid, id); err != nil {
		writeLinkStoreError(w, r, err)
		return
	}
	l.Service.Forget(id)
	w.WriteHeader(http.StatusNoContent)
}
