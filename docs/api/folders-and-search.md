# Folders and search

Every route here is under `/api/v1/accounts/{accountID}` and needs the access token. `{folder}` is the folder's
server name, percent-encoded as one segment. Errors not listed per route are the usual ones for a mail route
([errors.md](errors.md)).

## List folders

`GET /api/v1/accounts/{accountID}/folders`

Lists the folders live from the server.

**200 OK**

```json
{
  "folders": [
    {"name": "INBOX", "delimiter": "/", "attributes": ["\\HasNoChildren", "\\Subscribed"], "uidValidity": 12345, "exists": 42, "unseen": 3, "uidNext": 5088, "keywords": true}
  ],
  "specialFolders": {"trash": "Trash", "archive": null, "rejects": null, "reports": []},
  "subscriptionKnown": true
}
```

- `attributes` are the server's LIST attributes, special-use ones included (`\Sent`, `\Trash`, `\Junk`, `\Drafts`,
  `\Archive`, `\All`, `\Flagged`).
- `uidNext` is the folder's UIDNEXT, 0 when the server didn't answer it. Delete all and Mark all as read take it.
- `specialFolders.trash` and `specialFolders.archive` are the folders those actions use, resolved from SPECIAL-USE
  or, failing that, by name; `null` when nothing matches. The client shows or offers to make the folder from this,
  rather than resolving roles itself.
