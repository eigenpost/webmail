# Eigenpost REST API

The webmail's frontend talks to its backend only through the API described here. The mail servers stay the
source of truth: almost every mail route is a live IMAP, SMTP or ManageSieve operation on the account's own
server, and the backend keeps only Eigenpost's users, sessions, encrypted account credentials and a few
per-person settings.

Every route lives under `/api/v1` unless noted. A handful of page-level routes outside it (the brand script,
the app manifest, icons) are in [pages-and-branding.md](pages-and-branding.md).

## Files

| File | Covers |
|---|---|
| [accounts.md](accounts.md) | Sign-in, sessions, two-factor, mail accounts, passwords, verification, recovery addresses, forgotten passwords, invitations, administrators |
| [messages.md](messages.md) | The message list, previews, structure and parts, flags, move and copy, bulk actions, whole-folder actions, trusted senders |
| [folders-and-search.md](folders-and-search.md) | Folders, special folders, folder order, search and its filters |
| [conversations.md](conversations.md) | Conversation rows and one message's conversation |
| [compose-and-drafts.md](compose-and-drafts.md) | Sending, drafts, replies and forwards, inline pictures, kept attachments, signatures, address suggestions |
| [scheduled-send.md](scheduled-send.md) | Messages sent later |
| [contacts.md](contacts.md) | The address book |
| [calendar.md](calendar.md) | Calendars and events on the account's CalDAV server, and the invitations mail carries |
| [filters-and-auto-reply.md](filters-and-auto-reply.md) | Sieve scripts, filter rules, auto-reply |
| [live-and-notifications.md](live-and-notifications.md) | The folder event stream, server state, the new-mail stream, Web Push |
| [preferences.md](preferences.md) | The preferences document, its fields, languages |
| [pages-and-branding.md](pages-and-branding.md) | Brand script and object, the installable app, the page security policy, browser storage, the local mail cache |
| [assistants.md](assistants.md) | Assistant connections in Settings, and signing in from a web assistant |
| [mcp.md](mcp.md) | The MCP endpoint assistants call: its tools, results, refusals and limits |
| [administration.md](administration.md) | The administrators' dashboard: domains, mailboxes, addresses, aliases, brands and Google and Microsoft set-up on the bundled mail server |
| [access.md](access.md) | Who may sign in and who may be added: one set of rules over own domains, outside services, addresses and everything else |
| [external-accounts.md](external-accounts.md) | Mail services outside the install (Google, Microsoft, Yahoo and others): which may sign in where, and which may be added |
| [setup-and-settings.md](setup-and-settings.md) | Setup in the browser on first start, the settings that replace the operator file, and keys |
| [moving-in.md](moving-in.md) | Copying another IMAP server's mailboxes, contacts and passwords into the bundled mail server |
| [server-config.md](server-config.md) | The operator settings that change what the API answers, with their test vectors |
| [errors.md](errors.md) | Every error code, its status and its fixed message |

## Test vectors

Rules that both the backend and the frontend implement are pinned by test vectors: tables of inputs and the
expected results. They sit in sections whose headings start with **Test vectors**, are kept verbatim, and are
what each side's tests run. Change a rule by changing its vectors first.

## Authentication and sessions

Eigenpost uses two credentials:

- **The session cookie** `imapio_session` (`HttpOnly`, `SameSite=Strict`, `Path=/`, `Secure` behind HTTPS), a
  stored name kept from before the rename so nobody is signed out. It is
  set by a successful `POST /api/v1/auth/login`, `POST /api/v1/auth/login/2fa` or
  `POST /api/v1/auth/invitations/accept`, and cleared by `POST /api/v1/auth/logout`. On its own it authorizes
  only `GET /api/v1/auth/session`.
- **The access token**: short-lived (10 minutes), signed and stateless. Send it on every other request as
  `Authorization: Bearer <accessToken>`. Login and `GET /api/v1/auth/session` return it with
  `accessTokenExpiresAt` (RFC 3339). Keep it in memory only.

To get a new access token, call `GET /api/v1/auth/session` again: it answers with the identity and a fresh token
as long as the cookie is valid. There is no separate refresh endpoint.

