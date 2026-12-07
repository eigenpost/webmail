package calendar

import (
	"crypto/rand"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"
)

// Limits on what an event may hold.
const (
	maxTitle        = 500
	maxLocation     = 500
	maxNotes        = 10000
	maxReminder     = 40320
	maxAttendees    = 100
	maxRepeatNumber = 999
)

// productID names Eigenpost as the writer of the objects it makes.
const productID = "-//Eigenpost//Calendar//EN"

// Draft is an event as a person writes it: the body of a create or a change.
type Draft struct {
	CalendarID      string       `json:"calendarId"`
	Title           string       `json:"title"`
	Start           string       `json:"start"`
	End             string       `json:"end"`
	AllDay          bool         `json:"allDay"`
	TimeZone        *string      `json:"timeZone"`
	Location        string       `json:"location"`
	Color           *string      `json:"color"`
	Notes           string       `json:"notes"`
	ReminderMinutes *int         `json:"reminderMinutes"`
	Repeat          *RepeatInput `json:"repeat"`
	Attendees       []Attendee   `json:"attendees"`
	// ETag is the copy a change is based on; empty for a create.
	ETag string `json:"etag"`
}

// RepeatInput is a draft's repeat, with what was left out told apart from zero.
type RepeatInput struct {
	Freq     string  `json:"freq"`
	Interval *int    `json:"interval"`
	Until    *string `json:"until"`
	Count    *int    `json:"count"`
	Custom   bool    `json:"custom"`
}

// checked is a draft that passed validation.
type checked struct {
	title, location, notes string
	// color is one of Colors, or "" for none.
	color      string
	start, end eventTime
	reminder   *int
	// repeat is nil for none; custom keeps the rule the event has.
	repeat    *Repeat
	attendees []Attendee
}

// check validates d as the contract lists; the error is a *FieldError.
func (d Draft) check() (checked, error) {
	c := checked{title: strings.TrimSpace(d.Title), location: d.Location, notes: d.Notes, reminder: d.ReminderMinutes}
	if strings.TrimSpace(d.CalendarID) == "" {
		return checked{}, &FieldError{Field: "calendarId", Reason: "required"}
	}
	if c.title == "" || utf8.RuneCountInString(c.title) > maxTitle {
		return checked{}, &FieldError{Field: "title", Reason: "must be 1 to 500 characters"}
	}
	var zone *time.Location
	if d.TimeZone != nil && *d.TimeZone != "" && !d.AllDay {
		name := *d.TimeZone
		loc, err := time.LoadLocation(name)
		if err != nil || name == "Local" {
			return checked{}, &FieldError{Field: "timeZone", Reason: "unknown time zone"}
		}
		zone = ianaZone(loc.String())
	}
	var err error
	if c.start, err = parseDraftTime(d.Start, d.AllDay, zone); err != nil {
		return checked{}, &FieldError{Field: "start", Reason: "doesn't parse"}
	}
	if c.end, err = parseDraftTime(d.End, d.AllDay, zone); err != nil {
		return checked{}, &FieldError{Field: "end", Reason: "doesn't parse"}
	}
	if !c.end.t.After(c.start.t) {
		return checked{}, &FieldError{Field: "end", Reason: "must be after start"}
	}
	if utf8.RuneCountInString(d.Location) > maxLocation {
		return checked{}, &FieldError{Field: "location", Reason: "over 500 characters"}
	}
	if d.Color != nil {
		if c.color = knownColor(*d.Color); c.color == "" {
			return checked{}, &FieldError{Field: "color", Reason: "not one of the event colours"}
		}
	}
	if utf8.RuneCountInString(d.Notes) > maxNotes {
		return checked{}, &FieldError{Field: "notes", Reason: "over 10,000 characters"}
	}
	if r := d.ReminderMinutes; r != nil && (*r < 0 || *r > maxReminder) {
		return checked{}, &FieldError{Field: "reminderMinutes", Reason: "must be 0 to 40,320"}
	}
	if c.repeat, err = d.Repeat.check(); err != nil {
		return checked{}, err
	}
	if len(d.Attendees) > maxAttendees {
		return checked{}, &FieldError{Field: "attendees", Reason: "more than 100"}
	}
	seen := map[string]bool{}
	for _, a := range d.Attendees {
		address := strings.TrimSpace(a.Address)
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address {
			return checked{}, &FieldError{Field: "attendees", Reason: "not an address"}
		}
		key := strings.ToLower(address)
		if seen[key] {
			continue
		}
		seen[key] = true
		c.attendees = append(c.attendees, Attendee{Address: address, Name: strings.TrimSpace(a.Name), Status: StatusNeedsAction})
	}
	return c, nil
}

