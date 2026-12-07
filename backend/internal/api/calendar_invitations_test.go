package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// inviteMail is a message from bob carrying a calendar part with method, as RFC 6047 lays
// it out.
func inviteMail(method string) string {
	return strings.ReplaceAll(`From: Bob <bob@example.org>
To: alice@example.com
Subject: Planning
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=utf-8

Planning
--alt
Content-Type: text/calendar; charset=utf-8; method=`+method+`

BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Example//Test//EN
METHOD:`+method+`
BEGIN:VEVENT
UID:planning@example.org
DTSTAMP:20260501T000000Z
SEQUENCE:0
DTSTART:20260512T130000Z
DTEND:20260512T140000Z
SUMMARY:Planning
ORGANIZER;CN=Bob:mailto:bob@example.org
ATTENDEE;CN=Alice;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:alice@example.com
END:VEVENT
END:VCALENDAR
--alt--
`, "\n", "\r\n")
}

type invitationRig struct {
	dav      *caldavtest.Server
	mail     *imaptest.Server
	sent     []smtp.OutgoingMessage
	calendar http.Handler
	messages http.Handler
}

// newInvitationRig serves the calendar and message routes for alice over fake CalDAV and
// IMAP servers, recording what is sent. INBOX holds a request (1), a plain message (2) and a
// cancellation (3). noServer gives the account no calendar server.
func newInvitationRig(t *testing.T, noServer bool) *invitationRig {
	t.Helper()
	rig := &invitationRig{dav: caldavtest.New(t)}
	rig.mail = imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			{UID: 1, Body: inviteMail("REQUEST")},
			{UID: 2, Body: "From: bob@example.org\r\nSubject: Hi\r\n\r\nHello\r\n"},
			{UID: 3, Body: inviteMail("CANCEL")},
		}},
		{Name: "Sent", Delimiter: "/", UIDValidity: 3, RealFetch: true, Attributes: []string{`\Sent`}},
	}))
	t.Cleanup(rig.mail.Close)
	resolve, _ := poolResolver(t, rig.mail, pool.Config{})
	svc := calendar.NewService(nil)
	open := func(ctx context.Context, accountID string) (*calendar.Client, error) {
		if noServer {
			return nil, calendar.ErrNoServer
		}
		return svc.Open(ctx, calendar.Account{ID: accountID, URL: rig.dav.Endpoint(), Username: caldavtest.User, Password: caldavtest.Password, Address: caldavtest.User})
	}
	sender := &fakeSender{SendFunc: func(_ smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
		rig.sent = append(rig.sent, msg)
		return smtp.SendResult{Accepted: msg.To, MessageID: msg.MessageID}, nil
	}}
	rig.calendar = NewCalendarHandlers(open, CalendarMail{Sender: sender, SMTP: fixedConfigResolver(testAccountSMTPConfig), IMAP: resolve})
	rig.messages = NewImapHandlers(resolve, WithInvitations(open))
	return rig
}

const inboxURL = "/api/v1/accounts/acc1/folders/INBOX/messages/"

func (rig *invitationRig) structure(t *testing.T, uid string) map[string]any {
	t.Helper()
	code, body := calendarCall(t, rig.messages, http.MethodGet, inboxURL+uid+"/structure", nil)
	if code != http.StatusOK {
		t.Fatalf("structure %s: %d %v", uid, code, body)
	}
	return body
}

func TestStructureInvitation(t *testing.T) {
	t.Parallel()
	rig := newInvitationRig(t, false)
	body := rig.structure(t, "1")
	inv, ok := body["invitation"].(map[string]any)
	if !ok || inv["method"] != "request" || inv["uid"] != "planning@example.org" || inv["title"] != "Planning" ||
		inv["start"] != "2026-05-12T13:00:00Z" || inv["from"] != "bob@example.org" || inv["status"] != "needs_action" ||
		inv["inCalendar"] != false || inv["calendarId"] != nil || inv["outdated"] != false {
		t.Errorf("invitation = %v", body["invitation"])
	}
	if v, present := rig.structure(t, "2")["invitation"]; !present || v != nil {
		t.Errorf("a message without one: %v (present %v)", v, present)
	}

	// Without a calendar server the invitation still shows, in no calendar.
	inv, _ = newInvitationRig(t, true).structure(t, "1")["invitation"].(map[string]any)
	if inv == nil || inv["method"] != "request" || inv["inCalendar"] != false {
		t.Errorf("no calendar server: %v", inv)
	}
}

