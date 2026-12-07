package calendar

import (
	"github.com/emersion/go-ical"
)

// object is what one UID holds in a calendar file: a master and its exceptions, written to
// a server as one calendar object.
type object struct {
	uid   string
	comps []*ical.Component
}

// splitObjects groups a calendar file's components by UID, in the order each UID first
// appears. VTIMEZONEs are left out; zonesFor adds back the ones an object uses. Components
// without a UID come back as loose, one each.
func splitObjects(cal *ical.Calendar) (objects []object, loose []*ical.Component) {
	at := map[string]int{}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			continue
		}
		uid := text(c, ical.PropUID)
		if uid == "" {
			loose = append(loose, c)
			continue
		}
		i, ok := at[uid]
		if !ok {
			i = len(objects)
			at[uid] = i
			objects = append(objects, object{uid: uid})
		}
		objects[i].comps = append(objects[i].comps, c)
	}
	return objects, loose
}

// onlyEvents reports whether every component of o is a VEVENT.
func (o object) onlyEvents() bool {
	for _, c := range o.comps {
		if c.Name != ical.CompEvent {
			return false
		}
	}
	return len(o.comps) > 0
}

// title is the object's summary, its master's when it has one.
func (o object) title() string {
	for _, c := range o.comps {
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			return text(c, ical.PropSummary)
		}
	}
	if len(o.comps) > 0 {
		return text(o.comps[0], ical.PropSummary)
	}
	return ""
}

// calendar is o as a calendar object of its own, with the time zones of from it uses.
func (o object) calendar(from *ical.Calendar) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, productID)
	cal.Children = append(zonesFor(o.comps, from), o.comps...)
	return cal
}

// zonesFor is the VTIMEZONEs of from that comps name in a TZID, each once.
func zonesFor(comps []*ical.Component, from *ical.Calendar) []*ical.Component {
	used := map[string]bool{}
	var walk func(c *ical.Component)
	walk = func(c *ical.Component) {
		for _, props := range c.Props {
			for _, p := range props {
				if tzid := p.Params.Get(ical.ParamTimezoneID); tzid != "" {
					used[tzid] = true
				}
			}
		}
		for _, child := range c.Children {
			walk(child)
		}
	}
	for _, c := range comps {
		walk(c)
	}
	var out []*ical.Component
	for _, c := range from.Children {
		if id := text(c, ical.PropTimezoneID); c.Name == ical.CompTimezone && used[id] {
			out = append(out, c)
			delete(used, id)
		}
	}
	return out
}
