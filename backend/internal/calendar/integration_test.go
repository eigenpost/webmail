//go:build integration

package calendar_test

// Integration tests for the calendar against the real CalDAV servers of
// backend/compose.test.yaml: Stalwart, and Eigenpost's mox with CalDAV on. Each
// test makes its own accounts, so every run starts with empty calendars and
// nothing collides with the other suites. Accounts are found the way a
// signed-in account is, through the IMAP host's /.well-known/caldav. Each
// server's cases skip without its settings, like the other integration suites.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/stalwarttest"
	"github.com/emersion/go-ical"
)

// davServer is a CalDAV server the tests run against.
type davServer struct {
	// base is where its HTTP answers, scheme and host.
	base string
	// newAccount makes an account with an empty calendar home and returns how
	// Eigenpost would open it.
	newAccount func(t *testing.T) calendar.Account
}

// davServers are the servers of the test network; a test runs on each in turn.
var davServers = []struct {
	name  string
	start func(t *testing.T) davServer
}{
	{"stalwart", stalwartDAV},
	{"mox", moxDAV},
}

func eachServer(t *testing.T, test func(t *testing.T, srv davServer)) {
	for _, s := range davServers {
		t.Run(s.name, func(t *testing.T) { test(t, s.start(t)) })
	}
}

func testPassword(t *testing.T) string {
	t.Helper()
	return "Calendar-test-" + strings.ToLower(rand.Text()[:12])
}

func stalwartDAV(t *testing.T) davServer {
	t.Helper()
	s := stalwarttest.Start(t)
	base := "http://" + net.JoinHostPort(s.Host, "8080")
	return davServer{base: base, newAccount: func(t *testing.T) calendar.Account {
		t.Helper()
		password := testPassword(t)
		address := s.CreateUser(t, password)
		return calendar.Account{ID: address, IMAPHost: s.Host, Username: address, Password: password, Address: address}
	}}
}

func moxDAV(t *testing.T) davServer {
	t.Helper()
	live := moxtest.Real(t)
	admin, err := mailadmin.NewMox(live.AdminURL, live.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + net.JoinHostPort(live.Host, "1080")
	return davServer{base: base, newAccount: func(t *testing.T) calendar.Account {
		t.Helper()
		ctx := context.Background()
		name := moxtest.Unique("cal")
		// localserve's one domain.
		address := name + "@localhost"
		if err := admin.AccountAdd(ctx, name, address); err != nil {
			t.Fatalf("add mox account: %v", err)
		}
		password := testPassword(t)
		if err := admin.SetPassword(ctx, name, password); err != nil {
			t.Fatalf("set mox password: %v", err)
		}
		t.Cleanup(func() {
			if err := admin.AccountRemove(context.Background(), name); err != nil {
				t.Errorf("remove mox account: %v", err)
			}
		})
		return calendar.Account{ID: address, IMAPHost: live.Host, Username: address, Password: password, Address: address}
	}}
}

// service finds calendars on the test network: its servers answer plain HTTP on
// their own ports, where a real install has HTTPS on 443.
func (srv davServer) service() *calendar.Service {
	return calendar.NewService(nil, calendar.WithWellKnown(func(string) string { return srv.base + "/.well-known/caldav" }))
}

func openAccount(t *testing.T, svc *calendar.Service, a calendar.Account) (*calendar.Client, calendar.Calendar) {
	t.Helper()
	ctx := context.Background()
	c, err := svc.Open(ctx, a)
	if err != nil {
		t.Fatalf("open %s: %v", a.Address, err)
	}
	list, err := c.Calendars(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("calendars of %s: %+v, %v", a.Address, list, err)
	}
	for _, cal := range list {
		if !cal.ReadOnly {
			return c, cal
		}
	}
	t.Fatalf("%s has no writable calendar: %+v", a.Address, list)
	return nil, calendar.Calendar{}
}

// object is an event as the server stores it, read past Eigenpost's client to see
// what the server made of what was written.
type object struct {
	path string
	etag string
	text string
}

// objectPath is the server path behind an event id, which Eigenpost makes from it.
func objectPath(t *testing.T, eventID string) string {
	t.Helper()
	p, err := base64.RawURLEncoding.DecodeString(eventID)
	if err != nil {
		t.Fatalf("event id %q: %v", eventID, err)
	}
	return string(p)
}

// raw sends one request straight to the server as the account and returns the
// answer's status, ETag and body.
func (srv davServer) raw(t *testing.T, a calendar.Account, method, p, ifMatch, body string) (int, string, string) {
	t.Helper()
	u, err := url.Parse(srv.base)
	if err != nil {
		t.Fatal(err)
	}
	u = u.ResolveReference(&url.URL{Path: p})
	req, err := http.NewRequest(method, u.String(), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(a.Username, a.Password)
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if body != "" {
		req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, p, err)
	}
	data, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("%s %s: %v", method, p, err)
	}
	return res.StatusCode, res.Header.Get("ETag"), string(data)
}

