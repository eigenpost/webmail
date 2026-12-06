// Package calendar is a person's calendars, kept on their mail server and read over CalDAV.
// Eigenpost stores nothing about events: every call is a live CalDAV operation. Each event is
// held as its whole iCalendar object, so properties Eigenpost doesn't show survive an edit.
package calendar

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrNoServer reports an account without a calendar server.
	ErrNoServer = errors.New("calendar: no calendar server")
	// ErrUnavailable reports a calendar server that can't be reached or answered in a way
	// Eigenpost can't use.
	ErrUnavailable = errors.New("calendar: the calendar server can't be reached")
	// ErrNotFound reports a calendar or event that isn't there.
	ErrNotFound = errors.New("calendar: not found")
	// ErrReadOnly reports a write to a calendar the server keeps read-only.
	ErrReadOnly = errors.New("calendar: read-only calendar")
	// ErrSignInRefused reports a server that refused the sign-in. It comes wrapped with
	// ErrUnavailable, which is what it means for a mail account.
	ErrSignInRefused = errors.New("calendar: the server refused the sign-in")
	// ErrManagedElsewhere reports creating, renaming, recolouring or deleting a calendar its
	// provider keeps.
	ErrManagedElsewhere = errors.New("calendar: the provider manages this account's calendars")
	// ErrAccessNeeded reports a provider account whose grant doesn't reach its calendars.
	ErrAccessNeeded = errors.New("calendar: calendar access wasn't allowed")
	// ErrProviderUnsupported reports a provider whose calendars Eigenpost can't reach.
	ErrProviderUnsupported = errors.New("calendar: this provider's calendars aren't supported")
	// ErrLinkNeedsPassword reports a linked account whose stored password stopped working:
	// it isn't sent again until a new one is entered.
	ErrLinkNeedsPassword = errors.New("calendar: the linked account needs its password again")
)

// ChangedError reports a write refused because the server holds a newer copy of the event
// than the one the change was based on. Current is that copy.
type ChangedError struct {
	Current Event
}

func (e *ChangedError) Error() string { return "calendar: the event changed on the server" }

// FieldError reports a request field that fails validation.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return fmt.Sprintf("calendar: %s: %s", e.Field, e.Reason) }

// Colors are the colours an event can take, as iCalendar's COLOR names them (CSS colour names).
// One from another app outside these reads as none.
var Colors = []string{"blue", "green", "red", "orange", "yellow", "purple", "pink", "teal"}

// knownColor returns name lower-cased when it's one of Colors, else "".
func knownColor(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, c := range Colors {
		if c == name {
			return name
		}
	}
	return ""
}

// DefaultName is the name of the calendar made for an account that has none.
const DefaultName = "Calendar"

// Calendar is one of an account's calendars.
type Calendar struct {
	ID        string  `json:"id"`
	AccountID string  `json:"accountId"`
	Name      string  `json:"name"`
	Color     *string `json:"color"`
	ReadOnly  bool    `json:"readOnly"`

	// path is the calendar's collection on the server.
	path string
}

// Event is one occurrence of an event, as the calendar views draw it.
type Event struct {
	CalendarID      string     `json:"calendarId"`
	EventID         string     `json:"eventId"`
	ETag            string     `json:"etag"`
	Occurrence      *string    `json:"occurrence"`
	Title           string     `json:"title"`
	Start           string     `json:"start"`
	End             string     `json:"end"`
	AllDay          bool       `json:"allDay"`
	TimeZone        *string    `json:"timeZone"`
	Location        string     `json:"location"`
	Color           *string    `json:"color"`
	Notes           string     `json:"notes"`
	ReminderMinutes *int       `json:"reminderMinutes"`
	Repeat          *Repeat    `json:"repeat"`
	Attendees       []Attendee `json:"attendees"`
	Organizer       *Person    `json:"organizer"`
	MyStatus        *string    `json:"myStatus"`
}

// Repeat is how an event repeats: a frequency and interval with at most one of Until and
// Count, or Custom for a rule Eigenpost can't edit.
type Repeat struct {
	Freq     string `json:"freq,omitempty"`
	Interval int    `json:"interval,omitempty"`
	Until    string `json:"until,omitempty"`
	Count    int    `json:"count,omitempty"`
	Custom   bool   `json:"custom,omitempty"`
}

// Attendee is someone invited to an event, with their answer.
type Attendee struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Status  string `json:"status"`
}

// Person is an event's organiser.
type Person struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

// Answers an attendee can give.
const (
	StatusNeedsAction = "needs_action"
	StatusAccepted    = "accepted"
	StatusTentative   = "tentative"
	StatusDeclined    = "declined"
)

// encodeID turns a server path into an opaque id that is one URL path segment.
func encodeID(path string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(path))
}

// decodeID reverses encodeID; false for anything encodeID can't have made.
func decodeID(id string) (string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(b) == 0 || !strings.HasPrefix(string(b), "/") {
		return "", false
	}
	return string(b), true
}
