package calendar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// Methods of the calendar messages Eigenpost acts on (iMIP, RFC 6047), as the API names them.
const (
	MethodRequest = "request"
	MethodReply   = "reply"
	MethodCancel  = "cancel"
)

var (
	// ErrInvalidInvitation reports a message without an invitation, or a request that doesn't
	// fit its method.
	ErrInvalidInvitation = errors.New("calendar: no invitation this fits")
	// ErrOutdated reports a message about an older version of an event than the calendar holds.
	ErrOutdated = errors.New("calendar: the calendar holds a newer version of the event")
)

// maxIMIPBytes caps a calendar part read from a message; invitations are a few kilobytes.
const maxIMIPBytes = 1 << 20

// writeAttempts bounds how often a write that raced another client is tried again.
const writeAttempts = 3

// IMIP is a calendar message read from a mail's text/calendar part.
type IMIP struct {
	// Method is one of MethodRequest, MethodReply and MethodCancel.
	Method string
	// From is the message's sender, a bare address.
	From string
	cal  *ical.Calendar
	s    *series
	uid  string
}

// Invitation is what a calendar message says and where it stands in the account's calendars.
type Invitation struct {
	Method     string  `json:"method"`
	UID        string  `json:"uid"`
	Title      string  `json:"title"`
	Start      string  `json:"start"`
	End        string  `json:"end"`
	AllDay     bool    `json:"allDay"`
	Occurrence *string `json:"occurrence"`
	Organizer  *Person `json:"organizer"`
	From       string  `json:"from"`
	Status     *string `json:"status"`
	InCalendar bool    `json:"inCalendar"`
	CalendarID *string `json:"calendarId"`
	EventID    *string `json:"eventId"`
	Outdated   bool    `json:"outdated"`
}

// Notice is calendar mail the account owes: an invitation, an answer or a cancellation, for
// the account's normal send.
type Notice struct {
	// Method is the iCalendar METHOD: REQUEST, REPLY or CANCEL.
	Method  string
	To      []Person
	Subject string
	// Text is the short plain-text part beside the calendar part.
	Text string
	// Body is the iCalendar text.
	Body []byte
}

// ParseIMIP reads a calendar part. It returns nil without an error when the part isn't one
// Eigenpost acts on: no METHOD, another method (PUBLISH, COUNTER and so on), or no event.
// from is the message's sender.
func ParseIMIP(r io.Reader, from string) (*IMIP, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxIMIPBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxIMIPBytes {
		return nil, errors.New("calendar: the calendar part is over 1 MB")
	}
	cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode()
	if err != nil {
		return nil, fmt.Errorf("calendar: the calendar part doesn't parse: %w", err)
	}
	method := ""
	if p := cal.Props.Get(ical.PropMethod); p != nil {
		method = strings.ToLower(strings.TrimSpace(p.Value))
	}
	switch method {
	case MethodRequest, MethodReply, MethodCancel:
	default:
		return nil, nil
	}
	s, err := readSeries(cal)
	if err != nil {
		// A task or free-busy message: nothing for the calendar views.
		return nil, nil
	}
	uid := text(s.first(), ical.PropUID)
	if uid == "" {
		return nil, errors.New("calendar: an invitation without a UID")
	}
	for _, c := range eventsOf(cal) {
		if text(c, ical.PropUID) != uid {
			return nil, errors.New("calendar: an invitation about several events")
		}
	}
	return &IMIP{Method: method, From: strings.TrimSpace(from), cal: cal, s: s, uid: uid}, nil
}

// eventsOf is the calendar's VEVENTs, in order.
func eventsOf(cal *ical.Calendar) []*ical.Component {
	var out []*ical.Component
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			out = append(out, c)
		}
	}
	return out
}

// occurrence is the one occurrence the message is about, nil when it is about the whole
// event: a message without a master speaks for the occurrence its RECURRENCE-ID names.
func (m *IMIP) occurrence() *eventTime {
	if m.s.master != nil {
		return nil
	}
	rid, err := readTime(m.s.first().Props.Get(ical.PropRecurrenceID), m.cal)
	if err != nil {
		return nil
	}
	return &rid
}

// replier is the attendee a REPLY carries the answer of: the sender's own, nil without it. A
// sender answers for themselves only.
func (m *IMIP) replier(comp *ical.Component) *ical.Prop {
	list := comp.Props.Values(ical.PropAttendee)
	for i := range list {
		if strings.EqualFold(address(list[i].Value), m.From) {
			return &list[i]
		}
	}
	return nil
}