func (r *RepeatInput) check() (*Repeat, error) {
	if r == nil {
		return nil, nil
	}
	if r.Custom {
		return &Repeat{Custom: true}, nil
	}
	bad := &FieldError{Field: "repeat", Reason: "not a repeat Eigenpost can write"}
	freq, ok := map[string]string{"daily": "daily", "weekly": "weekly", "monthly": "monthly", "yearly": "yearly"}[r.Freq]
	if !ok {
		return nil, bad
	}
	out := &Repeat{Freq: freq, Interval: 1}
	if r.Interval != nil {
		if *r.Interval < 1 || *r.Interval > maxRepeatNumber {
			return nil, bad
		}
		out.Interval = *r.Interval
	}
	if r.Until != nil && r.Count != nil {
		return nil, bad
	}
	if r.Count != nil {
		if *r.Count < 1 || *r.Count > maxRepeatNumber {
			return nil, bad
		}
		out.Count = *r.Count
	}
	if r.Until != nil {
		if _, err := time.Parse(apiDateLayout, *r.Until); err != nil {
			return nil, bad
		}
		out.Until = *r.Until
	}
	return out, nil
}

// parseDraftTime reads a start or end: a date for an all-day event, else RFC 3339.
func parseDraftTime(value string, allDay bool, zone *time.Location) (eventTime, error) {
	if allDay {
		t, err := time.Parse(apiDateLayout, value)
		if err != nil {
			return eventTime{}, err
		}
		return eventTime{t: t, allDay: true}, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return eventTime{}, err
	}
	return eventTime{t: t.UTC(), zone: zone}, nil
}

