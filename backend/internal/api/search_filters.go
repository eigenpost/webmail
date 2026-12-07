package api

import (
	"net/url"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/searchfilter"
)

// searchFilterError is a search filter parameter the request got wrong.
type searchFilterError struct {
	field   string
	message string
}

// parseSearchFilters reads the search filter parameters from q. A toggle
// is on only when its value is exactly "1"; any other value leaves it off,
// as an absent parameter does. An empty text or date parameter is absent
// too. The checks themselves are searchfilter's, which the assistant tools
// share.
func parseSearchFilters(q url.Values) (imap.SearchFilters, *searchFilterError) {
	f, bad := searchfilter.Parse(searchfilter.Input{
		Unread:      q.Get("unread") == "1",
		Flagged:     q.Get("flagged") == "1",
		Attachments: q.Get("attachments") == "1",
		From:        q.Get("from"),
		To:          q.Get("to"),
		Since:       q.Get("since"),
		Until:       q.Get("until"),
		Larger:      q.Get("larger"),
	})
	if bad != nil {
		return imap.SearchFilters{}, &searchFilterError{field: string(bad.Field), message: bad.Message}
	}
	return f, nil
}