// organizerOf is the address of comp's ORGANIZER, "" without one.
func organizerOf(comp *ical.Component) string {
	if p := comp.Props.Get(ical.PropOrganizer); p != nil {
		return address(p.Value)
	}
	return ""
}

// fromOrganizer reports whether the message may change the stored event s: it names the
// organiser s already has, comes from that organiser's address, and the organiser isn't the
// account itself. UIDs travel to every guest, so without this anyone who has seen one could
// rewrite or cancel the event by mail.
func (m *IMIP) fromOrganizer(s *series, me string) bool {
	stored := organizerOf(s.first())
	return stored != "" && strings.EqualFold(organizerOf(m.s.first()), stored) &&
		strings.EqualFold(m.From, stored) && !strings.EqualFold(stored, me)
}

// describe is the invitation as the message alone tells it.
func (m *IMIP) describe() Invitation {
	comp := m.s.first()
	inv := Invitation{Method: m.Method, UID: m.uid, Title: text(comp, ical.PropSummary), From: m.From}
	if start, end, err := span(comp, m.cal); err == nil {
		inv.Start, inv.End, inv.AllDay = start.apiString(), end.apiString(), start.allDay
	}
	if occ := m.occurrence(); occ != nil {
		v := occ.apiString()
		inv.Occurrence = &v
	}
	if p := comp.Props.Get(ical.PropOrganizer); p != nil {
		inv.Organizer = &Person{Address: address(p.Value), Name: p.Params.Get(ical.ParamCommonName)}
	}
	switch m.Method {
	case MethodRequest:
		v := StatusNeedsAction
		inv.Status = &v
	case MethodReply:
		v := StatusNeedsAction
		if a := m.replier(comp); a != nil {
			v = status(a.Params.Get(ical.ParamParticipationStatus))
		}
		inv.Status = &v
	}
	return inv
}

// Describe is the invitation with where it stands in c's calendars. c nil means an account
// without a calendar server: the event is then in none. An error leaves what the message
// alone says.
func (m *IMIP) Describe(ctx context.Context, c *Client) (Invitation, error) {
	inv := m.describe()
	if c == nil {
		return inv, nil
	}
	list, err := c.list(ctx)
	if err != nil {
		return inv, err
	}
	st, found, err := c.findUID(ctx, list, m.uid)
	if err != nil || !found {
		return inv, err
	}
	calID, eventID := st.cal.ID, encodeID(st.path)
	inv.InCalendar, inv.CalendarID, inv.EventID = true, &calID, &eventID
	comp := m.counterpart(st.series)
	inv.Outdated = m.outdated(st.series)
	if inv.Start == "" || inv.Title == "" {
		// A reply or cancellation needn't repeat the event's details; the calendar has them.
		var occ *time.Time
		if o := m.occurrence(); o != nil {
			occ = &o.t
		}
		if e, err := eventFor(calID, eventID, st.etag, st.series, occ, c.me); err == nil {
			if inv.Title == "" {
				inv.Title = e.Title
			}
			if inv.Start == "" {
				inv.Start, inv.End, inv.AllDay = e.Start, e.End, e.AllDay
			}
		}
	}
	if m.Method == MethodRequest {
		v := attendeeStatus(comp, c.me)
		inv.Status = &v
	}
	return inv, nil
}

// counterpart is the stored component the message speaks about: the exception for its
// occurrence when there is one, else the event's own.
func (m *IMIP) counterpart(s *series) *ical.Component {
	if occ := m.occurrence(); occ != nil {
		if ex := s.exception(occ.t); ex != nil {
			return ex
		}
	}
	return s.first()
}

// outdated reports whether the calendar holds a later version than the message.
func (m *IMIP) outdated(s *series) bool {
	return sequenceOf(m.counterpart(s)) > sequenceOf(m.s.first())
}

// attendeeStatus is who's answer on comp, needs_action when they aren't listed.
func attendeeStatus(comp *ical.Component, who string) string {
	for _, p := range comp.Props.Values(ical.PropAttendee) {
		if who != "" && strings.EqualFold(address(p.Value), who) {
			return status(p.Params.Get(ical.ParamParticipationStatus))
		}
	}
	return StatusNeedsAction
}

// partstats are the answers a person can give, as PARTSTAT writes them.
var partstats = map[string]string{StatusAccepted: "ACCEPTED", StatusTentative: "TENTATIVE", StatusDeclined: "DECLINED"}