func (srv davServer) get(t *testing.T, a calendar.Account, eventID string) object {
	t.Helper()
	p := objectPath(t, eventID)
	code, etag, text := srv.raw(t, a, http.MethodGet, p, "", "")
	if code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", p, code, text)
	}
	return object{path: p, etag: etag, text: text}
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func starts(events []calendar.Event) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Start+" "+e.Title)
	}
	return out
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Alice plans her week: a weekly event with a reminder in her own time zone,
// listed with its occurrences, moved whole and then one week alone, and deleted.
// The zone is written as a bare IANA name without a VTIMEZONE, so this also
// pins that each server keeps it and reads its times in that zone.
func TestCalendarPlanWeek(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		a := srv.newAccount(t)
		c, cal := openAccount(t, srv.service(), a)

		zone, ten, count := "Europe/Berlin", 10, 4
		created, invited, err := c.CreateEvent(ctx, calendar.Draft{
			CalendarID: cal.ID, Title: "Team sync", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z",
			TimeZone: &zone, ReminderMinutes: &ten, Repeat: &calendar.RepeatInput{Freq: "weekly", Count: &count},
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if len(invited) != 0 {
			t.Errorf("an event without guests mails no one: %+v", invited)
		}
		if created.Start != "2026-05-11T07:00:00Z" || created.End != "2026-05-11T07:30:00Z" || created.TimeZone == nil || *created.TimeZone != zone ||
			created.ReminderMinutes == nil || *created.ReminderMinutes != ten || created.Repeat == nil ||
			*created.Repeat != (calendar.Repeat{Freq: "weekly", Interval: 1, Count: 4}) || created.ETag == "" {
			t.Fatalf("created = %+v", created)
		}

		// The server keeps the local time and its zone name as written: 09:00 in
		// Berlin, which is 07:00 UTC in May.
		stored := srv.get(t, a, created.EventID)
		if !strings.Contains(stored.text, "DTSTART;TZID=Europe/Berlin:20260511T090000") {
			t.Errorf("stored start:\n%s", stored.text)
		}
		t.Logf("stored with a VTIMEZONE the server added: %v", strings.Contains(stored.text, "BEGIN:VTIMEZONE"))

		from, to := utc("2026-05-01T00:00:00Z"), utc("2026-06-01T00:00:00Z")
		events, err := c.Events(ctx, nil, from, to)
		if err != nil {
			t.Fatalf("events: %v", err)
		}
		want := []string{"2026-05-11T07:00:00Z Team sync", "2026-05-18T07:00:00Z Team sync", "2026-05-25T07:00:00Z Team sync", "2026-06-01T07:00:00Z Team sync"}
		if got := starts(events); !sameList(got, want[:3]) {
			t.Errorf("May = %v", got)
		}
		for _, e := range events {
			if e.ReminderMinutes == nil || *e.ReminderMinutes != ten || e.Occurrence == nil || *e.Occurrence != e.Start {
				t.Errorf("occurrence = %+v", e)
			}
		}
		// A range holding only the last occurrence: the server's own time filter
		// has to place the repeats in the right zone to find the event at all.
		late, err := c.Events(ctx, nil, utc("2026-06-01T06:00:00Z"), utc("2026-06-01T08:00:00Z"))
		if err != nil || !sameList(starts(late), want[3:]) {
			t.Errorf("June 1 = %v, %v", starts(late), err)
		}

		// The whole series an hour later.
		first := utc("2026-05-11T07:00:00Z")
		movedAll, _, err := c.ChangeEvent(ctx, created.EventID, &first, calendar.ScopeAll, calendar.Draft{
			CalendarID: cal.ID, Title: "Team sync", Start: "2026-05-11T08:00:00Z", End: "2026-05-11T08:30:00Z",
			TimeZone: &zone, ReminderMinutes: &ten, Repeat: &calendar.RepeatInput{Freq: "weekly", Count: &count}, ETag: created.ETag,
		})
		if err != nil {
			t.Fatalf("move all: %v", err)
		}
		if movedAll.ETag == created.ETag {
			t.Errorf("the ETag didn't change: %s", movedAll.ETag)
		}
		events, err = c.Events(ctx, nil, from, to)
		if err != nil || !sameList(starts(events), []string{"2026-05-11T08:00:00Z Team sync", "2026-05-18T08:00:00Z Team sync", "2026-05-25T08:00:00Z Team sync"}) {
			t.Fatalf("after moving all = %v, %v", starts(events), err)
		}

		// One week alone, as an exception.
		second := utc("2026-05-18T08:00:00Z")
		movedOne, _, err := c.ChangeEvent(ctx, created.EventID, &second, calendar.ScopeThis, calendar.Draft{
			CalendarID: cal.ID, Title: "Team sync, moved", Start: "2026-05-18T12:00:00Z", End: "2026-05-18T12:30:00Z",
			TimeZone: &zone, ReminderMinutes: &ten, ETag: movedAll.ETag,
		})
		if err != nil {
			t.Fatalf("move one: %v", err)
		}
		if movedOne.Start != "2026-05-18T12:00:00Z" || movedOne.Occurrence == nil || *movedOne.Occurrence != "2026-05-18T08:00:00Z" {
			t.Errorf("moved one = %+v", movedOne)
		}
		events, err = c.Events(ctx, nil, from, to)
		if err != nil || !sameList(starts(events), []string{"2026-05-11T08:00:00Z Team sync", "2026-05-18T12:00:00Z Team sync, moved", "2026-05-25T08:00:00Z Team sync"}) {
			t.Fatalf("after moving one = %v, %v", starts(events), err)
		}

		// A change based on an older copy is refused with the server's.
		_, _, err = c.ChangeEvent(ctx, created.EventID, nil, calendar.ScopeAll, calendar.Draft{
			CalendarID: cal.ID, Title: "Stale", Start: "2026-05-11T07:00:00Z", End: "2026-05-11T07:30:00Z", ETag: movedAll.ETag,
		})
		var changed *calendar.ChangedError
		if !errors.As(err, &changed) || changed.Current.ETag != movedOne.ETag {
			t.Fatalf("stale change: %v", err)
		}
		if _, err := c.DeleteEvent(ctx, created.EventID, nil, calendar.ScopeAll, movedAll.ETag); !errors.As(err, &changed) {
			t.Fatalf("stale delete: %v", err)
		}

		if _, err := c.DeleteEvent(ctx, created.EventID, nil, calendar.ScopeAll, movedOne.ETag); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if events, err := c.Events(ctx, nil, from, to); err != nil || len(events) != 0 {
			t.Errorf("after deleting = %v, %v", starts(events), err)
		}
	})
}

