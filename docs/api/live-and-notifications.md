# Live updates and notifications

Two server-sent event streams keep an open app current, and Web Push reaches a closed one. Both streams are
`text/event-stream` responses that stay open (`Cache-Control: no-cache`, `X-Accel-Buffering: no`). Read them with
`fetch()` and the usual `Authorization: Bearer` header; `EventSource` can't set headers.

Each stream starts with the comment `: connected` and sends a `: heartbeat` comment every 25 s, so a client can tell a
quiet stream from a dead one. When the access token expires, the stream sends `event: token-expired` with data `{}` and
ends; the client refreshes its token and reconnects.

Live updates need the backend's kept-open IMAP connections. When the operator turns them off
(`EIGENPOST_IMAP_POOL=off`), both streams answer `404 unsupported_extension` and clients fall back to manual refresh.

## Folder events

`GET /api/v1/accounts/{accountID}/events?folder={folder}`

**Request headers**: `Authorization: Bearer …` (required); `Last-Event-ID: <id>` (optional, to resume).

```text
: connected

event: server
data: {"reachable": true}

id: 41
event: new
data: {"folder":"INBOX","uids":[12460],"exists":43}

id: 42
event: flags
data: {"folder":"INBOX","changes":[{"uid":12455,"flags":["\\Seen"]}]}

: heartbeat
```

