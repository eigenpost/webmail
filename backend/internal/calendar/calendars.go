package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrLastCalendar reports deleting the account's last calendar Eigenpost can write to: new
// events and accepted invitations would have nowhere to go.
var ErrLastCalendar = errors.New("calendar: the account's last writable calendar")

// ErrCalendarKept reports a calendar the server won't delete. Stalwart keeps each account's
// default calendar; the person is told that rather than that the server is unavailable.
var ErrCalendarKept = errors.New("calendar: the server keeps this calendar")

// MaxNameLength is the longest a calendar's name may be, in characters.
const MaxNameLength = 100

// writtenColors is how each colour is stored as Apple's calendar-color, which phones read.
var writtenColors = map[string]string{
	"blue":   "#3B82F6",
	"green":  "#16A34A",
	"red":    "#DC2626",
	"orange": "#EA580C",
	"yellow": "#CA8A04",
	"purple": "#9333EA",
	"pink":   "#DB2777",
	"teal":   "#0D9488",
}

// ColorOf reads a stored calendar-color as the nearest of Colors by RGB distance: #RRGGBB
// or #RRGGBBAA, the alpha ignored. Anything else, or nothing, is nil.
func ColorOf(stored string) *string {
	rgb, ok := parseHex(strings.TrimSpace(stored))
	if !ok {
		return nil
	}
	best, bestDistance := "", -1
	// Colors' order breaks ties, so the answer never depends on map order.
	for _, name := range Colors {
		c, _ := parseHex(writtenColors[name])
		d := 0
		for i := range rgb {
			diff := rgb[i] - c[i]
			d += diff * diff
		}
		if bestDistance < 0 || d < bestDistance {
			best, bestDistance = name, d
		}
	}
	return &best
}

// parseHex reads #RRGGBB or #RRGGBBAA into red, green and blue.
func parseHex(s string) ([3]int, bool) {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return [3]int{}, false
	}
	var rgb [3]int
	for i := range rgb {
		v, err := strconv.ParseUint(s[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return [3]int{}, false
		}
		rgb[i] = int(v)
	}
	if len(s) == 9 {
		if _, err := strconv.ParseUint(s[7:9], 16, 8); err != nil {
			return [3]int{}, false
		}
	}
	return rgb, true
}

// Sync is what a phone's calendar app needs to reach the account's calendars: the CalDAV
// address a phone reaches (Account.PhoneURL, else the one Eigenpost uses) and the account's
// sign-in name. The password is the mail one.
type Sync struct {
	URL      string `json:"url"`
	Username string `json:"username"`
}

// Sync returns where a phone finds the account's calendars.
func (c *Client) Sync() Sync { return c.sync }

// PhoneURL is where a phone reaches the calendars of a server Eigenpost reaches at private, an
// address on the private network such as http://mox:1080/dav/cal/ that no phone can reach.
// The server answers CalDAV on its public HTTPS listener too, at its mail host, so the
// address is https://, host on the default port, then private's path. "" when private
// doesn't read or host is empty.
func PhoneURL(private, host string) string {
	u, err := url.Parse(private)
	host = strings.TrimSpace(host)
	if err != nil || host == "" {
		return ""
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	return (&url.URL{Scheme: "https", Host: urlHost(host), Path: path}).String()
}

// checkName trims a calendar's name and checks its length.
func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > MaxNameLength {
		return "", &FieldError{Field: "name", Reason: fmt.Sprintf("must be 1 to %d characters", MaxNameLength)}
	}
	return name, nil
}

// checkColor returns color lower-cased when it's one of Colors; nil stays nil.
func checkColor(color *string) (*string, error) {
	if color == nil {
		return nil, nil
	}
	known := knownColor(*color)
	if known == "" {
		return nil, &FieldError{Field: "color", Reason: "must be null or one of " + strings.Join(Colors, ", ")}
	}
	return &known, nil
}

// escaped is s as XML text.
func escaped(s string) (string, error) {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return "", err
	}
	return b.String(), nil
}

// refused turns an error from a calendar change into the package's: a server that answered
// but refused is unavailable for this change, without forgetting what discovery found.
func (c *Client) refused(err error) error {
	if statusOf(err) != 0 {
		return unavailable(err)
	}
	return c.fail(err, false)
}