// A write that races another client's is only safe because the server refuses
// a conditional request on a copy it no longer holds: Eigenpost checks the ETag it
// was given, then writes with If-Match, and another app can change the event in
// between. The server must answer 412 to both a PUT and a DELETE with a stale
// If-Match and leave the event as it is.
func TestCalendarStaleIfMatch(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		a := srv.newAccount(t)
		c, cal := openAccount(t, srv.service(), a)
		created, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: cal.ID, Title: "Review", Start: "2026-05-12T09:00:00Z", End: "2026-05-12T10:00:00Z"})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		stored := srv.get(t, a, created.EventID)
		if stored.etag == "" {
			t.Fatalf("GET answered no ETag")
		}
		stale := `"not-the-current-copy"`

		if code, _, body := srv.raw(t, a, http.MethodPut, stored.path, stale, stored.text); code != http.StatusPreconditionFailed {
			t.Errorf("PUT with a stale If-Match: %d %s", code, body)
		}
		if code, _, body := srv.raw(t, a, http.MethodDelete, stored.path, stale, ""); code != http.StatusPreconditionFailed {
			t.Errorf("DELETE with a stale If-Match: %d %s", code, body)
		}
		if code, etag, _ := srv.raw(t, a, http.MethodGet, stored.path, "", ""); code != http.StatusOK || etag != stored.etag {
			t.Errorf("after the stale writes: %d, ETag %s, want %s", code, etag, stored.etag)
		}
	})
}