// ParseOccurrence reads an occurrence as the contract gives one: a date or RFC 3339.
func ParseOccurrence(value string) (time.Time, error) {
	if t, err := time.Parse(apiDateLayout, value); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// toEvent describes one occurrence. me is the account's own address.
func toEvent(calendarID, eventID, etag string, s *series, o occurrence, me string) Event {
	comp := o.comp
	e := Event{
		CalendarID: calendarID,
		EventID:    eventID,
		ETag:       etag,
		Title:      text(comp, ical.PropSummary),
		Start:      o.start.apiString(),
		End:        o.end.apiString(),
		AllDay:     o.start.allDay,
		TimeZone:   o.start.zoneName(),
		Location:   text(comp, ical.PropLocation),
		Color:      eventColor(comp),
		Notes:      text(comp, ical.PropDescription),
		Attendees:  []Attendee{},
	}
	if o.recurrenceID != nil {
		occ := o.recurrenceID.apiString()
		e.Occurrence = &occ
	}
	e.ReminderMinutes = reminder(comp, o.start, s.cal)
	if s.master != nil {
		if start, _, err := span(s.master, s.cal); err == nil {
			e.Repeat = repeatOf(s.master, start, s.cal)
		}
	}
	for _, p := range comp.Props.Values(ical.PropAttendee) {
		e.Attendees = append(e.Attendees, Attendee{Address: address(p.Value), Name: p.Params.Get(ical.ParamCommonName), Status: status(p.Params.Get(ical.ParamParticipationStatus))})
	}
	if p := comp.Props.Get(ical.PropOrganizer); p != nil && len(e.Attendees) > 0 {
		e.Organizer = &Person{Address: address(p.Value), Name: p.Params.Get(ical.ParamCommonName)}
		if me != "" && !strings.EqualFold(e.Organizer.Address, me) {
			for _, a := range e.Attendees {
				if strings.EqualFold(a.Address, me) {
					answer := a.Status
					e.MyStatus = &answer
					break
				}
			}
		}
	}
	return e
}

// eventColor reads COLOR, nil when there's none Eigenpost draws.
func eventColor(comp *ical.Component) *string {
	if c := knownColor(text(comp, ical.PropColor)); c != "" {
		return &c
	}
	return nil
}

func text(comp *ical.Component, name string) string {
	p := comp.Props.Get(name)
	if p == nil {
		return ""
	}
	v, err := p.Text()
	if err != nil {
		return p.Value
	}
	return v
}

// address strips mailto: from a calendar user address.
func address(value string) string {
	v := strings.TrimSpace(value)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return v
}

func status(partstat string) string {
	switch strings.ToUpper(partstat) {
	case "ACCEPTED":
		return StatusAccepted
	case "TENTATIVE":
		return StatusTentative
	case "DECLINED":
		return StatusDeclined
	default:
		return StatusNeedsAction
	}
}

// reminder is minutes before start of the first display alarm, nil without one.
func reminder(comp *ical.Component, start eventTime, cal *ical.Calendar) *int {
	for _, alarm := range comp.Children {
		if alarm.Name != ical.CompAlarm || !strings.EqualFold(text(alarm, ical.PropAction), "DISPLAY") {
			continue
		}
		trigger := alarm.Props.Get(ical.PropTrigger)
		if trigger == nil || strings.EqualFold(trigger.Params.Get(ical.ParamRelated), "END") {
			continue
		}
		var before time.Duration
		if strings.EqualFold(trigger.Params.Get(ical.ParamValue), string(ical.ValueDateTime)) {
			at, err := readTime(trigger, cal)
			if err != nil {
				continue
			}
			before = start.t.Sub(at.t)
		} else {
			d, err := trigger.Duration()
			if err != nil {
				continue
			}
			before = -d
		}
		if before < 0 {
			continue
		}
		minutes := int(before / time.Minute)
		return &minutes
	}
	return nil
}

// newObject is a calendar object for a new event with uid.
func newObject(uid string, c checked, me string, now time.Time) (*ical.Calendar, error) {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, productID)
	ev := ical.NewComponent(ical.CompEvent)
	ev.Props.SetText(ical.PropUID, uid)
	ev.Props.SetDateTime(ical.PropCreated, now.UTC())
	if err := apply(ev, c, true, me, now); err != nil {
		return nil, err
	}
	if len(c.attendees) > 0 {
		// The first version an invitation goes out with.
		setSequence(ev, 0)
	}
	cal.Children = append(cal.Children, ev)
	return cal, nil
}

// newUID is a fresh event UID, also the object's name on the server.
func newUID() string {
	return strings.ToLower(rand.Text())
}

// apply writes c into comp. withRule writes c's repeat too; an exception has none.
func apply(comp *ical.Component, c checked, withRule bool, me string, now time.Time) error {
	comp.Props.SetText(ical.PropSummary, c.title)
	setOrDelete(comp, ical.PropLocation, c.location)
	setOrDelete(comp, ical.PropDescription, c.notes)
	setOrDelete(comp, ical.PropColor, c.color)
	setTime(comp.Props, ical.PropDateTimeStart, c.start)
	setTime(comp.Props, ical.PropDateTimeEnd, c.end)
	comp.Props.Del(ical.PropDuration)
	if withRule {
		switch {
		case c.repeat == nil:
			comp.Props.Del(ical.PropRecurrenceRule)
			comp.Props.Del(ical.PropRecurrenceDates)
			comp.Props.Del(ical.PropExceptionDates)
		case c.repeat.Custom:
			if comp.Props.Get(ical.PropRecurrenceRule) == nil && comp.Props.Get(ical.PropRecurrenceDates) == nil {
				return &FieldError{Field: "repeat", Reason: "the event has no rule to keep"}
			}
		default:
			rule, err := ruleString(c.repeat.Freq, c.repeat.Interval, c.repeat.Count, c.repeat.Until, c.start)
			if err != nil {
				return &FieldError{Field: "repeat", Reason: "not a repeat Eigenpost can write"}
			}
			p := ical.NewProp(ical.PropRecurrenceRule)
			p.Value = rule
			comp.Props.Set(p)
		}
	}
	setReminder(comp, c.reminder, c.start)
	setAttendees(comp, c.attendees, me)
	comp.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	comp.Props.SetDateTime(ical.PropLastModified, now.UTC())
	// SEQUENCE is the organiser's count of versions, which attendees compare to tell an
	// update from an old copy: only the organiser's side moves it, and an event with guests
	// always carries one.
	if organisedHere(comp, me) {
		if comp.Props.Get(ical.PropSequence) != nil || len(comp.Props.Values(ical.PropAttendee)) > 0 {
			setSequence(comp, sequenceOf(comp)+1)
		}
	}
	return nil
}

