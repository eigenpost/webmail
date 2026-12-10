# Accounts and sign-in

A person signs in to Eigenpost with one mailbox's address and password; that mailbox becomes their primary account and
their Eigenpost user is created on the first successful sign-in. They may add more mailboxes. Eigenpost checks every
password live against the mail server and stores the credentials encrypted.

How the two credentials (session cookie, access token) work is in [README.md](README.md#authentication-and-sessions).
Wrong passwords and codes on routes where the session is already valid answer `422`, never `401`, so a client never
mistakes them for an expired session. Limits answer `429 too_many_attempts` with `Retry-After`.

## Signing in

### Sign in

`POST /api/v1/auth/login`, no credentials needed.

```json
{"email": "alice@example.com", "password": "…", "turnstileToken": "…"}
```

`turnstileToken` is needed only when the sign-in options carry `turnstile` ([Human check](#human-check)).
The servers are found from the address ([server-config.md](server-config.md#servers-and-discovery)).

**200 OK**, signed in: sets the session cookie and returns the first access token.

```json
{"status": "ok", "userId": "...", "accessToken": "...", "accessTokenExpiresAt": "2026-01-01T00:10:00Z"}
```

**200 OK**, a second factor is needed: no cookie yet; complete with `POST /api/v1/auth/login/2fa`.

```json
{"status": "two_factor_required", "pendingLoginToken": "...", "factors": ["totp", "passkey", "email", "recovery"], "passkey": null, "emailHint": "a***@example.org"}
```

`factors` lists what this person can use; `passkey` is the WebAuthn request options (for
`navigator.credentials.get`) when one of them is a passkey, else `null`; `emailHint` is the masked recovery address
when one of them is `email`, else `null`. For a mailbox on the bundled server the
factors are the mail server's own ([Second factor on the bundled server](#second-factor-on-the-bundled-server)); for
any other, the webmail's authenticator app and recovery codes as before (`factors` then never holds `passkey`).

**200 OK**, signed in but a second factor must be set up first (the mailbox's domain requires one and it has none):
the session cookie and token are set and the body is as signed in plus `"setupRequired": true`. Until a factor is
added, every route except the factor routes, `GET /api/v1/auth/session` and sign-out answers
`403 second_factor_setup_required`.

**Errors**:

- `401 invalid_credentials`: a wrong password, an address the sign-in lists refuse, or a domain with no servers found.
  One generic message; the server log says which.
- `429 too_many_attempts`, `Retry-After: <seconds>`: the sign-in limit for this address or client is reached.
- `403 human_check_failed`: the human check is on and the token is missing or Cloudflare refused it. Checked first,
  before the limits; not counted.
- `403 wrong_address`, with `"signInAt": "https://mail.example.org"`: the mailbox's domain signs in at its own address
  ([Sign-in address](#test-vectors-sign-in-address)). Decided before the password is checked.
- `403 no_factor_here`: the password was right, but the mailbox has only passkeys, none usable at this address (they
  belong to another one), and no recovery codes. Better than a code screen that can't succeed.
- `502 imap_unavailable`: the server was found but didn't answer.
- `502 imap_unavailable`: the server was found but didn't answer, or the bundled server's domains haven't been read
  yet since Eigenpost started (read again every 10 seconds until they are): a right password isn't called wrong.

When an existing user signs in with a password that works on their primary account's server, Eigenpost stores it for that
account (IMAP, and SMTP and ManageSieve where they use the same username as IMAP) and sets its `credentialStatus` to
`ok`. This is how a password changed elsewhere is picked up.

### Second factor

`POST /api/v1/auth/login/2fa` with `{"pendingLoginToken": "...", "code": "123456"}`. The code is an authenticator code
or a recovery code. With a passkey: `{"pendingLoginToken": "...", "passkey": <the PublicKeyCredential as JSON>}`.
With an emailed code: first `POST /api/v1/auth/login/2fa/email` with `{"pendingLoginToken": "..."}` → `204` (a
6-digit code went to the recovery address, valid 10 minutes, a new one replacing the last; `429 too_many_attempts`
with `Retry-After` past 1 a minute or 5 an hour), then this route with `{"pendingLoginToken", "code", "method":
"email"}`.

**200 OK**: sets the session cookie; same body as a signed-in login.

**Errors**: `401 invalid_credentials` for an invalid or expired `pendingLoginToken` or a wrong code (one generic answer
for both); `429 too_many_attempts` with `Retry-After` when the two-factor limit is reached, which also cancels the
pending sign-in (sign in again after the wait).

### Sign in with a passkey

For mailboxes on the bundled server, without the password:

- `POST /api/v1/auth/login/passkey/options`, no credentials → `200 {"options": {…}, "passkeyToken": "..."}`
  (WebAuthn request options, discoverable credentials; the token lasts 5 minutes, once).
- `POST /api/v1/auth/login/passkey` with `{"passkeyToken": "...", "passkey": <PublicKeyCredential JSON>}` → as a
  signed-in login. `401 invalid_credentials` for an unknown, refused or expired one; `429 too_many_attempts`.
  `404 not_supported` when the bundled server offers no passkeys (`passkeys` false) or the page's origin isn't one
  of the identity client's `Origins`.
- The sign-in options carry `"passkeys": true` when the bundled server offers them.
- The relying party is the host the page was served from; it must be one of the identity client's `Origins`.

### Session

`GET /api/v1/auth/session`, authorized by the cookie alone. Returns the identity and mints a fresh access token; call it
on page load and whenever a request answers `401`.

```json
{"userId": "...", "isAdministrator": false, "twoFactorEnabled": true, "accessToken": "...", "accessTokenExpiresAt": "...", "brand": null}
```

`brand` is the brand object for the primary account's domain, or `null`
([pages-and-branding.md](pages-and-branding.md#brand-object)).

**Errors**: `401 unauthenticated` without a valid session.

### Sign out

`POST /api/v1/auth/logout`. Ends the session and clears the cookie. **204 No Content**, also when already signed out.

### My sign-ins

`GET /api/v1/auth/sign-ins` → `[{at, result, clientAddress, device, current}]`, newest first, the last 30 days,
at most 100.

- Written at each sign-in to Eigenpost of an address that belongs to a user: `result` is `ok`, `wrong_password` or
  `two_factor_failed`. Attempts for addresses that belong to no one aren't kept.
- `clientAddress` is the client's address as Eigenpost sees it; `device` is the user agent cut to its browser and
  system (`"Firefox on Linux"`), `""` when unknown; `current` marks the sign-in that started this session.
- Rows older than 30 days are removed.

`POST /api/v1/auth/sessions/end-others` → **200** `{"ended": 2}`: every other session of this user is signed out;
this one stays.

### Signed in now

`GET /api/v1/auth/sessions` → `[{id, device, lastAddress, lastActiveAt, createdAt, current}]`, the person's live
sessions, the current one first, then by `lastActiveAt` newest first.

- `id` is an opaque string, neither the session token nor its hash; it stays the same for the session's life.
- `device` as in sign-ins (`""` when unknown); `lastAddress` the client's address at the last request;
  `lastActiveAt` the last request, kept to the minute (written at most once a minute per session).
- `DELETE /api/v1/auth/sessions/{id}` → **204**: that session can't renew its access, so it is signed out within
  the access token's life (10 minutes at most), as with "sign out everywhere else".
  `400 invalid_request` for the current one (sign out instead); `404 not_found` for an unknown or ended id, or
  another person's.
- Mail apps signed in with app passwords are listed by the app-password routes, not here.

### Sign-in options

`GET /api/v1/auth/options`, no credentials needed → `200 {"forgotPassword": true, "providers": ["google", "microsoft"],
"signIn": ["google"], "addAccount": ["google", "microsoft"], "turnstile": {"siteKey": "1x00000000000000000000AA"}}`.
`turnstile` is `null` when the human check is off.
`forgotPassword: false` means password reset isn't set up on this server. `providers` lists the sign-in providers the
operator configured ([Google and Microsoft sign-in](#google-and-microsoft-sign-in)); `[]` when none. `signIn` and
`addAccount` narrow it for this host as [external-accounts.md](external-accounts.md#where-it-applies) says.

### Human check

When the operator turns it on ([server-config.md](server-config.md#human-check)), signing in and asking for a reset link
carry a Cloudflare Turnstile token. The page renders the widget with the options' `siteKey`, `appearance:
"interaction-only"` (invisible unless Cloudflare wants a click), the page's language and theme, and `action`
`"sign-in"` or `"forgot-password"`. The token is sent once: after any answer the page resets the widget for a fresh
one. The submit button stays disabled, with the reason, while there is no token; a widget that fails to load says so.

The server checks the token with Cloudflare's `siteverify`, with the client address, before anything else. It
accepts it only when Cloudflare says `success`, the `action` is the route's, and the `hostname` is the host the
request was sent to. If Cloudflare can't be reached in 5 seconds or answers 5xx, the check is skipped and a warning
logged: an outage at Cloudflare locks no one out, and the limits still apply.

The second factor, provider sign-in and every route with a session are not checked.

### Google and Microsoft sign-in

Mailboxes at Google and Microsoft sign in through the provider (OAuth with PKCE); the mail server then proves the
address with an XOAUTH2 login before any user or account is stored. Grants and tokens never reach the browser.
`{provider}` is `google` or `microsoft`.

#### Recognising an address

`GET /api/v1/auth/providers/match?email=<address>` → `{provider: "google"|"microsoft"|null, configured: bool}`.
No credentials needed; same sign-in rate limit as login. `provider` is `null` when the address isn't recognised;
`configured` says whether the operator set that provider up. The answer never says whether an Eigenpost user exists.

The sign-in screen shows only the providers that may sign in there; the add-account dialog always shows both, a
provider that can't be added there **disabled** with its reason ("Not set up on this server", or as
[external-accounts.md](external-accounts.md#where-it-applies) says). An address recognised for a provider that
can't be used keeps the password field.

When no provider is configured, only known domains are recognised and DNS isn't asked.

Known domains (the same list on both sides): `gmail.com`, `googlemail.com`, `msn.com`, and `outlook`,
`hotmail` or `live` followed by `.com`, a two-letter country ending, `.co.xx` or `.com.xx`.

Rules, in order: a `servers` entry for the domain in the operator config → `null` (the operator decided where
the domain's mail is); a known domain; the domain's MX hosts.

##### Test vectors

The frontend uses only the known-domain list, to show the button while typing; the backend decides with MX as
well.

| Address | Known-domain answer | With MX |
|---|---|---|
| `alice@gmail.com` | google | google |
| `alice@googlemail.com` | google | google |
| `alice@outlook.com`, `@hotmail.com`, `@hotmail.co.uk`, `@live.com`, `@live.nl`, `@msn.com` | microsoft | microsoft |
| `alice@example.com`, MX `aspmx.l.google.com` | null | google |
| `alice@example.org`, MX `example-org.mail.protection.outlook.com` | null | microsoft |
| `alice@example.net`, MX `mail.example.net` | null | null |
| `alice@Gmail.COM` | google | google |
| `not-an-address` | null | null |

#### Starting

`GET /api/v1/auth/providers/{provider}/start?intent=<intent>&email=<address>&account=<id>`

| `intent` | Needs a session | What it does |
|---|---|---|
| `signin` | no | signs in, creating the user the first time |
| `add` | yes | adds the account to the signed-in user |
| `reauth` | yes | renews the grant of `account` |
| `switch` | yes | moves `account` (a password account at the same provider) to provider sign-in |

Sets the `imapio_provider_flow` cookie (HttpOnly, Secure, SameSite=Lax, 10 minutes, sealed: state, PKCE
verifier, nonce, intent, account, return host) and answers `302` to the provider. `email` is passed as the
login hint. Unknown or unconfigured provider → `404`.

#### Coming back

`GET /api/v1/auth/providers/{provider}/callback?code=&state=` (the redirect URI registered with the provider:
`<webmail>/api/v1/auth/providers/<provider>/callback`). Always answers `302` into the app and clears the cookie:

| Outcome | Redirect |
|---|---|
| Signed in | `/` (session cookie set) |
| Two-factor needed (user has Eigenpost two-factor) | `/login?pending=<pendingLoginToken>` |
| Account added, renewed or switched | `/settings/accounts?done=<intent>` |
| Refused | `/login?error=<code>` or `/settings/accounts?error=<code>` |

Error codes: `cancelled` (the person cancelled, or `access_denied`), `scope_missing` (mail access unticked),
`invalid_credentials` (lists refuse the address, or the mail server refused the token: one answer for both),
`wrong_address` (with `&signInAt=<url-encoded webmail address>`, as at login), `account_exists`, `account_mismatch` (reauth or switch signed in
as a different address), `imap_unavailable`, `provider_unavailable`, `expired` (state missing or over 10
minutes), `too_many_attempts`, `external_account_off` (adding a service an administrator turned off,
[external-accounts.md](external-accounts.md)).

### Refused users

Any request from a user the sign-in lists (as loaded at start) refuse answers `401 unauthenticated` and deletes the
session.

### Test vectors: sign-in address

`POST /api/v1/auth/login` with a browser's `Host`. A domain's **own address** is the `webmail` of its server entry
([server-config.md](server-config.md#system-mail-and-the-mail-server-adapter)).

| Mailbox's domain | Host | Mailbox is an administrator | Answer |
|---|---|---|---|
| has own address A | A | either | proceeds to the password |
| has own address A | B, in its `signInAt` ([access.md](access.md#each-domains-own-lists)) | either | proceeds to the password |
| has own address A | B, not in its `signInAt` | no | `403 wrong_address`, `signInAt: A`, before the password |
| has own address A | B | yes | proceeds to the password |
| no own address | any | either | proceeds to the password |
| no own address | any, request without `Host` | either | proceeds (not a browser) |

The administrator lookup counts against the sign-in limit like any attempt. Accepting an invitation signs the new
mailbox in without a `Host` check.

## Mail accounts

### List accounts

`GET /api/v1/accounts` →

```json
{
  "accounts": [
    {"id": "...", "imapUsername": "alice@example.com", "isPrimary": true, "credentialStatus": "ok", "address": "alice@example.com", "newSignatureId": null, "replySignatureId": null},
    {"id": "...", "imapUsername": "alice@example.org", "isPrimary": false, "credentialStatus": "needs_update", "address": "alice@example.org", "newSignatureId": null, "replySignatureId": null}
  ]
}
```

- `credentialStatus` is `ok` or `needs_update` (the mail server refused the stored password, the provider withdrew
  its grant, or the mail server's identity service ended the account's session).
- `signIn` is `password`, `eigenpost`, `google` or `microsoft`. `eigenpost` is a mailbox on the bundled mail
  server signed in with tokens ([server-config.md](server-config.md#the-bundled-mail-server)): Eigenpost holds no
  password for it, and it answers every route as a `password` account does. `features` is `{"filters": bool, "autoReply": bool, "reason"?:
  "server"}`. Accounts on a bundled mail server whose `bundled` block names no `sieve`
  ([server-config.md](server-config.md#the-bundled-mail-server)) answer `{"filters": false, "autoReply": false,
  "reason": "server"}` (shown disabled as "Not available on this server"); with `sieve` they answer like any
  password account. `reason` is absent otherwise. Both are
  `false` for Google and Microsoft accounts, whose Sieve routes answer as an account with no Sieve server
  (`GET .../auto-reply` → `{"available": false}`, the filter routes → `404 sieve_not_configured`).
- A Google or Microsoft account answers `400 provider_account` on `PUT .../password` and `PUT .../credentials`; a
  withdrawn grant is renewed by signing in again (`start?intent=reauth&account=<id>`).
- `address` is the person's sign-in address for the primary account, otherwise the account's IMAP username when it is
  an email address; omitted when unknown. A server configured to log in by local part logs in as `alice`, not
  `alice@example.com`, so clients use `address` for the person's own addresses (Reply all, From).
- `newSignatureId`, `replySignatureId`: the account's default signatures
  ([compose-and-drafts.md](compose-and-drafts.md#signatures)).

### Junk settings

On the bundled mail server only, the person's own junk handling there.

| Method and path | Body / answer |
|---|---|
| `GET /api/v1/accounts/{accountID}/junk` | `{"filter": "off"\|"normal"\|"strict", "keepRefused": bool, "keepRejects": bool}` |
| `PUT /api/v1/accounts/{accountID}/junk` | the same body → **204** |

- `normal` is the server's filter at threshold 0.95, as the install sets it; `strict` at 0.8; `off` turns it off. A
  threshold set some other way reads as the nearest of the two.
- `keepRejects`: mail the server refused stays in Rejects ([folders-and-search.md](folders-and-search.md#list-folders))
  instead of being removed after a while.
- `keepRefused`: the server keeps a copy of the mail it refuses, in `Rejects`; other servers keep none. `false` by
  default: a mailbox Eigenpost creates on the bundled server starts without copies. While it is `false`,
  `keepRejects` is ignored and reads `false`.
- **Errors**: `409 needs_bundled_server` for an account on any other server; `400 invalid_request` with `field`.

### Add an account

`POST /api/v1/accounts`, either

```json
{"email": "alice@example.org", "password": "…"}
```

with the servers found as at sign-in (under the add-account lists), or the full settings:

```json
{
  "imap": {"host": "mail.example.org", "port": 993, "tlsMode": "tls", "username": "alice@example.org", "secret": "..."},
  "smtp": {"host": "mail.example.org", "port": 587, "tlsMode": "starttls", "username": "alice@example.org", "secret": "..."},
  "sieve": null
}
```

`tlsMode` is `tls`, `starttls` or `none`. The details are checked live before anything is saved.

**201 Created**: one entry of the account list.

**Errors**:

- `403 account_not_allowed`: the add-account lists refuse the address (checked before any connection). Mailboxes
  already added are not re-checked.
- `403 external_account_off` with `service`: the address belongs to an external service an administrator turned
  off for adding ([external-accounts.md](external-accounts.md)). Checked before any connection.
- `422 discovery_failed`: no servers were found; the client asks for the server settings and sends the full shape.
- `422 invalid_account`: the connection details failed the live check.
- `429 too_many_attempts`, `Retry-After: <seconds>`: the sign-in limit for the mailbox or for the person adding it is
  reached. Adding checks the mailbox's password as signing in does, so it counts under the same limit; a refused
  check (`403 account_not_allowed`, `422 invalid_account`) counts as a failure.

### Remove an account

`DELETE /api/v1/accounts/{accountID}`. **204 No Content**. For an `eigenpost` account, its session at the identity
service is ended too.

**Errors**: `400 primary_account_immutable` for the primary account; `404 not_found`.

### Update connection settings

`PUT /api/v1/accounts/{accountID}/credentials`, the full shape as for adding. Updates only the protocols present in the
request, each checked live against the stored host, port and username. **204 No Content**; the account is `ok` again.

**Errors**: `422 invalid_account` (failed the check, or a secret for a protocol the account has no settings for);
`404 not_found`.

### A mail password changed elsewhere

For an `eigenpost` account the same happens when the identity service refuses its refresh token (the session was
ended, or the password changed elsewhere): `credentialStatus` becomes `needs_update`, requests answer
`409 reauth_required`, and signing in again or the route below trades the password for new tokens. Drafts and
everything else the account holds stay.

When the mail server refuses an account's stored password (a refused login, not a network or server error), the
account's `credentialStatus` becomes `needs_update` at once. A later successful login with the stored password (the
person reverted it) sets it back to `ok`.

While an account is `needs_update`, Eigenpost doesn't try its stored password again: requests for it answer
`409 reauth_required` at once, without connecting, since a server that bans an address after repeated failures would
otherwise ban Eigenpost. Only a new password lets it connect again: signing in again (for the primary account) or the
route below.

### Give an account its new password

`PUT /api/v1/accounts/{accountID}/password` with `{"password": "…"}`. Tries an IMAP login with the account's stored
servers and username and the new password, then stores it as signing in does. The password is never logged or echoed.
For an `eigenpost` account it trades the password for new tokens at the identity service instead (`502
imap_unavailable` when that service can't be reached).

| Case | Answer |
|---|---|
| The login works | 204; the account is `ok` |
| The mail server refuses the password | 422 `invalid_credentials` |
| The mail server can't be reached | 502 `imap_unavailable` |
| Empty password | 400 `invalid_request` |
| Not the person's account | 404 `not_found` |
| More than 5 refused tries for the account in 15 minutes | 429 `too_many_attempts` |

## Verifying before a sensitive change

Changing the password, the recovery address or the second factor needs a fresh `grant`: proof, a few minutes old, that
the person at the keyboard is the account's owner, so a stolen session alone can't take the account over.

`action` is one of `change_password`, `change_recovery`, `two_factor_on`, `two_factor_manage`, `app_password`.

- `GET /api/v1/auth/verify?action=...` → `200 {"methods": ["password", "email", "authenticator", "passkey"], "recoveryAddress": "a***@example.org" | null}`.
  Only the methods this person can use for this action: `two_factor_manage` offers `authenticator` and `passkey`
  alone. For a mailbox whose factors the bundled server keeps, `authenticator` (an authenticator or recovery code)
  and `passkey` are checked by the mail server.
- `POST /api/v1/auth/verify/passkey` with `{"action": "..."}` → `200 {"options": {…}}` (WebAuthn request options);
  the assertion then goes to `POST /api/v1/auth/verify` as `{"action", "method": "passkey", "secret": "<the
  PublicKeyCredential as JSON>"}`. `409 no_passkey` without one.
- `POST /api/v1/auth/verify/email` → `204`: a 6-digit code went to the confirmed recovery address, valid 10 minutes; a
  new one replaces it. `409 no_recovery_address`; `404 unsupported` when the server can't send mail.
- `POST /api/v1/auth/verify` with `{"action": "...", "method": "...", "secret": "..."}` → `200 {"grant": "..."}`, valid
  5 minutes, once, for this person and this action. `422 invalid_password` or `422 invalid_code`.

An action given no valid `grant` answers `403 verification_required`. An action the server refuses (a weak new password,
say) leaves the grant usable.

## Password

### Password status

`GET /api/v1/auth/password` → `200 {"supported": true, "changedAt": "2026-11-08T21:36:00Z" | null}`, or
`{"supported": false, "reason": "server"}` when this mailbox's server doesn't let Eigenpost change it. `changedAt` is the
last change made through Eigenpost.

### Change the password

`POST /api/v1/auth/password` with `{"grant": "...", "newPassword": "..."}`, for the primary mailbox. The mail server
makes the change ([server-config.md](server-config.md#system-mail-and-the-mail-server-adapter)).

- `204`: changed. The person's other sessions end; this one continues. For an `eigenpost` mailbox the change is made
  as the bundled server's administrator, so no stored password is needed, and the mail server ends the mailbox's
  other token sessions; Eigenpost's own account gets new tokens.
- `422 password_needed`: verified without the password while the copy Eigenpost keeps is out of date; verify with the
  password. Never for an `eigenpost` mailbox.
- On the bundled server every app password of the mailbox is removed with the change.
- `422 password_rejected`: the server refused the new password; `message` is its reason.
- `404 unsupported`: this mailbox's server doesn't support it.
- `403 verification_required`.

## App passwords

For phones and desktop mail apps, which can't sign in with Eigenpost: one password per device, shown once, limited to
mail, calendar or both, removable on its own. Only for `eigenpost` mailboxes (the bundled server, signed in with
tokens); for any other account `GET` answers `appPasswords: false` and the others `409 not_supported`.

- `GET /api/v1/accounts/{accountID}/app-passwords` → `200 {"appPasswords": true, "items": [{id, name, scope,
  createdAt, lastUsedAt, lastAddress}]}`, oldest first. `id` a string; `scope` `mail` | `calendar` | `both`;
  `lastUsedAt` `null` until first used, updated at most once a minute; `lastAddress` `""` until then.
- `POST /api/v1/accounts/{accountID}/app-passwords` with `{"grant", "name", "scope"}` → `201 {…item, "password":
  "epap_…", "settings": {imap: {host, port, tls}, smtp: {host, port, tls}, caldav: {url} | null, username}}`: the
  value appears here only, never again and never logged; `settings` is what to type into the device: the mail host
  with the bundled server's public listeners, `imap` port 993 and `smtp` 465, `tls: true` meaning TLS from the start
  (never the private link Eigenpost itself uses); `caldav` the address phones reach, `null` when the server has no
  calendars. `name` 1–64 characters, unique per mailbox (`409 exists`); `400
  invalid_request` (field `name` or `scope`). Needs a `grant` for `app_password` (`403 verification_required`).
- `DELETE /api/v1/accounts/{accountID}/app-passwords/{id}` → `204`; `404 not_found` for an unknown one.
- A password change or reset removes them all. The mail server needing the person to sign in again answers
  `409 reauth_required` here too; the identity service unreachable, `502 imap_unavailable`.

### Add a device

For an iPhone, iPad or Mac, the app password comes inside a configuration profile the mail server builds and
signs: mail and, when the scope includes it and the server has calendars, calendar, with the domain's own mail
host, ports, TLS, address and the new app password. The person installs it and types nothing.

- `POST /api/v1/accounts/{accountID}/app-passwords/apple-link` with `{"grant", "name", "scope", "description"?}` (as creating an app
  password: same checks, same errors, and the same kind of app password is made) → `201 {…item, "url":
  "https://mail.example.com/device-setup/<token>", "expiresAt": "…", "signed": true}`. No `password` and no
  `settings`: the value is only in the profile. `signed` is false when the mail server has no certificate for the
  domain's mail host; the profile then installs as Unverified. `url` is on the webmail's own origin.
  A profile made but whose link can't be stored: its app password is removed again, the grant stays
  unused, `500 internal`.
- `GET /device-setup/{token}`, no sign-in: `200`, `Content-Type: application/x-apple-aspen-config`,
  `Content-Disposition: attachment; filename="<domain>.mobileconfig"` (the mailbox address's domain), `Cache-Control: no-store`, the profile as
  the mail server signed it. It opens until 10 minutes after the link was made, and at most 2 minutes after its
  first download. A token that is unknown, altered or closed: `404` with the same plain page as an expired calendar
  setup link.
- The token is 32 random bytes; only its SHA-256 is stored, with the profile sealed, until the link closes.
- **Unused:** 10 minutes after the link was made, its app password is removed when it was never used
  (`lastUsedAt` still `null`), whether or not the profile was downloaded. A used one stays like any other.
  The check runs every minute; a link whose check keeps failing is given up a day after it closed, its app
  password left in the list.
- Android has no profiles: the app makes an ordinary app password (`POST …/app-passwords`) and shows it once with
  Copy; the calendar keeps the DAVx5 link ([calendar.md](calendar.md#phone-setup)).

#### Mail server: `app-passwords/profile`

`POST <identity url>app-passwords/profile`, authenticated like `app-passwords/create` (client credentials and
`access_token`), form fields `name`, `scope`, optional `fullName` and `description` (what the device calls the account, else its address) → `201 {id, name, scope, created, lastUsed,
lastAddress, "profile": "<base64>", "signed": true|false}`, with the same errors as create. It makes the app
password and returns the profile holding it:

- **Mail** (scope `mail` or `both`): IMAP and submission at the account domain's client settings host (as
  `mox config dnsrecords` and autoconfig give it), the ports and TLS of the public listener, user name the
  account's address, the app password for both directions.
- **Calendar** (scope `calendar` or `both`, and a listener serves CalDAV over HTTPS): the same host, port 443, the
  account's principal, the same user name and password.
- **Signed** as CMS SignedData (DER) over the plist, with the certificate and key the public listener serves for
  that host, and the chain. No certificate for the host: the plist itself, `signed: false`.
- Identifiers and UUIDs come from the account and the app password's id, so each device's profile is its own and
  removing one in Settings → Profiles leaves the others.

## Two-factor authentication

Two-factor uses an authenticator app (TOTP) plus one-time recovery codes. Enroll, disable and regenerate take proof:

- `{"grant": "..."}` from [verification](#verifying-before-a-sensitive-change): for `two_factor_on` when enrolling while
  two-factor is off, for `two_factor_manage` otherwise. This is what the app sends.
- Or, directly: `{"password": "..."}` (the mail password) to enroll while off, or `{"code": "123456"}` (an authenticator
  or recovery code) while on.

Proof errors: `403 verification_required`; `422 invalid_code` or `422 invalid_password` (never `401`: the session is
valid); `429 too_many_attempts` with `Retry-After`, under the same limits as signing in (the two-factor limit for codes,
the sign-in limit for the password); `502 imap_unavailable` when the mail server can't check the password.

| Route | Request | Answer |
|---|---|---|
| `POST /api/v1/auth/2fa/enroll` | proof | `200 {"provisioningUri": "otpauth://totp/Eigenpost:alice@example.com?secret=...&issuer=Eigenpost"}` |
| `POST /api/v1/auth/2fa/verify` | `{"code": "123456"}` from the app | `200 {"recoveryCodes": ["ABCD-1234", "..."]}`: two-factor is on. The codes are shown once; `422 invalid_code` for a wrong code |
| `POST /api/v1/auth/2fa/disable` | proof | `204`; not checked when two-factor is already off |
| `POST /api/v1/auth/2fa/recovery-codes/regenerate` | proof | `200 {"recoveryCodes": [...]}`, replacing the old ones; `404 not_found` when two-factor is off |

### Second factor on the bundled server

A mailbox on the bundled server (signed in with tokens) keeps its factors at the mail server, so they also protect
it outside Eigenpost: authenticator apps and passkeys, several of each, and recovery codes. The routes above
(`/auth/2fa/…`) then answer `409 managed_by_server`.

- `GET /api/v1/auth/factors` → `200 {"factors": [{id, type, name, createdAt, lastUsedAt}], "recoveryCodesLeft": 8,
  "required": true}`; `type` `totp` | `passkey` | `email` (its `name` is the masked address); `required`: the domain requires a factor. `404 not_supported` for
  a mailbox elsewhere.
- `POST /api/v1/auth/factors/totp` with `{"grant"}` → `200 {"enrollToken", "secret", "provisioningUri"}`; then
  `POST /api/v1/auth/factors/totp/finish` with `{"enrollToken", "code", "name"}` → `201 {"factor": {…},
  "recoveryCodes": [...] | null}` (ten codes when the person has none left: an authenticator app comes with them, as
  people expect); `422 invalid_code`.
- `POST /api/v1/auth/factors/passkey` with `{"grant"}` → `200 {"enrollToken", "options"}` (for
  `navigator.credentials.create`); then `POST /api/v1/auth/factors/passkey/finish` with `{"enrollToken",
  "credential", "name"}` → `201 {"factor": {…}, "recoveryCodes": null}`: a passkey makes no codes; `422
  invalid_credential`.
- `POST /api/v1/auth/factors/email` with `{"grant", "address"?}` → `200 {"enrollToken", "address": "a***@example.org"}`: a code
  went to the confirmed recovery address, or, for a person without one, to `address` (`422 invalid_address` when it
  is missing, malformed or one of the person's own mailboxes); finishing then also makes `address` the confirmed
  recovery address, the code proving it as the confirmation link would. Then `POST /api/v1/auth/factors/email/finish` with `{"enrollToken",
  "code"}` → `201 {"factor": {…}, "recoveryCodes": null}`; `422 invalid_code`; `409 no_recovery_address`; `409
  exists` when the person has it already. One per person.
- `DELETE /api/v1/auth/factors/{id}` with `{"grant"}` → `204`; `409 last_factor` when the domain requires one.
- `POST /api/v1/auth/factors/recovery-codes` with `{"grant"}` → `200 {"recoveryCodes": [...]}`: ten new ones,
  replacing any left; also how a person with only passkeys gets codes. Someone who loses their only passkey and has
  no codes is let back in by an administrator's reset.
- `grant`: action `two_factor_manage`, or `two_factor_on` while the person has no factor. While setup is required
  (just signed in with the password) no grant is asked.
- `name` 1–64 characters. `enrollToken` lasts 10 minutes.
- The webmail's own authenticator and recovery codes move to the mail server at the person's first sign-in on this
  version, unchanged (the same app and codes keep working), and are then deleted here.
- The mail server mails the mailbox itself about a sign-in from a new device, a factor added or removed, a new app
  password and a changed password.

## Recovery address

An address outside the person's own mailboxes, for codes and password resets. It is confirmed by a link sent to it.
Both values are masked in answers, so a stolen session can't read them.

- `GET /api/v1/auth/recovery-address` → `200 {"address": "a***@example.org" | null, "pending": "b***@example.net" | null}`.
  `address` is confirmed; `pending` waits for its link. `404 unsupported` when Eigenpost can't send mail.
- `PUT /api/v1/auth/recovery-address` with `{"grant": "...", "address": "bob@example.net"}` → `204`: a confirmation
  link went to the new address. `422 invalid_address` when it is empty, malformed or one of the person's own mailboxes.
  On the bundled server, confirming the new address removes the email factor (add it again for the new one); `409
  last_factor` up front when it is the person's only factor and the domain requires one.
- `POST /api/v1/auth/recovery-address/confirm` with `{"token": "..."}`, no credentials needed → `204`, or
  `410 link_invalid`.

## Forgotten password

Both routes need no credentials.

### Ask for a reset link

`POST /api/v1/auth/password/forgot` with `{"email": "alice@example.com", "turnstileToken": "…"}` → **202**, always, for
any address, without waiting. A reset link goes to the address's confirmed recovery address, if it has one. Only limits
and the human check answer otherwise: 3 an hour per address and 20 an hour per client, every request counted;
`403 human_check_failed` as for signing in, checked first and not counted.

### Reset

`POST /api/v1/auth/password/reset` with `{"token": "...", "newPassword": "...", "code": "123456"}`, `code` only when the
first attempt asked for it.

- `204`: done. All the person's sessions end; they sign in normally. On the bundled mail server the new password is
  set as its administrator, with no stored password involved, every token session of the mailbox ends, and anyone
  else holding that mailbox in Eigenpost is signed out of it.
- `422 two_factor_required`: ask for a code. The link stays valid. The code is an authenticator or recovery code,
  never an emailed one: the link came to that same inbox.
- `409 reset_needs_administrator`: on the bundled server, no factor of the person's can be proven with a code (only
  the email code, or passkeys and no recovery codes left); an administrator resets it.
- `422 invalid_code` or `422 password_rejected`. The link stays valid.
- `410 link_invalid`: expired, used, superseded or unknown, all alike.
- `409 reset_unavailable`: on a server other than the bundled one, the stored password is out of date, or the
  configured credential has administrator power. The person must ask their provider.

## Set-password links

An administrator sends one from the admin app to an address outside the mailbox
([administration.md](administration.md#mailboxes)). The person chooses the mailbox's password; they are not signed
in, and Eigenpost keeps no copy of it.

`POST /api/v1/auth/set-password` with `{"token": "...", "password": "..."}`, no credentials needed. It works only
for mailboxes on the bundled mail server.

- `204`: the mail server has the new password. Every Eigenpost session holding that mailbox ends and its assistant
  connections are revoked, as after a reset; the next sign-in stores the new password.
- `410 link_invalid`: expired, used, superseded or unknown, all alike; also when the mailbox is gone, its domain
  has left the bundled server, or it has become a system mailbox since the link was sent.
- `422 password_rejected`: under 8 characters, or refused by the mail server; `message` is the reason. The link
  stays valid.
- `502 imap_unavailable`: the mail server didn't answer. The link stays valid.

The page first shows which mailbox the link is for: `POST /api/v1/auth/set-password/check` with `{"token": "..."}` →
`200 {"address": "alice@example.org"}` or `410 link_invalid`, without using the link. Both routes count links that
didn't work against the client, as the other emailed links do (10 in 15 minutes): `429 too_many_attempts` with
`Retry-After`. A working link costs nothing, however often the person retries.

## Invitations

An administrator invites a new mailbox; Eigenpost creates it on the mail server and emails a link to the invitee's current
address. Needs the mail server adapter with invitations enabled
([server-config.md](server-config.md#system-mail-and-the-mail-server-adapter)).

### Accept an invitation

`POST /api/v1/auth/invitations/accept` with `{"token": "...", "password": "..."}`, no credentials needed. Answers as
`POST /api/v1/auth/login` does, with a session: the mailbox exists and the recovery address (where the link went) is
confirmed.

- `409 address_taken`, `410 link_invalid`, `422 password_rejected`.
- `502 imap_unavailable`: the link stays valid; a retry with the same password finishes the job.

When the inviter is still an administrator, they receive one system email: subject "Invitation accepted", lead
"{mailbox} accepted your invitation and is ready to use.", no button. Invitations made with the operator command (no
inviter) send none. A failed send is logged; the acceptance stands.

### Manage invitations

Administrators only: anyone else gets `403 administrator_required`. `404 unsupported` when invitations aren't set up.

- `GET /api/v1/admin/invitations` →
  `200 {"invitations": [{"id", "address", "recoveryAddress", "createdAt", "expiresAt", "state": "pending|accepted|expired"}], "domains": ["example.org", …]}`.
  `domains` are the sorted literal domains of server entries with invitations enabled that the sign-in lists allow
  (wildcard entries aren't listed); empty when invitations aren't set up.
- `POST /api/v1/admin/invitations` with `{"address", "recoveryAddress"}` → `201`. Any administrator may invite for any
  listed domain from any host. `422 invalid_address`, `409 address_taken`, `422 domain_not_allowed` (not in `domains`:
  not on the mail server, or the sign-in lists refuse it).
- `POST /api/v1/admin/invitations/{id}/resend` → `204`, with a new link and expiry; the old link stops working.
- `DELETE /api/v1/admin/invitations/{id}` → `204`.

Operators can also invite from the command line ([server-config.md](server-config.md#invitation-commands)).

## Administrators

- `POST /api/v1/admin/users/{userID}/2fa/disable` → `204`: turns off another user's two-factor and records it.
  `403 administrator_required`; `404 not_found` when `{userID}` doesn't exist.
- `GET /api/v1/admin/recovery-actions` →
  `200 {"actions": [{"id": "...", "administratorUserId": "...", "affectedUserId": "...", "action": "disable_two_factor", "createdAt": "..."}]}`.
  `403 administrator_required`.

## Links in emails

`{webmail}/reset-password#token=...`, `{webmail}/confirm-recovery#token=...`, `{webmail}/invite#token=...`,
`{webmail}/set-password#token=...`, where `{webmail}` is the own address of the person's domain (for an invitation,
the invited domain; for a set-password link, the mailbox's domain), else the top-level one.
The page reads the token from the fragment, removes it from the address bar, and sends it in the request body.

System mail's sender name, look and language are in [pages-and-branding.md](pages-and-branding.md#system-mail) and
[preferences.md](preferences.md#system-mail).

**Features on servers without Sieve.** An account whose server offers no ManageSieve (none configured and none
found) reports `features: {"filters": false, "autoReply": false, "reason": "server"}`, whatever server it is,
so the Filters and Auto-reply pages show disabled with the reason rather than failing.

