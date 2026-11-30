# Setup and settings

JSON; errors as in `docs/api/errors.md`. Times RFC 3339 UTC.

## Setup (no session)

| Method and path | Body / answer |
|---|---|
| `GET /api/v1/setup` | `{needed, step, bundled}`; `needed` false once setup finished (then `step` `"done"`) |
| `POST /api/v1/setup/code` | `{code}` → 204 and a host-only `imapio_setup` cookie (1 hour); `403 setup_code_invalid`; `404 not_found` when not needed |
| `POST /api/v1/setup/server` | `{kind: "bundled"}` \| `{kind: "existing", domain}` \| `{kind: "existing", imap: {host, port, tls}, smtp: {host, port, tls}}` → `{imap, smtp, sieve}` (`sieve` null when none); `422 mail_server_unreachable` with `which: "imap"\|"smtp"` |
| `POST /api/v1/setup/administrator` | `{address, password}` → as `POST /api/v1/auth/login` answers (session cookie, access token). Bundled: creates the mailbox (and its domain if new); existing: signs in at the server. The person becomes the first administrator. `422 password_rejected`, `401 invalid_credentials` |

`step` is one of `code`, `server`, `administrator`, `signin`, `hosts`, `brand`, `done`; it's stored, so an
interrupted setup resumes. `tls` is `tls`, `starttls` or `none`. All setup routes except `GET` need the
setup cookie; after `administrator`, the remaining steps use the admin routes below with the new session,
and `POST /api/v1/admin/setup/finish` → 204 ends setup (`step` `done`; the code and cookie stop working).

The code: 6 groups of 4 letters and digits, written at first start to the log and to
`<data dir>/setup-code` (mode 0600), replaced on each start while setup isn't finished. Wrong codes count
against the sign-in rate limit.

## Settings (administrators)

`GET /api/v1/admin/settings` → every key below as `{value, source: "dashboard"|"file"|"default"}`.
`PUT /api/v1/admin/settings/{key}` with the value → `{value, source}`; `DELETE` → back to the file's or the
default. `400 invalid_request` with `field`. Changes apply within a second, no restart.

| Key | Value |
|---|---|
| `signIn` | `{allow: [pattern], block: [pattern]}` (patterns as the file's: `example.com`, `*.example.net`, `alice@example.org`) |
| `addAccount` | `{allow: [pattern], block: [pattern]}` |
| `assistants` | `{enabled, allow: [pattern], block: [pattern]}` |
| `mailServers` | `{default: server \| null, domains: [{domain, server}]}`, server `{imap: {host, port, tls}, smtp: {host, port, tls}, sieve: {host, port, tls} \| null}` |
| `webmail` | `{url}` (absolute `https`, `http` only for `localhost`) |
| `systemMail` | `{address, smtp: {host, port, tls}, username, passwordSet}`; `PUT` takes `password` (omitted keeps the stored one), never answers it |
| `adminHosts` | `{hosts: [name]}`; on the bundled server each is added to mox's web server, which gets its certificate |

`POST /api/v1/admin/settings/mailServers/test` with a server → `{ok, which: null\|"imap"\|"smtp"\|"sieve"}`.

## Keys (administrators)

`GET /api/v1/admin/keys` → `{keys: [{id, createdAt, active}], resealing}`.
`POST /api/v1/admin/keys/rotate` → 202; a new active key, stored secrets resealed in the background
(`resealing` true meanwhile). Written to the activity log as `keys.rotate`; settings changes as
`settings.<key>`; setup as `setup.finish`.

## Bundled-only pages on other servers

`GET /api/v1/admin/app` gains `bundled: bool`. The mail routes keep answering `404 not_found` without a
bundled server.