// makeCalendar makes a calendar that holds events only, so a phone doesn't offer it for
// tasks, and returns its path. color, when not nil, is one of Colors.
func (c *Client) makeCalendar(ctx context.Context, name string, color *string) (string, error) {
	p := c.home + newUID() + "/"
	text, err := escaped(name)
	if err != nil {
		return "", err
	}
	props := `<D:displayname>` + text + `</D:displayname><C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`
	if color != nil {
		props += `<A:calendar-color>` + writtenColors[*color] + `</A:calendar-color>`
	}
	body := `<?xml version="1.0" encoding="utf-8"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/"><D:set><D:prop>` + props + `</D:prop></D:set></C:mkcalendar>`
	resp, err := c.send(ctx, "MKCALENDAR", p, body)
	if err != nil {
		return "", c.refused(err)
	}
	if err := resp.Body.Close(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return p, nil
}

// CreateCalendar makes a calendar for events named name, in color when not nil. A
// *FieldError reports a name or colour that fails validation.
func (c *Client) CreateCalendar(ctx context.Context, name string, color *string) (Calendar, error) {
	if c.managed != "" {
		return Calendar{}, ErrManagedElsewhere
	}
	name, err := checkName(name)
	if err != nil {
		return Calendar{}, err
	}
	if color, err = checkColor(color); err != nil {
		return Calendar{}, err
	}
	p, err := c.makeCalendar(ctx, name, color)
	if err != nil {
		return Calendar{}, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Calendar{}, err
	}
	if cal, err := find(list, encodeID(p)); err == nil {
		return cal, nil
	}
	// A server that lists a new calendar a moment late still made it.
	return Calendar{ID: encodeID(p), AccountID: c.accountID, Name: name, Color: color, path: p}, nil
}

// CalendarChange is a rename, a recolour or both. With ColorSet, Color is the new colour,
// nil to remove it; without, the colour stays.
type CalendarChange struct {
	Name     *string
	Color    *string
	ColorSet bool
}

// UpdateCalendar renames or recolours the calendar with id and returns it as it is now. A
// *FieldError reports a change that fails validation; ErrReadOnly a calendar the server
// keeps read-only.
func (c *Client) UpdateCalendar(ctx context.Context, id string, change CalendarChange) (Calendar, error) {
	if c.managed != "" {
		return Calendar{}, ErrManagedElsewhere
	}
	if change.Name == nil && !change.ColorSet {
		return Calendar{}, &FieldError{Field: "name", Reason: "name or color is needed"}
	}
	var name string
	if change.Name != nil {
		checked, err := checkName(*change.Name)
		if err != nil {
			return Calendar{}, err
		}
		name = checked
	}
	color, err := checkColor(change.Color)
	if err != nil {
		return Calendar{}, err
	}
	list, err := c.list(ctx)
	if err != nil {
		return Calendar{}, err
	}
	cal, err := find(list, id)
	if err != nil {
		return Calendar{}, err
	}
	if cal.ReadOnly {
		return Calendar{}, ErrReadOnly
	}
	set, remove := "", ""
	if change.Name != nil {
		text, err := escaped(name)
		if err != nil {
			return Calendar{}, err
		}
		set += `<D:displayname>` + text + `</D:displayname>`
	}
	if change.ColorSet && color != nil {
		set += `<A:calendar-color>` + writtenColors[*color] + `</A:calendar-color>`
	}
	if change.ColorSet && color == nil {
		remove = `<D:remove><D:prop><A:calendar-color/></D:prop></D:remove>`
	}
	if set != "" {
		set = `<D:set><D:prop>` + set + `</D:prop></D:set>`
	}
	body := `<?xml version="1.0" encoding="utf-8"?><D:propertyupdate xmlns:D="DAV:" xmlns:A="http://apple.com/ns/ical/">` + set + remove + `</D:propertyupdate>`
	if err := c.proppatch(ctx, cal.path, body); err != nil {
		return Calendar{}, err
	}
	if list, err = c.list(ctx); err != nil {
		return Calendar{}, err
	}
	return find(list, id)
}

// multistatus is the part of a PROPPATCH answer Eigenpost reads: each property's status.
type multistatus struct {
	Responses []struct {
		Status    string `xml:"status"`
		Propstats []struct {
			Status string `xml:"status"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// proppatch sends a PROPPATCH to p. The server answers each property apart, inside a 207, so
// a refused property is read from there.
func (c *Client) proppatch(ctx context.Context, p, body string) error {
	resp, err := c.send(ctx, "PROPPATCH", p, body)
	if err != nil {
		return c.refused(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil
	}
	var ms multistatus
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&ms); err != nil {
		return fmt.Errorf("%w: the change's answer doesn't read: %v", ErrUnavailable, err)
	}
	for _, r := range ms.Responses {
		statuses := []string{r.Status}
		for _, ps := range r.Propstats {
			statuses = append(statuses, ps.Status)
		}
		for _, s := range statuses {
			if code := statusCode(s); code != 0 && (code < 200 || code > 299) {
				return fmt.Errorf("%w: the server refused the change: %s", ErrUnavailable, strings.TrimSpace(s))
			}
		}
	}
	return nil
}

// statusCode reads the code from a status line such as "HTTP/1.1 403 Forbidden", 0 when
// there is none.
func statusCode(line string) int {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0
	}
	return code
}

// DeleteCalendar deletes the calendar with id; the server deletes its events with it. It
// refuses a read-only calendar (ErrReadOnly) and the account's last writable one
// (ErrLastCalendar).
func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	if c.managed != "" {
		return ErrManagedElsewhere
	}
	list, err := c.list(ctx)
	if err != nil {
		return err
	}
	cal, err := find(list, id)
	if err != nil {
		return err
	}
	if cal.ReadOnly {
		return ErrReadOnly
	}
	writable := 0
	for _, other := range list {
		if !other.ReadOnly {
			writable++
		}
	}
	if writable <= 1 {
		return ErrLastCalendar
	}
	if err := c.dav.RemoveAll(ctx, cal.path, nil); err != nil {
		switch statusOf(err) {
		case http.StatusNotFound, http.StatusGone:
			return fmt.Errorf("%w: %v", ErrNotFound, err)
		case http.StatusForbidden:
			return fmt.Errorf("%w: %v", ErrCalendarKept, err)
		}
		return c.refused(err)
	}
	return nil
}

// CheckName trims a calendar's or subscription's name and checks its length: a *FieldError
// when it's empty or too long.
func CheckName(name string) (string, error) { return checkName(name) }

// CheckColor returns color lower-cased when it's one of Colors, nil staying nil: a
// *FieldError otherwise.
func CheckColor(color *string) (*string, error) { return checkColor(color) }
