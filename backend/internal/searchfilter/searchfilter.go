// Package searchfilter turns the app's search filters, as text, into the
// imap.SearchFilters a search runs with. The REST search and the assistant
// tools both call it, so the same choice of filters finds the same mail.
package searchfilter

import (
	"fmt"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

const (
	// MaxText caps the from and to filters, in characters.
	MaxText = 200
	// MaxLargerMB caps the size filter, in whole megabytes.
	MaxLargerMB = 1000
	// DateLayout is the since and until format: a calendar day.
	DateLayout = "2006-01-02"
)

// Input is the filters as a caller received them. An empty string is an
// absent filter.
type Input struct {
	Unread      bool
	Flagged     bool
	Attachments bool
	// From matches the From header; To matches To or Cc.
	From string
	To   string
	// Since and Until are days as YYYY-MM-DD, both inclusive.
	Since string
	Until string
	// Larger is a whole number of megabytes, 1 to MaxLargerMB.
	Larger string
}

// Field names one Input field in an Error, by the REST query parameter's
// name; a caller with other names maps them.
type Field string

// The fields an Error can name.
const (
	FieldFrom   Field = "from"
	FieldTo     Field = "to"
	FieldSince  Field = "since"
	FieldUntil  Field = "until"
	FieldLarger Field = "larger"
)

// Error is a filter value that can't be used.
type Error struct {
	Field   Field
	Message string
}

func (e *Error) Error() string { return e.Message }

// Parse checks in and returns the filters it asks for.
func Parse(in Input) (imap.SearchFilters, *Error) {
	f := imap.SearchFilters{Unread: in.Unread, Flagged: in.Flagged, Attachments: in.Attachments}

	var bad *Error
	if f.From, bad = text(FieldFrom, in.From); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.To, bad = text(FieldTo, in.To); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.Since, bad = day(FieldSince, in.Since); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.Until, bad = day(FieldUntil, in.Until); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && f.Since.After(f.Until) {
		return imap.SearchFilters{}, &Error{Field: FieldUntil, Message: "until must not be before since"}
	}

	if in.Larger != "" {
		mb, err := strconv.ParseUint(in.Larger, 10, 16)
		if err != nil || mb < 1 || mb > MaxLargerMB {
			return imap.SearchFilters{}, &Error{Field: FieldLarger, Message: fmt.Sprintf("larger must be a whole number of megabytes from 1 to %d", MaxLargerMB)}
		}
		f.LargerBytes = int64(mb) << 20
	}
	return f, nil
}

// text checks a text filter: at most MaxText characters of valid UTF-8 with
// no control characters, which have no place in an address or name and
// could break the IMAP command.
func text(name Field, v string) (string, *Error) {
	if v == "" {
		return "", nil
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > MaxText {
		return "", &Error{Field: name, Message: fmt.Sprintf("%s must be at most %d characters", name, MaxText)}
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return "", &Error{Field: name, Message: string(name) + " must not contain control characters"}
		}
	}
	return v, nil
}

// day reads a YYYY-MM-DD day; it must be a real date.
func day(name Field, v string) (time.Time, *Error) {
	if v == "" {
		return time.Time{}, nil
	}
	d, err := time.Parse(DateLayout, v)
	if err != nil {
		return time.Time{}, &Error{Field: name, Message: string(name) + " must be a date as YYYY-MM-DD"}
	}
	return d, nil
}