- `keywords` is `true` when the server lets keywords be stored on the folder's messages (its PERMANENTFLAGS has
  `\*`). Mute needs it ([conversations.md](conversations.md#mute)).
- `specialFolders.rejects` is, on the bundled mail server only, the folder that server sets refused mail aside in
  (its account's Rejects mailbox), once it exists; `null` elsewhere. It is treated like the junk-role folder: it
  counts toward no unread total and is never notified, and `not_spam` moves its mail to INBOX. When the account keeps
  no copies (`keepRefused` off, [accounts.md](accounts.md#junk-settings)), a folder named `Rejects` still answers
  here while it exists, so its last copies stay reachable.
- `specialFolders.reports` lists, on the bundled mail server only, the folders where that server files the DMARC
  and TLS reports other servers send about a domain, when this account receives them; `[]` elsewhere. They count
  toward no unread total, are never notified, and come after the person's own folders.
- `subscriptionKnown` is `true` when the server reported subscription state (`LIST RETURN SUBSCRIBED`). When it is
  `false`, `\Subscribed` is never present and its absence doesn't mean "not subscribed".

## Create a folder

`POST /api/v1/accounts/{accountID}/folders`

```json
{"parent": "", "name": "Receipts"}
```

`parent: ""` makes a top-level folder; otherwise the new folder nests under `parent`.

**201 Created**, one entry of the folder list:
`{"name": "Receipts", "delimiter": "/", "attributes": [], "uidValidity": 123, "exists": 0, "unseen": 0, "uidNext": 0}`

**Errors**: `400 bad_request` for an empty name or one over 255 bytes; `409 conflict` when the server refuses the name
(it exists, or breaks the server's naming rules). Deeper validation is the server's.

## Rename a folder

`PATCH /api/v1/accounts/{accountID}/folders/{folder}` with `{"newName": "Receipts 2026"}`. **204 No Content**.

**Errors**: `409 protected_folder` for a special-use folder; `409 conflict` when the server refuses the new name.

## Delete a folder

`DELETE /api/v1/accounts/{accountID}/folders/{folder}`. **204 No Content**.

**Errors**: `409 protected_folder` for a special-use folder. A folder with messages or subfolders is not refused;
confirming that is the client's job.

## Subscribe and unsubscribe

`POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe` and `.../unsubscribe`, no body. **204 No Content**.
The new state shows in the folder list's `attributes` (`\Subscribed`).

## Make a special folder

`POST /api/v1/accounts/{accountID}/special-folders/{role}`

`role` is `archive`, `trash` or `junk`. Answers **200** `{"name": "Archive"}`: the folder the account has for that
role, made first when it has none. A made folder is top-level, named `Archive`, `Trash` or `Junk`, and carries its
special use when the server has CREATE-SPECIAL-USE. Clients call it before an Archive, Delete or Report spam on an
account without that folder.

**Errors**: `400 bad_request` for any other role; `409 conflict` when the server refuses the name.

## Folder order

The person's own order of their non-special folders is a preference, `folderOrder:<accountId>`
([preferences.md](preferences.md#folder-order)). Special folders always keep the role order Inbox, Drafts, Sent,
Archive, All mail, Flagged, Spam, Trash and come first; the junk-role folder is shown as "Spam".

### Test vectors: folder sort

Special folders keep the role order Inbox, Drafts, Sent, Archive, All mail, Flagged, Spam, Trash.

| Server order | Stored order | Shown |
|---|---|---|
| Trash, Work, INBOX, Bills | none | INBOX, Trash, Work, Bills |
| Trash, Work, INBOX, Bills | Bills, Work | INBOX, Trash, Bills, Work |
| Work, Bills, Notes | Bills | Bills, Work, Notes |
| Work, Bills | Old, Bills, Work | Bills, Work |
| INBOX, Work | INBOX, Work | INBOX, Work (special folders in the stored order are ignored) |

Folders the stored order doesn't name follow the named ones in server order; names no longer on the server are
ignored.

## Search

`GET /api/v1/accounts/{accountID}/search?q=&scope=&folder=&limit=&before=&unread=&flagged=&attachments=&from=&to=&since=&until=&larger=`

**Query**

- `q`: the words to find. Required unless at least one filter below is given; with neither the answer is
  `400 bad_request`.
- `scope`: `folder` (default) or `all_folders`.
- `folder`: the folder to search; required with `scope=folder` (`400 bad_request` otherwise), ignored with
  `all_folders`.
- `limit`, `before`: search's own cursor. With `scope=folder`, `before` is a UID and results are the matches with a
  lower UID. With `scope=all_folders`, `limit` applies to the total and the cursor is `folder:uid`.

**Filters**, all combined with each other and with `q`:

| Param | Value | IMAP |
|---|---|---|
| `unread` | `1` | `NOT SEEN` |
| `flagged` | `1` | `FLAGGED` |
| `attachments` | `1` | `OR HEADER Content-Type "multipart/mixed" KEYWORD $HasAttachment` (the keyword only where the server lists it) |
| `from` | text, 1–200 characters | `FROM "<text>"` |
| `to` | text, 1–200 characters | `OR TO "<text>" CC "<text>"` |
| `since` | `YYYY-MM-DD` | `SINCE <date>` |
| `until` | `YYYY-MM-DD` (inclusive) | `BEFORE <until + 1 day>` |
| `larger` | whole MB, 1–1000 | `LARGER <n × 1048576>` |

A toggle is on only when its value is exactly `1`; an empty text or date parameter counts as absent. A bad value is
`400 bad_request` with `field`: a malformed date, `since` after `until`, `larger` out of range, text too long or
holding control characters.

**200 OK**

```json
{
  "results": [
    {
      "folder": "INBOX",
      "uidValidity": 7,
      "message": {
        "uid": 42,
        "envelope": {"from": [{"name": "", "mailbox": "a", "host": "example.com", "email": "a@example.com"}], "to": [{"name": "", "mailbox": "b", "host": "example.com", "email": "b@example.com"}], "subject": "Invoice", "date": "2026-07-01T10:00:00Z"},
        "flags": ["\\Seen"],
        "size": 4096,
        "snippet": "Please find the attached invoice for last month...",
        "hasAttachments": true
      }
    }
  ],
  "skipped": ["attachments"]
}
```

- `message` has the shape of a message list row ([messages.md](messages.md#list-messages)); `uidValidity` is that
  result's folder's.
- `results: []` means no matches; it isn't an error.
- `skipped` is present only when the server refused some filters, which were then dropped; it lists their
  parameter names.

**Errors**: as the message list; `404 unsupported_extension` when the server can't search.

### Test vectors: mail address filters

The app's mail address carries the search and filters:
`/mail/<folder>[/<uid>]?q=…&scope=all&unread=1&flagged=1&att=1&from=…&to=…&since=…&until=…&larger=…`. Presets
("last 7 days") are stored as dates. Leaving the folder clears every one of these, as it clears `q`.

| Address query | Filters |
|---|---|
| `?unread=1` | unread |
| `?flagged=1&att=1` | flagged, attachments |
| `?from=alice&since=2026-11-20&until=2026-11-27` | from "alice", 20–27 Nov 2026 |
| `?larger=5&scope=all&q=invoice` | larger than 5 MB, all folders, words "invoice" |
| `?unread=0` | (none: only `1` turns a toggle on) |
| `?since=2026-13-01` | (dropped: invalid date) |
