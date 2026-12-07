package calendar

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"

	// The time zone database is built in, so events read the same wherever
	// Eigenpost runs, even on an image without one.
	_ "time/tzdata"
)

const (
	dateLayout     = "20060102"
	localLayout    = "20060102T150405"
	utcLayout      = "20060102T150405Z"
	apiDateLayout  = "2006-01-02"
	maxRepeatSteps = 100000
)

// allDaySlack widens an all-day event's day on both sides when matching a range: a date has
// no time zone, and the range is asked for in the person's own.
const allDaySlack = 14 * time.Hour

// eventTime is a date or time read from, or written to, an event.
type eventTime struct {
	// t is the instant; for a date, midnight UTC of that date.
	t      time.Time
	allDay bool
	// zone is the IANA zone the time is written in; nil for UTC, floating times and dates.
	zone *time.Location
}

// local is t on the wall clock it was written for.
func (e eventTime) local() time.Time {
	if e.zone != nil && !e.allDay {
		return e.t.In(e.zone)
	}
	return e.t.UTC()
}

// day counts whole days since 1970 for e's date on its own wall clock.
func (e eventTime) day() int64 {
	l := e.local()
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// apiString is e in the form the contract gives times: a date, or RFC 3339 in UTC.
func (e eventTime) apiString() string {
	if e.allDay {
		return e.t.UTC().Format(apiDateLayout)
	}
	return e.t.UTC().Format(time.RFC3339)
}

// zoneName is e's IANA zone, nil for dates and times without one.
func (e eventTime) zoneName() *string {
	if e.allDay || e.zone == nil {
		return nil
	}
	name := e.zone.String()
	return &name
}

// readTimes reads a date or time property, which may hold several values (EXDATE, RDATE).
func readTimes(p *ical.Prop, cal *ical.Calendar) ([]eventTime, error) {
	var out []eventTime
	for _, value := range strings.Split(p.Value, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		t, err := parseTime(value, p.Params, cal)
		if err != nil {
			return nil, fmt.Errorf("calendar: %s: %w", p.Name, err)
		}
		out = append(out, t)
	}
	return out, nil
}

// readTime reads a single date or time property.
func readTime(p *ical.Prop, cal *ical.Calendar) (eventTime, error) {
	times, err := readTimes(p, cal)
	if err != nil {
		return eventTime{}, err
	}
	if len(times) != 1 {
		return eventTime{}, fmt.Errorf("calendar: %s holds %d values", p.Name, len(times))
	}
	return times[0], nil
}

func parseTime(value string, params ical.Params, cal *ical.Calendar) (eventTime, error) {
	if strings.EqualFold(params.Get(ical.ParamValue), string(ical.ValueDate)) || len(value) == len(dateLayout) {
		t, err := time.ParseInLocation(dateLayout, value, time.UTC)
		if err != nil {
			return eventTime{}, err
		}
		return eventTime{t: t, allDay: true}, nil
	}
	if strings.HasSuffix(value, "Z") {
		t, err := time.ParseInLocation(utcLayout, value, time.UTC)
		if err != nil {
			return eventTime{}, err
		}
		return eventTime{t: t}, nil
	}
	// A time without a zone floats; Eigenpost reads it as UTC.
	var zone *time.Location
	if tzid := params.Get(ical.ParamTimezoneID); tzid != "" {
		zone = findZone(tzid, cal)
	}
	loc := time.UTC
	if zone != nil {
		loc = zone
	}
	t, err := time.ParseInLocation(localLayout, value, loc)
	if err != nil {
		return eventTime{}, err
	}
	return eventTime{t: t.UTC(), zone: zone}, nil
}

// findZone turns a TZID into a time zone: an IANA name, one behind a writer's prefix (such as
// /mozilla.org/20050126_1/Europe/Paris), or the IANA name the calendar's VTIMEZONE gives. nil
// when none fits; the time is then read as UTC.
func findZone(tzid string, cal *ical.Calendar) *time.Location {
	name := strings.Trim(tzid, `"`)
	if zone := ianaZone(name); zone != nil {
		return zone
	}
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		if zone := ianaZone(strings.Join(parts[i:], "/")); zone != nil {
			return zone
		}
	}
	if cal != nil {
		for _, c := range cal.Children {
			if c.Name != ical.CompTimezone || c.Props.Get(ical.PropTimezoneID) == nil || c.Props.Get(ical.PropTimezoneID).Value != tzid {
				continue
			}
			if p := c.Props.Get("X-LIC-LOCATION"); p != nil {
				return ianaZone(p.Value)
			}
		}
	}
	return nil
}