// invitation is a calendar message from bob at an outside domain, who
// organises the event uid and invites the account at me.
func invitation(method, uid, me string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\nMETHOD:" + method + "\r\n" +
		"BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20260501T000000Z\r\nSEQUENCE:0\r\n" +
		"DTSTART:20260512T130000Z\r\nDTEND:20260512T140000Z\r\nSUMMARY:Planning\r\n" +
		"ORGANIZER;CN=Bob:mailto:bob@example.org\r\n" +
		"ATTENDEE;CN=Bob;PARTSTAT=ACCEPTED:mailto:bob@example.org\r\n" +
		"ATTENDEE;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:" + me + "\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func parseIMIP(t *testing.T, text, from string) *calendar.IMIP {
	t.Helper()
	m, err := calendar.ParseIMIP(strings.NewReader(text), from)
	if err != nil || m == nil {
		t.Fatalf("ParseIMIP: %+v, %v", m, err)
	}
	return m
}

// An invitation from outside: answering it writes the event with the answer,
// the organiser's cancellation removes it, and a cancellation from anyone else
// changes nothing.
func TestCalendarInvitationFromOutside(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		a := srv.newAccount(t)
		c, _ := openAccount(t, srv.service(), a)
		uid := strings.ToLower(rand.Text()) + "@example.org"
		request := parseIMIP(t, invitation("REQUEST", uid, a.Address), "bob@example.org")

		inv, err := request.Describe(ctx, c)
		if err != nil || inv.InCalendar || inv.Status == nil || *inv.Status != calendar.StatusNeedsAction {
			t.Fatalf("before answering: %+v, %v", inv, err)
		}
		reply, err := c.Answer(ctx, request, calendar.StatusAccepted, "")
		if err != nil {
			t.Fatalf("answer: %v", err)
		}
		if reply.Method != "REPLY" || len(reply.To) != 1 || reply.To[0].Address != "bob@example.org" || !strings.Contains(string(reply.Body), "PARTSTAT=ACCEPTED") {
			t.Errorf("reply = %+v\n%s", reply, reply.Body)
		}
		inv, err = request.Describe(ctx, c)
		if err != nil || !inv.InCalendar || inv.EventID == nil || inv.Status == nil || *inv.Status != calendar.StatusAccepted {
			t.Fatalf("after answering: %+v, %v", inv, err)
		}
		events, err := c.Events(ctx, nil, utc("2026-05-12T00:00:00Z"), utc("2026-05-13T00:00:00Z"))
		if err != nil || len(events) != 1 {
			t.Fatalf("events = %v, %v", starts(events), err)
		}
		if e := events[0]; e.Title != "Planning" || e.Start != "2026-05-12T13:00:00Z" || e.MyStatus == nil || *e.MyStatus != calendar.StatusAccepted ||
			e.Organizer == nil || e.Organizer.Address != "bob@example.org" {
			t.Errorf("event = %+v", e)
		}
		before := srv.get(t, a, *inv.EventID)

		// Another guest knows the UID too, but isn't the organiser.
		forged := parseIMIP(t, invitation("CANCEL", uid, a.Address), "carol@example.net")
		if err := c.Apply(ctx, forged); !errors.Is(err, calendar.ErrInvalidInvitation) {
			t.Errorf("cancel from someone else: %v", err)
		}
		if after := srv.get(t, a, *inv.EventID); after.etag != before.etag {
			t.Errorf("the refused cancel changed the event: %s → %s", before.etag, after.etag)
		}

		cancel := parseIMIP(t, invitation("CANCEL", uid, a.Address), "bob@example.org")
		if err := c.Apply(ctx, cancel); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if events, err := c.Events(ctx, nil, utc("2026-05-12T00:00:00Z"), utc("2026-05-13T00:00:00Z")); err != nil || len(events) != 0 {
			t.Errorf("after the cancel = %v, %v", starts(events), err)
		}
		if inv, err := cancel.Describe(ctx, c); err != nil || inv.InCalendar {
			t.Errorf("after the cancel: %+v, %v", inv, err)
		}
	})
}

