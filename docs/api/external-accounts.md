# External accounts

Mail services outside this install whose accounts people may use here: to sign in to Imapio, and to add as
another account. Google and Microsoft sign in through their own page (set up as in
[administration.md](administration.md), `providers`); the others sign in with the address and a password (often an
app password the service gives). Every service is on by default; an administrator can turn one off, or limit
what it may be used for.

## The services

| `service` | Name | Addresses | Through the service's page |
|---|---|---|---|
| `google` | Google | `gmail.com`, `googlemail.com`; any domain whose MX is Google's | yes, once set up |
| `microsoft` | Microsoft | `outlook`, `hotmail` or `live` with the endings in [accounts.md](accounts.md#recognising-an-address), `msn.com`; any domain whose MX is Microsoft's | yes, once set up |
| `yahoo` | Yahoo | `yahoo.com`, `ymail.com`, `rocketmail.com`, `yahoo.` + two-letter ending, `yahoo.co.xx`, `yahoo.com.xx` | no |
| `icloud` | iCloud | `icloud.com`, `me.com`, `mac.com` | no |
| `fastmail` | Fastmail | `fastmail.com`, `fastmail.fm` | no |
| `zoho` | Zoho | `zoho.com`, `zohomail.com`, `zoho.eu`, `zohomail.eu` | no |
| `aol` | AOL | `aol.com`, `aim.com` | no |
| `gmx` | GMX | `gmx.com`, `gmx.net`, `gmx.de`, `gmx.at`, `gmx.ch`, `gmx.us` | no |

Only Google and Microsoft are also recognised by MX (as in [accounts.md](accounts.md#recognising-an-address)); the
others by these domains alone. An address recognised as none of them is not an external account and nothing here
applies to it. A domain the operator gave a `servers` entry, or one of the bundled server's domains, is never an
external account.

### Test vectors

| Address | `service` |
|---|---|
| `alice@gmail.com`, `alice@Gmail.COM` | `google` |
| `alice@hotmail.co.uk`, `alice@live.nl` | `microsoft` |
| `alice@yahoo.com`, `alice@yahoo.fr`, `alice@yahoo.co.jp`, `alice@yahoo.com.br`, `alice@ymail.com` | `yahoo` |
| `alice@icloud.com`, `alice@me.com`, `alice@mac.com` | `icloud` |
| `alice@fastmail.fm` | `fastmail` |
| `alice@zohomail.eu` | `zoho` |
| `alice@aim.com` | `aol` |
| `alice@gmx.de` | `gmx` |
| `alice@yahoo.example.com`, `alice@notgmail.com`, `alice@example.com` (no MX at Google or Microsoft) | none |

## The setting

A settings key ([setup-and-settings.md](setup-and-settings.md#settings-administrators)), `externalAccounts`, with
the usual `{value, source, fileSet}`, `PUT`, `DELETE` and `400 invalid_request` with `field`:

```json
{"services": {"google": {"enabled": true, "signIn": {"mode": "some", "domains": ["example.org"]}, "addAccount": true}}}
```

| Field | Meaning |
|---|---|
| `enabled` | off: the service's addresses can neither sign in nor be added |
| `signIn.mode` | `all`: on every web address; `some`: only on the web addresses of `signIn.domains`; `none`: never |
| `signIn.domains` | mail domains (plain names, no patterns); only read with `some`, kept with the others; at most 100 |
| `addAccount` | the service's addresses may be added as another account |

A service left out of `services` has the defaults: `enabled` true, `signIn` `{mode: "all", domains: []}`,
`addAccount` true. `GET` always answers every service of the table, in its order, filled with the defaults; a
`PUT` takes any subset of services, leaving the others as they were. An unknown service
is `400` with `field: "services.<name>"`. The operator file may set the same key.

**The web address's domain:** the sign-in page's host (its port ignored) belongs to the plain domains of the
`servers` entries whose `webmail` address is at that host (all of them when several are); else to the longest
domain it sits under among those a brand can be given to ([setup-and-settings.md](setup-and-settings.md#answers-in-detail)).
A host belonging to no domain counts only for `mode: "all"`.

**Storing:** a service sent in a `PUT` replaces that service's whole rule (fields left out take their defaults).
In force, each service uses the admin app's rule, else the file's, else the defaults; `DELETE` drops all the admin
app's rules. Domains are kept lower-cased, once, without a trailing dot. A failed MX lookup (other than "no such
domain") counts as no service, so DNS trouble never shuts anyone out.

These rules add to the sign-in and add-account lists, never replace them: an address must pass both.
Turning a service off, or narrowing it, never signs anyone out or removes an account already added; it takes
effect at the next sign-in or add.

### Test vectors

Domains a brand can be given to: `example.org`, `example.net`.

| Service rule | Host | Sign-in allowed |
|---|---|---|
| `enabled: true`, `mode: all` | `mail.example.org` | yes |
| `enabled: true`, `mode: all` | `localhost` | yes |
| `enabled: true`, `mode: none` | `mail.example.org` | no |
| `enabled: true`, `mode: some`, `[example.net]` | `mail.example.org` | no |
| `enabled: true`, `mode: some`, `[example.net]` | `webmail.example.net` | yes |
| `enabled: true`, `mode: some`, `[example.net]` | `localhost` | no |
| `enabled: false`, `mode: all` | `mail.example.org` | no |

## Where it applies

- **Sign-in options:** `GET /api/v1/auth/options` (no credentials) answers for the requesting host:
  `{forgotPassword, providers, signIn, addAccount}`. `providers` stays the services set up to sign in through
  their page (`["google", "microsoft"]` or fewer); `signIn` lists those of `providers` that may sign in on this
  host; `addAccount` lists those of `providers` that may be added.
- **Sign-in screen:** both buttons always show. A provider not in `providers` is disabled with "Not set up on this
  server"; one in `providers` but not in `signIn`, with "Not available here". An address recognised for such a
  provider keeps the password field, as today.
- **Add-account dialog:** a provider not in `providers` is disabled with "Not set up on this server"; one in
  `providers` but not in `addAccount`, with "Turned off by your administrator".
- **The server enforces it** whatever the page shows:
  - password sign-in (`POST /api/v1/auth/login`) for an address of a service that may not sign in on that host:
    `401 invalid_credentials`, the answer the sign-in lists give;
  - `GET /api/v1/auth/providers/{provider}/start` with `intent=signin`, and its callback, for a provider that may not
    sign in on the return host: the callback's `/login?error=invalid_credentials` (start answers `302` there too);
  - adding an account of a service off or with `addAccount` false: `POST /api/v1/accounts` answers `403
    external_account_off` with `service`; provider `start` with `intent=add` or `switch` redirects to
    `/settings/accounts?error=external_account_off`. `reauth` of an account already added still works.
- Recognising a password address for these checks uses the domains above, and MX for Google and Microsoft only
  when that provider's rule could refuse it (so a default install asks no more DNS than today).

## The admin app

The admin app's addresses (`adminHosts`) take only password sign-in: there, `GET /api/v1/auth/options` answers
`signIn: []`, its sign-in page shows no Google or Microsoft buttons, and provider `start` with `intent=signin` (and
its callback) whose return host is an admin host redirects to `/login?error=invalid_credentials`. Adding accounts
is a webmail action and doesn't happen there.

## When the lists already decide

The sign-in and add-account lists can rule a whole service out: a list whose `allow` is not empty and holds only
plain domains and addresses (no `*` in them), none of whose domains belongs to the service (by its domains, and
MX for Google and Microsoft), admits none of its addresses; a `block` holding `*` refuses every one. (Blocking
some of a service's domains doesn't rule it out: its other domains, and for Google and Microsoft any company
domain they host, still pass.) Then:

- `GET /api/v1/auth/options` leaves the provider out of `signIn` (sign-in lists) or `addAccount` (add-account
  lists), so its button is disabled with "Not available here" / "Turned off by your administrator";
- `GET /api/v1/admin/settings/externalAccounts/effect` → `{services: {<service>: {signIn: bool, addAccount:
  bool}}}`, every service in table order: false where the lists rule it out whatever its rule says, so the admin
  app can say so.

MX answers are cached as discovery's are; a failed lookup counts as not the service.

### Test vectors

| Sign-in `allow` | `block` | MX of `example.org` | Google may sign in |
|---|---|---|---|
| (empty) | (empty) | — | yes |
| `example.org` | (empty) | `mail.example.org` | no |
| `example.org` | (empty) | `aspmx.l.google.com` | yes |
| `example.org`, `gmail.com` | (empty) | `mail.example.org` | yes |
| `alice@gmail.com` | (empty) | — | yes |
| `*.example.org` | (empty) | — | yes |
| (empty) | `gmail.com` | — | yes (Workspace domains still pass) |
| (empty) | `*` | — | no |

## Admin app

`externalAccounts` is read and changed through the settings routes; the provider set-up routes stay as they are.
Activity: `settings.externalAccounts`.
