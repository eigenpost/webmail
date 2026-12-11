# Configuration

Eigenpost reads two kinds of settings, both once at start. Change one, then restart the backend
(`eigenpost up -d backend`, or `eigenpost restart backend` for the operator file alone).

The admin app's **Settings** page holds who may sign in and add mailboxes, assistants (on or off,
allow and block), the mail servers (`servers` and `default`), `webmail`, `systemMail` (its password
stored sealed) and the admin app's hosts. A value set there wins over the operator file's and applies
at once, with no restart; removing it there brings the file's back. The file is optional.

- **Environment variables**, in `.env.prod`. Secrets and server tuning.
- **The operator file**, `config/eigenpost.yaml`. Mail servers, who may sign in, brands.

## Environment (`.env.prod`)

### Compose and the stack

Compose reads these from `--env-file .env.prod` to build the stack; the backend never sees them.

| Name | Default | What it does |
|---|---|---|
| `EIGENPOST_VERSION` | `latest` | The release to run, such as `0.5.1`: the image's tag. Pin it: `latest` moves on every release ([Upgrading](upgrading.md)). |
| `EIGENPOST_IMAGE` | `ghcr.io/eigenpost/webmail` | The image to run, as `<EIGENPOST_IMAGE>:<EIGENPOST_VERSION>`. Set it to run an image you built ([Install](install.md#from-a-checkout-with-your-own-image)). |
| `EIGENPOST_PUBLISH` | `127.0.0.1:8090` | Where the host publishes the backend's port, for your own proxy. Keep it on loopback: ports Docker publishes skip the host firewall. |
| `EIGENPOST_LOCAL_MAIL_HOST` | unset (`mail.invalid`) | The mail server's name, when it runs on this same machine. The backend then reaches it through the host ([Network](network.md#a-mail-server-on-the-same-machine)). |
| `EIGENPOST_SUBNET` | `172.30.0.0/24` | Eigenpost's own container network, fixed so a mail server can trust it for the PROXY protocol. Change it only on a clash; a new value needs `eigenpost down` then `up -d` (the database volume stays). |
| `COMPOSE_PROFILES` | unset | `caddy` adds the bundled Caddy on ports 80 and 443. |
| `EIGENPOST_SITE` | none | The bundled Caddy's site address, such as `webmail.example.com`; it gets the certificate for it. `localhost` uses Caddy's own CA, for a test. |

### Database

| Name | Default | What it does |
|---|---|---|
| `POSTGRES_USER` | none (`eigenpost` in the example) | The Postgres container's user, created on its first start. |
| `POSTGRES_DB` | none (`eigenpost` in the example) | The Postgres container's database, created on its first start. |
| `POSTGRES_PASSWORD` | none | That user's password. Changing it later doesn't change the existing database's password; use `ALTER USER` in `psql`. |
| `EIGENPOST_DATABASE_URL` | none | How the backend, `migrate` and `keys` reach Postgres: `postgres://eigenpost:<password>@postgres:5432/eigenpost?sslmode=disable`. Without it the backend serves only `/healthz` and the page; no sign-in. |

### Secrets

| Name | Default | What it does |
|---|---|---|
| `EIGENPOST_MASTER_KEY` | none | 32 random bytes, base64 (`openssl rand -base64 32`). Signs the short-lived access tokens, and is the old key `keys init` copies into the first keyset. Without a valid one the backend runs without sign-in and logs why. Set it once; a new value makes every access token in flight invalid. |
| `EIGENPOST_SYSTEM_MAIL_SECRET` | unset | The password, or API key with `auth: token`, of the `systemMail` mailbox. |
| `EIGENPOST_IDENTITY_CLIENT_SECRET` | unset | The webmail's client secret at the bundled mail server's identity service (`epcs_…`, from `mox config identity client add`), for `bundled.identity`. |
| `EIGENPOST_INVITATION_MAIL_SECRET` | unset | The password, or API key with `auth: token`, of `systemMail.invitations`. |
| `EIGENPOST_MAIL_ADMIN_KEY` | unset | The mail server key invitations create mailboxes with. It must be able to do nothing else ([Accounts](accounts.md#invitations)). |
| `EIGENPOST_MAIL_ADMIN_KEY_FILE` | unset | A file holding that key instead, such as a container secret. Wins over `EIGENPOST_MAIL_ADMIN_KEY`. |
| `EIGENPOST_TURNSTILE_SECRET` | unset | The Cloudflare Turnstile widget's secret key. Needs [`turnstile`](#turnstile) set too ([Protecting sign-in](security.md#human-check)). |

### Behaviour

| Name | Default | What it does |
|---|---|---|
| `EIGENPOST_COOKIE_SECURE` | `true` | Marks the session cookie HTTPS-only. Only the exact value `false` turns it off, for plain-HTTP testing on `localhost`; browsers drop a secure cookie over HTTP, and every sign-in then seems to work and immediately signs out. |
| `EIGENPOST_BOOTSTRAP_ADMIN_EMAIL` | unset | At each start, makes the user with this sign-in address an administrator, once they have signed in. Leaving it set is harmless; removing it doesn't take the role away. |

### Connections to the mail server

All optional; the defaults suit most servers.

| Name | Default | What it does |
|---|---|---|
| `EIGENPOST_IMAP_POOL` | `on` | Keeps signed-in IMAP connections open and reuses them across requests. `off` opens a connection per request and turns live updates off. |
| `EIGENPOST_IMAP_POOL_PER_ACCOUNT` | `4` | Most connections one mailbox may hold at once, the one watching the open folder included. At least 2. Some providers cap connections per mailbox across all of a person's mail apps (Gmail at 15), so keep it small. |
| `EIGENPOST_IMAP_POOL_MAX` | `200` | Most connections across all mailboxes. At the limit, the least recently used idle one closes first. |
| `EIGENPOST_IMAP_POOL_IDLE` | `5m` | Closes a connection idle this long. A Go duration: `90s`, `5m`, `1h`. |
| `EIGENPOST_LIVE_POLL_INTERVAL` | `60s` | How often an open folder is checked for changes on a server without IMAP IDLE. |
| `EIGENPOST_LIVE_RECOVERY_WINDOW` | `10m` | How long missed live events are kept, so a browser that reconnects within it catches up without reloading the folder. |

An invalid value in any of these stops the backend with the variable's name.

### Set by the compose file or the image

Don't put these in `.env.prod`; `compose.prod.yaml` and the image set them.

| Name | Value | What it does |
|---|---|---|
| `EIGENPOST_ADDR` | `:8080` | The address the backend listens on inside the container. |
| `EIGENPOST_CONFIG` | `/etc/eigenpost/eigenpost.yaml` | The operator file, mounted from `./config`. Unset, sign-in is open to anyone and a warning is logged. |
| `EIGENPOST_KEYSET_FILE` | `/etc/eigenpost-keys/keyset.json` | The keyset, mounted from `./keys`. When the file doesn't exist, the backend makes it on start, as `keys init` does, and logs that it did. Unset, it's `keyset.json` in `EIGENPOST_DATA_DIR`. |
| `EIGENPOST_DATA_DIR` | the keyset's folder | Where the backend keeps its own files: the keyset when `EIGENPOST_KEYSET_FILE` is unset, and `setup-code`, the one-time code of a new install's setup. |
| `EIGENPOST_WEB_DIR` | `/web` | The built app inside the image, which the backend serves. |
| `EIGENPOST_DEV_FRONTEND` | unset | Development only: proxies the page to a Vite dev server instead. Can't be set with `EIGENPOST_WEB_DIR`. |

## Operator file (`config/eigenpost.yaml`)

Read once at start; edits apply on restart. Unknown keys are an error, and an invalid file stops the
backend with the key and line. `eigenpost.example.yaml`, from the release, shows every section.

### Address patterns

The access lists and `domains` take patterns. A pattern is a domain or `local@domain`; `*` matches any
run of characters within its part; case doesn't matter.

| Pattern | Matches |
|---|---|
| `example.com` | every address `@example.com`, not `@mail.example.com` |
| `*.example.net` | every subdomain of `example.net`, not `example.net` itself |
| `sales-*@example.com` | `sales-eu@example.com`, `sales-us@example.com`, ... |
| `*` | every address |

### `signin`

Who may sign in.

| Key | Default | What it does |
|---|---|---|
| `signin.allow` | empty | Patterns allowed to sign in. Empty or absent means anyone who can log in to a mail server anywhere; the backend warns at start. |
| `signin.block` | empty | Patterns refused. The block list always wins. |

A user the lists no longer allow loses their sessions at the next restart. Edit the lists by hand, or
with the `config` tool ([Accounts](accounts.md#who-may-sign-in)).

### `addAccount`

Which further mailboxes a signed-in person may add.

| Key | Default | What it does |
|---|---|---|
| `addAccount.allow` | empty | Patterns allowed. Empty means any mailbox. |
| `addAccount.block` | empty | Patterns refused; wins over `allow`. |

Mailboxes already added aren't checked again.

### `assistants`

AI assistants connected through the MCP endpoint ([user's guide](../guide/assistants.md)). On by default.

| Key | Default | What it does |
|---|---|---|
| `assistants.enabled` | `true` | `false` turns assistant connections off for everyone: no Settings section, no `/mcp`, no sign-in. Existing connections are refused, not deleted. |
| `assistants.callsPerMinute` | `60` | Each connection's average rate, in bursts of up to 10. |
| `assistants.keepActivity` | `720h` | How long each connection's activity list is kept. A Go duration. |

Assistants are on or off for everyone who can sign in. The `assistants.allow` and `assistants.block` lists of
earlier releases are gone: empty ones are let be, and a file whose lists still name anyone refuses to
start, so remove them (and set `enabled: false` if they were keeping assistants from everyone).

Web assistants sign in at the webmail address configured for the domain (`webmail` here or in its `servers`
entry); a host with no address of its own offers no sign-in. Read at start: restart after a change.

### `providers`

Sign-in through Google and Microsoft ([Google and Microsoft sign-in](providers.md), which has the registration
steps). Off unless set.

| Key | What it does |
|---|---|
| `providers.google.clientId` | The OAuth client ID from Google Cloud |
| `providers.google.clientSecretFile` | A file holding the client secret; relative paths are from the operator file's folder |
| `providers.microsoft.clientId` | The application (client) ID from Microsoft Entra |
| `providers.microsoft.clientSecretFile` | A file holding the client secret value |
| `providers.microsoft.tenant` | `common` (default: work and personal accounts), `organizations`, `consumers`, or one tenant ID |

A provider with a client ID but no readable, non-empty secret file stops start-up, naming the setting. The sign-in
and add-account lists apply to their addresses as to any other. Read at start: restart after a change.

### `servers`

The mail server per domain. The first entry whose `domains` match wins. A matching entry replaces a
mailbox's stored server settings at sign-in, so moving a domain to another mail server is an edit here
and a restart.

| Key | Default | What it does |
|---|---|---|
| `domains` | required | Domain patterns this entry serves. Domains only, no `@`. |
| `imap` | required | `{host, port, tls}`. `tls` is `tls` (implicit TLS, usually 993), `starttls` (usually 143) or `none`. |
| `smtp` | required | `{host, port, tls}` for sending: usually `465` with `tls`, or `587` with `starttls`. |
| `sieve` | found | `{host, port, tls}` for ManageSieve, which gives filters and auto-reply. Logs in with the IMAP credentials. Without it, Eigenpost tries the domain's `_sieve._tcp` SRV record, then the IMAP host on port 4190 with `starttls`; if neither answers, the mailbox has no filters. |
| `username` | `email` | What to log in with: `email`, the full address, or `localpart`, the part before `@`. |
| `proxyProtocol` | `false` | Sends each connection's real client address to these hosts with the PROXY protocol. Switch it on together with the mail server ([Network](network.md#the-clients-address-at-the-mail-server)). A host named both with and without it is an error. |
| `webmail` | unset | This domain's own webmail address, such as `https://webmail.example.org`. Its people then sign in only there, and its emailed links use it ([Accounts](accounts.md#a-webmail-address-per-domain)). |
| `signIn` | unset | Older setting. `own` needs `webmail` and changes nothing; `any` is ignored with a warning. Leave it out. |
| `brand` | unset | This domain's look ([below](#serversbrand)). |
| `manage` | unset | The mail server's account features ([below](#serversmanage)). |
| `contacts` | unset | `{type: carddav, url: "https://mail.example.org/dav/card/"}`: the server keeps address books, and contacts live there, so phones see the same ones. Without it, Eigenpost keeps each person's contacts itself. |
| `authservId` | IMAP host | The name the mail server signs its sender checks (`Authentication-Results`) with, if not its IMAP host name. A sender shows as verified only from results under that name. |

#### `servers[].manage`

| Key | Default | What it does |
|---|---|---|
| `type` | required | `stalwart`, the only kind so far. |
| `url` | required | The server's JMAP address, such as `https://mail.example.com/jmap/`. People can then change their mailbox password in Settings, with their own credentials; no key. Use `https`: passwords travel to it, and start-up warns about `http`. |
| `invitations` | `false` | Lets invitations create mailboxes on this domain. Needs `systemMail` and `EIGENPOST_MAIL_ADMIN_KEY` ([Accounts](accounts.md#invitations)). |

#### `servers[].brand`

Shown on the sign-in page at the domain's `webmail` address, in the app for its people, and as the
sender name on Eigenpost's mail to them.

| Key | Default | What it does |
|---|---|---|
| `name` | required | One line, at most 60 characters. |
| `logo` | none | Path relative to `eigenpost.yaml`, such as `brands/example.svg` in `config/brands/`. PNG, JPEG, WebP or SVG, at most 512 KB. |
| `icon` | none | The app icon for installing to a home screen: a square PNG, at least 512×512, at most 512 KB, relative like `logo`. |
| `accent` | default | `#rrggbb`. A colour that would vanish against the page in light or dark mode falls back to the default there, with a log line. |
| `radius` | default | Corner radius, `0rem` to `2rem`, such as `0.375rem`. |
| `language` | none | The language the address opens in until a person picks their own: `en`, `ar`, `de`, `es`, `fr`, `it`, `ja`, `ko`, `pl`, `pt-BR`, `ru`, `tr`, `zh-Hans`. Any other value is ignored with a warning. |
| `surfaces` | default | Dark mode only: `background`, `card`, `sidebar`, `muted`, `highlight`, `foreground`, `mutedForeground`, `sidebarForeground`, `border`, `input`, each `#rrggbb`. Text that can't be read on its surface (contrast under 4.5:1) is an error. |

An invalid brand stops the start and names the domain.

### `default`

Used when no `servers` entry matches. Without it, unmatched domains are found automatically from DNS.
Logs in with the full address.

| Key | Default | What it does |
|---|---|---|
| `imap`, `smtp` | required | `{host, port, tls}`, as in `servers`. |
| `sieve` | found | As in `servers`. |
| `proxyProtocol` | `false` | As in `servers`. |

### `limits`

Failed attempts allowed per address and per client before Eigenpost slows them down.

| Key | Default | What it does |
|---|---|---|
| `limits.signin` | `{attempts: 5, window: 15m}` | Wrong passwords. |
| `limits.twoFactor` | `{attempts: 5, window: 15m}` | Wrong two-factor codes. |

`attempts: 0` turns a limit off, with a warning at start. `window` is a duration: `30s`, `15m`, `1h`.

### `turnstile`

| Key | Default | What it does |
|---|---|---|
| `turnstile.siteKey` | unset | The Cloudflare Turnstile widget's site key. With `EIGENPOST_TURNSTILE_SECRET`, sign-in and "Forgot password?" need Cloudflare's token ([Protecting sign-in](security.md#human-check)). One without the other stops the backend at start. |

### `trustProxy`

| Key | Default | What it does |
|---|---|---|
| `trustProxy` | empty | CIDR ranges or single IPs of the proxies in front of Eigenpost. `X-Forwarded-For` is believed only from these. Empty uses the connection's own address, which behind a proxy is the proxy's, so every client shares one limit. |

### `webmail`

| Key | Default | What it does |
|---|---|---|
| `webmail` | unset | The default webmail address, such as `https://webmail.example.com`, for the links in Eigenpost's mail to domains without their own. Never taken from a request. Required by `systemMail`. |

### `systemMail`

The mailbox Eigenpost's own mail comes from: password reset, address confirmation and invitation links.
Without it there is no "Forgot password?".

| Key | Default | What it does |
|---|---|---|
| `from` | required | The sender, such as `"Mail <no-reply@example.com>"`. |
| `host`, `port`, `tls` | required | Its SMTP server, as an endpoint above. |
| `username` | unset | Its login. Leave it out to send without signing in. |
| `auth` | `password` | `password`, or `token` when `EIGENPOST_SYSTEM_MAIL_SECRET` is an API key. `token` needs `username`. |
| `invitations` | unset | A second sender, for invitation mail only, on the same server: `from`, `username`, `auth` as above. Its secret is `EIGENPOST_INVITATION_MAIL_SECRET`. Without it invitations come from `from`. |

The secret itself is `EIGENPOST_SYSTEM_MAIL_SECRET` in `.env.prod`. Values set in the admin app win over these.

```yaml
systemMail:
  from: "Mail <no-reply@example.com>"
  host: mail.example.com
  port: 465
  tls: tls
  username: no-reply@example.com
  invitations:
    from: "Mail <invites@example.com>"
    username: invites@example.com
```

### `push`

| Key | Default | What it does |
|---|---|---|
| `push` | `true` | Web Push for new mail, which keeps each subscribed person's Inbox watched even with no tab open. `false` turns both off. |