// Answering writes the event with the answer and mails bob a REPLY through the normal send,
// with the copy in Sent; the cancellation then removes the event.
func TestAnswerAndApplyInvitation(t *testing.T) {
	t.Parallel()
	rig := newInvitationRig(t, false)
	code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"1/invitation", map[string]any{"answer": "accepted"})
	inv, _ := body["invitation"].(map[string]any)
	if code != http.StatusOK || inv["inCalendar"] != true || inv["status"] != "accepted" || inv["eventId"] == nil {
		t.Fatalf("answer: %d %v", code, body)
	}
	if len(rig.sent) != 1 {
		t.Fatalf("sent %d messages", len(rig.sent))
	}
	reply := rig.sent[0]
	if reply.From != caldavtest.User || len(reply.To) != 1 || !strings.Contains(reply.To[0], "bob@example.org") || reply.Calendar == nil ||
		reply.Calendar.Method != "REPLY" || !strings.Contains(string(reply.Calendar.Body), "PARTSTAT=ACCEPTED") {
		t.Errorf("reply = %+v", reply)
	}
	copies := rig.mail.MessagesIn("Sent")
	if len(copies) != 1 || !strings.Contains(copies[0].Body, "text/calendar") || !strings.Contains(copies[0].Body, "method=REPLY") ||
		!strings.Contains(copies[0].Body, "multipart/alternative") {
		t.Errorf("Sent = %+v", copies)
	}
	objects := rig.dav.Objects(rig.dav.Calendars()[0].Path)
	if len(objects) != 1 {
		t.Fatalf("objects = %v", objects)
	}
	if stored, _ := rig.dav.Object(objects[0]); !strings.Contains(stored, "PARTSTAT=ACCEPTED") {
		t.Errorf("stored = %s", stored)
	}
	// The message view now places it.
	if inv := rig.structure(t, "1")["invitation"].(map[string]any); inv["inCalendar"] != true || inv["status"] != "accepted" {
		t.Errorf("structure after answering: %v", inv)
	}

	for _, tc := range []struct {
		target string
		body   any
	}{
		{inboxURL + "1/invitation", map[string]any{"answer": "maybe"}},
		{inboxURL + "2/invitation", map[string]any{"answer": "accepted"}},
		{inboxURL + "3/invitation", map[string]any{"answer": "accepted"}},
	} {
		if code, body := calendarCall(t, rig.calendar, http.MethodPost, tc.target, tc.body); code != http.StatusUnprocessableEntity || body["error"] != "invalid_invitation" {
			t.Errorf("%s %v: %d %v", tc.target, tc.body, code, body)
		}
	}
	if code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"9/invitation", map[string]any{"answer": "accepted"}); code != http.StatusNotFound {
		t.Errorf("no message: %d %v", code, body)
	}

	code, body = calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"3/invitation/apply", nil)
	if inv, _ := body["invitation"].(map[string]any); code != http.StatusOK || inv["method"] != "cancel" || inv["inCalendar"] != false {
		t.Fatalf("apply cancel: %d %v", code, body)
	}
	if objects := rig.dav.Objects(rig.dav.Calendars()[0].Path); len(objects) != 0 {
		t.Errorf("objects after the cancel = %v", objects)
	}
	if code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"3/invitation/apply", nil); code != http.StatusNotFound {
		t.Errorf("apply to an event in no calendar: %d %v", code, body)
	}
}

