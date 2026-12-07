# Conversations

A message is still `{folder, uid, uidValidity}`. A conversation is a set of them and has no id of its own.

**Linking.** Two messages are in one conversation when one names the other's `Message-ID` in `In-Reply-To` or
`References`, or both name a common id. Subjects never link.

**Members** come from the folder being read and from Sent (resolved as for the Sent copy of a send; none if there is
no Sent folder). When the folder read is Sent, they come from Sent alone. Messages in Trash or Spam join only when
that folder is the one read. A Sent message with the same `Message-ID` as one in the folder read is a copy of it (mail
to oneself) and is left out; same-id messages within one folder stay.

**Never grouped:** Drafts, Trash and Spam. For them the list route answers `400 invalid_request`
(`folder is listed per message`) and the client uses the message list instead.

Grouping is a per-person choice, the `conversations` preference (boolean, default `true`;
[preferences.md](preferences.md#fields)).

## List conversations

`GET /api/v1/accounts/{accountID}/folders/{folder}/conversations?limit=&before=&previews=`

Rows newest first by their latest member's date. `limit` is 1–100 (default 50). `before` is the previous page's
`nextBefore`.

```json
{
  "uidValidity": 12345,
  "conversations": [
    {
      "latest": { "uid": 812, "envelope": { "...": "as GET .../messages" }, "flags": [], "snippet": "Works for me.", "hasAttachments": false },
      "count": 4,
      "participants": [{ "name": "Bob", "address": "bob@example.org" }, { "name": "", "address": "test@localhost" }],
      "unread": true,
      "flagged": false,
      "muted": false,
      "hasAttachments": true,
      "members": [
        { "folder": "INBOX", "uid": 790, "uidValidity": 12345 },
        { "folder": "Sent", "uid": 41, "uidValidity": 777 },
        { "folder": "INBOX", "uid": 812, "uidValidity": 12345 }
      ]
    }
  ],
  "nextBefore": "2026-10-20T08:00:00Z|790"
}
```

- `latest` is the newest member **in the folder read** (a row is never led by a Sent copy), with the fields of a
  message list row. A conversation with no member in the folder has no row.
- `participants`: the distinct From addresses of all members, oldest first, at most 4. The person's own address
  (any of their accounts' `address`, else `imapUsername`) appears once, last, and is kept when the others are cut
  to 3.
- `unread`: any member in the folder read is unread. `flagged`, `hasAttachments`, `muted`: any member, Sent
  included; `muted` is a member with `$Muted`.
- `members`: oldest first, every member including Sent.
- `nextBefore` is opaque (it carries the folder's `uidValidity`); absent on the last page.
- `previews=deferred`: as for the message list, `latest.snippet` is empty and `latest.previewPending` true; the
  client fills them with `POST .../previews`. `inline` (the default) keeps them. Any other value is
  `400 bad_request`.
- One page costs at most three commands per folder: the latest members' summaries (which carry their flags), their
  previews unless deferred, and FETCH FLAGS for the other members.

**Errors**: as the message list: `401`, `404`, `502 imap_unavailable`; `400 invalid_request` with `field` for a
`limit` out of range or a malformed `before`; and `409 uid_validity_changed` only when the folder's `uidValidity`
changed since the `before` cursor was issued (otherwise a cursor from an older index continues from its date and
UID).

## One message's conversation

`GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation?v=`

The conversation of one message, for opening it from the list or a link. `v` is the folder's `uidValidity`,
optional (`400 bad_request` when not a number).

```json
{ "members": [ { "folder": "INBOX", "uid": 790, "uidValidity": 12345, "envelope": {}, "flags": ["\\Seen"], "snippet": "…", "hasAttachments": false, "inReplyTo": "", "messageId": "<a@example.org>" } ] }
```

- Oldest first, at most 200: when longer, the newest 200 with `"truncated": true`.
- A message with no relatives returns itself alone; so does any message in Drafts, Trash or Spam.

**Errors**: `404 not_found` (no such message), `409 uid_validity_changed`, `401`, `502`.

## Snippets

A message's `snippet`, in the message list, a row's `latest` and a conversation's members, stops where the quoted
history starts ([messages.md](messages.md#list-messages)), so a reply's preview shows the reply.

## Actions

There are no conversation routes for actions. Use [`POST .../messages/bulk`](messages.md#bulk-actions) with the
members as targets:

- archive, delete, move, spam: the members whose folder is the one read;
- read and unread, flag: all members.

## Mute

Muting is `set_flags` with `add: ["$Muted"]` on all members; unmuting removes it. Mute is offered only where the
folder's `keywords` is true ([folders-and-search.md](folders-and-search.md#list-folders)). New mail whose
`In-Reply-To` or `References` names a message carrying `$Muted` gets `\Seen` and `$Muted` when the server sees it
arrive, and is never notified ([live-and-notifications.md](live-and-notifications.md#new-mail-stream)). Mail that
arrived while nothing watched the account gets them at the next list of its folder.

### Test vectors: muted on arrival

| New message's headers | Muted messages' Message-IDs | Arrives muted |
|---|---|---|
| `In-Reply-To: <a@example.com>` | `<a@example.com>` | yes |
| `References: <x@example.com> <a@example.com>` | `<a@example.com>` | yes |
| `In-Reply-To: <b@example.com>` | `<a@example.com>` | no |
| none | `<a@example.com>` | no |

## Test vectors: conversations

| Input | Result |
|---|---|
| INBOX: A `<a@x>`; B In-Reply-To `<a@x>`; Sent: C References `<a@x> <b@x>` | one row, count 3, members A, C, B by date, `latest` = B (newest in INBOX) |
| INBOX: D and E, both subject "Invoice", no reply headers | two rows |
| INBOX: F References `<gone@x>`; G References `<gone@x>` (the parent is nowhere) | one row of 2 (common id) |
| INBOX: H In-Reply-To `<h@x>` (itself) | one row of 1 |
| Sent only: C | no row in INBOX |
| row with members INBOX 790 (seen), INBOX 812 (unseen) | `unread: true` |
| `GET .../messages/790/conversation` for A above | members A, C, B |
| INBOX: A `<a@x>`; Sent: A' `<a@x>` (mail to oneself) | one member, the INBOX copy |
| `limit=0` / `limit=101` | 400 `invalid_request`, field `limit` |
| reading Sent: C (Sent) replies to A (INBOX) | Sent rows hold C once; A is not a member |
| `GET .../folders/Drafts/conversations` | 400 `invalid_request` |
| PATCH preferences `{"conversations":"yes"}` | 400, field `conversations` |
| snippet of plain `Ten is fine.` + `On Oct 27, 2026, 10:36, Alice <a@example.org> wrote:` + `> The 14th…` | `Ten is fine.` |
| snippet of HTML `<p>Looks good.</p><p>On Oct 26, Alice wrote:</p><blockquote type=cite>…` | `Looks good.` |
| snippet of plain `Passt.` + `Am 26.10.2026 um 16:35 schrieb test@example.com:` + `> …` | `Passt.` |
| snippet of plain `> only a quote` | `> only a quote` |
| snippet of plain `Meet on Monday: room 2.` | `Meet on Monday: room 2.` |