// ianaZone loads an IANA zone; UTC and anything unknown give nil, so times in UTC are written
// as UTC rather than with a TZID.
func ianaZone(name string) *time.Location {
	if name == "" || name == "Local" {
		return nil
	}
	zone, err := time.LoadLocation(name)
	if err != nil || zone == time.UTC || zone.String() == "UTC" {
		return nil
	}
	return zone
}

// span reads a component's start and exclusive end. Without an end, a timed event lasts an
// hour and an all-day one a day.
func span(comp *ical.Component, cal *ical.Calendar) (eventTime, eventTime, error) {
	p := comp.Props.Get(ical.PropDateTimeStart)
	if p == nil {
		return eventTime{}, eventTime{}, fmt.Errorf("calendar: event without DTSTART")
	}
	start, err := readTime(p, cal)
	if err != nil {
		return eventTime{}, eventTime{}, err
	}
	end := start
	switch {
	case comp.Props.Get(ical.PropDateTimeEnd) != nil:
		end, err = readTime(comp.Props.Get(ical.PropDateTimeEnd), cal)
		if err != nil {
			return eventTime{}, eventTime{}, err
		}
		end.allDay, end.zone = start.allDay, start.zone
	case comp.Props.Get(ical.PropDuration) != nil:
		d, err := comp.Props.Get(ical.PropDuration).Duration()
		if err != nil {
			return eventTime{}, eventTime{}, err
		}
		end.t = start.t.Add(d)
	case start.allDay:
		end.t = start.t.AddDate(0, 0, 1)
	default:
		end.t = start.t.Add(time.Hour)
	}
	if end.t.Before(start.t) {
		end.t = start.t
	}
	return start, end, nil
}

// lasting is an occurrence's end: start plus the series' length, counted in days for
// all-day events so it stays whole days.
func lasting(start, seriesStart, seriesEnd eventTime) eventTime {
	end := start
	if start.allDay {
		end.t = start.t.AddDate(0, 0, int(seriesEnd.day()-seriesStart.day()))
	} else {
		end.t = start.t.Add(seriesEnd.t.Sub(seriesStart.t))
	}
	return end
}

// series is one calendar object's event: the master and its exceptions.
type series struct {
	cal    *ical.Calendar
	master *ical.Component
	// exceptions are the components with a RECURRENCE-ID, in the object's order.
	exceptions []*ical.Component
}

func readSeries(cal *ical.Calendar) (*series, error) {
	s := &series{cal: cal}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			s.exceptions = append(s.exceptions, c)
		} else if s.master == nil {
			s.master = c
		}
	}
	if s.master == nil && len(s.exceptions) == 0 {
		return nil, fmt.Errorf("calendar: object without an event")
	}
	return s, nil
}

// first is the component that speaks for the event: the master, or, for an object holding
// only exceptions (an invitation to one occurrence), the first of them.
func (s *series) first() *ical.Component {
	if s.master != nil {
		return s.master
	}
	return s.exceptions[0]
}

// repeating reports whether the master has a rule or extra dates.
func (s *series) repeating() bool {
	return s.master != nil && (s.master.Props.Get(ical.PropRecurrenceRule) != nil || s.master.Props.Get(ical.PropRecurrenceDates) != nil)
}

// exception returns the exception for the occurrence originally at t, nil for none.
func (s *series) exception(t time.Time) *ical.Component {
	for _, c := range s.exceptions {
		rid, err := readTime(c.Props.Get(ical.PropRecurrenceID), s.cal)
		if err == nil && rid.t.Equal(t) {
			return c
		}
	}
	return nil
}