// setPartstat records who's answer on comp, adding them as an attendee when they aren't one.
func setPartstat(comp *ical.Component, who, name, partstat string) {
	list := comp.Props.Values(ical.PropAttendee)
	for i := range list {
		if strings.EqualFold(address(list[i].Value), who) {
			list[i].Params.Set(ical.ParamParticipationStatus, partstat)
			delete(list[i].Params, ical.ParamRSVP)
			if name != "" && list[i].Params.Get(ical.ParamCommonName) == "" {
				list[i].Params.Set(ical.ParamCommonName, name)
			}
			return
		}
	}
	p := ical.NewProp(ical.PropAttendee)
	p.Value = "mailto:" + who
	p.Params.Set(ical.ParamParticipationStatus, partstat)
	if name != "" {
		p.Params.Set(ical.ParamCommonName, name)
	}
	comp.Props.Add(p)
}

// findUID finds the event with uid in the calendars of list, wherever it is.
func (c *Client) findUID(ctx context.Context, list []Calendar, uid string) (stored, bool, error) {
	for _, cal := range list {
		objects, err := c.dav.QueryCalendar(ctx, cal.path, &caldav.CalendarQuery{
			CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true},
			CompFilter: caldav.CompFilter{Name: ical.CompCalendar, Comps: []caldav.CompFilter{{
				Name: ical.CompEvent, Props: []caldav.PropFilter{{Name: ical.PropUID, TextMatch: &caldav.TextMatch{Text: uid}}},
			}}},
		})
		if err != nil {
			return stored{}, false, c.fail(err, false)
		}
		// The server's match is a substring one; the UID must be the same.
		for _, o := range objects {
			s, err := readSeries(o.Data)
			if err != nil || text(s.first(), ical.PropUID) != uid {
				continue
			}
			return stored{cal: cal, path: o.Path, etag: quote(o.ETag), series: s}, true, nil
		}
	}
	return stored{}, false, nil
}

// own is the account's own calendar, the one new events go to: its first writable one.
func own(list []Calendar) (Calendar, error) {
	for _, cal := range list {
		if !cal.ReadOnly {
			return cal, nil
		}
	}
	return Calendar{}, ErrReadOnly
}

// answerTarget is the calendar an answered invitation is written to: the one with id, or
// the first writable one when id is "".
func answerTarget(list []Calendar, id string) (Calendar, error) {
	if id == "" {
		return own(list)
	}
	cal, err := find(list, id)
	if err != nil {
		return Calendar{}, err
	}
	if cal.ReadOnly {
		return Calendar{}, ErrReadOnly
	}
	return cal, nil
}

// errRaced reports a conditional write another client got in before.
var errRaced = errors.New("calendar: the event changed while it was written")

// put writes obj at p: over the copy with etag, or as a new object when etag is "".
func (c *Client) put(ctx context.Context, p string, obj *ical.Calendar, etag string) error {
	opts := &caldav.PutCalendarObjectOptions{IfNoneMatch: "*"}
	if etag != "" {
		opts = &caldav.PutCalendarObjectOptions{IfMatch: webdav.ConditionalMatch(etag)}
	}
	if _, err := c.write(ctx, p, obj, opts); err != nil {
		if statusOf(err) == http.StatusPreconditionFailed {
			return errRaced
		}
		return c.fail(err, true)
	}
	return nil
}

// remove deletes the object at p, as long as it is still the copy with etag.
func (c *Client) remove(ctx context.Context, p, etag string) error {
	if err := c.dav.RemoveAll(ctx, p, &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(etag)}); err != nil {
		if statusOf(err) == http.StatusPreconditionFailed {
			return errRaced
		}
		return c.fail(err, true)
	}
	return nil
}