A missing, malformed, expired or invalid token is `401 unauthenticated`, and it is the only code a client
should answer by refreshing its token. `409 reauth_required` means the *mail server* refused the stored
password; the Eigenpost session is fine (see [accounts.md](accounts.md#a-mail-password-changed-elsewhere)).

Routes that are open without either credential: `POST /api/v1/auth/login`, `POST /api/v1/auth/login/2fa`,
`POST /api/v1/auth/logout`, `GET /api/v1/auth/options`, `POST /api/v1/auth/password/forgot`,
`POST /api/v1/auth/password/reset`, `POST /api/v1/auth/recovery-address/confirm`,
`POST /api/v1/auth/invitations/accept`, and the page routes in [pages-and-branding.md](pages-and-branding.md).

### Cross-site requests

There is no CSRF token. A state-changing request needs the bearer token in a header, which another site
can't attach, and the cookie is `SameSite=Strict` and authorizes nothing but minting that token.

### Account ownership

Routes under `/api/v1/accounts/{accountID}/...` act on one of the caller's mail accounts. An `accountID` that
doesn't exist and one that belongs to someone else both answer `404 not_found`, so a caller can't learn which
ids exist.

Preferences, signatures, trusted senders, contacts, push devices and notifications belong to the signed-in
Eigenpost user, not to one mail account.

## Requests and responses

- Bodies are JSON (`Content-Type: application/json`) unless a route says otherwise (Sieve scripts are
  `application/sieve`, contact import and export are `text/vcard`, message parts are their own type).
- JSON request bodies are limited to 64 KiB, except: send, drafts and scheduled send 35 MiB; signatures
  768 KiB; preferences 32 KiB; Sieve scripts 1 MiB; contact import 5 MB. Over the limit is
  `413 payload_too_large` (contact import: `413 too_large`).
- Path segments are percent-encoded (`encodeURIComponent`); a folder name is one segment.
- Times are RFC 3339 strings; calendar days are `YYYY-MM-DD`.
- A field that may be absent is omitted, unless its section says it is `null`.

## Errors

Every error body is

```json
{"error": "<code>", "message": "<text>"}
```

Clients branch on `error`, never on `message`. A validation error may add `"field"` naming the offending field.
`message` never carries a mail server's host name, address or its own words, and every 5xx carries a generic
text. The full table is in [errors.md](errors.md).

## UIDs and UIDVALIDITY

A message is identified by `{folder, uid, uidValidity}`:

- `uid` is the IMAP UID, unique only within one folder. A message moved or copied to another folder gets a new
  UID there, which move, copy and bulk responses return as `newUid`. `newUid` is `null` when the server didn't
  report one (no UIDPLUS); the move still happened, and the client re-lists the destination rather than guess.
- `uidValidity` is the folder's UIDVALIDITY. When it changes, every UID in the folder may name a different
  message. The message list, search results and folder list carry it.

Every action that names messages accepts an optional `uidValidity`. When it differs from the folder's current
one the request changes nothing and answers `409 uid_validity_changed` (in a bulk request, that target's
`error` starts with `uid_validity_changed`). The client then reloads the folder. Requests without
`uidValidity` act on the UID as given. Vectors: [messages.md](messages.md#test-vectors-message-identity).

## Paging

- **Message list**: newest first. Omit the cursor for the first page; for the next page send the last row's
  `uid` as `before` and its `envelope.date` as `beforeDate`. `limit` is 1–200, default 50.
  See [messages.md](messages.md#list-messages).
- **Search**: `before` is a UID in one folder, `folder:uid` across all folders.
  See [folders-and-search.md](folders-and-search.md#search).
- **Conversations**: `before` is the previous page's opaque `nextBefore`; `limit` 1–100, default 50.
  See [conversations.md](conversations.md#list-conversations).

## Live updates

Two server-sent event streams, both read with `fetch` and the bearer header (an `EventSource` can't set it):

- `GET /api/v1/accounts/{accountID}/events?folder=…`: changes in one folder (new, removed, flags), the inbox
  counts and whether the account's mail server answers. Missed events replay on reconnect with
  `Last-Event-ID`.
- `GET /api/v1/notifications/events`: new mail across all of the person's accounts, for notifications and unread
  counts.

When the browser is closed, Web Push delivers new-mail notifications instead. All three are in
[live-and-notifications.md](live-and-notifications.md).

## Rate limits

Sign-in, adding a mailbox, two-factor codes, the forgotten-password form and password checks are limited per address
and per client. An address counts without its `+tag` (`alice+news@example.org` is `alice@example.org`). Over a limit
is `429 too_many_attempts` with `Retry-After: <seconds>`. The limits are operator
settings ([server-config.md](server-config.md#limits)).