// recurrence is the master's recurrence set, starting at start.
func (s *series) recurrence(start eventTime) (*rrule.Set, error) {
	loc := time.UTC
	if start.zone != nil && !start.allDay {
		loc = start.zone
	}
	dtstart := start.t.In(loc)
	set := &rrule.Set{}
	if p := s.master.Props.Get(ical.PropRecurrenceRule); p != nil {
		opt, err := rrule.StrToROptionInLocation(p.Value, loc)
		if err != nil {
			return nil, fmt.Errorf("calendar: RRULE: %w", err)
		}
		opt.Dtstart = dtstart
		rule, err := rrule.NewRRule(*opt)
		if err != nil {
			return nil, fmt.Errorf("calendar: RRULE: %w", err)
		}
		set.RRule(rule)
	}
	set.DTStart(dtstart)
	// The start is always the first occurrence, even when the rule wouldn't give it.
	set.RDate(dtstart)
	for _, p := range s.master.Props.Values(ical.PropRecurrenceDates) {
		times, err := readTimes(&p, s.cal)
		if err != nil {
			// A period (RDATE;VALUE=PERIOD) isn't a time; it is left out.
			continue
		}
		for _, t := range times {
			set.RDate(t.t.In(loc))
		}
	}
	for _, p := range s.master.Props.Values(ical.PropExceptionDates) {
		times, err := readTimes(&p, s.cal)
		if err != nil {
			return nil, err
		}
		for _, t := range times {
			set.ExDate(t.t.In(loc))
		}
	}
	return set, nil
}

// isOccurrence reports whether the series has an occurrence originally at t.
func (s *series) isOccurrence(t time.Time) (bool, error) {
	if s.exception(t) != nil {
		return true, nil
	}
	if !s.repeating() {
		return false, nil
	}
	start, _, err := span(s.master, s.cal)
	if err != nil {
		return false, err
	}
	set, err := s.recurrence(start)
	if err != nil {
		return false, err
	}
	next := set.Iterator()
	for i := 0; i < maxRepeatSteps; i++ {
		o, ok := next()
		if !ok || o.After(t) {
			return false, nil
		}
		if o.Equal(t) {
			return true, nil
		}
	}
	return false, nil
}

// occurrence is one time an event takes place.
type occurrence struct {
	start, end eventTime
	// recurrenceID is the occurrence's original start, nil for a single event.
	recurrenceID *eventTime
	// comp holds its details: the master, or the exception that changed it.
	comp *ical.Component
}

// overlaps reports whether an occurrence from start to end touches [from, to).
func overlaps(start, end eventTime, from, to time.Time) bool {
	s, e := start.t, end.t
	if start.allDay {
		s, e = s.Add(-allDaySlack), e.Add(allDaySlack)
	}
	if !e.After(s) {
		return !s.Before(from) && s.Before(to)
	}
	return s.Before(to) && e.After(from)
}

// expand returns every occurrence of the object's event that overlaps [from, to), sorted
// by start. Cancelled exceptions are left out.
func expand(cal *ical.Calendar, from, to time.Time) ([]occurrence, error) {
	s, err := readSeries(cal)
	if err != nil {
		return nil, err
	}
	return s.expand(from, to)
}

func (s *series) expand(from, to time.Time) ([]occurrence, error) {
	cal := s.cal
	var out []occurrence
	if s.master != nil {
		start, end, err := span(s.master, cal)
		if err != nil {
			return nil, err
		}
		if !s.repeating() {
			if overlaps(start, end, from, to) {
				out = append(out, occurrence{start: start, end: end, comp: s.master})
			}
		} else {
			set, err := s.recurrence(start)
			if err != nil {
				return nil, err
			}
			length := end.t.Sub(start.t)
			low, high := from.Add(-length-allDaySlack), to.Add(allDaySlack)
			next := set.Iterator()
			for i := 0; i < maxRepeatSteps; i++ {
				t, ok := next()
				if !ok || !t.Before(high) {
					break
				}
				if t.Before(low) || s.exception(t) != nil {
					continue
				}
				o := eventTime{t: t.UTC(), allDay: start.allDay, zone: start.zone}
				oEnd := lasting(o, start, end)
				if overlaps(o, oEnd, from, to) {
					rid := o
					out = append(out, occurrence{start: o, end: oEnd, recurrenceID: &rid, comp: s.master})
				}
			}
		}
	}
	for _, c := range s.exceptions {
		if status := c.Props.Get(ical.PropStatus); status != nil && strings.EqualFold(status.Value, string(ical.EventCancelled)) {
			continue
		}
		start, end, err := span(c, cal)
		if err != nil {
			return nil, err
		}
		rid, err := readTime(c.Props.Get(ical.PropRecurrenceID), cal)
		if err != nil {
			return nil, err
		}
		if overlaps(start, end, from, to) {
			out = append(out, occurrence{start: start, end: end, recurrenceID: &rid, comp: c})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].start.t.Before(out[j].start.t) })
	return out, nil
}

