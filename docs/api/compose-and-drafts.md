# Compose and drafts

Routes under `/api/v1/accounts/{accountID}` need the access token and act on one of the caller's accounts. Errors not
listed per route are the usual ones ([errors.md](errors.md)).

## The message body

Send, drafts and scheduled send take the same JSON body:

```json
{
  "from": "alice@example.com",
  "to": ["bob@example.org"],
  "cc": [],
  "bcc": [],
  "subject": "Hi",
  "textBody": "Hello!",
  "htmlBody": null,
  "attachments": [
    {"filename": "notes.pdf", "mimeType": "application/pdf", "contentBase64": "..."}
  ]
}
```

Optional fields, each described below: `draftUid`, `inReplyTo`, `references`, `origin`, `attachOriginal`,
`keepAttachments`, and `contentId` on an attachment.

- `contentBase64` is decoded as a stream into the outgoing message; the decoded bytes are never held whole.
- A request body over 35 MiB is `413 payload_too_large` before any IMAP or SMTP work. The composed message is also
  capped at 35 MiB, or lower when the server's SIZE says so.
- A send or draft with no `textBody` and no `htmlBody` is valid when it has at least one attachment or an
  `attachOriginal` (a forward as attachment opens with an empty body). With neither, it is `400 invalid_request`.
- The delivered message never carries a `Bcc` header. Stored copies (drafts and the Sent copy) keep it.

## Send

`POST /api/v1/accounts/{accountID}/messages`

**200 OK**, also when some recipients were refused:

```json
{
  "accepted": ["bob@example.org"],
  "rejected": {},
  "messageId": "<generated-id@eigenpost.local>",
  "sentCopy": "saved",
  "draftRemoved": null
}
```

- `rejected` maps each refused recipient to `Refused by the mail server` (the server's reason is logged, not
  returned).
- `sentCopy`:
  - `"saved"`: Eigenpost appended the copy to Sent (made if missing), with Bcc kept and `\Seen` set;
  - `"server"`: the provider files sent mail itself (Gmail, seen by `X-GM-EXT-1`, or a known Microsoft 365 /
    Outlook.com host), so no copy was appended;
  - `"failed"`: the copy could not be appended. The send itself succeeded.
- `sentCopyError`: present only when `sentCopy` is `"failed"`; always `Sent, but not saved to Sent`.
- `draftRemoved`: `null` without `draftUid`; `true` when the draft was removed; `false` when the send succeeded but
  the draft is still in Drafts.
- `originMarked`: present when `origin` was sent; whether the original got its flag.

**Errors**:

- `400 invalid_request`: no `from`, no recipient, no body (see above), or an invalid optional field (`field` names it);
- `413 payload_too_large`;
- `422 send_rejected`: the server refused the message or every recipient, with
  `"rejected": {"bad@example.com": "Refused by the mail server"}`. Nothing is written to Sent and the draft is left
  alone;
- `409 smtp_not_configured`: the account has no outgoing server;
- `409 uid_validity_changed`, `404 not_found`: the `attachOriginal` message changed or is gone; nothing was sent;
- `409 draft_gone`: `keepAttachments` names a draft that no longer exists;
- `409 reauth_required`, `502 imap_unavailable`.

The SMTP step doesn't depend on the IMAP server: while the IMAP server is down a send still goes out, and only its
IMAP steps (the Sent copy, removing the draft) fail, as `sentCopy` and `draftRemoved` report.

## Drafts

Drafts are ordinary messages flagged `\Draft \Seen` in the account's Drafts folder, made as `Drafts` if none
resolves. Eigenpost stores nothing else about them. Changes to one account's drafts are serialized in the Eigenpost
process, so two tabs can't interleave a replace.

### Save a new draft

`POST /api/v1/accounts/{accountID}/drafts`. Every field is optional; `{}` is valid. The server composes the full MIME
message, with a `Bcc` header when there are Bcc recipients.

**201 Created**

```json
{"uid": 812, "folder": "Drafts", "attachments": []}
```

