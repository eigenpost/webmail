# Calendar

The person's calendars, kept on each account's own mail server over CalDAV. Eigenpost stores nothing about events: every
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
- `sync` is what a phone's calendar app needs: the address a phone reaches the calendars at, and the account's
  sign-in name. The password is the mail password. For the bundled server it is `https://`, the bundled IMAP
  host, then the path of its CalDAV listener (`http://mox:1080/dav/cal/` gives `https://mail.example.com/dav/cal/`):
  mox serves CalDAV on its public HTTPS listener too, while Eigenpost itself uses the private one. Otherwise it is the
  address discovery found or the operator file names. The Apple profile and the Android link use the same.
- When the account has no calendar server: `200 {"available": false, "reason": "no_calendar_server"}`. Also:
  - `reason: "calendar_access_needed"`: a Google account that hasn't allowed calendar access
    ([Google calendars](#google-calendars));
  - `reason: "provider_unsupported"`: a Microsoft account.
- `managed` is `"google"` for a Google account's calendars, else absent: their calendars can't be created,
  renamed, recoloured or deleted (`409 calendar_managed_elsewhere`); their events can.
- `phoneSetup` is `true` when [phone setup](#phone-setup) is offered: the server was found and isn't Google's or
  Microsoft's. `false` for linked accounts.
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

## Calendar sources

The sheet and the page show calendars from three kinds of source. Each source has an id (a UUID), distinct across
kinds; the preferences `calendarDefault:<id>` and `calendarHidden:<id>` take any of them.

- **Mail accounts**, under `/api/v1/accounts/{accountID}/` as above.
- **Linked calendar accounts** ([below](#linked-calendar-accounts)): every calendar and event route of this page
  also answers under `/api/v1/calendar-links/{linkID}/`, with the same bodies and errors, plus
  `409 link_needs_password` once the stored password stops working. Invitations from mail don't apply to them.
  Their `sync` is the link's own address and user name. A linked account has no mail to send invitations from,
  so its events' guests are read-only: the server keeps the attendees the object already holds, ignores
  `attendees` in a create or change, and mails nothing.
- **Subscriptions** ([below](#subscriptions)): read-only calendar links.

## Phone setup

One way in for every phone: a setup link, shown as a QR code to scan and opened directly by "Download" on the
device itself. The phone needn't be signed in to Eigenpost, so the link carries its own short-lived proof.

- `POST /api/v1/accounts/{accountID}/calendar/phone-link` → `200 {"url": "https://mail.example.com/calendar-setup/<token>",
  "expiresAt": "…"}`. The token is the account and the user sealed with an expiry 15 minutes ahead; nothing is
  stored, and it can be opened any number of times until then. `404 not_found` when `phoneSetup` is false or the
  account isn't the caller's.
- `GET /calendar-setup/{token}`, no sign-in, on the webmail's own origin:
  - an iPhone, iPad or Mac (by `User-Agent`): `200`, `Content-Type: application/x-apple-aspen-config`,
    `Content-Disposition: attachment; filename="calendar.mobileconfig"`. One CalDAV account (host, port, TLS,
    principal address, user name, a description naming the account), no password: the device asks for it.
    Installing it again replaces it.
  - an Android device: `302` to the DAVx5 link below, which opens its login with the server and user name filled in.
  - anything else: the profile, as for Apple.
  - an expired or altered token, or an account that is no longer the user's or no longer offers phone setup:
    `404` with a plain page.
- The DAVx5 link is `davx5://`, the URL-escaped `username`, `@`, then the `sync` `url`'s host and path.

| `sync` | Link |
|---|---|
| `{"url": "https://mail.example.com/dav/cal/", "username": "alice@example.com"}` | `davx5://alice%40example.com@mail.example.com/dav/cal/` |
| `{"url": "https://cal.example.org:8443/dav/", "username": "bob"}` | `davx5://bob@cal.example.org:8443/dav/` |

Setting up by hand uses `sync`: the address, the user name, and the mail password.

For an `eigenpost` mailbox the device's password is an app password, never the mailbox's own: next to the QR code the
page offers to create one with scope `calendar` (`POST …/app-passwords`, [accounts.md](accounts.md#app-passwords)),
shown once for the person to type when the phone asks. The profile still carries no password.

## Google calendars

- `POST /api/v1/accounts/{accountID}/calendar/access` → `200 {"url": "https://accounts.google.com/…"}`: where to
  send the browser to allow calendar access. It returns through the usual provider callback to
  `/settings/calendar`. `409 not_a_google_account` for any other account.
- Declining at Google changes nothing; mail keeps working.
- Google keeps its calendars itself: creating, renaming, recolouring and deleting answer
  `409 calendar_managed_elsewhere`.

## Linked calendar accounts

A calendar account without mail (iCloud with an app password, Fastmail, Nextcloud…), kept per Eigenpost user with its
password encrypted.

- `GET /api/v1/calendar-links` → `200 {"links": [{"id": "…", "address": "alice@example.org", "url":
  "https://cal.example.org/dav/", "username": "alice@example.org", "status": "ok"}]}`. `status` is `ok` or
  `needs_password`.
- `POST /api/v1/calendar-links` with `{"address", "username", "password", "url"}` → `201` with the link. `username`
  empty means the address; `url` empty means find it: the address's domain's `/.well-known/caldav`, then its
  `_caldavs._tcp` SRV record. A typed `url` that isn't itself a calendar address (a server's bare address) is
  tried, then that host's `/.well-known/caldav`. The sign-in is checked before it's saved.
- `PATCH /api/v1/calendar-links/{linkID}` with `{"password"}` → `200` with the link, after checking the sign-in.
- `DELETE /api/v1/calendar-links/{linkID}` → `204`. Nothing changes on the calendar server.

**Errors**:
- `400 invalid_request` with `field`: `address` not an address or over 320 characters; `username` over 320;
  `password` empty; `url` not `https` (or `http` to a local test host) or over 2,048.
- `422 calendar_server_not_found` with `field: "url"`: nothing found; the form asks for the address.
- `422 sign_in_failed`: the server refused the sign-in.
- `409 link_exists`: the same server and user name is already linked.
- `409 too_many_links`: 10 already.

## Subscriptions

Calendar links to `.ics` feeds (holidays, a published team calendar), read-only, kept per Eigenpost user. Phones don't
see them.

- `GET /api/v1/calendar-subscriptions` → `200 {"subscriptions": [{"id": "…", "url": "https://example.org/h.ics",
  "name": "Holidays", "color": "red", "stale": false, "fetchedAt": "2026-12-06T10:00:00Z"}]}`.
- `POST /api/v1/calendar-subscriptions` with `{"url", "name", "color"}` → `201` with the subscription, fetched once
  first. `webcal://` and `webcals://` become `https://`.
- `PATCH /api/v1/calendar-subscriptions/{subscriptionID}` with `name`, `color` or both → `200`.
- `DELETE /api/v1/calendar-subscriptions/{subscriptionID}` → `204`.
- `GET /api/v1/calendar-subscriptions/{subscriptionID}/events?from=&to=` → `200 {"events": [Event, …], "stale":
  false}`: Events as [below](#event), `calendarId` the subscription's id, `etag` `""`, read-only. `from` and `to`
  as for calendars.
- **Fetching:** at most once an hour per link for the whole install; 10 s, 5 MB and 10 redirects at most; private,
  loopback and link-local addresses are refused, after every redirect too. A failed refresh keeps the last copy for
  24 hours with `stale: true`.

**Errors**:
- `400 invalid_request` with `field`: `url` not `http`, `https`, `webcal` or `webcals`, or over 2,048 characters;
  `name` empty or over 100; `color` not `null` or one of the eight.
- `422 feed_unreachable`: it couldn't be fetched (or is a private address); `422 not_a_calendar`: it isn't one.
- `409 subscription_exists`; `409 too_many_subscriptions` (20).
- `502 feed_unreachable` on events, when there's no copy at all.

## Import and export

- `POST …/calendars/{calendarID}/import` (under an account or a link), `multipart/form-data` with `file` →
  `200 {"added": 2, "updated": 1, "failed": [{"uid": "…", "title": "…", "reason": "not_an_event"}]}`. Each event
  (its UID, with its exceptions) is one object written like any change: the same UID already there is replaced,
  others are added. `METHOD` is dropped and no invitation is mailed. `reason` is `not_an_event`, `invalid` or
  `refused` (the server refused it).
- `GET …/calendars/{calendarID}/export` → `200`, `text/calendar`, `Content-Disposition: attachment;
  filename="<calendar name>.ics"`: every object, with its time zones.

**Errors**: `413 too_large` over 5 MB; `400 too_many_events` over 5,000; `400 not_a_calendar`; `409
calendar_read_only`; and the calendar errors above.

### Test vectors: import

| Calendar before | File | Result |
|---|---|---|
| empty | 3 events, distinct UIDs | `added: 3` |
| the same 3 | the same file | `updated: 3`, still 3 events |
| empty | one UID with a master and one exception | `added: 1`, one object holding both |
| empty | an event with `METHOD:REQUEST` and attendees | `added: 1`, stored without `METHOD`, no mail sent |
| empty | a `VTODO` and an event | `added: 1`, `failed: [{"reason": "not_an_event"}]` |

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
  date, `YYYY-MM-DD`) or `"count"`, or `{"custom": true}` for a rule Eigenpost can't edit (several rules, `BYDAY` lists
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

`start`, `end` and `allDay` follow the Event's rules. Attendees' `status` is ignored on input: Eigenpost keeps what the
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
[structure](messages.md#structure); answering it is in [messages.md](messages.md#invitations). Invitations Eigenpost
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
