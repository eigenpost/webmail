# Server configuration that shapes the API

Several API answers depend on the operator's settings: who may sign in, where each domain's mail servers are, the
limits, and what the mail server lets Eigenpost do. This page covers those settings as far as the API is concerned and
holds their test vectors. The full reference for every key is the hosting guide's
[configuration reference](../hosting/configuration.md); key handling in practice is in [keys](../hosting/keys.md).

The operator file is YAML, named by `EIGENPOST_CONFIG`. It is read once at start; edits apply on restart. An invalid file
stops start-up with the error and its line. Eigenpost makes no mail server call at start-up. Secrets never go in it; they
come from the environment.

## Sign-in lists

```yaml
signin:
  allow: ["example.com", "*.example.net", "alice@example.org"]   # empty or absent = open
  block: ["bob@example.com"]                                       # always wins
addAccount:
  allow: []                                                        # empty = any mailbox
  block: ["biz.example"]
```

`signin` decides who may sign in; `addAccount` which mailboxes a signed-in person may add. One matcher serves both. A
refused sign-in is `401 invalid_credentials`, a refused add `403 account_not_allowed`, and a user the lists refuse
later is signed out on their next request ([accounts.md](accounts.md#refused-users)).

With a `bundled` block, every domain the bundled server serves is allowed for `signin` and `addAccount` as if
listed in `allow`; a `block` entry still refuses it.

### Test vectors: address patterns

Backend tests run these (one matcher for both lists). Address is trimmed and lower-cased first.

| Pattern | Address | Match |
|---|---|---|
| `example.com` | `alice@example.com` | yes |
| `example.com` | `Alice@Example.COM ` | yes |
| `example.com` | `alice@mail.example.com` | no |
| `*.example.com` | `alice@mail.example.com` | yes |
| `*.example.com` | `alice@example.com` | no |
| `*@example.com` | `bob@example.com` | yes |
| `sales-*@example.com` | `sales-eu@example.com` | yes |
| `sales-*@example.com` | `sales@example.com` | no |
| `sales*@example.com` | `sales@example.com` | yes |
| `alice@example.org` | `alice@example.org` | yes |
| `alice@example.org` | `alice2@example.org` | no |
| `*` | `anyone@example.net` | yes |

| allow | block | Address | Allowed |
|---|---|---|---|
| (empty) | (empty) | `alice@example.com` | yes |
| `example.com` | `bob@example.com` | `bob@example.com` | no |
| `example.com` | (empty) | `carol@example.org` | no |
| `*` | `*` | `alice@example.com` | no |
| (empty) | `biz.example` | `dave@biz.example` | no |

## Servers and discovery

```yaml
servers:
  - domains: ["example.com", "*.example.net"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    sieve: {host: "mail.example.com", port: 4190, tls: "starttls"}   # optional
    username: "email"          # or "localpart"
default:                       # optional; used when no servers entry matches
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 587, tls: "starttls"}
```

- `tls` is `tls`, `starttls` or `none`.
- At sign-in and add-account by `{email, password}`, the servers are found in this order: the first `servers` entry
  matching the address's domain; `default`; Mozilla autoconfig on the domain; RFC 6186 SRV records; conventional host
  names. Each discovered server is checked by reading its greeting, and discovery connects only to public addresses.
  When nothing is found, sign-in answers `401 invalid_credentials` and adding `422 discovery_failed`.
- A `servers` entry that matches a user's domain overrides that user's stored server settings at sign-in.
- `username: localpart` logs in as `alice` rather than `alice@example.com`; accounts then carry `address` for the full
  form ([accounts.md](accounts.md#list-accounts)).
- An entry may also name its address book (`contacts`) and the authserv-id its server writes in
  `Authentication-Results` (`authservId`), which decides [`senderVerified`](messages.md#test-vectors-sender-verification).
  It may name its calendar server too (`calendars: {type: caldav, url: "https://mail.example.com/dav/cal/"}`), see
  [Calendar discovery](#calendar-discovery).

### The bundled mail server

An install that runs its own mail server (mox) names it once, and every domain that server serves is reached
through it with no `servers` entry:

```yaml
bundled:
  imap:  {host: "mail.example.com", port: 993, tls: "tls"}
  smtp:  {host: "mail.example.com", port: 465, tls: "tls"}
  sieve: {host: "mail.example.com", port: 4190, tls: "starttls"}  # optional: its ManageSieve
  admin: "http://mail.example.com:1080/admin/"   # mox's admin interface, on the private network only
  adminPasswordFile: mox-admin-password          # beside the operator file, or an absolute path
  calendars: "http://mail.example.com:1080/dav/cal/"  # optional: its CalDAV listener; default: admin's origin + /dav/cal/
  identity: {url: "https://mail.example.com:1443/identity/", clientId: "eigenpost-webmail"}  # optional: sign in with tokens
```

`imap`, `smtp`, `admin` and `adminPasswordFile` are required once the block is there; `sieve` is optional and
checked like the others when given (host, port, `tls`, `starttls` or `none`). An address is served by, in
order: its `servers` entry, the bundled server if it serves the domain, `default`, then discovery. The domain
list is read at start, after each dashboard change, and every 5 minutes. With `sieve`, accounts on it get
their filters and auto-reply from that ManageSieve server, and its host is trusted like `imap`'s and
`smtp`'s; without it they report filters and auto-reply off with `reason: "server"`, and no ManageSieve
server is looked for. Invitations on its domains need no administrator key; password changes and resets
go through the mail server's own account interface. The [administration](administration.md) routes need it.

With `identity` (and `EIGENPOST_IDENTITY_CLIENT_SECRET`), Eigenpost keeps no password for mailboxes on the
bundled server: at sign-in the password is traded for tokens at the mail server's identity service and
forgotten, only the sealed refresh token is stored, and IMAP, SMTP, ManageSieve and CalDAV sign in with
short-lived access tokens. Those accounts answer `signIn: "eigenpost"`. An account stored with a password
before `identity` was set trades it once at its next use, and the stored password is deleted. Without
`identity`, bundled mailboxes keep the stored password as before. `url` is checked like `admin` (its host is
trusted like `imap`'s); `clientId` is `[a-z0-9-]{1,64}`.

A domain added in the dashboard signs in at once: routing and the sign-in lists both read the bundled server's
domain list. `EIGENPOST_BOOTSTRAP_ADMIN_EMAIL` is made an administrator at its first sign-in, so a fresh install
needs no restart.

### Test vectors: bundled domains in the sign-in lists

`signin.allow` is `example.com`; the bundled server serves `example.org`. `addAccount` follows the same rules with
its own lists.

| Address | Block entry | Sign-in |
|---|---|---|
| alice@example.org | none | allowed |
| Alice@Example.ORG | none | allowed |
| alice@sub.example.org | none | refused |
| alice@example.net | none | refused |
| bob@example.org | `bob@example.org` | refused |
| alice@example.org | `bob@example.org` | allowed |
| alice@example.org | `example.org` | refused |
| alice@example.org | no `bundled` block | refused |

### The admin app

```yaml
admin:
  hosts: ["admin.example.com", "manage.example.org"]   # the admin app's addresses; empty or absent = no admin app
```

The dashboard is its own app at these hosts, with its own sign-in ([pages-and-branding.md](pages-and-branding.md#the-admin-app)).
Any host names work, on any domain: a subdomain of the mail domain or a client's own domain. Each needs a DNS
record pointing at the server and a certificate; with the bundled server, the install adds them to mox. The
install suggests `admin.<domain>`; the dev config uses `admin.localhost`. The admin app's Open webmail goes to the top-level
`webmail` address; without it, Open webmail shows disabled.

### Test vectors: bundled routing

| `servers` | Bundled domains | Address | Served by |
|---|---|---|---|
| `example.com` → mail.example.com | `example.com` | alice@example.com | the `servers` entry |
| none | `example.org` | bob@example.org | bundled |
| none | `example.org` | bob@sub.example.org | discovery |
| none | `example.org` | BOB@Example.ORG | bundled |

### Removing a carried `servers` entry

A `servers` entry for a domain the bundled server now serves keeps routing it to the old server.
`eigenpost config server-remove <domain>`, run as the other `eigenpost config` commands, removes the domain from
every `servers` entry that lists it exactly (case aside) and drops an entry left with no domains, keeping the
rest of the file's text and comments. It prints each change, `Removed example.com from servers[0] (imap
old.example.net).` or `Removed servers[1] (imap old.example.net): example.com was its only domain.`, and
`example.com still matches *.example.com in servers[2].` when a wildcard entry still takes it. A domain no
entry lists changes nothing, prints `example.com is not in any servers entry.` and exits 1; an address
exits 1, a missing or extra argument 2. It edits the file only (applied on restart); the admin app's mail
server settings are changed there. `POST domains` says when an entry still routes a domain away
([administration.md](administration.md)).

### Sieve discovery

`sieve` is optional in `servers`, `default` and `bundled`. A domain on the bundled server uses `bundled.sieve`, or
has no Sieve without it; it is never discovered. For other domains, when the config names no Sieve server:

1. try the `_sieve._tcp.<domain>` SRV record;
2. then the IMAP host on 4190 (STARTTLS);
3. otherwise there is no Sieve (`404 sieve_not_configured` on the filter routes).

Credentials are the IMAP login: discovered settings store no username or secret of their own, so an IMAP password
update covers Sieve too. Discovery has a 3 s limit and runs whenever an account without Sieve settings is used: at
sign-in, add-account and its first Sieve request (before answering `sieve_not_configured`). It runs at most once an hour
per account and never fails a sign-in.

### Calendar discovery

An account's CalDAV server is, in order:

1. its `servers` entry's `calendars.url`;
2. for a domain on the bundled server, `bundled.calendars` (by default the `admin` URL's scheme and host with
   `/dav/cal/`);
3. `https://<IMAP host>/.well-known/caldav`, following redirects on the same host only;
4. otherwise none: `GET .../calendars` answers `available: false, reason: no_calendar_server`.

Sign-in is the IMAP login and stored password. Discovery has a 3 s limit, and its result (a server and the calendar
home, or none) is kept in memory per account for an hour; a `calendar_unavailable` answer drops it. Discovery connects
only to public addresses, except the hosts the config names.

### Test vectors: calendar discovery

| Config | Account | CalDAV server |
|---|---|---|
| `servers` entry for `example.com` with `calendars.url: https://cal.example.com/dav/` | `alice@example.com` | `https://cal.example.com/dav/` |
| `bundled.admin: http://mail.example.com:1080/admin/`, no `bundled.calendars`; the bundled server serves `example.org` | `bob@example.org` | `http://mail.example.com:1080/dav/cal/` |
| `bundled.calendars: http://mox:1080/dav/cal/`; serves `example.org` | `bob@example.org` | `http://mox:1080/dav/cal/` |
| No entry; IMAP host `imap.example.net` answers `/.well-known/caldav` with 308 to `/dav/` | `carol@example.net` | `https://imap.example.net/dav/` |
| No entry; the well-known address answers 404 | `dave@example.net` | none |

## Limits

```yaml
limits:                        # optional; these are the defaults
  signin:    {attempts: 5, window: 15m}   # attempts: 0 = off (warned at start)
  twoFactor: {attempts: 5, window: 15m}
```

Each limit counts per address and per client. Over it is `429 too_many_attempts` with `Retry-After`. The password is
checked under `signin`, codes under `twoFactor`. The forgotten-password form has its own fixed limits
([accounts.md](accounts.md#ask-for-a-reset-link)).

### Client address

```yaml
trustProxy: []                 # the proxies in front, e.g. ["172.16.0.0/12"]; empty = the connection address
```

The client is the connection's address, or, when the connection comes from a listed proxy, the address that proxy
forwarded. Limits key the client as below.

### Test vectors: client key

The client-IP key is the address for IPv4 (and IPv4-mapped IPv6), and the /64 prefix for IPv6.

| Client address | Key |
|---|---|
| `192.0.2.7` | `192.0.2.7` |
| `::ffff:192.0.2.7` | `192.0.2.7` |
| `2001:db8:1:2:aaaa::1` | `2001:db8:1:2::/64` |
| `2001:db8:1:2:bbbb::9` | `2001:db8:1:2::/64` |
| `2001:db8:1:3::1` | `2001:db8:1:3::/64` |

## Human check

```yaml
turnstile:                     # optional; off when absent
  siteKey: 0x4AAAAAAA...       # the Turnstile widget's site key (Cloudflare dashboard)
```

The widget's secret key comes from the environment, `EIGENPOST_TURNSTILE_SECRET`; a site key without it, or a secret
without a site key, stops the server at start. With both, sign-in and the forgotten-password form need a Turnstile
token ([accounts.md](accounts.md#human-check)), and the page policy adds `https://challenges.cloudflare.com` to
`script-src` and `frame-src`. Without them the policy is unchanged. The widget's hostnames in the Cloudflare
dashboard must include every webmail and admin host.

Development and tests use Cloudflare's test keys: site key `1x00000000000000000000AA`; secret
`1x0000000000000000000000000000000AA` always passes, `2x0000000000000000000000000000000AA` always fails. Test keys
don't answer the real host or action, so with a test secret (`1x…`, `2x…`, `3x…`) the server skips those two checks.

## Client address at the mail server

So the mail server sees (and can rate-limit or ban) the real client rather than Eigenpost, Eigenpost can open each connection
with a PROXY protocol v2 header.

`servers[]` and `default` take `proxyProtocol: true|false` (default false). It covers that entry's IMAP, SMTP and Sieve
hosts. A host named with both values stops start-up. Hosts the config doesn't name never get a header.

```yaml
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    proxyProtocol: true
```

The header is the first bytes of the connection, before TLS, the greeting or STARTTLS. The client is the request's
client address, IPv4-mapped addresses as IPv4. Source port: the connection's own local port (the browser's isn't
known). Destination: the connection's remote address and port when it is the client's family, else the zero address of
the client's family with that port.

### Test vectors: PROXY header

Signature `S` = `0d0a0d0a000d0a515549540a`.

| Case | Client, source port | Destination | Bytes (hex) |
|---|---|---|---|
| IPv4 | 203.0.113.9, 40000 | 192.0.2.1:993 | `S 21 11 000c cb007109 c0000201 9c40 03e1` |
| IPv6 | 2001:db8::7, 40000 | zero address, port 993 | `S 21 21 0024 20010db8000000000000000000000007 00000000000000000000000000000000 9c40 03e1` |
| IPv4-mapped | ::ffff:203.0.113.9, 40000 | 192.0.2.1:993 | same as IPv4 |
| No client in context, or invalid | none | none | `S 20 00 0000` |

### Test vectors: PROXY behaviour

| Situation | Result |
|---|---|
| Request with a client address, marked host | Header with that address |
| Pool warm-up, live watch, reconnect with no request context | LOCAL |
| Host not marked, discovered, or guarded dialer | Nothing added; connection as today |
| Writing the header fails or passes the dial deadline | Dial fails, connection closed |
| Marked, but the server doesn't trust this network | Existing `imap_unavailable` after the read timeout |
| Server trusts this network, host not marked | Existing `imap_unavailable` at once |
| Server closes before answering a marked connection (banned client) | Existing `imap_unavailable`; `proxyproto` log line |

## System mail and the mail server adapter

```yaml
webmail: "https://mail.example.com"     # the default address; links use it for domains without their own
systemMail:                             # no section: no reset, no invitations, no emailed codes
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
  auth: token                           # the secret is an API key; default password
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"   # this domain's own address; its links use it, and its mailboxes sign in only there
    manage:                               # what Eigenpost may ask this mail server
      type: stalwart                      # the only type so far
      url: "https://mail.example.org/jmap/"   # enables change password
      invitations: true                   # needs the administrator key below
```

- **`webmail`** on a `servers` entry is that domain's own address: its mailboxes sign in only there (administrators
  anywhere; `403 wrong_address` otherwise), and its emailed links use it. A legacy `signIn: any` is ignored with a
  start-up warning.
- **`systemMail`** sends reset links, codes, recovery confirmations and invitations. Without it,
  `GET /api/v1/auth/options` says `forgotPassword: false` and the routes that need mail answer `404 unsupported`.
- **`manage`** is the adapter for the mail server's own account API. `url` enables changing the password
  (`GET /api/v1/auth/password` says `supported`); `invitations: true` enables invitations.
- **Secrets**, environment only: `EIGENPOST_SYSTEM_MAIL_SECRET`, and `EIGENPOST_MAIL_ADMIN_KEY` or the file
  `EIGENPOST_MAIL_ADMIN_KEY_FILE` names.

### Mail server calls (Stalwart)

Only these, on `urn:stalwart:jmap`:

- With the person's password: `x:AccountPassword/set`, and the power check.
- With the administrator key: `x:Account/query`, `x:Domain/query`, `x:Domain/get`, `x:Account/set` create, and the
  power check.

The power check is an `x:Account/set` update of an account that doesn't exist, which changes nothing and must be
refused as `forbidden`. A credential that isn't refused could change other accounts. With the key, any other answer
refuses the action with `500` and logs that the key is too powerful; with the person's password, a reset answers
`409 reset_unavailable`.

## Invitation commands

Run in the backend's container, as `eigenpost config` is:

- `eigenpost invite <address> <current-email>`: as `POST /api/v1/admin/invitations`, for any domain the operator allows.
- `eigenpost invites`: the list.
- `eigenpost invite-resend <id>`, `eigenpost invite-cancel <id>`.

The repository's `Makefile` wraps them: `make invite ADDRESS=... EMAIL=...`, `make invites`, `make invite-resend ID=...`,
`make invite-cancel ID=...` (add `PROD=1` for the production stack).

## Push

`push: false` at the top level turns Web Push off: `GET /api/v1/push/key` says `enabled: false` and registering a device
is `409 push_disabled`. Left out, push is on.

## Brands

Brands are made and given in the admin app ([administration.md](administration.md)). A `servers[].brand` (`name`,
`logo`, `icon`, `accent`, `radius`, `surfaces`, `language`; `logo` and `icon` paths relative to the operator file) is
only read to copy it into the admin app once, at the first start that finds no brand of that name; after that it can be
removed from the file. The `icon` must be a PNG, square, at least 512×512 and at most 512 KB; otherwise the server
refuses to start and names the field and line, as it does for `logo`.

## Keys for stored secrets

Stored secrets (mail passwords, two-factor secrets, the push key) are sealed with a Tink keyset.

| Setting | Meaning |
|---|---|
| `EIGENPOST_KEYSET_FILE` | Path to the cleartext Tink keyset (JSON). Required. When the file doesn't exist, the server creates it (mode 0600) on first start; its folder must be writable for that and for rotating from the admin app. |
| `EIGENPOST_DATA_DIR` | Where the server keeps files of its own, such as the one-time setup code. Default: the keyset's folder. |
| `EIGENPOST_MASTER_KEY` | Still required. It signs access tokens, and `keys init` reads it. It no longer encrypts anything new. |

### Commands

All four run as `server keys <command>` in the backend image, against the configured database.

| Command | Does | Output |
|---|---|---|
| `keys init --out <file>` | Writes a keyset holding the current master key (RAW) and a new primary key (TINK). It refuses to overwrite an existing file. | The new key IDs |
| `keys add` | Adds a new primary key to the keyset file. The old keys stay for reading. | The new primary ID |
| `keys rotate` | Re-seals every stored secret under the primary key with its associated data, in batches of 500, one transaction per batch. It can be run again safely. | The count per table and column, and how many were already current |
| `keys retire <id>` | Removes a key from the file. It refuses while any value is still sealed by it, naming the table and column. | `retired <id>` or the refusal |

Exit status is 0 on success and 1 on refusal or error. Output carries counts only, never values.

**Rotation is safe while Eigenpost runs.** Each value is re-sealed compare-and-set: the update applies only where the
column still holds the value that was read. A password changed meanwhile is skipped, because it is already sealed under
the server's primary key, and it's counted as current on the next run.

**Order.** The running server keeps the keyset it loaded at start, so:

1. `keys add`, then restart, so new writes use the new primary;
2. `keys rotate`;
3. `keys retire <old id>`, then restart.

### Associated data

`<table>.<column>:<row id>`. The grant's password uses `grant:<user id>`.

| Value | Associated data |
|---|---|
| IMAP password | `mail_accounts.imap_secret_encrypted:<account id>` |
| SMTP password | `mail_accounts.smtp_secret_encrypted:<account id>` |
| Sieve password | `mail_accounts.sieve_secret_encrypted:<account id>` |
| TOTP secret | `two_factor_credentials.totp_secret_encrypted:<user id>` |
| Pending TOTP secret | `two_factor_credentials.pending_secret_encrypted:<user id>` |
| VAPID private key | `push_keys.private_key_encrypted:1` (the table holds one row) |

### Test vectors: keys

1. A value sealed by the older single-key `Encryptor` with key K opens through a keyset holding K as RAW, using any
   associated data. The fallback applies.
2. A value sealed by the keyset for `mail_accounts.imap_secret_encrypted:A` fails to open as `...:B`.
3. After `keys rotate`, `keys retire <the RAW key id>` succeeds, and every account still connects.