// retry runs a read-and-write again when another client changed the event in between.
func retry(write func() error) error {
	var err error
	for i := 0; i < writeAttempts; i++ {
		if err = write(); !errors.Is(err, errRaced) {
			return err
		}
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

// Address is the account's own address, "" when it has none.
func (c *Client) Address() string { return c.me }

// Answer records the account's answer to a REQUEST: on the event where a calendar already
// holds it, else in the calendar with calendarID, or the first writable one when calendarID
// is "". It returns the REPLY to mail the organiser.
func (c *Client) Answer(ctx context.Context, m *IMIP, answer, calendarID string) (Notice, error) {
	partstat, ok := partstats[answer]
	if m.Method != MethodRequest || !ok || c.me == "" {
		return Notice{}, ErrInvalidInvitation
	}
	org := m.s.first().Props.Get(ical.PropOrganizer)
	if org == nil || address(org.Value) == "" {
		return Notice{}, ErrInvalidInvitation
	}
	now := c.s.now()
	err := retry(func() error {
		list, err := c.Calendars(ctx)
		if err != nil {
			return err
		}
		st, found, err := c.findUID(ctx, list, m.uid)
		if err != nil {
			return err
		}
		if found {
			if !m.fromOrganizer(st.series, c.me) {
				return ErrInvalidInvitation
			}
			if m.outdated(st.series) {
				return ErrOutdated
			}
			if st.cal.ReadOnly {
				return ErrReadOnly
			}
			obj, added := m.merge(st.series, now)
			for _, comp := range added {
				setPartstat(comp, c.me, "", partstat)
			}
			return c.put(ctx, st.path, obj, st.etag)
		}
		cal, err := answerTarget(list, calendarID)
		if err != nil {
			return err
		}
		obj, added := m.merge(nil, now)
		for _, comp := range added {
			setPartstat(comp, c.me, "", partstat)
		}
		return c.put(ctx, cal.path+newUID()+".ics", obj, "")
	})
	if err != nil {
		return Notice{}, err
	}
	return m.reply(c.me, partstat, answer, now)
}

// Apply brings the calendar up to date with a message: a REPLY records the sender's answer on
// its attendee, a CANCEL removes the event or the occurrence it names, a REQUEST writes the
// new version keeping the account's answer. The event must already be in a calendar.
func (c *Client) Apply(ctx context.Context, m *IMIP) error {
	now := c.s.now()
	return retry(func() error {
		list, err := c.list(ctx)
		if err != nil {
			return err
		}
		st, found, err := c.findUID(ctx, list, m.uid)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		if m.Method == MethodReply {
			// Only the organiser records answers, and only from guests the event already has.
			if !strings.EqualFold(organizerOf(st.series.first()), c.me) {
				return ErrInvalidInvitation
			}
		} else if !m.fromOrganizer(st.series, c.me) {
			return ErrInvalidInvitation
		}
		if m.outdated(st.series) {
			return ErrOutdated
		}
		if st.cal.ReadOnly {
			return ErrReadOnly
		}
		switch m.Method {
		case MethodReply:
			if err := m.recordReply(st.series, now); err != nil {
				return err
			}
		case MethodCancel:
			occ := m.occurrence()
			if occ == nil {
				return c.remove(ctx, st.path, st.etag)
			}
			empty, err := cancelOccurrence(st.series, occ.t, now)
			if err != nil {
				return err
			}
			if empty {
				return c.remove(ctx, st.path, st.etag)
			}
		case MethodRequest:
			// The answers the account gave, by occurrence, read before the merge rewrites them.
			kept := map[string]string{}
			for _, comp := range eventsOf(st.series.cal) {
				for _, p := range comp.Props.Values(ical.PropAttendee) {
					if strings.EqualFold(address(p.Value), c.me) {
						kept[ridKey(comp)] = p.Params.Get(ical.ParamParticipationStatus)
					}
				}
			}
			obj, added := m.merge(st.series, now)
			for _, comp := range added {
				answer, ok := kept[ridKey(comp)]
				if !ok {
					answer, ok = kept[""]
				}
				if ok && answer != "" {
					setPartstat(comp, c.me, "", answer)
				}
			}
			return c.put(ctx, st.path, obj, st.etag)
		default:
			return ErrInvalidInvitation
		}
		return c.put(ctx, st.path, st.series.cal, st.etag)
	})
}

// ridKey names a component by its RECURRENCE-ID, "" for the master.
func ridKey(comp *ical.Component) string {
	p := comp.Props.Get(ical.PropRecurrenceID)
	if p == nil {
		return ""
	}
	return p.Value
}

// recordReply writes the answer of each replying attendee onto the stored event, on the
// occurrence a reply names when it names one.
func (m *IMIP) recordReply(s *series, now time.Time) error {
	for _, comp := range eventsOf(m.cal) {
		who := m.replier(comp)
		if who == nil || !isGuest(s, m.From) {
			return ErrInvalidInvitation
		}
		target := s.first()
		if p := comp.Props.Get(ical.PropRecurrenceID); p != nil {
			rid, err := readTime(p, m.cal)
			if err != nil {
				return ErrInvalidInvitation
			}
			ok, err := s.isOccurrence(rid.t)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			if !ok {
				return ErrNotFound
			}
			if target, err = s.addException(rid.t); err != nil {
				return err
			}
		}
		partstat := strings.ToUpper(who.Params.Get(ical.ParamParticipationStatus))
		if partstat == "" {
			partstat = "NEEDS-ACTION"
		}
		setPartstat(target, address(who.Value), who.Params.Get(ical.ParamCommonName), partstat)
		target.Props.SetDateTime(ical.PropLastModified, now.UTC())
	}
	return nil
}

// isGuest reports whether addr is an attendee of any of the stored event's occurrences.
func isGuest(s *series, addr string) bool {
	for _, comp := range eventsOf(s.cal) {
		for _, p := range comp.Props.Values(ical.PropAttendee) {
			if strings.EqualFold(address(p.Value), addr) {
				return true
			}
		}
	}
	return false
}

// cancelOccurrence removes the occurrence originally at occ. empty reports an object left
// with no event, which is then removed whole.
func cancelOccurrence(s *series, occ time.Time, now time.Time) (empty bool, err error) {
	if s.master != nil {
		return false, deleteThis(s, occ, now)
	}
	// An object holding only invited occurrences: the one cancelled goes.
	ex := s.exception(occ)
	if ex == nil {
		return false, ErrNotFound
	}
	kept := s.cal.Children[:0]
	events := 0
	for _, child := range s.cal.Children {
		if child == ex {
			continue
		}
		if child.Name == ical.CompEvent {
			events++
		}
		kept = append(kept, child)
	}
	s.cal.Children = kept
	return events == 0, nil
}

// merge writes the message's version of the event over old, the stored copy, or as a new
// object when old is nil. A message about the whole event replaces it; one about single
// occurrences replaces those. The person's own reminders and colour stay. It returns the
// object and the components that came from the message.
func (m *IMIP) merge(old *series, now time.Time) (*ical.Calendar, []*ical.Component) {
	var out *ical.Calendar
	var added []*ical.Component
	if old == nil || m.s.master != nil {
		out = &ical.Calendar{Component: copyComponent(m.cal.Component)}
		// A stored calendar object carries no METHOD (RFC 4791).
		out.Props.Del(ical.PropMethod)
		if out.Props.Get(ical.PropVersion) == nil {
			out.Props.SetText(ical.PropVersion, "2.0")
		}
		if out.Props.Get(ical.PropProductID) == nil {
			out.Props.SetText(ical.PropProductID, productID)
		}
		added = eventsOf(out)
		if old != nil {
			for _, comp := range added {
				keepPersonal(comp, old)
			}
		}
	} else {
		out = old.cal
		for _, comp := range eventsOf(m.cal) {
			cp := copyComponent(comp)
			keepPersonal(cp, old)
			kept := out.Children[:0]
			for _, child := range out.Children {
				if child.Name == ical.CompEvent && child.Props.Get(ical.PropRecurrenceID) != nil && sameOccurrence(child, cp, out, m.cal) {
					continue
				}
				kept = append(kept, child)
			}
			out.Children = append(kept, cp)
			added = append(added, cp)
		}
		addZones(out, m.cal)
	}
	for _, comp := range added {
		if comp.Props.Get(ical.PropDateTimeStamp) == nil {
			comp.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
		}
	}
	return out, added
}

// sameOccurrence reports whether two exceptions, each read against its own calendar's time
// zones, are for the same occurrence.
func sameOccurrence(a, b *ical.Component, aCal, bCal *ical.Calendar) bool {
	ra, errA := readTime(a.Props.Get(ical.PropRecurrenceID), aCal)
	rb, errB := readTime(b.Props.Get(ical.PropRecurrenceID), bCal)
	if errA != nil || errB != nil {
		return ridKey(a) == ridKey(b)
	}
	return ra.t.Equal(rb.t)
}

// addZones copies the VTIMEZONEs of from that to lacks, so the times it now holds read the same.
func addZones(to, from *ical.Calendar) {
	have := map[string]bool{}
	for _, c := range to.Children {
		if c.Name == ical.CompTimezone {
			have[text(c, ical.PropTimezoneID)] = true
		}
	}
	var zones []*ical.Component
	for _, c := range from.Children {
		if c.Name == ical.CompTimezone && !have[text(c, ical.PropTimezoneID)] {
			zones = append(zones, copyComponent(c))
		}
	}
	// Time zones come first, as writers put them.
	to.Children = append(zones, to.Children...)
}

// keepPersonal carries the person's own reminders and colour from the stored copy of the
// same occurrence onto comp, a new version from the organiser.
func keepPersonal(comp *ical.Component, old *series) {
	from := old.first()
	if p := comp.Props.Get(ical.PropRecurrenceID); p != nil {
		from = nil
		for _, ex := range old.exceptions {
			if ridKey(ex) == p.Value {
				from = ex
			}
		}
		if from == nil {
			from = old.master
		}
	}
	if from == nil {
		return
	}
	var alarms []*ical.Component
	for _, child := range from.Children {
		if child.Name == ical.CompAlarm {
			alarms = append(alarms, copyComponent(child))
		}
	}
	if len(alarms) > 0 {
		kept := comp.Children[:0]
		for _, child := range comp.Children {
			if child.Name != ical.CompAlarm {
				kept = append(kept, child)
			}
		}
		comp.Children = append(kept, alarms...)
	}
	if c := from.Props.Get(ical.PropColor); c != nil {
		comp.Props.Set(c)
	}
}

// answerWords are the subjects' words for each answer.
var answerWords = map[string]string{StatusAccepted: "Accepted", StatusTentative: "Tentative", StatusDeclined: "Declined"}

// reply is the REPLY to the organiser carrying me's answer, for each event the message held.
func (m *IMIP) reply(me, partstat, answer string, now time.Time) (Notice, error) {
	out := newMessage("REPLY")
	addZones(out, m.cal)
	for _, comp := range eventsOf(m.cal) {
		r := ical.NewComponent(ical.CompEvent)
		for _, name := range []string{ical.PropUID, ical.PropSequence, ical.PropRecurrenceID, ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDuration, ical.PropSummary, ical.PropOrganizer} {
			if vs := comp.Props.Values(name); len(vs) > 0 {
				r.Props[name] = []ical.Prop{copyProp(vs[0])}
			}
		}
		r.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
		name := ""
		for _, p := range comp.Props.Values(ical.PropAttendee) {
			if strings.EqualFold(address(p.Value), me) {
				name = p.Params.Get(ical.ParamCommonName)
			}
		}
		setPartstat(r, me, name, partstat)
		out.Children = append(out.Children, r)
	}
	body, err := encode(out)
	if err != nil {
		return Notice{}, err
	}
	first := m.s.first()
	org := first.Props.Get(ical.PropOrganizer)
	title := text(first, ical.PropSummary)
	subject := answerWords[answer] + ": " + title
	return Notice{
		Method:  "REPLY",
		To:      []Person{{Address: address(org.Value), Name: org.Params.Get(ical.ParamCommonName)}},
		Subject: subject,
		Text:    subject + "\n" + when(first, m.cal) + "\n",
		Body:    body,
	}, nil
}

func copyProp(p ical.Prop) ical.Prop {
	q := ical.Prop{Name: p.Name, Value: p.Value, Params: ical.Params{}}
	for k, v := range p.Params {
		q.Params[k] = append([]string(nil), v...)
	}
	return q
}

// newMessage is an empty calendar message with method.
func newMessage(method string) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, productID)
	cal.Props.SetText(ical.PropMethod, method)
	return cal
}

