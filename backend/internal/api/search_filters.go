package api

import (
	"fmt"
	"net/url"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/imapio/webmail/backend/internal/imap"
)

const (
	// maxSearchFilterText caps the from and to filters, in characters.
	maxSearchFilterText = 200
	// maxSearchFilterLargerMB caps the size filter, in whole megabytes.
	maxSearchFilterLargerMB = 1000
	// searchFilterDate is the since and until format: a calendar day.
	searchFilterDate = "2006-01-02"
)

// searchFilterError is a search filter parameter the request got wrong.
type searchFilterError struct {
	field   string
	message string
}

// parseSearchFilters reads the search filter parameters from q. A toggle
// is on only when its value is exactly "1"; any other value leaves it off,
// as an absent parameter does. An empty text or date parameter is absent
// too.
func parseSearchFilters(q url.Values) (imap.SearchFilters, *searchFilterError) {
	var f imap.SearchFilters
	f.Unread = q.Get("unread") == "1"
	f.Flagged = q.Get("flagged") == "1"
	f.Attachments = q.Get("attachments") == "1"

	var bad *searchFilterError
	if f.From, bad = searchFilterText(q, "from"); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.To, bad = searchFilterText(q, "to"); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.Since, bad = searchFilterDay(q, "since"); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if f.Until, bad = searchFilterDay(q, "until"); bad != nil {
		return imap.SearchFilters{}, bad
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && f.Since.After(f.Until) {
		return imap.SearchFilters{}, &searchFilterError{field: "until", message: "until must not be before since"}
	}

	if v := q.Get("larger"); v != "" {
		mb, err := strconv.ParseUint(v, 10, 16)
		if err != nil || mb < 1 || mb > maxSearchFilterLargerMB {
			return imap.SearchFilters{}, &searchFilterError{field: "larger", message: fmt.Sprintf("larger must be a whole number of megabytes from 1 to %d", maxSearchFilterLargerMB)}
		}
		f.LargerBytes = int64(mb) << 20
	}
	return f, nil
}

// searchFilterText reads a text filter: at most maxSearchFilterText
// characters of valid UTF-8 with no control characters, which have no
// place in an address or name and could break the IMAP command.
func searchFilterText(q url.Values, name string) (string, *searchFilterError) {
	v := q.Get(name)
	if v == "" {
		return "", nil
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxSearchFilterText {
		return "", &searchFilterError{field: name, message: fmt.Sprintf("%s must be at most %d characters", name, maxSearchFilterText)}
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return "", &searchFilterError{field: name, message: name + " must not contain control characters"}
		}
	}
	return v, nil
}

// searchFilterDay reads a YYYY-MM-DD day; it must be a real date.
func searchFilterDay(q url.Values, name string) (time.Time, *searchFilterError) {
	v := q.Get(name)
	if v == "" {
		return time.Time{}, nil
	}
	day, err := time.Parse(searchFilterDate, v)
	if err != nil {
		return time.Time{}, &searchFilterError{field: name, message: name + " must be a date as YYYY-MM-DD"}
	}
	return day, nil
}