// organisedHere reports whether the account writes the event's versions: it has no
// organiser, or the account is it.
func organisedHere(comp *ical.Component, me string) bool {
	org := comp.Props.Get(ical.PropOrganizer)
	return org == nil || (me != "" && strings.EqualFold(address(org.Value), me))
}

// setSequence writes SEQUENCE as the integer it is.
func setSequence(comp *ical.Component, n int) {
	p := ical.NewProp(ical.PropSequence)
	p.Value = strconv.Itoa(n)
	comp.Props.Set(p)
}

// sequenceOf is the component's SEQUENCE, 0 when absent or unreadable. The value is read
// whatever its VALUE parameter says: earlier versions wrote it marked as text.
func sequenceOf(comp *ical.Component) int {
	p := comp.Props.Get(ical.PropSequence)
	if p == nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(p.Value))
	if err != nil {
		return 0
	}
	return n
}

func setOrDelete(comp *ical.Component, name, value string) {
	if value == "" {
		comp.Props.Del(name)
		return
	}
	comp.Props.SetText(name, value)
}

// timeProp writes t as a date, a time in its zone, or a UTC time.
func timeProp(name string, t eventTime) *ical.Prop {
	p := ical.NewProp(name)
	switch {
	case t.allDay:
		p.SetDate(t.t.UTC())
	case t.zone != nil:
		p.Params.Set(ical.ParamTimezoneID, t.zone.String())
		p.Value = t.t.In(t.zone).Format(localLayout)
	default:
		p.Value = t.t.UTC().Format(utcLayout)
	}
	return p
}

func setTime(props ical.Props, name string, t eventTime) {
	props.Set(timeProp(name, t))
}

// setReminder leaves the alarms alone when they already say want; otherwise the display
// alarms are replaced by one at want minutes before start, or none.
func setReminder(comp *ical.Component, want *int, start eventTime) {
	have := reminder(comp, start, nil)
	if (have == nil && want == nil) || (have != nil && want != nil && *have == *want) {
		return
	}
	kept := comp.Children[:0]
	for _, child := range comp.Children {
		if child.Name == ical.CompAlarm && strings.EqualFold(text(child, ical.PropAction), "DISPLAY") {
			continue
		}
		kept = append(kept, child)
	}
	comp.Children = kept
	if want == nil {
		return
	}
	alarm := ical.NewComponent(ical.CompAlarm)
	alarm.Props.SetText(ical.PropAction, "DISPLAY")
	alarm.Props.SetText(ical.PropDescription, "Reminder")
	trigger := ical.NewProp(ical.PropTrigger)
	trigger.SetDuration(-time.Duration(*want) * time.Minute)
	alarm.Props.Set(trigger)
	comp.Children = append(comp.Children, alarm)
}

// setAttendees writes the guest list. Attendees who stay keep what the server holds,
// their answer included; new ones start at NEEDS-ACTION. With guests, the account is the
// organiser. An event someone else organises keeps its guest list.
func setAttendees(comp *ical.Component, list []Attendee, me string) {
	if org := comp.Props.Get(ical.PropOrganizer); org != nil && me != "" && !strings.EqualFold(address(org.Value), me) && len(comp.Props.Values(ical.PropAttendee)) > 0 {
		return
	}
	existing := map[string]ical.Prop{}
	for _, p := range comp.Props.Values(ical.PropAttendee) {
		existing[strings.ToLower(address(p.Value))] = p
	}
	comp.Props.Del(ical.PropAttendee)
	if len(list) == 0 {
		comp.Props.Del(ical.PropOrganizer)
		return
	}
	for _, a := range list {
		p, ok := existing[strings.ToLower(a.Address)]
		if !ok {
			p = *ical.NewProp(ical.PropAttendee)
			p.Value = "mailto:" + a.Address
			p.Params.Set(ical.ParamParticipationStatus, "NEEDS-ACTION")
			p.Params.Set(ical.ParamRSVP, "TRUE")
			p.Params.Set(ical.ParamRole, "REQ-PARTICIPANT")
		}
		if a.Name != "" {
			p.Params.Set(ical.ParamCommonName, a.Name)
		}
		comp.Props.Add(&p)
	}
	if comp.Props.Get(ical.PropOrganizer) == nil && me != "" {
		org := ical.NewProp(ical.PropOrganizer)
		org.Value = "mailto:" + me
		comp.Props.Set(org)
	}
}

