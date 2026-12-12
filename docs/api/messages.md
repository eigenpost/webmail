# Messages

Every route here is under `/api/v1/accounts/{accountID}` and needs the access token. `{folder}` is the folder's
server name, percent-encoded as one path segment. Errors not listed per route are the usual ones for a mail
route: `401 unauthenticated`, `404 not_found` (account, folder or message), `409 reauth_required`,
`502 imap_unavailable`, `500 internal_error` ([errors.md](errors.md)).

While an account's mail server is known not to answer, every IMAP-backed route for it returns
`502 imap_unavailable` within 2 s without contacting it ([live-and-notifications.md](live-and-notifications.md#server-state)).

## List messages

`GET /api/v1/accounts/{accountID}/folders/{folder}/messages?limit=&before=&beforeDate=&previews=&uids=`

Lists message summaries live from the server.

**Query**

- `limit`: 1–200, default 50. Out of range or not a number: `400 bad_request`.
- `before` + `beforeDate`: the cursor. Omit both for the first page. For the next page send the last row's `uid`
  as `before` and its `envelope.date` as `beforeDate` (a full RFC 3339 time, as the row has it). A message is
  included only if it sorts after the cursor: `date < beforeDate`, or `date == beforeDate && uid < before`.
- `previews`: `inline` (default) or `deferred`; anything else is `400 bad_request`. With `deferred`, every
  summary has `"snippet": ""` and `"previewPending": true` and no body text is fetched, so the rows come back
  faster; fill them in with [`POST .../previews`](#previews). `previewPending` is omitted otherwise.
- `uids`: fetch these messages instead of a page, `uids=12459,12458`. See [By UID](#by-uid).

**Order.** On servers with the SORT extension the list is by `envelope.date`, newest first, `uid` descending as
the tie-break. On servers without it (Gmail), it is newest *arrival* first, i.e. `uid` descending, which is also
Gmail's own web order; there the cursor is `before` alone and `beforeDate` is accepted but ignored. Clients echo
the last row's `uid` and `date` either way.

`before` alone is not a valid cursor on a date-sorted list: a moved or restored message gets a new, high UID with
an old date, so a UID-only cursor would skip or repeat messages.

**200 OK**

```json
{
  "uidValidity": 7,
  "messages": [
    {
      "uid": 991,
      "envelope": {"from": [{"name": "A Sender", "mailbox": "a", "host": "example.com", "email": "a@example.com"}], "to": [{"name": "", "mailbox": "b", "host": "example.com", "email": "b@example.com"}], "subject": "Hi", "date": "2026-07-24T10:00:00Z"},
      "flags": ["\\Seen"],
      "size": 4096,
      "snippet": "Thanks for sending this over, I'll take a look this afternoon and...",
      "hasAttachments": false
    }
  ]
}
```

- **Addresses.** Each entry of `envelope.from`, `to` and `cc` (`cc` omitted when empty) is
  `{"name", "mailbox", "host", "email"}`. `name` is the display name, empty when the address had none. `email` is
  `mailbox@host`, empty when either part is missing (for example group syntax markers). Show `name`, falling
  back to `email`; use `email` for anything address-shaped.
- **`snippet`** is a short plain-text preview, built from a small partial body fetch in the same round trip.
  `""` is a normal value (no previewable text), not an error. It stops where quoted history starts: in HTML at
  the first `<blockquote>`, `div.gmail_quote` or Outlook's `#divRplyFwdMsg`; in plain text at the first `>`
  line; and a trailing "On … wrote:" line (the verb last, or before the name as in "Am … schrieb Bob:") is
  dropped. When nothing of the message's own would be left, the snippet is the text as it starts. Vectors are
  in [conversations.md](conversations.md#test-vectors-conversations).
- **`hasAttachments`** says whether any part has the `attachment` role, by the same rules as
  [the structure](#structure).
- **Drafts.** A message is a draft when its `flags` hold `\Draft`.
- A message without a Date header sorts last.

### By UID

`uids=` takes 1–100 decimal UIDs, comma-separated, and returns those messages in list order; UIDs that don't exist
are omitted and duplicates collapse. `previews=deferred` applies as usual. `400 bad_request` for: 0 or more than
100 UIDs, a non-numeric or zero UID, an empty element (`5,,3`), `uids` given twice, or `limit`, `before` or
`beforeDate` present, even empty.

## Previews

`POST /api/v1/accounts/{accountID}/folders/{folder}/previews`

The second half of a list fetched with `previews=deferred`.

**Request** `{"uids": [12459, 12458]}`, 1–100 UIDs. An empty list is `400 bad_request`; more than 100 is
`413 batch_too_large`.

**200 OK** `{"previews": {"12459": "Hi…", "12458": ""}}`. Every requested UID that exists is a key; missing UIDs are
omitted; `""` means no previewable text. The server may fetch over several kept-open connections at once.

## Structure

`GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/structure?uidValidity=`

The message's headers and its parts, without the bodies. Never sets `\Seen`. `uidValidity` is optional.

**200 OK**

```json
{
  "headers": {"from": "Alice Example <alice@example.com>", "to": "...", "cc": "...",
              "subject": "...", "date": "...", "messageId": "...", "inReplyTo": "...",
              "references": "...", "replyTo": "..."},
  "size": 20981234,
  "text": "1",
  "html": "2.1",
  "parts": [
    {"path": "1", "type": "text/plain", "charset": "utf-8", "size": 812, "role": "text"},
    {"path": "2.1", "type": "text/html", "charset": "iso-8859-1", "size": 4410, "role": "html"},
    {"path": "2.2", "type": "image/png", "size": 5120, "contentId": "logo@example.com",
     "role": "inline"},
    {"path": "3", "type": "application/pdf", "size": 20971520, "filename": "invoice.pdf",
     "role": "attachment"}
  ]
}
```

- **Headers** are decoded (RFC 2047) UTF-8 strings; absent headers are omitted. `bcc` is present when the message
  has a Bcc header, which only a stored copy ever does (a draft or Sent); delivered mail never carries one.
- **`text` / `html`** name the part to show (the `multipart/alternative` choice: the first plain text that isn't
  empty, the last HTML), or are absent.
- **`disposition`**: the part's Content-Disposition (`inline` or `attachment`, lower-cased), omitted when absent.
- **Untyped parts**: a part with no Content-Type is `text/plain` (RFC 2045), whatever type the server reports for
  it.
- **`role`**: `text`, `html` (also any other unnamed plain-text or HTML alternative of the body), `inline` (an image with a Content-ID inside `multipart/related`, or an image with
  `disposition: inline` and no filename), or `attachment` (everything else that isn't a container). Containers
  (`multipart/*`) aren't listed. `message/rfc822` parts are attachments, their filename defaulting to the subject
  plus `.eml`.
- **`size`** is the encoded size the server reports, so approximate.
- **`filename`** is decoded (RFC 2047/2231); a missing name is omitted.
- **`senderVerified`**: `true` when the account's own mail server confirmed the sender
  ([vectors](#test-vectors-sender-verification)); omitted otherwise.
- **`invitation`**: when the message carries a calendar invitation, reply or cancellation (a `text/calendar` part
  with a `METHOD`), what it says and where it stands in the person's calendars; `null` otherwise. See
  [Invitations](#invitations).

**Errors**: `404 not_found`, `409 uid_validity_changed`, `400 bad_request` for a non-numeric `uid` or
`uidValidity`.

## Invitations

The `invitation` on a message's structure:

```json
{"method": "request", "uid": "…", "title": "Planning", "start": "2026-05-12T13:00:00Z",
 "end": "2026-05-12T14:00:00Z", "allDay": false, "occurrence": null,
 "organizer": {"address": "bob@example.org", "name": "Bob"}, "from": "bob@example.org",
 "status": "needs_action", "inCalendar": false, "calendarId": null, "eventId": null, "outdated": false}
```

- `method` is `request`, `reply` or `cancel`. Other methods (`publish`, `counter` and so on) give `null`.
- `start`, `end`, `allDay` and `occurrence` follow the [Event](calendar.md#event)'s rules; `occurrence` names the one
  occurrence a message is about, `null` for the whole event.
- `status`: for a `request`, the person's own answer as their calendar holds it (`needs_action` when the event isn't
  in it); for a `reply`, the sender's answer in the message; for a `cancel`, `null`.
- `inCalendar` with `calendarId` and `eventId` say whether and where the event (by `UID`) is in one of the account's
  calendars.
- `outdated` is `true` when the calendar holds a newer version of the event than the message (a later `SEQUENCE`);
  answering is then refused.
- An account without a calendar server still gets `invitation`, with `inCalendar: false`; answering or applying it
  is `409 no_calendar_server`.

### Answer

`POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/invitation` with
`{"answer": "accepted|tentative|declined", "calendarId": "…"}` → `200 {"invitation": …}`

Writes the event with that answer where it already is, else into the body's optional `calendarId` (the app sends
the person's default, see [Calendars](calendar.md#calendars)) or the account's first writable calendar, then mails the organiser a `REPLY`
through the account's normal send. Answering again changes the answer and mails a new `REPLY`. A declined event stays
in the calendar, marked declined.

### Apply

`POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/invitation/apply` → `200 {"invitation": …}`

- For a `reply`: records the sender's answer on the event's attendee.
- For a `cancel`: removes the event, or the occurrence it names.
- For a `request` from an organiser updating an event already in the calendar: writes the new version, keeping the
  person's answer.

**Errors** (both): `404 not_found` for the message, or when applying to an event in no calendar;
`409 invitation_outdated` when `outdated`; `409 no_calendar_server`; `409 calendar_read_only`;
`422 invalid_invitation` when the message has no invitation, the answer doesn't fit its method, or the message
isn't from someone who can change the stored event: an update or cancellation must come from the event's
organiser (and the account mustn't be that organiser), a reply from one of its guests answering for themselves to
an event the account organises;
`502 calendar_unavailable`. When the `REPLY` can't be sent, Answer fails with the [send](compose-and-drafts.md#send) route's codes
(`smtp_not_configured`, `send_rejected` and so on) after the calendar is written; answering again is safe.

## Parts

`GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{path}`

One part, `path` as in the structure. The content is streamed with its transfer encoding removed.
`Content-Type` is the part's type, with `charset` for text parts; `Content-Length` is set only when known after
decoding (otherwise chunked). Always `X-Content-Type-Options: nosniff` and `Content-Security-Policy: sandbox`.
Never sets `\Seen`. An unknown path is `404 not_found`.

### Whole message

`GET .../messages/{uid}/parts/-` (or `parts/` with no path) returns the complete original message, for download
or for reopening a draft:

- `Content-Type` is always `message/rfc822`.
- The body is byte-identical to what the mail server stores: every header and the full MIME body with all its
  attachments.
- No size limit beyond what the mail server serves; it streams like any part.
- It never changes `\Seen` or any other flag.
- There is no `Content-Disposition: attachment`. A client that wants a "Save as" fetches it, makes a `Blob` and
  saves it through a same-origin `blob:` link.

## Flags

`PATCH /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/flags`

```json
{"add": ["\\Seen"], "remove": [], "uidValidity": 7}
```

Adds and removes IMAP flags on one message. Mark read is `{"add": ["\\Seen"], "remove": []}`, mark unread
`{"add": [], "remove": ["\\Seen"]}`; any combination is accepted. `uidValidity` is optional. **204 No Content**.

**Errors**: `400 bad_request` (invalid `uid` or body), `404 not_found`, `409 uid_validity_changed`.

## Move

`POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/move`

```json
{"destFolder": "Trash", "uidValidity": 7}
```

`destFolder` is a real folder name, typically one of the folder list's `specialFolders`. `uidValidity` is the
source folder's, optional.

**200 OK** `{"newUid": 1042, "uidValidity": 9}`: the message's UID in `destFolder` and that folder's UIDVALIDITY.
Use `newUid`, never the old UID, to address the message there afterwards (an undo, say). Without UIDPLUS the
answer is `{"newUid": null}` and `uidValidity` is omitted: the move happened, and the client re-lists
`destFolder`.

**Errors**: `400 bad_request` (invalid `uid` or body), `404 not_found` (folder, message or `destFolder`),
`409 uid_validity_changed`.

## Copy

`POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy`

The same as move, but the original stays. Request `{"destFolder": "Receipts", "uidValidity": 7}`; **200 OK**
`{"newUid": 17, "uidValidity": 9}`, or `{"newUid": null}` without UIDPLUS.

## Delete forever

`POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete`

Removes one message from the account's Trash for good. The path names no folder because the route only ever acts
on Trash; `{uid}` is the UID in Trash. Body `{"uidValidity": 7}` (Trash's) or empty. **204 No Content**.

**Errors**: `404 unsupported_extension` when the account has no Trash, or the server lacks UIDPLUS (a single
message can't be removed safely without it); `409 uid_validity_changed`.

## Bulk actions

`POST /api/v1/accounts/{accountID}/messages/bulk`

One request for many messages, which may be in different folders.

```json
{
  "action": "set_flags",
  "targets": [{"folder": "INBOX", "uid": 101, "uidValidity": 7}, {"folder": "Receipts", "uid": 55}],
  "add": ["\\Seen"],
  "remove": []
}
```

| `action` | Extra fields | Does |
|---|---|---|
| `set_flags` | `add`, `remove` | Adds and removes flags |
| `move` | `destFolder` | Moves to `destFolder` |
| `delete` | | Moves to the account's Trash (not a permanent delete) |
| `permanent_delete` | | Removes from Trash for good |
| `spam` | | Sets `$Junk`, clears `$NotJunk` where the folder's PERMANENTFLAGS allow, then moves to the junk-role folder (shown as Spam) |
| `not_spam` | | Sets `$NotJunk`, clears `$Junk`, then moves to INBOX |

Each target's `uidValidity` is optional.

**Rejected before anything is touched**: empty `targets` or an unknown `action` is `400 bad_request`; more than 500
targets is `413 batch_too_large`. `spam` on an account without a junk folder is `422 no_junk_folder`.

**200 OK**, always one result per target, even when every target failed:

```json
{
  "results": [
    {"folder": "INBOX", "uid": 101, "error": null},
    {"folder": "Receipts", "uid": 55, "error": "Mail server did not respond"}
  ]
}
```

- `error` is `null` on success; failures are listed in [errors.md](errors.md#bulk-per-target-errors). A stale
  `uidValidity` fails that target only and touches nothing else in its folder.
- `move`, `delete`, `spam` and `not_spam` results add `newUid` (nullable, as for a single move), and the
  destination's `uidValidity` whenever `newUid` is known:
  `{"folder": "INBOX", "uid": 101, "error": null, "newUid": 900, "uidValidity": 9}`.
- `spam` and `not_spam` results also carry `ok` (boolean) and `destFolder`:
  `{folder, uid, ok, error, newUid, uidValidity?, destFolder}`. A target already in the destination fails with
  `already_there`.
- `permanent_delete` results carry no `newUid`. A target outside the account's Trash fails with `not_in_trash`, as
  does every target when the account has no Trash. On a server without UIDPLUS every Trash target fails with
  `Not supported by the mail server` and nothing is removed.

**Conversations** act through this route with the conversation's members as targets
([conversations.md](conversations.md#actions)).

## Delete all

`POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all`

Body `{"uidValidity": 7, "uidNext": 5088}`, both from the folder list, both required and non-zero
(`400 bad_request` otherwise). Only messages with a UID below `uidNext` are touched, so mail arriving meanwhile
stays.

**200 OK**

```json
{"count": 4987, "result": "moved", "moved": {"folder": "Trash", "uidValidity": 7, "uids": [[101, 5087]]}}
```

- `result` is `moved` (to Trash), or `deleted` (for good) in Trash, in the junk folder, or when the account has no
  Trash.
- `count` is how many messages it acted on.
- `moved` says where the messages went, from the server's COPYUID (RFC 4315), as `[first, last]` UID ranges.
  Absent when nothing moved or the server reported no COPYUID, in which case there is nothing to undo with.

**Errors**: `409 uid_validity_changed`.

## Move UIDs back

`POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids`

The undo of Delete all: moves `moved` back with one UID MOVE. Body `{"uidValidity", "uids", "destFolder"}`, where
`{folder}` and `uidValidity` are `moved`'s, `uids` its ranges, and `destFolder` the folder Delete all ran in.
**204 No Content**. UIDs no longer in `{folder}` are skipped.

**Errors**: `400 bad_request` (`uidValidity` 0, `uids` empty or over 1,000 ranges, a range with a 0 or with first
greater than last, `destFolder` empty); `409 uid_validity_changed`; `404 not_found` when `destFolder` is gone.

## Mark all as read

`POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read`

Body `{"uidValidity", "uidNext"}`, both required and non-zero, from the folder list.

**200 OK** `{"count": 412, "uids": [[101, 300], [305, 517]]}`

- Only messages below `uidNext` that were unread are marked read.
- `count`: how many it marked.
- `uids`: the UIDs it marked, as `[first, last]` ranges in this folder; omitted when `count` is 0 or the ranges
  would pass 1,000, in which case there is nothing to undo with.

**Errors**: `400 bad_request` when either field is 0 or missing; `409 uid_validity_changed`; `404 not_found` when
the folder is gone.

## Set flags on UIDs

`POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids`

The undo of Mark all as read. Body `{"uidValidity", "uids", "add", "remove"}`, one UID STORE; **204 No Content**.
UIDs no longer in the folder are skipped.

**Errors**: `409 uid_validity_changed`; `400 bad_request` when:

- `uidValidity` is 0;
- `uids` is empty or has more than 1,000 ranges;
- a range has a 0, or its first is greater than its last;
- `add` and `remove` are both empty;
- a flag is an empty string.

## Trusted senders

Senders whose remote images always load. They belong to the signed-in Eigenpost user, not to one mail account.

| Route | Request | Answer |
|---|---|---|
| `GET /api/v1/trusted-senders` | | `200 {"senders": [{"address": "alice@example.com", "createdAt": "..."}]}` |
| `POST /api/v1/trusted-senders` | `{"address": "alice@example.com"}` | `204`; idempotent; the address is lower-cased; an invalid one is `400 invalid_request` |
| `DELETE /api/v1/trusted-senders/{address}` | | `204`, also when it wasn't there |

## Test vectors: message identity

| Request | Folder state | Result |
|---|---|---|
| `?uids=5,3,9` | UIDs 3, 5 exist; date(5) > date(3) | `messages` = [5, 3], `uidValidity` present |
| `?uids=` | any | 400 `bad_request` |
| `?uids=1&limit=10` | any | 400 `bad_request` |
| `?uids=` + 101 UIDs | any | 400 `bad_request` |
| flags, `uidValidity: 7` | UIDVALIDITY 7 | 204 |
| flags, `uidValidity: 7` | UIDVALIDITY 8 | 409 `uid_validity_changed`, no STORE sent |
| flags, no `uidValidity` | UIDVALIDITY 8 | 204 (unchanged behaviour) |
| move, `uidValidity: 7`, dest UIDVALIDITY 9, UIDPLUS | src 7 | 200 `{"newUid": n, "uidValidity": 9}` |
| bulk, targets A (7 ✓) and B (stale) | A=7, B=8 | A `error: null`; B `error` starts `uid_validity_changed` |

## Test vectors: sender verification

`senderVerified` is true only when the account's own mail server added the verdict: the topmost
`Authentication-Results` header, with a `Received` header above it, whose authserv-id names the account's server.
That verdict must report `dmarc=pass` for the From domain, or `dkim=pass` with `header.d` equal to the From domain.
A header with any other authserv-id proves nothing.

For an account on `mail.example.org`, From `bob@example.net`. Each verdict below follows a `Received` header
unless the row says otherwise.

| Topmost `Authentication-Results` | Result |
|---|---|
| `mail.example.org; dmarc=pass header.from=example.net` | true |
| `mail.example.org; dkim=pass header.d=example.net; spf=fail` | true |
| `mail.example.org; dkim=pass header.d=other.example` | false |
| `evil.example; dmarc=pass header.from=example.net` | false |
| none | false |
| a forged pass below the server's own `dmarc=fail` | false |
| `mail.example.org; dmarc=pass header.from=example.net`, no `Received` above it | false |