// Two accounts on one server, opened by one service as Eigenpost does: each sees
// only its own calendar, and an event id of one is nothing to the other.
func TestCalendarTwoAccounts(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		svc := srv.service()
		alice, bob := srv.newAccount(t), srv.newAccount(t)
		ac, aliceCal := openAccount(t, svc, alice)
		bc, bobCal := openAccount(t, svc, bob)
		if aliceCal.ID == bobCal.ID {
			t.Fatalf("both accounts got calendar %s", aliceCal.ID)
		}
		e, _, err := ac.CreateEvent(ctx, calendar.Draft{CalendarID: aliceCal.ID, Title: "Dentist", Start: "2026-05-13T08:00:00Z", End: "2026-05-13T09:00:00Z"})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		from, to := utc("2026-05-13T00:00:00Z"), utc("2026-05-14T00:00:00Z")
		if events, err := ac.Events(ctx, nil, from, to); err != nil || !sameList(starts(events), []string{"2026-05-13T08:00:00Z Dentist"}) {
			t.Errorf("alice's = %v, %v", starts(events), err)
		}
		if events, err := bc.Events(ctx, nil, from, to); err != nil || len(events) != 0 {
			t.Errorf("bob's = %v, %v", starts(events), err)
		}
		if _, err := bc.DeleteEvent(ctx, e.EventID, nil, calendar.ScopeAll, ""); !errors.Is(err, calendar.ErrNotFound) {
			t.Errorf("bob deleting alice's event: %v", err)
		}
		// Straight at the server too: bob's sign-in can't read alice's event.
		if code, _, _ := srv.raw(t, bob, http.MethodGet, objectPath(t, e.EventID), "", ""); code == http.StatusOK {
			t.Errorf("bob read alice's event over CalDAV")
		}
	})
}