// copyComponent is a deep copy of c.
func copyComponent(c *ical.Component) *ical.Component {
	out := ical.NewComponent(c.Name)
	for name, props := range c.Props {
		for _, p := range props {
			q := ical.Prop{Name: p.Name, Value: p.Value, Params: ical.Params{}}
			for k, v := range p.Params {
				q.Params[k] = append([]string(nil), v...)
			}
			out.Props[name] = append(out.Props[name], q)
		}
	}
	for _, child := range c.Children {
		out.Children = append(out.Children, copyComponent(child))
	}
	return out
}

// changeAll applies c to the whole event. ref is the start the person saw for the
// occurrence they edited, nil for none: on a repeating event that keeps repeating, the
// series moves by as much as that occurrence did.
func changeAll(s *series, c checked, ref *eventTime, me string, now time.Time) error {
	comp := s.first()
	if s.repeating() && c.repeat != nil && ref != nil {
		start, _, err := span(comp, s.cal)
		if err != nil {
			return err
		}
		moved := moveAlong(start, *ref, c.start)
		if !moved.t.Equal(start.t) || moved.allDay != start.allDay || zoneOf(moved) != zoneOf(start) {
			if err := s.shiftDates(start, moved); err != nil {
				return err
			}
		}
		c.start, c.end = moved, lasting(moved, c.start, c.end)
	}
	if s.repeating() && c.repeat == nil {
		kept := s.cal.Children[:0]
		for _, child := range s.cal.Children {
			if child.Name == ical.CompEvent && child.Props.Get(ical.PropRecurrenceID) != nil {
				continue
			}
			kept = append(kept, child)
		}
		s.cal.Children = kept
		s.exceptions = nil
	}
	return apply(comp, c, s.master != nil, me, now)
}

// moveAlong moves v as from moved to to: by the same number of days on the wall clock, to
// to's time of day and zone.
func moveAlong(v, from, to eventTime) eventTime {
	days := int(to.day() - from.day())
	local := v.local()
	if to.allDay {
		return eventTime{t: time.Date(local.Year(), local.Month(), local.Day()+days, 0, 0, 0, 0, time.UTC), allDay: true}
	}
	loc := time.UTC
	if to.zone != nil {
		loc = to.zone
	}
	at := to.t.In(loc)
	t := time.Date(local.Year(), local.Month(), local.Day()+days, at.Hour(), at.Minute(), at.Second(), 0, loc)
	return eventTime{t: t.UTC(), zone: to.zone}
}

// shiftDates moves the excluded dates and the exceptions' original starts with the series.
func (s *series) shiftDates(from, to eventTime) error {
	var exdates []eventTime
	for _, p := range s.master.Props.Values(ical.PropExceptionDates) {
		times, err := readTimes(&p, s.cal)
		if err != nil {
			return err
		}
		exdates = append(exdates, times...)
	}
	s.master.Props.Del(ical.PropExceptionDates)
	for _, t := range exdates {
		s.master.Props.Add(timeProp(ical.PropExceptionDates, moveAlong(t, from, to)))
	}
	for _, c := range s.exceptions {
		rid, err := readTime(c.Props.Get(ical.PropRecurrenceID), s.cal)
		if err != nil {
			return err
		}
		c.Props.Set(timeProp(ical.PropRecurrenceID, moveAlong(rid, from, to)))
	}
	return nil
}