// Frequencies Eigenpost can edit.
var frequencies = map[string]string{"DAILY": "daily", "WEEKLY": "weekly", "MONTHLY": "monthly", "YEARLY": "yearly"}

// repeatOf reads how a master repeats: nil when it doesn't, Custom for what Eigenpost can't edit.
func repeatOf(master *ical.Component, start eventTime, cal *ical.Calendar) *Repeat {
	rules := master.Props.Values(ical.PropRecurrenceRule)
	extra := len(master.Props.Values(ical.PropRecurrenceDates)) > 0
	switch {
	case len(rules) == 0 && !extra:
		return nil
	case len(rules) != 1 || extra:
		return &Repeat{Custom: true}
	}
	return parseRule(rules[0].Value, start, cal)
}

// parseRule reads one RRULE. A part that only restates the start (BYDAY of its weekday on a
// weekly rule, BYMONTHDAY of its day, BYMONTH of its month) keeps the rule editable; any
// other BY part, a frequency below a day, or a rule that breaks RFC 5545 makes it custom.
func parseRule(value string, start eventTime, cal *ical.Calendar) *Repeat {
	custom := &Repeat{Custom: true}
	r := &Repeat{Interval: 1}
	local := start.local()
	hasUntil, hasCount := false, false
	byDay, byMonthDay, byMonth := false, false, false
	for _, part := range strings.Split(value, ";") {
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return custom
		}
		key, val = strings.ToUpper(strings.TrimSpace(key)), strings.TrimSpace(val)
		switch key {
		case "FREQ":
			freq, ok := frequencies[strings.ToUpper(val)]
			if !ok {
				return custom
			}
			r.Freq = freq
		case "INTERVAL":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 999 {
				return custom
			}
			r.Interval = n
		case "COUNT":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 999 {
				return custom
			}
			r.Count, hasCount = n, true
		case "UNTIL":
			until, err := parseTime(val, ical.Params{}, cal)
			if err != nil {
				return custom
			}
			if !until.allDay && start.zone != nil {
				until.zone = start.zone
			}
			r.Until, hasUntil = until.local().Format(apiDateLayout), true
		case "WKST":
		case "BYDAY":
			byDay = strings.EqualFold(val, weekdayCode(local.Weekday()))
			if !byDay {
				return custom
			}
		case "BYMONTHDAY":
			byMonthDay = val == strconv.Itoa(local.Day())
			if !byMonthDay {
				return custom
			}
		case "BYMONTH":
			byMonth = val == strconv.Itoa(int(local.Month()))
			if !byMonth {
				return custom
			}
		default:
			return custom
		}
	}
	switch {
	case r.Freq == "", hasUntil && hasCount,
		byDay && r.Freq != "weekly",
		byMonthDay && r.Freq != "monthly" && r.Freq != "yearly",
		byMonth && r.Freq != "yearly":
		return custom
	}
	return r
}

var weekdayCodes = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

func weekdayCode(d time.Weekday) string { return weekdayCodes[d] }

// ruleString writes an editable repeat as an RRULE for an event starting at start. An end
// date becomes the end of that day on the event's own clock, as a date for all-day events.
func ruleString(freq string, interval, count int, until string, start eventTime) (string, error) {
	var b strings.Builder
	b.WriteString("FREQ=" + strings.ToUpper(freq))
	if interval > 1 {
		b.WriteString(";INTERVAL=" + strconv.Itoa(interval))
	}
	if count > 0 {
		b.WriteString(";COUNT=" + strconv.Itoa(count))
	}
	if until != "" {
		day, err := time.Parse(apiDateLayout, until)
		if err != nil {
			return "", err
		}
		if start.allDay {
			b.WriteString(";UNTIL=" + day.Format(dateLayout))
		} else {
			loc := time.UTC
			if start.zone != nil {
				loc = start.zone
			}
			end := time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 0, loc)
			b.WriteString(";UNTIL=" + end.UTC().Format(utcLayout))
		}
	}
	return b.String(), nil
}