// storedColor is the calendar-color the server holds for the calendar with id, read past
// Eigenpost's client to see what the server made of what was written; "" for none.
func (srv davServer) storedColor(t *testing.T, a calendar.Account, id string) string {
	t.Helper()
	p, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		t.Fatalf("calendar id %q: %v", id, err)
	}
	u, err := url.Parse(srv.base)
	if err != nil {
		t.Fatal(err)
	}
	u = u.ResolveReference(&url.URL{Path: string(p)})
	body := `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:" xmlns:A="http://apple.com/ns/ical/"><D:prop><A:calendar-color/></D:prop></D:propfind>`
	req, err := http.NewRequest("PROPFIND", u.String(), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(a.Username, a.Password)
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PROPFIND %s: %v", p, err)
	}
	defer res.Body.Close()
	var ms struct {
		Responses []struct {
			Propstats []struct {
				Color  string `xml:"prop>calendar-color"`
				Status string `xml:"status"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.NewDecoder(res.Body).Decode(&ms); err != nil {
		t.Fatalf("PROPFIND %s: %d: %v", p, res.StatusCode, err)
	}
	for _, r := range ms.Responses {
		for _, ps := range r.Propstats {
			if strings.Contains(ps.Status, " 200 ") {
				return strings.TrimSpace(ps.Color)
			}
		}
	}
	return ""
}

func findCalendar(list []calendar.Calendar, id string) (calendar.Calendar, bool) {
	for _, cal := range list {
		if cal.ID == id {
			return cal, true
		}
	}
	return calendar.Calendar{}, false
}

func colorOf(c *string) string {
	if c == nil {
		return "<none>"
	}
	return *c
}

// Alice keeps work apart: an account without a calendar gets one named Calendar, she adds Work in green,
// renames and recolours it, puts an event in it, and deletes it with its event. Her last
// calendar can't be deleted.
func TestCalendarManageCalendars(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		a := srv.newAccount(t)
		c, given := openAccount(t, srv.service(), a)
		// Both servers give a new account a calendar of their own. Without it, Eigenpost makes
		// one named Calendar, through the same events-only MKCALENDAR as any other.
		t.Logf("the server's own calendar is %q", given.Name)
		p, err := base64.RawURLEncoding.DecodeString(given.ID)
		if err != nil {
			t.Fatal(err)
		}
		home := given
		// Stalwart keeps an account's default calendar: deleting it is refused.
		code, _, body := srv.raw(t, a, http.MethodDelete, string(p), "", "")
		keepsDefault := code == http.StatusForbidden && strings.Contains(body, "default-calendar-needed")
		switch {
		case keepsDefault:
			t.Logf("the server keeps its default calendar")
		case code < 200 || code > 299:
			t.Fatalf("delete the server's calendar: %d %s", code, body)
		default:
			made, err := c.Calendars(ctx)
			if err != nil || len(made) != 1 || made[0].Name != calendar.DefaultName || made[0].ReadOnly {
				t.Fatalf("calendars after the server's was deleted = %+v, %v", made, err)
			}
			home = made[0]
		}
		if sync := c.Sync(); sync.URL == "" || sync.Username != a.Username {
			t.Errorf("sync = %+v", sync)
		}

		work, err := c.CreateCalendar(ctx, "Work", ptr("green"))
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if work.Name != "Work" || colorOf(work.Color) != "green" || work.ReadOnly {
			t.Errorf("created = %+v", work)
		}
		t.Logf("green is stored as %q", srv.storedColor(t, a, work.ID))

		renamed, err := c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{Name: ptr("Office"), Color: ptr("purple"), ColorSet: true})
		if err != nil {
			t.Fatalf("rename and recolour: %v", err)
		}
		if renamed.Name != "Office" || colorOf(renamed.Color) != "purple" {
			t.Errorf("renamed = %+v", renamed)
		}
		t.Logf("purple is stored as %q", srv.storedColor(t, a, work.ID))
		cleared, err := c.UpdateCalendar(ctx, work.ID, calendar.CalendarChange{ColorSet: true})
		if err != nil {
			t.Fatalf("remove the colour: %v", err)
		}
		if cleared.Name != "Office" || cleared.Color != nil {
			t.Errorf("without a colour = %+v (stored %q)", cleared, srv.storedColor(t, a, work.ID))
		}

		e, _, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: work.ID, Title: "Review", Start: "2026-05-14T09:00:00Z", End: "2026-05-14T10:00:00Z"})
		if err != nil {
			t.Fatalf("create the event: %v", err)
		}
		from, to := utc("2026-05-14T00:00:00Z"), utc("2026-05-15T00:00:00Z")
		events, err := c.Events(ctx, []string{work.ID}, from, to)
		if err != nil || len(events) != 1 || events[0].Title != "Review" || events[0].CalendarID != work.ID {
			t.Fatalf("Office's events = %v, %v", starts(events), err)
		}

		if keepsDefault {
			// The server refuses, and Eigenpost says the server keeps it.
			if err := c.DeleteCalendar(ctx, home.ID); !errors.Is(err, calendar.ErrCalendarKept) {
				t.Errorf("delete the server's default calendar: %v", err)
			}
		}

		if err := c.DeleteCalendar(ctx, work.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}
		list, err := c.Calendars(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := findCalendar(list, work.ID); ok || len(list) != 1 {
			t.Errorf("after the delete: %+v", list)
		}
		if events, err := c.Events(ctx, nil, from, to); err != nil || len(events) != 0 {
			t.Errorf("events after the delete = %v, %v", starts(events), err)
		}
		if code, _, _ := srv.raw(t, a, http.MethodGet, objectPath(t, e.EventID), "", ""); code != http.StatusNotFound {
			t.Errorf("the deleted calendar's event answers %d", code)
		}
		if err := c.DeleteCalendar(ctx, home.ID); !errors.Is(err, calendar.ErrLastCalendar) {
			t.Errorf("delete the last calendar: %v", err)
		}
	})
}

// An accepted invitation goes into the calendar the person chose.
func TestCalendarAnswerIntoChosen(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		a := srv.newAccount(t)
		c, home := openAccount(t, srv.service(), a)
		work, err := c.CreateCalendar(ctx, "Work", nil)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		uid := strings.ToLower(rand.Text()) + "@example.org"
		request := parseIMIP(t, invitation("REQUEST", uid, a.Address), "bob@example.org")
		if _, err := c.Answer(ctx, request, calendar.StatusAccepted, work.ID); err != nil {
			t.Fatalf("answer: %v", err)
		}
		inv, err := request.Describe(ctx, c)
		if err != nil || !inv.InCalendar || inv.CalendarID == nil || *inv.CalendarID != work.ID {
			t.Fatalf("after answering: %+v, %v", inv, err)
		}
		from, to := utc("2026-05-12T00:00:00Z"), utc("2026-05-13T00:00:00Z")
		if events, err := c.Events(ctx, []string{home.ID}, from, to); err != nil || len(events) != 0 {
			t.Errorf("Calendar's events = %v, %v", starts(events), err)
		}
	})
}

// A calendar account linked without mail: Stalwart stands in for another service, found
// from the address's domain and signed in with its password.
func TestCalendarLinkStalwart(t *testing.T) {
	srv := stalwartDAV(t)
	a := srv.newAccount(t)
	ctx := context.Background()
	svc := srv.service()
	if _, err := svc.FindLink(ctx, a.Address, a.Username, "not-the-password", ""); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Fatalf("a wrong password: %v, want ErrSignInRefused", err)
	}
	found, err := svc.FindLink(ctx, a.Address, a.Username, a.Password, "")
	if err != nil || found == "" {
		t.Fatalf("FindLink = %q, %v", found, err)
	}
	if again, err := svc.FindLink(ctx, a.Address, a.Username, a.Password, found); err != nil || again != found {
		t.Fatalf("the found address typed in = %q, %v", again, err)
	}
	// Stalwart's root answers a PROPFIND as a web page; its well-known address leads on.
	if bare, err := svc.FindLink(ctx, a.Address, a.Username, a.Password, srv.base+"/"); err != nil || bare == "" {
		t.Fatalf("the server's bare address typed in = %q, %v", bare, err)
	}
	if _, err := svc.FindLink(ctx, a.Address, a.Username, "not-the-password", srv.base+"/dav/cal/"); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Fatalf("the calendar address with a wrong password: %v, want ErrSignInRefused", err)
	}
	link := calendar.Account{ID: "link-" + a.Address, URL: found, Username: a.Username, Password: a.Password, Address: a.Address, NoMail: true}
	c, cal := openAccount(t, svc, link)
	guests := []calendar.Attendee{{Address: "bob@example.org"}}
	created, notices, err := c.CreateEvent(ctx, calendar.Draft{CalendarID: cal.ID, Title: "Linked", Start: "2026-05-11T09:00:00Z", End: "2026-05-11T10:00:00Z", Attendees: guests})
	if err != nil || len(notices) != 0 || len(created.Attendees) != 0 {
		t.Fatalf("create: %+v, %d notices, %v", created, len(notices), err)
	}
	moved, _, err := c.ChangeEvent(ctx, created.EventID, nil, calendar.ScopeAll, calendar.Draft{CalendarID: cal.ID, Title: "Linked", Start: "2026-05-11T11:00:00Z", End: "2026-05-11T12:00:00Z", ETag: created.ETag})
	if err != nil || moved.Start != "2026-05-11T11:00:00Z" {
		t.Fatalf("move: %+v, %v", moved, err)
	}
	link.Password = "changed-elsewhere"
	svc.Forget(link.ID)
	if _, err := svc.Open(ctx, link); !errors.Is(err, calendar.ErrSignInRefused) {
		t.Errorf("a changed password: %v, want ErrSignInRefused", err)
	}
}

// An exported calendar imports into another as the same events, and importing it twice
// adds nothing twice.
func TestCalendarImportExport(t *testing.T) {
	eachServer(t, func(t *testing.T, srv davServer) {
		ctx := context.Background()
		svc := srv.service()
		c, cal := openAccount(t, svc, srv.newAccount(t))
		one, weekly, task := runUID("one"), runUID("weekly"), runUID("task")
		file := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Export//EN\r\nMETHOD:REQUEST\r\n" +
			"BEGIN:VEVENT\r\nUID:" + one + "\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260511T090000Z\r\nDTEND:20260511T100000Z\r\nSUMMARY:One\r\n" +
			"ORGANIZER:mailto:bob@example.org\r\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:carol@example.net\r\nEND:VEVENT\r\n" +
			"BEGIN:VEVENT\r\nUID:" + weekly + "\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260512T090000Z\r\nDTEND:20260512T093000Z\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nSUMMARY:Weekly\r\nEND:VEVENT\r\n" +
			"BEGIN:VEVENT\r\nUID:" + weekly + "\r\nDTSTAMP:20260101T000000Z\r\nRECURRENCE-ID:20260519T090000Z\r\nDTSTART:20260519T140000Z\r\nDTEND:20260519T143000Z\r\nSUMMARY:Weekly (moved)\r\nEND:VEVENT\r\n" +
			"BEGIN:VTODO\r\nUID:" + task + "\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:Task\r\nEND:VTODO\r\n" +
			"END:VCALENDAR\r\n"
		parsed, err := calendar.ReadImport([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		first, err := c.Import(ctx, cal.ID, parsed)
		if err != nil || first.Added != 2 || len(first.Failed) != 1 || first.Failed[0].Reason != calendar.ImportNotAnEvent {
			t.Fatalf("first import = %+v, %v", first, err)
		}
		parsed, err = calendar.ReadImport([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		second, err := c.Import(ctx, cal.ID, parsed)
		if err != nil || second.Added != 0 || second.Updated != 2 {
			t.Fatalf("second import = %+v, %v", second, err)
		}
		from, to := utc("2026-05-01T00:00:00Z"), utc("2026-06-01T00:00:00Z")
		events, err := c.Events(ctx, nil, from, to)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"2026-05-11T09:00:00Z One", "2026-05-12T09:00:00Z Weekly", "2026-05-19T14:00:00Z Weekly (moved)", "2026-05-26T09:00:00Z Weekly"}
		if got := starts(events); !sameList(got, want) {
			t.Fatalf("events = %v, want %v", got, want)
		}

		_, exported, err := c.Export(ctx, cal.ID)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		if err := ical.NewEncoder(&b).Encode(exported); err != nil {
			t.Fatal(err)
		}
		c2, cal2 := openAccount(t, svc, srv.newAccount(t))
		reparsed, err := calendar.ReadImport([]byte(b.String()))
		if err != nil {
			t.Fatalf("the export doesn't read: %v\n%s", err, b.String())
		}
		again, err := c2.Import(ctx, cal2.ID, reparsed)
		if err != nil || again.Added != 2 || len(again.Failed) != 0 {
			t.Fatalf("re-import = %+v, %v", again, err)
		}
		events2, err := c2.Events(ctx, nil, from, to)
		if err != nil {
			t.Fatal(err)
		}
		if got := starts(events2); !sameList(got, want) {
			t.Errorf("re-imported events = %v, want %v", got, want)
		}
	})
}

// runUID is a UID unique to the run, so servers that keep UIDs across accounts never clash.
func runUID(name string) string {
	return name + "-" + strings.ToLower(rand.Text()[:10]) + "@example.org"
}