// recurrenceForm is occurrence t written the way the master's start is.
func (s *series) recurrenceForm(t time.Time) (eventTime, error) {
	start, _, err := span(s.master, s.cal)
	if err != nil {
		return eventTime{}, err
	}
	return eventTime{t: t, allDay: start.allDay, zone: start.zone}, nil
}

// changeThis writes c as an exception for the occurrence originally at occ.
func changeThis(s *series, c checked, occ time.Time, me string, now time.Time) error {
	ok, err := s.isOccurrence(occ)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	ex, err := s.addException(occ)
	if err != nil {
		return err
	}
	c.repeat = nil
	return apply(ex, c, false, me, now)
}

// addException returns the exception for the occurrence originally at occ, making it from
// the master when there is none yet.
func (s *series) addException(occ time.Time) (*ical.Component, error) {
	if ex := s.exception(occ); ex != nil {
		return ex, nil
	}
	if s.master == nil {
		return nil, ErrNotFound
	}
	ex := copyComponent(s.master)
	for _, name := range []string{ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates, "EXRULE"} {
		ex.Props.Del(name)
	}
	rid, err := s.recurrenceForm(occ)
	if err != nil {
		return nil, err
	}
	start, end, err := span(s.master, s.cal)
	if err != nil {
		return nil, err
	}
	ex.Props.Set(timeProp(ical.PropRecurrenceID, rid))
	setTime(ex.Props, ical.PropDateTimeStart, rid)
	setTime(ex.Props, ical.PropDateTimeEnd, lasting(rid, start, end))
	ex.Props.Del(ical.PropDuration)
	s.cal.Children = append(s.cal.Children, ex)
	s.exceptions = append(s.exceptions, ex)
	return ex, nil
}

// deleteThis removes the occurrence originally at occ: an excluded date, and its exception
// if it had one.
func deleteThis(s *series, occ time.Time, now time.Time) error {
	ok, err := s.isOccurrence(occ)
	if err != nil {
		return err
	}
	if !ok || s.master == nil {
		return ErrNotFound
	}
	if ex := s.exception(occ); ex != nil {
		kept := s.cal.Children[:0]
		for _, child := range s.cal.Children {
			if child != ex {
				kept = append(kept, child)
			}
		}
		s.cal.Children = kept
	}
	rid, err := s.recurrenceForm(occ)
	if err != nil {
		return err
	}
	s.master.Props.Add(timeProp(ical.PropExceptionDates, rid))
	s.master.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	s.master.Props.SetDateTime(ical.PropLastModified, now.UTC())
	return nil
}

// eventFor describes the occurrence of s that a write answers with: the one originally at
// occ when given and still there, else the first.
func eventFor(calendarID, eventID, etag string, s *series, occ *time.Time, me string) (Event, error) {
	comp := s.first()
	start, end, err := span(comp, s.cal)
	if err != nil {
		return Event{}, err
	}
	o := occurrence{start: start, end: end, comp: comp}
	if s.repeating() {
		rid := start
		o.recurrenceID = &rid
	} else if s.master == nil {
		rid, err := readTime(comp.Props.Get(ical.PropRecurrenceID), s.cal)
		if err != nil {
			return Event{}, err
		}
		o.recurrenceID = &rid
	}
	if occ != nil {
		if ex := s.exception(*occ); ex != nil {
			exStart, exEnd, err := span(ex, s.cal)
			if err != nil {
				return Event{}, err
			}
			rid, err := readTime(ex.Props.Get(ical.PropRecurrenceID), s.cal)
			if err != nil {
				return Event{}, err
			}
			o = occurrence{start: exStart, end: exEnd, recurrenceID: &rid, comp: ex}
		} else if ok, err := s.isOccurrence(*occ); err == nil && ok && s.master != nil {
			rid := eventTime{t: *occ, allDay: start.allDay, zone: start.zone}
			o = occurrence{start: rid, end: lasting(rid, start, end), recurrenceID: &rid, comp: s.master}
		}
	}
	return toEvent(calendarID, eventID, etag, s, o, me), nil
}

// zoneOf names t's zone, "" for none.
func zoneOf(t eventTime) string {
	if t.zone == nil {
		return ""
	}
	return t.zone.String()
}