// encode is a message's body. cal is always the message's own copy, never the stored object.
func encode(cal *ical.Calendar) ([]byte, error) {
	withoutScheduleParams(cal)
	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(cal); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// when is a component's time for a mail's text: a date or dates for an all-day event, else
// the times in the event's own zone, or UTC.
func when(comp *ical.Component, cal *ical.Calendar) string {
	start, end, err := span(comp, cal)
	if err != nil {
		return ""
	}
	if start.allDay {
		last := end.t.AddDate(0, 0, -1)
		if !last.After(start.t) {
			return start.t.Format("Mon, 2 Jan 2006")
		}
		return start.t.Format("Mon, 2 Jan 2006") + " – " + last.Format("Mon, 2 Jan 2006")
	}
	zone := "UTC"
	s, e := start.t.UTC(), end.t.UTC()
	if start.zone != nil {
		zone = start.zone.String()
		s, e = start.t.In(start.zone), end.t.In(start.zone)
	}
	if s.Format("20060102") == e.Format("20060102") {
		return s.Format("Mon, 2 Jan 2006 15:04") + "–" + e.Format("15:04") + " (" + zone + ")"
	}
	return s.Format("Mon, 2 Jan 2006 15:04") + " – " + e.Format("Mon, 2 Jan 2006 15:04") + " (" + zone + ")"
}

// organises reports whether the account sends this event's invitations: it is the organiser
// of an event with guests.
func organises(cal *ical.Calendar, me string) bool {
	events := eventsOf(cal)
	if me == "" || len(events) == 0 {
		return false
	}
	org := events[0].Props.Get(ical.PropOrganizer)
	return org != nil && strings.EqualFold(address(org.Value), me) && len(guests(cal, me)) > 0
}

// guests are the event's attendees other than me, over all its occurrences, in the order
// they first appear.
func guests(cal *ical.Calendar, me string) []Person {
	seen := map[string]bool{}
	var out []Person
	for _, comp := range eventsOf(cal) {
		for _, p := range comp.Props.Values(ical.PropAttendee) {
			a := address(p.Value)
			key := strings.ToLower(a)
			if a == "" || seen[key] || strings.EqualFold(a, me) {
				continue
			}
			seen[key] = true
			out = append(out, Person{Address: a, Name: p.Params.Get(ical.ParamCommonName)})
		}
	}
	return out
}

// significant are the properties whose change attendees are told about; a reminder or a
// colour is the organiser's own.
var significant = []string{
	ical.PropSummary, ical.PropLocation, ical.PropDescription, ical.PropDateTimeStart, ical.PropDateTimeEnd,
	ical.PropDuration, ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates,
	ical.PropRecurrenceID, ical.PropStatus,
}

// fingerprint sums up what attendees see of an event, to tell whether a save changed it.
func fingerprint(cal *ical.Calendar) string {
	var parts []string
	for _, comp := range eventsOf(cal) {
		var b strings.Builder
		for _, name := range significant {
			for _, p := range comp.Props.Values(name) {
				fmt.Fprintf(&b, "%s;%s;%s:%s\n", name, p.Params.Get(ical.ParamTimezoneID), p.Params.Get(ical.ParamValue), p.Value)
			}
		}
		parts = append(parts, b.String())
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x00")
}

// minus is the people of a not in b.
func minus(a, b []Person) []Person {
	in := map[string]bool{}
	for _, p := range b {
		in[strings.ToLower(p.Address)] = true
	}
	var out []Person
	for _, p := range a {
		if !in[strings.ToLower(p.Address)] {
			out = append(out, p)
		}
	}
	return out
}

// request is the REQUEST carrying the whole event to its guests: the stored object with the
// method, without the organiser's reminders and colour.
func request(cal *ical.Calendar, to []Person, subject string) (Notice, error) {
	out := &ical.Calendar{Component: copyComponent(cal.Component)}
	out.Props.SetText(ical.PropMethod, "REQUEST")
	for _, comp := range eventsOf(out) {
		stripPersonal(comp)
	}
	body, err := encode(out)
	if err != nil {
		return Notice{}, err
	}
	first := eventsOf(out)[0]
	return Notice{Method: "REQUEST", To: to, Subject: subject, Text: subject + "\n" + when(first, out) + "\n", Body: body}, nil
}

func stripPersonal(comp *ical.Component) {
	kept := comp.Children[:0]
	for _, child := range comp.Children {
		if child.Name != ical.CompAlarm {
			kept = append(kept, child)
		}
	}
	comp.Children = kept
	comp.Props.Del(ical.PropColor)
}

// cancel is the CANCEL of the events comps, read against cal's time zones, to the people to,
// as the given version.
func cancel(cal *ical.Calendar, comps []*ical.Component, to []Person, sequence int, now time.Time) (Notice, error) {
	out := newMessage("CANCEL")
	addZones(out, cal)
	for _, comp := range comps {
		c := copyComponent(comp)
		stripPersonal(c)
		c.Props.Del(ical.PropAttendee)
		for _, p := range to {
			a := ical.NewProp(ical.PropAttendee)
			a.Value = "mailto:" + p.Address
			if p.Name != "" {
				a.Params.Set(ical.ParamCommonName, p.Name)
			}
			c.Props.Add(a)
		}
		c.Props.SetText(ical.PropStatus, "CANCELLED")
		setSequence(c, sequence)
		c.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
		out.Children = append(out.Children, c)
	}
	body, err := encode(out)
	if err != nil {
		return Notice{}, err
	}
	subject := "Cancelled: " + text(comps[0], ical.PropSummary)
	return Notice{Method: "CANCEL", To: to, Subject: subject, Text: subject + "\n" + when(comps[0], cal) + "\n", Body: body}, nil
}

// savedNotices is the mail a save owes the guests when the account organises the event:
// a REQUEST to those added, and to the others when what they see changed; a CANCEL to those
// removed. before is nil for a new event.
func savedNotices(before, after *ical.Calendar, me string, now time.Time) ([]Notice, error) {
	var was, is []Person
	if before != nil && organises(before, me) {
		was = guests(before, me)
	}
	if organises(after, me) {
		is = guests(after, me)
	}
	if len(was) == 0 && len(is) == 0 {
		return nil, nil
	}
	title := text(eventsOf(after)[0], ical.PropSummary)
	var out []Notice
	if added := minus(is, was); len(added) > 0 {
		n, err := request(after, added, "Invitation: "+title)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if stayed := minus(is, minus(is, was)); len(stayed) > 0 && fingerprint(before) != fingerprint(after) {
		n, err := request(after, stayed, "Updated invitation: "+title)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if removed := minus(was, is); len(removed) > 0 {
		seq := sequenceOf(eventsOf(before)[0]) + 1
		if events := eventsOf(after); len(events) > 0 {
			seq = max(seq, sequenceOf(events[0]))
		}
		n, err := cancel(before, wholeEvent(before), removed, seq, now)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// wholeEvent is the components that cancel a whole event: its master, or every occurrence
// an object without one holds.
func wholeEvent(cal *ical.Calendar) []*ical.Component {
	s, err := readSeries(cal)
	if err != nil {
		return nil
	}
	if s.master != nil {
		return []*ical.Component{s.master}
	}
	return s.exceptions
}

// deletedNotices is the CANCEL a delete owes the guests when the account organises the
// event: of the whole event, or with occ of that occurrence only. s is the event before the
// delete.
func deletedNotices(s *series, occ *time.Time, me string, now time.Time) ([]Notice, error) {
	if !organises(s.cal, me) {
		return nil, nil
	}
	if occ == nil || !s.repeating() {
		comps := wholeEvent(s.cal)
		return one(cancel(s.cal, comps, guests(s.cal, me), sequenceOf(comps[0])+1, now))
	}
	comp := s.exception(*occ)
	if comp == nil {
		// The occurrence as the master gives it, named by its RECURRENCE-ID; made on a copy,
		// so the stored event is left as it is.
		copied, err := readSeries(&ical.Calendar{Component: copyComponent(s.cal.Component)})
		if err != nil {
			return nil, err
		}
		if comp, err = copied.addException(*occ); err != nil {
			return nil, err
		}
	}
	only := &ical.Calendar{Component: ical.NewComponent(ical.CompCalendar)}
	only.Children = []*ical.Component{comp}
	to := guests(only, me)
	if len(to) == 0 {
		return nil, nil
	}
	return one(cancel(s.cal, []*ical.Component{comp}, to, sequenceOf(comp)+1, now))
}

func one(n Notice, err error) ([]Notice, error) {
	if err != nil {
		return nil, err
	}
	return []Notice{n}, nil
}

// Eigenpost mails invitations and answers itself, so they work on any CalDAV server. A server
// that also schedules on its own (RFC 6638) would send each a second time and raise the
// event's sequence, so the guest's copy of Eigenpost's mail reads as outdated. SCHEDULE-AGENT=CLIENT
// on the organiser and every guest tells it the client does the scheduling.
const scheduleAgent = "SCHEDULE-AGENT"

// write stores obj at p, marked as scheduled by the client.
func (c *Client) write(ctx context.Context, p string, obj *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	for _, comp := range eventsOf(obj) {
		for _, name := range []string{ical.PropOrganizer, ical.PropAttendee} {
			props := comp.Props[name]
			for i := range props {
				if props[i].Params == nil {
					props[i].Params = ical.Params{}
				}
				props[i].Params.Set(scheduleAgent, "CLIENT")
			}
		}
	}
	return c.dav.PutCalendarObject(ctx, p, obj, opts)
}

// withoutScheduleParams drops what tells a calendar server who schedules: RFC 6638 keeps it
// out of the messages themselves.
func withoutScheduleParams(cal *ical.Calendar) {
	for _, comp := range eventsOf(cal) {
		for _, name := range []string{ical.PropOrganizer, ical.PropAttendee} {
			for i := range comp.Props[name] {
				for _, param := range []string{scheduleAgent, "SCHEDULE-STATUS", "SCHEDULE-FORCE-SEND"} {
					comp.Props[name][i].Params.Del(param)
				}
			}
		}
	}
}
