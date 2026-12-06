# Calendar

The person's calendars, kept on each account's own mail server over CalDAV. Imapio stores nothing about events: every
route is a live CalDAV operation. Every route needs the access token and acts only on the caller's own accounts
([account ownership](README.md#account-ownership)).

Which CalDAV server an account uses is found as described in
[server-config.md](server-config.md#calendar-discovery).

## Calendars

`GET /api/v1/accounts/{accountID}/calendars` →

```json
{"available": true,
 "sync": {"url": "https://mail.example.com/dav/cal/", "username": "alice@example.com"},
 "calendars": [{"id": "…", "accountId": "…", "name": "Calendar", "color": "blue", "readOnly": false}]}
```

- `id` is opaque and one path segment; it names the calendar's collection on the server.
- `color` is one of the eight event colours or `null` (see [Calendar colours](#calendar-colours)).
- `readOnly` is `true` when the server refuses writes to it (a shared calendar, a subscription); events in it can't
  be created, changed or deleted, and it can't be renamed, recoloured or deleted.
- `sync` is what a phone's calendar app needs: the CalDAV address discovery found and the account's sign-in name.
  The password is the mail password.
- When the account has no calendar server: `200 {"available": false, "reason": "no_calendar_server"}`.
- When the account has a calendar server but no calendar that holds events, one named `Calendar` is made first.
  Calendars that hold no events (a phone's task lists) aren't listed.
- Which calendar new events go to, and which are hidden, are the person's
  [preferences](preferences.md#fields) (`calendarDefault:<accountId>`, `calendarHidden:<accountId>`), applied by the
  app. Without a usable default, new events go to the first writable calendar.

**Errors**: `502 calendar_unavailable` when the server can't be reached.

### Create a calendar

`POST /api/v1/accounts/{accountID}/calendars` with `{"name": "Work", "color": "green"}` → `201` with the Calendar.
It is made for events only (`MKCALENDAR` with `VEVENT` as its one component).

### Rename or recolour

`PATCH /api/v1/accounts/{accountID}/calendars/{calendarID}` with `name`, `color` or both → `200` with the Calendar.
`color: null` removes it.

### Delete a calendar

`DELETE /api/v1/accounts/{accountID}/calendars/{calendarID}` → `204`. The server deletes its events with it; the app
asks first. Guests of its events are mailed nothing.

**Errors** (create, rename, delete):

- `400 invalid_request` with `field`: `name` empty or over 100 characters; `color` not `null` or one of the eight.
- `404 not_found`: no such calendar.
- `409 calendar_read_only`: the calendar is read-only.
- `409 last_calendar`: deleting the account's last writable calendar.
- `409 calendar_kept`: the server refuses to delete this calendar (`403`); Stalwart keeps each account's own.
- `502 calendar_unavailable`: the server can't be reached, or refused the change.

### Calendar colours

A calendar's colour is stored as Apple's `calendar-color` property, which phones read, as these values. A colour
another app set reads as the nearest of the eight by RGB distance; none reads as `null`, drawn in blue. An event's
own `color` wins over its calendar's.

| Name | Written |
|---|---|
| `blue` | `#3B82F6` |
| `green` | `#16A34A` |
| `red` | `#DC2626` |
| `orange` | `#EA580C` |
| `yellow` | `#CA8A04` |
| `purple` | `#9333EA` |
| `pink` | `#DB2777` |
| `teal` | `#0D9488` |

Read back (`#RRGGBB` or `#RRGGBBAA`, alpha ignored), with Apple's own calendar colours as vectors:

| Stored | `color` |
|---|---|
| `#3B82F6` | `blue` |
| `#16A34A` | `green` |
| `#1E90FFFF` | `blue` |
| `#5AC8FAFF` | `blue` |
| `#FF2968FF` | `pink` |
| `#F64F59FF` | `pink` |
| `#FF9500FF` | `yellow` |
| `#63DA38FF` | `green` |
| `#CC73E1FF` | `purple` |
| none, or not a colour | `null` |

## Events in a range

`GET /api/v1/accounts/{accountID}/calendar/events?from=&to=&calendars=` → `200 {"events": [Event, …]}`

- `from` and `to` are RFC 3339 times, `from` before `to`, at most 62 days apart; otherwise `400 bad_request`.
- `calendars` is a comma-separated list of calendar ids; without it, every calendar of the account is included. Hidden
  calendars are left out by the app, not the server. An
  unknown id is `404 not_found`.
- Repeating events are expanded: each occurrence that overlaps the range is one Event. Sorted by `start`, then
  `title`.
- The frontend asks each account separately and merges the lists.

### Event

```json
{
  "calendarId": "…",
  "eventId": "…",
  "etag": "\"a1b2c3\"",
  "occurrence": "2026-05-11T09:00:00Z",
  "title": "Team sync",
  "start": "2026-05-11T09:00:00Z",
  "end": "2026-05-11T09:30:00Z",
  "allDay": false,
  "timeZone": "Europe/Paris",
  "location": "Room 2",
  "color": "green",
  "notes": "",
  "reminderMinutes": 10,
  "repeat": {"freq": "weekly", "interval": 1},
  "attendees": [{"address": "bob@example.org", "name": "Bob", "status": "accepted"}],
  "organizer": {"address": "alice@example.com", "name": "Alice"},
  "myStatus": null
}
```

- `eventId` is opaque and one path segment; it names the event's object on the server, shared by all its
  occurrences. `etag` is the object's, quoted as the server gave it.
- `occurrence` is the occurrence's original start (its `RECURRENCE-ID`) for a repeating event, in the form `start`
  takes; `null` for a single event.
- `start` and `end`: RFC 3339 in UTC for timed events; `YYYY-MM-DD` for all-day events, `end` exclusive (a one-day
  event on May 4 is `2026-05-04` – `2026-05-05`). An event without an end lasts an hour, or one day when all-day.
- `timeZone` is the IANA zone the event was written in, `null` for floating and all-day events. Repeats follow it,
  so a 09:00 Paris meeting stays at 09:00 across the summer-time change.
- `reminderMinutes` is minutes before `start` of the first display alarm, `null` without one.
- `repeat` is `null`, `{"freq": "daily|weekly|monthly|yearly", "interval": n}` plus at most one of `"until"` (a
  date, `YYYY-MM-DD`) or `"count"`, or `{"custom": true}` for a rule Imapio can't edit (several rules, `BYDAY` lists
  other than the start's weekday, `BYSETPOS` and the like). A custom rule is kept as it is when the event is saved
  with `{"custom": true}`.
- `attendees` is `[]` without any. `status` is `needs_action`, `accepted`, `tentative` or `declined`.
- `organizer` is `null` for an event without attendees. `myStatus` is the account's own answer when someone else
  organises the event, `null` otherwise.
- `notes` and `location` are `""` when absent.
- `color` is one of `blue`, `green`, `red`, `orange`, `yellow`, `purple`, `pink`, `teal` (iCalendar's `COLOR`, a CSS
  colour name, so other apps show it too), or `null` for none, drawn in the default blue. A `COLOR` another app wrote
  outside these reads as `null`.

## Change events

The body for create and change:

```json
{"calendarId": "…", "title": "Team sync", "start": "2026-05-11T09:00:00Z", "end": "2026-05-11T09:30:00Z",
 "allDay": false, "timeZone": "Europe/Paris", "location": "", "color": "green", "notes": "", "reminderMinutes": 10,
 "repeat": {"freq": "weekly", "interval": 1, "count": 10},
 "attendees": [{"address": "bob@example.org", "name": "Bob"}]}
```

`start`, `end` and `allDay` follow the Event's rules. Attendees' `status` is ignored on input: Imapio keeps what the
server holds and starts new attendees at `needs_action`.

### Create

`POST /api/v1/accounts/{accountID}/calendar/events` → `201` with the Event (its first occurrence for a repeating one). With
attendees, the account becomes the organiser and each attendee is mailed an invitation (`REQUEST`).

### Change

`PUT /api/v1/accounts/{accountID}/calendar/events/{eventID}?occurrence=&scope=this|all` with the body plus `"etag"` → `200`
with the Event.

- `scope=all` (the default) changes the whole event. On a repeating event, the times move every occurrence by the
  same amount.
- `scope=this` with `occurrence` writes an exception for that occurrence only; `repeat` is ignored.
- `calendarId` different from the event's moves the event to that calendar (`scope=all` only).
- Attendees added, or who see a change (title, times, place, notes, repeat), are mailed a `REQUEST`; those removed a
  `CANCEL`. Only when the account is the organiser; a reminder or colour change mails no one.
- Guest mail goes through the account's normal send, so Sent keeps a copy. When it can't be sent, the event is still
  saved and answered as usual, and the failure is logged: failing the request would make a retry save it twice.

### Delete

`DELETE /api/v1/accounts/{accountID}/calendar/events/{eventID}?occurrence=&scope=this|all&etag=` → `204`.

- `scope=this` with `occurrence` removes that occurrence only (an `EXDATE`).
- When the account organises it, attendees are mailed a `CANCEL`.

**Errors** (create, change, delete):

- `409 event_changed` with `{"event": Event}`: the server holds a newer copy than `etag`. The client shows it and
  lets the person decide again.
- `404 not_found`: the event or the calendar is gone.
- `409 calendar_read_only`: the calendar, or the one an event moves to, is read-only.
- `400 invalid_request` with `field`:
  - `end` not after `start`, or a time that doesn't parse;
  - an unknown `timeZone`;
  - `title` empty or over 500 characters; `location` over 500; `notes` over 10,000;
  - `color` other than `null` or one of the eight names (case ignored, answered lower-cased);
  - `reminderMinutes` below 0 or over 40,320 (four weeks);
  - `repeat` with an unknown `freq`, `interval` outside 1–999, both `until` and `count`, or `count` outside 1–999;
  - more than 100 attendees, or an attendee address that isn't one;
  - `scope=this` without `occurrence` (`400 bad_request`, as are an unknown `scope` and a malformed `occurrence`).
- `502 calendar_unavailable`: the calendar server can't be reached.

## Invitations

Invitations arrive and leave as mail (iMIP). A message carrying one gains `invitation` on its
[structure](messages.md#structure); answering it is in [messages.md](messages.md#invitations). Invitations Imapio
sends go through the account's normal send, so Sent keeps a copy.

## Test vectors: repeats expanded

Each vector is an event, a range, and the starts of the occurrences that come back.

| Event | Range | Occurrences |
|---|---|---|
| Weekly on Monday 09:00 Europe/Paris from 2026-03-23, `COUNT=3` | 2026-03-01 – 2026-04-30 | 2026-03-23T08:00Z, 2026-03-30T07:00Z, 2026-04-06T07:00Z (summer time) |
| Daily 10:00 UTC from 2026-01-01, `EXDATE` 2026-01-02 | 2026-01-01 – 2026-01-03 | 2026-01-01T10:00Z, 2026-01-03T10:00Z |
| Monthly on the 31st, from 2026-01-31 | 2026-01-01 – 2026-04-30 | 2026-01-31, 2026-03-31 (months without a 31st skipped) |
| Yearly all-day 2024-02-29 | 2025-01-01 – 2028-12-31 | 2028-02-29 |
| Weekly 09:00 UTC from 2026-05-04 with an exception on 2026-05-11 moved to 14:00 | 2026-05-04 – 2026-05-17 | 2026-05-04T09:00Z, 2026-05-11T14:00Z |

## Test vectors: repeat rules

How a rule reads back as `repeat`.

| `RRULE` | `repeat` |
|---|---|
| `FREQ=DAILY` | `{"freq": "daily", "interval": 1}` |
| `FREQ=WEEKLY;INTERVAL=2;COUNT=5` | `{"freq": "weekly", "interval": 2, "count": 5}` |
| `FREQ=MONTHLY;UNTIL=20261231T235959Z` | `{"freq": "monthly", "interval": 1, "until": "2026-12-31"}` |
| `FREQ=WEEKLY;BYDAY=MO` on an event starting Monday | `{"freq": "weekly", "interval": 1}` |
| `FREQ=WEEKLY;BYDAY=MO,WE` | `{"custom": true}` |
| `FREQ=MONTHLY;BYDAY=-1FR` | `{"custom": true}` |
| `FREQ=HOURLY` | `{"custom": true}` |