// The answer goes to the calendar the body names when the event isn't stored yet.
func TestAnswerInvitationIntoCalendar(t *testing.T) {
	t.Parallel()
	rig := newInvitationRig(t, false)
	rig.dav.AddCalendar("home", "Home", "", false)
	work := rig.dav.AddCalendar("work", "Work", "", false)
	rig.dav.AddCalendar("shared", "Shared", "", true)
	_, body := calendarCall(t, rig.calendar, http.MethodGet, calendarsURL, nil)
	id := map[string]string{}
	for _, cal := range body["calendars"].([]any) {
		id[cal.(map[string]any)["name"].(string)] = cal.(map[string]any)["id"].(string)
	}
	if code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"1/invitation", map[string]any{"answer": "accepted", "calendarId": "nope"}); code != http.StatusNotFound || body["error"] != "not_found" {
		t.Errorf("unknown calendar: %d %v", code, body)
	}
	if code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"1/invitation", map[string]any{"answer": "accepted", "calendarId": id["Shared"]}); code != http.StatusConflict || body["error"] != "calendar_read_only" {
		t.Errorf("read-only calendar: %d %v", code, body)
	}
	if len(rig.sent) != 0 {
		t.Fatalf("sent %d messages for refused answers", len(rig.sent))
	}
	code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"1/invitation", map[string]any{"answer": "accepted", "calendarId": id["Work"]})
	if inv, _ := body["invitation"].(map[string]any); code != http.StatusOK || inv["calendarId"] != id["Work"] {
		t.Fatalf("answer: %d %v", code, body)
	}
	if objects := rig.dav.Objects(work); len(objects) != 1 {
		t.Errorf("work holds %v", objects)
	}
}

func TestInvitationNoCalendarServer(t *testing.T) {
	t.Parallel()
	rig := newInvitationRig(t, true)
	if code, body := calendarCall(t, rig.calendar, http.MethodPost, inboxURL+"1/invitation", map[string]any{"answer": "accepted"}); code != http.StatusConflict || body["error"] != "no_calendar_server" {
		t.Errorf("answer: %d %v", code, body)
	}
	if len(rig.sent) != 0 {
		t.Errorf("sent %d messages", len(rig.sent))
	}
}

// Saving an event with a guest invites them, and deleting it cancels, each through the normal
// send with a copy in Sent.
func TestSavedEventMailsGuests(t *testing.T) {
	t.Parallel()
	rig := newInvitationRig(t, false)
	_, body := calendarCall(t, rig.calendar, http.MethodGet, calendarsURL, nil)
	calID := body["calendars"].([]any)[0].(map[string]any)["id"].(string)
	draft := map[string]any{"calendarId": calID, "title": "Review", "start": "2026-05-11T07:00:00Z", "end": "2026-05-11T07:30:00Z",
		"attendees": []any{map[string]any{"address": "bob@example.org", "name": "Bob"}}}
	code, created := calendarCall(t, rig.calendar, http.MethodPost, eventsURL, draft)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, created)
	}
	if len(rig.sent) != 1 || rig.sent[0].Calendar == nil || rig.sent[0].Calendar.Method != "REQUEST" || rig.sent[0].Subject != "Invitation: Review" {
		t.Fatalf("sent = %+v", rig.sent)
	}

	// A change only the organiser sees (a reminder) mails no one.
	draft["etag"], draft["reminderMinutes"] = created["etag"], 10
	code, changed := calendarCall(t, rig.calendar, http.MethodPut, eventsURL+"/"+created["eventId"].(string), draft)
	if code != http.StatusOK || len(rig.sent) != 1 {
		t.Fatalf("reminder change: %d, sent %d", code, len(rig.sent))
	}

	if code, _ := calendarCall(t, rig.calendar, http.MethodDelete, eventsURL+"/"+created["eventId"].(string)+"?etag="+changed["etag"].(string), nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if len(rig.sent) != 2 || rig.sent[1].Calendar.Method != "CANCEL" {
		t.Fatalf("sent = %+v", rig.sent)
	}
	if copies := rig.mail.MessagesIn("Sent"); len(copies) != 2 {
		t.Errorf("Sent holds %d copies", len(copies))
	}
}
