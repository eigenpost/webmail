# Setup and settings

JSON; errors as in `docs/api/errors.md`. Times RFC 3339 UTC.

## Setup (no session)

| Method and path | Body / answer |
|---|---|
| `GET /api/v1/setup` | `{needed, step, bundled}`; `needed` false once setup finished (then `step` `"done"`) |
| `POST /api/v1/setup/code` | `{code}` → 204 and a host-only `imapio_setup` cookie (1 hour); `403 setup_code_invalid`; `404 not_found` when not needed |
| `POST /api/v1/setup/server` | `{kind: "bundled"}` \| `{kind: "existing", domain}` \| `{kind: "existing", imap: {host, port, tls}, smtp: {host, port, tls}}` → `{imap, smtp, sieve}` (`sieve` null when none; for `bundled`, the `bundled` block's `sieve`); `422 mail_server_unreachable` with `which: "imap"\|"smtp"` |
| `POST /api/v1/setup/administrator` | `{address, password}` → as `POST /api/v1/auth/login` answers (session cookie, access token). Bundled: creates the mailbox (and its domain if new); existing: signs in at the server. The person becomes the first administrator. `422 password_rejected`, `401 invalid_credentials` |

`step` is one of `code`, `server`, `administrator`, `signin`, `hosts`, `done`; it's stored, so an
interrupted setup resumes. `tls` is `tls`, `starttls` or `none`. All setup routes except `GET` need the
setup cookie; after `administrator`, the remaining steps use the admin routes below with the new session,
and `POST /api/v1/admin/setup/finish` → 204 ends setup (`step` `done`; the code and cookie stop working).

The code: 6 groups of 4 letters and digits, written at first start to the log and to
`<data dir>/setup-code` (mode 0600), replaced on each start while setup isn't finished. Wrong codes count
against the sign-in rate limit.

## Settings (administrators)

`GET /api/v1/admin/settings` → every key below as `{value, source: "dashboard"|"file"|"default", fileSet}`; `fileSet` is
true when the operator file sets the key, whatever `source` is, so the app can say what `DELETE` goes back to.
`PUT /api/v1/admin/settings/{key}` with the value → `{value, source, fileSet}`; `DELETE` → back to the file's or the
default. `400 invalid_request` with `field`. Changes apply within a second, no restart.

| Key | Value |
|---|---|
| `signIn` | `{allow: [pattern], block: [pattern]}` (patterns as the file's: `example.com`, `*.example.net`, `alice@example.org`) |
| `addAccount` | `{allow: [pattern], block: [pattern]}` |
| `assistants` | `{enabled}`: on or off for everyone who can sign in |
| `mailServers` | `{default: server \| null, domains: [{domain, server}]}`, server `{imap: {host, port, tls}, smtp: {host, port, tls}, sieve: {host, port, tls} \| null}` |
| `externalAccounts` | `{services: {<service>: {signIn, addAccount}}}` (booleans), as in [external-accounts.md](external-accounts.md#the-setting) |
| `access` | `{rules: [{match, signIn, addAccount}]}`, as in [access.md](access.md); once stored it alone decides who may sign in and be added, over `signIn`, `addAccount` and `externalAccounts` |
| `webmail` | `{url}` (absolute `https`, `http` only for `localhost`) |
| `systemMail` | `{address, name, mailbox, smtp: {host, port, tls}, username, passwordSet, invitations: {address, mailbox, username, passwordSet}}`; `PUT` takes `password` and `invitations.password` (each omitted keeps the stored one), never answers them. With `mailbox` set (a system mailbox on the bundled server) `PUT` takes only `mailbox`, `name` and `invitations.mailbox`; see [System emails](#answers-in-detail). Otherwise as before: `invitations` is the sender of invitation mail, on the same `smtp`; `invitations.address: ""` turns it off, and invitations then come from `address` |
| `POST settings/systemMail/test` | the same body as `PUT` plus `which: "system" \| "invitations"` (default `"system"`; all optional: what is left out comes from the setting in force) → `204` once a test message from that sender to the signed-in administrator's address was accepted; `422 system_mail_failed` with `stage: "connect"\|"tls"\|"auth"\|"send"` and a plain `message`; `400 invalid_request` with `field` for a body that fails validation; `429 too_many_attempts` with `Retry-After` past 5 tests a minute per administrator (each sends real mail). Nothing is saved |
| `GET settings/systemMail/mailboxes` | `{mailboxes: [address]}`: every address of the bundled server's system mailboxes, sorted. `404 not_supported` without a bundled server running the Eigenpost build of mox |
| `adminHosts` | `{hosts: [name]}` (host names or IP addresses, the latter for reaching the admin app by address); on the bundled server each is added to mox's web server, which gets its certificate; a host mox already serves as another site (a handler that isn't Eigenpost's, or a domain redirect) is refused with `409 host_in_use` and `field: "hosts[i]"`; with no webmail site on mox to copy, `409 webmail_site_missing` and `field: "hosts"`; a save mox refuses, `409 web_server_refused`; mox not answering, `503 mail_server_unavailable`. Nothing is kept on any of them |

`POST /api/v1/admin/settings/mailServers/test` with a server → `{ok, which: null\|"imap"\|"smtp"\|"sieve"}`.

## Keys (administrators)

`GET /api/v1/admin/keys` → `{keys: [{id, createdAt, active}], resealing, resealFailed}`. `resealFailed` is true when the
last resealing pass stopped before finishing (some secrets are still sealed with an older key); rotating again
clears it and starts a new pass.
`POST /api/v1/admin/keys/rotate` → 202; a new active key, stored secrets resealed in the background
(`resealing` true meanwhile). Written to the activity log as `keys.rotate`; settings changes as
`settings.<key>`; setup as `setup.finish`.

## Bundled-only pages on other servers

`GET /api/v1/admin/app` gains `bundled: bool` and `publicAddresses: {ipv4: string|null, ipv6: string|null}`,
the server's own public addresses for the records an admin host needs (from the bundled server's
configuration, else the operator's setting or what the server's outgoing interface reports); `GET
/api/v1/setup` carries the same `publicAddresses`. The mail routes keep answering `404 not_found` without a
bundled server.

## Answers in detail

- **Who sees setup:** an install with no users at all on its first start with this version, and without
  `EIGENPOST_BOOTSTRAP_ADMIN_EMAIL`. Every other install starts with `step` `done`. An administrator appearing
  by any other route ends setup.
- **The code** is sent as typed or pasted; case and dashes don't matter. The install's setup link carries it
  as `?code=`, which the page takes and removes from the address.
- **Without the setup cookie**, `GET /api/v1/setup` answers `step: "code"` while the stored step is `server`
  or `administrator`, and those two routes answer `403 setup_code_invalid`.
- **`409 setup_done`**: another setup finished first, or setup isn't needed; the page sends the person to
  sign in. A setup route after setup finished answers `404 not_found`, read the same way.
- **The steps move on by themselves:** `PUT settings/signIn` moves `signin` to `hosts`, `PUT
  settings/adminHosts` moves `hosts` to `done`: setup ends there. A stored `brand` step from before this
  reads as `done`. Brand, two-factor, the webmail's address and sign-in providers are next steps on the
  admin app's Overview, not setup steps; `POST admin/setup/finish` stays, answering `204` when setup is
  already done.
- **Ending signed in at the admin app's address.** Setup runs on whatever address the install's link names,
  and the admin app then answers only on its own hosts, where the setup page's session cookie isn't sent.
  `POST /api/v1/admin/handoff` with `{host}` (one of the admin hosts) answers `{url}`: a link on that host,
  `<scheme>://<host><port>/api/v1/auth/handoff?token=…`, that works once within 60 seconds and signs the same
  person in there (a new session, two-factor state carried over), then redirects to `/`. The token is random,
  stored only as a hash, and bound to the user; an unknown, used or expired one redirects to `/login`. Not
  an admin host: `400 invalid_request`, `field: "host"`. Any administrator may use it, not only during
  setup; the scheme and port are the request's own.
- **The existing-server step** saves the server as `mailServers.default` and signs in with the full address;
  a server that wants only the local part is set up in Settings afterwards.
- **`DELETE settings/{key}`** answers `200` with the value now in force and its `source`.
- **Unset values keep their shape:** `webmail` is `{url: ""}`; `systemMail` is `{address: "", smtp: {host:
  "", port: 0, tls: "tls"}, username: "", passwordSet: false, invitations: {address: "", username: "",
  passwordSet: false}}`.
- **The invitation sender** needs `systemMail` set (`400 invalid_request`, `field: "invitations.address"`
  otherwise). `invitations.username: ""` with no password sends without signing in, like `systemMail`. A send
  that fails from it is reported as failed; it is never retried from `systemMail`'s address.
- **`mailServers`** from the admin app are merged with the file's `servers` per domain, the admin app's
  first; a domain in both keeps the file's other fields. The admin app's `default` replaces the file's. A
  host the file reaches with the PROXY header is refused here (`400`).
- **An empty `signIn.allow` means anyone**, as in the file; setup requires at least one domain.
- **`field`** in a `400` is a path into the value, as `allow[0]` or `domains[1].server.imap.host`.
- **Key ids** are decimal strings; `createdAt` is when Eigenpost first saw the key. Rotating while resealing
  adds the key and queues another pass.
- **Admin hosts on the bundled server** get a forward in mox's web server shaped as the install writes it;
  hosts no longer listed are removed from it. Without the install's forward to copy, `409
  webmail_site_missing` with `field: "hosts"`. No answer carries mox's or Go's own error text.
- **Admin host check:** `POST /api/v1/admin/settings/adminHosts/check` `{hosts: [name]}` → `[{host, ok,
  addresses: [ip]}]`: what each name resolves to in public DNS (A and AAAA), `ok` when one of them is one of
  the server's `publicAddresses`. Resolved by the server, a few seconds at most; up to 20 names.
- **Finding a server in Settings:** `POST /api/v1/admin/settings/mailServers/find` `{domain}` → a server as
  in `mailServers` (`sieve` null when none), found the way setup finds one; `422 mail_server_unreachable`
  with `which` when found but not answering, `404 not_found` when nothing is found.
- **Password rules before submit:** `GET /api/v1/setup` carries `passwordMinLength`, the shortest password the
  first administrator's server takes (the bundled server's, else `null` when unknown).
- **System emails** (`systemMail`): what Eigenpost sends itself, from one address: password resets, set-password
  links, invitations, sign-in codes and security notices.
  - **From a system mailbox on the bundled server** (`mailbox` set): the administrator picks the mailbox and the
    name shown; Eigenpost does the rest. On `PUT` it sets `address` to `name <mailbox>`, `smtp` to the bundled
    server's submission endpoint, `username` to `mailbox`, and makes the mailbox a send key named `Eigenpost`
    (replacing an older one of that name) whose key becomes the stored password, never shown. Moving to another
    mailbox, or to another mail server, removes the `Eigenpost` key from the mailbox left. `invitations.mailbox`:
    `""` sends invitations from `mailbox`, else another system mailbox, keyed the same way. `422
    not_system_mailbox` with `field` (`mailbox` or `invitations.mailbox`) for an address that isn't one; `404
    not_supported` without the bundled server; `503 mail_server_unavailable` when it doesn't answer (nothing saved).
  - `name` is 1–64 characters, no `<`, `>` or `"`; `""` sends with the address alone.
  - **On `GET`**, `mailbox` is the sending mailbox whenever the setting in force sends through the bundled
    server's submission endpoint as one of its system mailboxes, whoever wrote it (the operator file, the
    environment or the admin app); else `""`. `name` is the display name in `address`, `""` without one.
    `invitations.mailbox` likewise.
  - **Another mail server** (`mailbox: ""`): `address`, `smtp`, `username` and `password` as before.
  - **The test** (`POST settings/systemMail/test`) takes the same body. From a system mailbox it signs in with a
    key made for the test and removed after it, so nothing is saved.
  - Activity `settings.systemMail` names the mailbox, never a key.
- **No sign-in for Eigenpost's sender:** `PUT settings/systemMail` with `username: ""` and `password: ""` means the
  server takes mail without signing in; the stored password is removed. Leaving `password` out keeps it.
- **Nothing found:** `POST setup/server` with a domain that discovery finds nothing for answers `404 not_found`,
  as `settings/mailServers/find` does; `422 mail_server_unreachable` is only for a server found but not
  answering.
- **Not locking oneself out:** `PUT settings/signIn` with a value whose lists would refuse the administrator
  saving it (the address patterns of [server-config.md](server-config.md#test-vectors-address-patterns), with the
  bundled server's domains allowed as there) answers `422 signin_locks_you_out` with `field` `"allow"` or
  `"block"` (the list that refuses them; `"block"` when both), and saves nothing.
- **Setup's allow list:** during setup, `PUT settings/signIn` with an empty `allow` answers `400
  invalid_request` with `field: "allow"`.
- **Brands without a bundled server:** any plain domain in `signIn.allow` (no wildcard, not an address) can be
  branded, besides the bundled server's domains and `servers`/`mailServers.domains` entries.

