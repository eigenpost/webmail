package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav/caldav"
)

// Limits on an imported file.
const (
	MaxImportBytes  = 5 << 20
	MaxImportEvents = 5000
)

// ErrTooManyEvents reports an imported file with more than MaxImportEvents events.
var ErrTooManyEvents = errors.New("calendar: too many events in the file")

// Reasons an imported event wasn't written.
const (
	ImportNotAnEvent = "not_an_event"
	ImportInvalid    = "invalid"
	ImportRefused    = "refused"
)

// ImportResult is what an import did.
type ImportResult struct {
	Added   int             `json:"added"`
	Updated int             `json:"updated"`
	Failed  []ImportFailure `json:"failed"`
}

// ImportFailure is one event of the file that wasn't written, and why.
type ImportFailure struct {
	UID    string `json:"uid"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// ReadImport reads an imported file: ErrNotACalendar when it isn't one, ErrTooManyEvents
// when it holds more than MaxImportEvents events.
func ReadImport(body []byte) (*ical.Calendar, error) {
	cal, err := ParseFile(body)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			n++
		}
	}
	if n > MaxImportEvents {
		return nil, ErrTooManyEvents
	}
	return cal, nil
}

// lockImport holds the source's import slot until the returned func is called: one import
// at a time per source, so two can't race to add the same events.
func (s *Service) lockImport(ctx context.Context, id string) (func(), error) {
	s.mu.Lock()
	slot := s.importing[id]
	if slot == nil {
		slot = make(chan struct{}, 1)
		s.importing[id] = slot
	}
	s.mu.Unlock()
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// safeName matches a UID that can name its object on the server as it is.
var safeName = regexp.MustCompile(`^[A-Za-z0-9@._-]{1,200}$`)

// Import writes each event of cal, its master with its exceptions, into the calendar with
// id: one already there with the same UID is replaced, others are added. Each is written
// like any change, marked so the server mails no one, and the file's METHOD is dropped.
// Tasks, events that don't read, and ones the server refuses are listed in Failed.
func (c *Client) Import(ctx context.Context, id string, cal *ical.Calendar) (ImportResult, error) {
	list, err := c.list(ctx)
	if err != nil {
		return ImportResult{}, err
	}
	target, err := find(list, id)
	if err != nil {
		return ImportResult{}, err
	}
	if target.ReadOnly {
		return ImportResult{}, ErrReadOnly
	}
	unlock, err := c.s.lockImport(ctx, c.accountID)
	if err != nil {
		return ImportResult{}, err
	}
	defer unlock()
	existing, err := c.uids(ctx, target)
	if err != nil {
		return ImportResult{}, err
	}
	result := ImportResult{Failed: []ImportFailure{}}
	objects, loose := splitObjects(cal)
	for _, comp := range loose {
		reason := ImportNotAnEvent
		if comp.Name == ical.CompEvent {
			reason = ImportInvalid
		}
		result.Failed = append(result.Failed, ImportFailure{Title: text(comp, ical.PropSummary), Reason: reason})
	}
	for _, o := range objects {
		fail := func(reason string) {
			result.Failed = append(result.Failed, ImportFailure{UID: o.uid, Title: o.title(), Reason: reason})
		}
		if !o.onlyEvents() {
			fail(ImportNotAnEvent)
			continue
		}
		obj := o.calendar(cal)
		if !readable(obj) {
			fail(ImportInvalid)
			continue
		}
		p, replace := existing[o.uid]
		opts := &caldav.PutCalendarObjectOptions{}
		if !replace {
			name := o.uid
			if !safeName.MatchString(name) {
				name = newUID()
			}
			p = target.path + name + ".ics"
			opts.IfNoneMatch = "*"
		}
		_, err := c.write(ctx, p, obj, opts)
		if err != nil && !replace && statusOf(err) == http.StatusPreconditionFailed {
			// Another object already has that name: the event gets a new one.
			p = target.path + newUID() + ".ics"
			_, err = c.write(ctx, p, obj, opts)
		}
		switch code := statusOf(err); {
		case err == nil && replace:
			result.Updated++
		case err == nil:
			result.Added++
			existing[o.uid] = p
		case code == http.StatusUnauthorized:
			return result, unavailable(err)
		case code != 0:
			fail(ImportRefused)
		default:
			// The server stopped answering: what's written stays, the rest isn't tried.
			return result, c.fail(err, true)
		}
	}
	return result, nil
}

// readable reports whether every event of obj has times Eigenpost can read, and its repeats
// expand: what a calendar would show.
func readable(obj *ical.Calendar) bool {
	s, err := readSeries(obj)
	if err != nil {
		return false
	}
	for _, comp := range append([]*ical.Component{s.master}, s.exceptions...) {
		if comp == nil {
			continue
		}
		if _, _, err := span(comp, obj); err != nil {
			return false
		}
	}
	if s.master != nil && s.repeating() {
		start, _, err := span(s.master, obj)
		if err != nil {
			return false
		}
		if _, err := s.recurrence(start); err != nil {
			return false
		}
	}
	return true
}

// uids maps the UID of each event in cal to its object's path.
func (c *Client) uids(ctx context.Context, cal Calendar) (map[string]string, error) {
	objects, err := c.dav.QueryCalendar(ctx, cal.path, &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, Comps: []caldav.CalendarCompRequest{{Name: ical.CompEvent, Props: []string{ical.PropUID}}}},
		CompFilter:  caldav.CompFilter{Name: ical.CompCalendar, Comps: []caldav.CompFilter{{Name: ical.CompEvent}}},
	})
	if err != nil {
		return nil, c.fail(err, false)
	}
	out := map[string]string{}
	for _, o := range objects {
		if o.Data == nil {
			continue
		}
		for _, comp := range o.Data.Children {
			if uid := text(comp, ical.PropUID); comp.Name == ical.CompEvent && uid != "" {
				out[uid] = o.Path
				break
			}
		}
	}
	return out, nil
}

// Export is every object of the calendar with id as one file, time zones kept once each.
func (c *Client) Export(ctx context.Context, id string) (Calendar, *ical.Calendar, error) {
	list, err := c.list(ctx)
	if err != nil {
		return Calendar{}, nil, err
	}
	cal, err := find(list, id)
	if err != nil {
		return Calendar{}, nil, err
	}
	objects, err := c.dav.QueryCalendar(ctx, cal.path, &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true},
		CompFilter:  caldav.CompFilter{Name: ical.CompCalendar},
	})
	if err != nil {
		return Calendar{}, nil, c.fail(err, false)
	}
	out := ical.NewCalendar()
	out.Props.SetText(ical.PropVersion, "2.0")
	out.Props.SetText(ical.PropProductID, productID)
	// Apple's and Google's apps name the calendar a file makes from this.
	out.Props.SetText("X-WR-CALNAME", cal.Name)
	zones := map[string]bool{}
	var tz, rest []*ical.Component
	for _, o := range objects {
		if o.Data == nil {
			continue
		}
		for _, comp := range o.Data.Children {
			if comp.Name != ical.CompTimezone {
				rest = append(rest, comp)
				continue
			}
			if id := text(comp, ical.PropTimezoneID); !zones[id] {
				zones[id] = true
				tz = append(tz, comp)
			}
		}
	}
	out.Children = append(tz, rest...)
	return cal, out, nil
}

// ExportName is the file name an exported calendar gets: its name, without what a file
// name can't hold.
func ExportName(cal Calendar) string {
	name := strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(cal.Name))
	if name == "" {
		name = DefaultName
	}
	return fmt.Sprintf("%s.ics", name)
}