`attachments` lists the attachment and inline parts of the new draft in the order written, so the next save can
keep them ([Kept attachments](#kept-attachments)).

**Errors**: `400 invalid_request` (bad JSON, bad base64, an invalid field); `413 payload_too_large`;
`502 imap_unavailable`, including "saved, but its UID could not be determined" (the client re-lists Drafts).

### Replace a draft

`PUT /api/v1/accounts/{accountID}/drafts/{uid}` (autosave). Checks that `{uid}` still exists with `\Draft`, appends
the new version, then removes `{uid}`. Safe to call repeatedly.

**200 OK**

```json
{"uid": 813, "folder": "Drafts", "previousRemoved": true, "attachments": [{"path": "2", "filename": "plan.pdf", "mimeType": "application/pdf", "size": 48213, "contentId": null}]}
```

`previousRemoved: false` means the new version is saved (use the new `uid` from now on) but the old copy is still
there, for example on a server without UIDPLUS.

**409 draft_gone**: `{uid}` no longer exists or isn't a draft (replaced in another tab, discarded or sent); nothing was
appended. The client decides what to do next, such as saving as a new draft.

**Other errors**: as for a new draft.

### Discard a draft

`DELETE /api/v1/accounts/{accountID}/drafts/{uid}`. Removes it from Drafts for good; it never goes to Trash, and the
route never touches another folder. **204 No Content**.

**Errors**: `404 not_found` (no such UID); `404 unsupported_extension` when the server lacks UIDPLUS: the draft is left
flagged `\Deleted` and no folder-wide EXPUNGE is issued.

### Open a draft

There is no draft-read route. Read it with the [structure](messages.md#structure) and
[parts](messages.md#parts) of the message in Drafts. Drafts written by Eigenpost guarantee:

- a `Bcc` header when the draft has Bcc recipients (the structure's `headers.bcc`);
- a body that is `text/plain`, `text/html`, or `multipart/alternative` with both;
- attachments as `Content-Disposition: attachment` parts with a filename;
- `In-Reply-To` and `References` when the draft was a reply.

Whether a message is a draft is the `\Draft` flag in its list row.

### Send a draft

Send with `"draftUid": 813`: the draft is removed after the send succeeds (`draftRemoved`).

## Replies and forwards

### Threading headers

```json
{
  "inReplyTo": "<orig-123@example.com>",
  "references": ["<root-1@example.com>", "<orig-123@example.com>"]
}
```

Accepted by send and drafts.

- Each value must be one message-id `<local@domain>`: printable ASCII, no whitespace, CR, LF or inner `<`/`>`, at
  most 900 characters (so the header stays within RFC 5322's 998-octet line). Otherwise `400 invalid_request`. An
  empty `inReplyTo` is invalid (omit it instead); more than 100 `references` is invalid.
- The backend writes `In-Reply-To` and `References`, keeping the first id and the last 10 when more than 11 are
  given.

### Marking the original and attaching it

```json
{
  "origin": {"folder": "INBOX", "uid": 42, "uidValidity": 7, "action": "reply"},
  "attachOriginal": {"folder": "INBOX", "uid": 42, "uidValidity": 7}
}
```

- `origin` is send only. `action` `reply` sets `\Answered` on the original, `forward` sets `$Forwarded`, after the SMTP
  server accepts the message. A failure there doesn't fail the send (`originMarked: false`).
- `attachOriginal` is accepted by send and drafts, so a forward as attachment saved as a draft keeps the original.
  The original is attached byte-identical as `message/rfc822`, named from its subject plus `.eml`. A changed
  UIDVALIDITY or a missing message is `409 uid_validity_changed` or `404 not_found` before anything is sent.

### Test vectors: reply and forward

Subjects are built by the frontend. References: both sides (the frontend builds the list, the backend trims what it
receives).

| Original subject | Action | Result |
|---|---|---|
| `Lunch` | reply | `Re: Lunch` |
| `Re: Lunch` | reply | `Re: Lunch` |
| `AW: Lunch` | reply | `AW: Lunch` |
| `RE:Lunch` | reply | `RE:Lunch` |
| `Re[2]: Lunch` | reply | `Re[2]: Lunch` |
| `Lunch` | forward | `Fwd: Lunch` |
| `Re: Lunch` | forward | `Fwd: Re: Lunch` |
| `Fwd: Lunch` | forward | `Fwd: Lunch` |
| `WG: Lunch` | forward | `WG: Lunch` |

| Original references | Original message-id | Sent References |
|---|---|---|
| (none) | `<a@x>` | `<a@x>` |
| `<r1@x> <r2@x>` | `<a@x>` | `<r1@x> <r2@x> <a@x>` |
| 15 ids `<r1@x>`…`<r15@x>` | `<a@x>` | `<r1@x>` `<r7@x>`…`<r15@x>` `<a@x>` (11 ids) |

Rule: the list is the original's References followed by its Message-Id; when it has more than 11 ids, keep the first
and the last 10. The frontend builds the list; the backend enforces the same trim on whatever it receives.

### Test vectors: reply recipients

Both sides: the frontend for the app's replies, the backend for drafts an assistant writes. Own addresses are the
account's `address` (and the person's other accounts' addresses). Comparison ignores case; nobody appears twice.

| Original | Own | Reply | Reply all |
|---|---|---|---|
| From `alice@example.com`, To `me@example.org` | `me@example.org` | To `alice@example.com` | To `alice@example.com` |
| From `alice@example.com`, Reply-To `list@example.net`, To `me@example.org` | `me@example.org` | To `list@example.net` | To `list@example.net` |
| From `alice@example.com`, To `me@example.org, bob@example.com`, Cc `carol@example.net` | `me@example.org` | To `alice@example.com` | To `alice@example.com`, Cc `bob@example.com, carol@example.net` |
| From `me@example.org`, To `alice@example.com`, Cc `bob@example.com` | `me@example.org` | To `alice@example.com` | To `alice@example.com`, Cc `bob@example.com` |
| From `me@example.org`, To `me@example.org` | `me@example.org` | To `me@example.org` | To `me@example.org` |
| From `Alice <ALICE@example.com>`, To `me@example.org`, Cc `alice@example.com` | `me@example.org` | To `Alice <ALICE@example.com>` | To `Alice <ALICE@example.com>` |

Rule: Reply goes to every Reply-To address, else From; to the original To when From is one of the own addresses.
Reply all adds the original To and Cc (only Cc for one's own mail) as Cc. Own addresses never appear, except that a
reply whose only recipient is oneself goes to oneself.

### Test vectors: plain-text quote (assistant drafts)

Drafts an assistant writes are plain text. The backend builds the body; the attribution and forward lines use the
person's language (the English strings shown), and the Date header as the original carries it.

| Kind | Written text | Original | Body |
|---|---|---|---|
| reply | `Sure.` | Date `Mon, 2 Nov 2026 10:00:00 +0100`, From `Alice <alice@example.com>`, text `Lunch?\n\nAt 12` | `Sure.\n\nOn Mon, 2 Nov 2026 10:00:00 +0100, Alice wrote:\n> Lunch?\n>\n> At 12` |
| reply | `Sure.` | no Date, From `alice@example.com`, text `Lunch?` | `Sure.\n\nalice@example.com wrote:\n> Lunch?` |
| forward | `FYI` | From `alice@example.com`, Date `Mon, 2 Nov 2026 10:00:00 +0100`, Subject `Lunch`, To `me@example.org`, text `Lunch?` | `FYI\n\n---------- Forwarded message ----------\nFrom: alice@example.com\nDate: Mon, 2 Nov 2026 10:00:00 +0100\nSubject: Lunch\nTo: me@example.org\n\nLunch?` |

A signature (the account's default for new messages or for replies) goes after the written text as `\n\n-- \n` and the
signature's text, before the quote; its HTML becomes text by the HTML-to-text vectors below. Subjects and References
follow the vectors above. Original text has trailing whitespace on each line kept and ends without a final newline.

## Inline pictures

An attachment may carry `contentId`:

```json
{"filename": "logo.png", "mimeType": "image/png", "contentBase64": "…", "contentId": "logo@example.com"}
```

- `contentId` is 1–250 printable ASCII characters with no `<`, `>`, space or control characters. Otherwise
  `400 invalid_request` with field `attachments[i].contentId`.
- Such an attachment is written as `Content-Disposition: inline; filename=…` with `Content-ID: <contentId>`, and the
  HTML refers to it as `cid:<contentId>`.
- With at least one inline attachment and `htmlBody` set, the body is
  `multipart/related; type="multipart/alternative"`, holding the alternative and then the inline parts, inside
  `multipart/mixed` when there are other attachments. Without `htmlBody`, inline attachments are written as ordinary
  attachments.
- Inline parts count toward the 35 MiB request limit.

## Kept attachments

A draft's attachments are uploaded once. Later saves and the final send name them by their part path in the draft
being replaced, and the backend streams them from the server into the new message; the browser never uploads or
downloads them again.

```json
{"subject": "Plan", "htmlBody": "…", "keepAttachments": ["2", "3.1"]}
```

- Allowed on `PUT /drafts/{uid}` (parts of draft `{uid}`) and on send with `draftUid` (parts of that draft).
  Elsewhere it is `400 invalid_request` with field `keepAttachments`.
- Each path must be an attachment or inline part of that draft (the structure's roles); otherwise `400` with field
  `keepAttachments[i]`. A missing draft is `409 draft_gone`.
- A kept part keeps its filename, type and `Content-ID`. It is written after the uploaded attachments, in the order
  given. It counts toward no request limit, but the composed message's cap still applies.
- The draft replies' `attachments` list the paths for the next save.

### Test vectors: compose

| Input | Result |
|---|---|
| attachment `contentId: "a@b"` with `htmlBody` `<img src="cid:a@b">` | `multipart/related` part with `Content-ID: <a@b>`, `inline` |
| same, plus one ordinary attachment | `multipart/mixed` → [`multipart/related` → [`multipart/alternative`, image], attachment] |
| `contentId` with no `htmlBody` | written as an ordinary attachment |
| `contentId: "<a@b>"` / `"a b"` / `""` | 400, field `attachments[0].contentId` |
| `POST /signatures` `{"name":"  ","html":""}` / name of 65 characters | 400, field `name` |
| `POST /signatures` `html` of 524,288 bytes / 524,289 bytes | 201 / 400, field `html` |
| `POST /signatures` when the user has 20 | 409 `too_many_signatures` |
| `PUT /accounts/a1/signature-defaults` `{"newSignatureId":"<bob's>","replySignatureId":null}` | 400, field `newSignatureId` |
| `DELETE /signatures/s1` where account a1 has `newSignatureId: "s1"` | 204; a1's `newSignatureId` is `null` |
| `PUT /drafts/812` `keepAttachments: ["2"]`, where part 2 of 812 is `plan.pdf` | 200; the new draft's `attachments` lists `plan.pdf` with the same bytes |
| `PUT /drafts/812` `keepAttachments: ["9"]` (no such part) / `["1"]` (the body) | 400, field `keepAttachments[0]` |
| `POST /drafts` with `keepAttachments` / `POST /messages` with it and no `draftUid` | 400, field `keepAttachments` |
| `POST /messages` `draftUid: 813`, `keepAttachments: ["2"]` | the sent message and its Sent copy carry `plan.pdf`; the draft is removed |
| Sent: To `Bob <BOB@example.org>` ×2; INBOX: From `bob@example.org` ×1, From own address ×4 | `[{"name":"Bob","address":"bob@example.org","sent":2,"received":1}]` |
| PATCH preferences `{"composeFormat":"plain"}` / `{"composeFormat":"html"}` | 200 / 400, field `composeFormat` |

## Signatures

A person's signatures belong to their Eigenpost user, not to one mail account. Each account picks a default for new
messages and one for replies and forwards.

```json
{"id": "6f1c…", "name": "Full", "html": "<p><strong>Alice</strong><br><img src=\"data:image/png;base64,…\" width=\"160\"></p>",
 "updatedAt": "2026-10-27T10:00:00Z"}
```

- `name`: 1 to 64 characters after trimming (Unicode code points).
- `html`: stored as sent; the backend doesn't parse it. Pictures are `data:image/png|jpeg|gif;base64,…` URLs inside it,
  which compose sends as inline parts (`cid:`). At most 512 KiB (UTF-8 bytes).
- At most 20 signatures per user.

| Route | Request | Reply |
|---|---|---|
| `GET /api/v1/signatures` | | `200 {"signatures": [...]}`, oldest first |
| `POST /api/v1/signatures` | `{"name", "html"}` | `201` the signature |
| `PUT /api/v1/signatures/{id}` | `{"name", "html"}` | `200` the signature |
| `DELETE /api/v1/signatures/{id}` | | `204`; accounts using it fall back to none |
| `PUT /api/v1/accounts/{accountID}/signature-defaults` | `{"newSignatureId", "replySignatureId"}` (each an id or `null`) | `200` the account |

**Errors**: `400 invalid_request` with `field` (`name`, `html`, `newSignatureId`, `replySignatureId`) for a bad value or
an id that isn't one of the caller's signatures; `409 too_many_signatures` on the 21st; `404 not_found` for another
user's signature or account; `401`. Request bodies are limited to 768 KiB.

Each account in `GET /api/v1/accounts` carries `newSignatureId` and `replySignatureId`, `null` when it uses none.

## Address suggestions

`GET /api/v1/accounts/{accountID}/correspondents`

The people in the account's recent mail.

```json
{"correspondents": [
  {"name": "Bob", "address": "bob@example.org", "sent": 12, "received": 30},
  {"name": "", "address": "carol@example.net", "sent": 0, "received": 2}
]}
```

- **Source**: the envelopes of the newest 500 messages in Sent and the newest 500 in INBOX. `sent` counts To, Cc and
  Bcc addresses in Sent; `received` counts From addresses in INBOX. Without a Sent folder, `sent` is all 0 and
  nothing is made.
- **Identity**: addresses are compared case-insensitively and returned lower-cased. The name is the most recent
  non-empty display name seen for that address.
- **Left out**: the caller's own addresses (every account's `address`, else `imapUsername`); addresses without `@`;
  group syntax.
- **Order**: `sent` descending, then `received` descending, then address; at most 1,000 people.
- **Caching**: kept in memory per account for 10 minutes, and dropped when the account's credentials change or it is
  removed.

**Errors**: `401`, `404 not_found`, `502 imap_unavailable`.

Suggestions merge these with the person's contacts ([contacts.md](contacts.md#test-vectors-suggestions)).

## Client-built bodies

The frontend builds `textBody` from the formatted editor's HTML, and quotes the original in `htmlBody` when replying
or forwarding. These vectors pin what goes on the wire.

The compose format is the `composeFormat` preference: `"rich"` (default) or `"plain"`.

### Test vectors: HTML to plain text

| HTML | Text |
|---|---|
| `<p>Hi</p><p>Bye</p>` | `Hi\n\nBye` |
| `<p>a<br>b</p>` | `a\nb` |
| `<p><strong>x</strong> <em>y</em> <u>z</u></p>` | `x y z` |
| `<ul><li>a</li><li>b</li></ul>` | `- a\n- b` |
| `<ol><li>a</li><li>b</li></ol>` | `1. a\n2. b` |
| `<ul><li>a<ul><li>b</li></ul></li></ul>` | `- a\n  - b` |
| `<p><a href="https://example.com">site</a></p>` | `site <https://example.com>` |
| `<p><a href="https://example.com">https://example.com</a></p>` | `https://example.com` |
| `<blockquote><p>q</p><p>r</p></blockquote>` | `> q\n>\n> r` |
| signature node `<p>Alice</p>` after body `<p>Hi</p>` | `Hi\n\n-- \nAlice` |
| `<p>&lt;tag&gt; &amp;</p>` | `<tag> &` |
| HTML quote with `<table><tr><td>A</td><td>B</td></tr></table>` | `> A B` |

### Test vectors: outgoing quote

The wrapper is
`<blockquote type="cite" class="imapio-quote" style="margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex">`:
the usual quote bar, inline so every mail app shows it. The class is a stored name, kept from before the rename
so quotes in mail already sent are still found.

| Original (sanitised) | Written inside `blockquote.imapio-quote` |
|---|---|
| `<html><head><style>p{color:red}</style></head><body><p>Hi</p></body></html>` | `<p>Hi</p>` |
| `<link rel="stylesheet" href="https://example.com/a.css"><p>Hi</p>` | `<p>Hi</p>` |
| `<p style="color:red">Hi</p>` | `<p style="color:red">Hi</p>` |
| `<img src="https://example.com/a.png">` (blocked in the editor) | `<img src="https://example.com/a.png">` |
| `<img src="cid:logo@example.com">` | `<img src="cid:logo@example.com">` (sent as an inline part) |