| Event | Data | Client action |
|---|---|---|
| `new` | `{"folder","uids":[…],"exists"}` | Fetch those rows (the message list with `uids=`) and insert them in order |
| `removed` | `{"folder","uids":[…],"exists"}` | Drop those rows. If the open message is among them, say it no longer exists |
| `flags` | `{"folder","changes":[{"uid","flags":[…]}]}` | Update those rows' state |
| `flagsMayHaveChanged` | `{"folder"}` | Refetch the visible page (servers without CONDSTORE) |
| `inbox` | `{"messages","unseen"}` | Update the inbox counts in the folder list |
| `folderGone` | `{"folder"}` | Tell the person; reload the folder list |
| `reload` | `{"folder","reason"}` | Reload the folder in full (replay impossible, or the watch restarted) |
| `server` | `{"reachable": bool}` | Show or clear the "server not answering" state ([Server state](#server-state)) |
| `token-expired` | `{}` | Refresh the access token, then reconnect with `Last-Event-ID` |

- `exists` is the folder's message count after the change.
- **Event ids** are monotonic within one watch. On reconnect with `Last-Event-ID`, the server replays the missed
  events if they're within the recovery window (default 10 minutes); otherwise, or for an unknown id, it starts with
  `event: reload`.
- Clients ignore events they don't know.
- **Errors before the stream starts**, as JSON bodies: `401 unauthenticated`; `400 bad_request` without `folder`;
  `404 not_found` for an unknown folder or another user's account; `404 unsupported_extension` when live updates are
  off; `409 reauth_required`; `502 imap_unavailable`.
- **Limits**: one watch per account and folder serves any number of streams. Opening a stream never takes more than
  the account's allowance of watching connections.

## Server state

The `server` event says whether the account's mail server answers.

- Every stream sends the current state once right after `: connected`, then only when the server stops or starts
  answering.
- It carries no `id`, is not stored for replay, and doesn't change `Last-Event-ID`.
- The server counts as answering again only when it replies (a greeting and login, or a tagged OK, NO or BAD) to an
  attempt made after it stopped; a cancelled attempt, a closed connection or a deadline is never a reply.

**Failing fast.** While the account's server is not answering, every IMAP-backed route for it (folders, messages,
search, actions, drafts, the events stream's first snapshot) answers `502 imap_unavailable` within 2 s without
contacting it. `409 reauth_required` never marks the server as not answering. SMTP and ManageSieve talk to other
servers and are not gated: a send still goes out, and only its IMAP steps (the Sent copy, removing the draft) fail fast,
reported as usual. Eigenpost-side limits (no free connection, shutting down) never mark the server as not answering.

### Test vectors: server state

| Situation | Result |
|---|---|
| Stream opens while reachable | `: connected` then `event: server` `{"reachable": true}`; nothing more while it answers |
| Probe NOOP answers within 10 s | stays reachable; no event |
| Probe gets no answer for 10 s | event `{"reachable": false}` to every stream of that account |
| Request while unreachable | 502 `imap_unavailable` in < 2 s; no connection attempt |
| Probe succeeds after unreachable | event `{"reachable": true}`; next request goes through |
| Stream opens while unreachable | `: connected` then `event: server` `{"reachable": false}` |
| Request command silent 5 s, probe answers | request continues (slow server) |
| Request command silent 5 s, probe fails | request fails 502 within ~15 s; event `false` |
| Login rejected (`reauth_required`) | 409; no `server` event |
| All connection slots busy at probe time | probe uses one extra connection; result as above |
| Server answers again after backed-off watch | `{"reachable": true}`, then `reload` at once |

## New-mail stream

`GET /api/v1/notifications/events`

One stream for the signed-in person across every account, for notifications and unread counts. One per browser is
expected; a second from the same person is served alike.

| Event | Data | When |
|---|---|---|
| `arrived` | `{messages: [{accountId, folder, uid, uidValidity, from: {name, email}, subject}], count}` | New unread mail in notified folders, gathered over 2 s; `messages` holds at most 5, `count` all |
| `counts` | `{folders: [{accountId, folder, unseen}]}` | On connect, and whenever a notified folder's unseen count changes |
| `server` | `{accountId, reachable}` | An account's server stopped or started answering |
| `off` | `{}` | The person turned notifications off; the stream ends |

- The first `counts` lists every notified folder of every account; later ones may list only the folders that changed.
- `folder` is the server name; the client shows it by its role's name.
- **Not notified**: mail with `\Seen` on arrival; mail in a muted conversation ([conversations.md](conversations.md#mute)),
  which the server marks `\Seen` as it arrives; mail in the bundled server's Rejects folder; mail from the account's own addresses; mail the person moved in from
  Eigenpost within the last 15 minutes (an undo, Not spam, a restore from Trash: a new UID, but no news); Spam, Trash,
  Sent, Drafts; and folders that only show mail kept elsewhere (`\All`, `\Flagged`, `\Important`: Gmail's All mail,
  Starred and Important), which would count every arrival twice.
- The stream reads the person's choices ([preferences](preferences.md#notifications)) at connect and again when they
  change. The server always sends the full event; the browser shows what the person's choices ask for.
- **Errors**: `401 unauthenticated`; `404 unsupported_extension` when live updates are off.

### Test vectors: new-mail stream

| Situation | `arrived` | `counts` |
|---|---|---|
| One message from bob@example.net to alice's INBOX | one, count 1 | INBOX unseen +1 |
| Three messages within 2 s | one event, 3 messages, count 3 | +3 |
| 40 messages at once | one event, 5 messages, count 40 | +40 |
| Mail from alice@example.org (her own address) to her INBOX | none | +1 if unseen |
| Mail arriving already `\Seen` | none | unchanged |
| Mail in Spam | none | none |
| A reply to a conversation alice muted | none | unchanged (it arrives `\Seen`) |
| Mail in Rejects on the bundled server | none | none |
| Mail in Gmail's All mail (`\All`) chosen in `notifyFolders` | none | none |
| `notifyFolders:<id>` = `[]` | none for that account | none for it |

## Web Push

When no tab is open, the backend sends new-mail notifications through the browser's push service (RFC 8030), so an
installed app or a closed browser still hears of new mail.

### Routes

All need a session (the access token).

| Method and path | Request | Response |
|---|---|---|
| `GET /api/v1/push/key` | — | `200 { "enabled": true, "publicKey": "<base64url, uncompressed P-256 point>" }`, or `{ "enabled": false }` |
| `PUT /api/v1/push/devices` | `{ "endpoint": "https://…", "keys": { "p256dh": "<base64url>", "auth": "<base64url>" } }` | `204`. The same endpoint again updates its keys and moves it to this session |
| `DELETE /api/v1/push/devices` | `{ "endpoint": "https://…" }` | `204`, also when the endpoint is unknown |

`publicKey` is the server's VAPID application key, for `PushManager.subscribe`.

**Errors**:

- `400 push_endpoint_refused`: not https, or not one of the allowed push service hosts;
- `400 invalid_request`: keys missing or of the wrong length (`p256dh` 65 bytes, `auth` 16 bytes);
- `409 push_disabled`: the operator turned push off ([server-config.md](server-config.md#push)).

### Allowed push service hosts

`fcm.googleapis.com`, `*.push.apple.com`, `updates.push.services.mozilla.com`, `*.notify.windows.com`.

### Push payload

The payload is encrypted with `aes128gcm` (RFC 8291) and padded to 1024 bytes.

```json
{
  "kind": "arrived",
  "title": "Alice Example",
  "body": "Lunch on Friday?",
  "tag": "arrived:<accountId>:<folder>",
  "badge": 3,
  "open": { "accountId": "a1", "folder": "INBOX", "uid": 42, "uidValidity": 7 }
}
```

- `kind` is `arrived` (new mail), `reauth` (an account's stored password was refused) or `notice` (a scheduled message
  wasn't sent; [scheduled-send.md](scheduled-send.md#failure-reasons)).
- When several messages arrived in one folder of one account, `open` names that folder with no `uid` or `uidValidity`,
  and a tap opens the folder. It is `null` when they span folders or accounts.
- A `reauth` push always has `open: null`, uses `tag: "reauth:<accountId>"`, and has its own title and body.

**Wording by `notifyDetail`:**

| `notifyDetail` | One message | Several (n) |
|---|---|---|
| `full` | title: sender name (else address); body: subject | title: "n new messages"; body: the newest sender |
| `sender` | title: sender; no body | title: "n new messages"; no body |
| `none` | title: "New mail"; no body | title: "n new messages"; no body |

### Test vectors: push encryption

The implementation MUST reproduce RFC 8291 Appendix A exactly: from the same keys, salt and plaintext, the same
ciphertext.
