# Deploying Imapio

One machine with Docker runs Postgres and the backend, which serves the app and its API on one
port. HTTPS comes from the proxy the machine already runs, or from the bundled Caddy on a machine
with none. Mail stays on your mail server; Imapio stores only its users, sessions and encrypted
mailbox passwords.

Every command here passes `--env-file .env.prod`: Compose reads the port and profile settings only
from there, not from the services' `env_file`. The `make ... PROD=1` targets do it for you.

## First run

1. Point a DNS name (e.g. `mail.example.com`) at the machine.
2. Clone the repository on the machine.
3. `cp .env.prod.example .env.prod` and fill it in:
   - a long random `POSTGRES_PASSWORD`, repeated inside `IMAPIO_DATABASE_URL`;
   - `IMAPIO_MASTER_KEY` from `openssl rand -base64 32`;
   - HTTPS: with a proxy already on the machine, set `IMAPIO_PUBLISH` to a free loopback port and
     see [Behind your own proxy](#behind-your-own-proxy). Without one, uncomment
     `COMPOSE_PROFILES=caddy`, set `IMAPIO_SITE` to the name and open ports 80 and 443 (443 over
     UDP too, for HTTP/3).
4. `mkdir config && cp backend/imapio.example.yaml config/imapio.yaml` and set your mail server under
   `default` (or a `servers` entry) and who may sign in, e.g.
   `make domain-add DOMAIN=example.com PROD=1` after the first start. Without a `signin.allow` list
   anyone with a mailbox anywhere can sign in, and the backend says so at start.
5. `trustProxy` in `config/imapio.yaml` must cover the address the proxy reaches the backend from,
   so failed sign-ins are counted per real client. The example's `172.16.0.0/12` covers Docker's
   networks: the bundled Caddy, and a host proxy through the published loopback port.
6. The keys that seal stored passwords: `mkdir -m 700 keys && sudo chown 65532:65532 keys` (the image's
   user), build with `docker compose -f compose.prod.yaml --env-file .env.prod build`, then
   `make keys-init PROD=1`. See [Keys](#keys).
7. `docker compose -f compose.prod.yaml --env-file .env.prod up -d`.
8. Check it: `curl -I https://mail.example.com` shows a `content-security-policy` header and a
   certificate your browser trusts; sign in, open a message, and send yourself one.

## Behind your own proxy

The backend listens on `IMAPIO_PUBLISH` (default `127.0.0.1:8090`; loopback, since Docker-published
ports skip the host firewall). Point the site at it and let the proxy handle HTTPS, HSTS and, if you
like, compression of API replies; the backend sets the page's other headers itself. For Caddy:

```caddyfile
mail.example.com {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy 127.0.0.1:8090
}
```

Other proxies must not buffer `/api/.../events`, the live update stream (nginx:
`proxy_buffering off` for that path), and must pass the client address in `X-Forwarded-For`.

## Mail server on the same machine

The machine's name often maps to `127.0.1.1` in its own `/etc/hosts`, and Docker's DNS passes that
on, so the backend ends up dialing itself: sign-in fails with `imap_unavailable` and the log says
`dial tcp 127.0.1.1:993: connection refused`. Set `IMAPIO_LOCAL_MAIL_HOST` to the mail server's name
in `.env.prod`, and the backend reaches it through the Docker host. The mail server must accept
connections from Docker's networks. It then sees every Imapio user coming from one address unless you
[pass on the client's address](#the-clients-address-at-the-mail-server).

## Preparing Stalwart

With the domain already on the server, this creates the two accounts Imapio uses, with no passwords and an API key
each, checks the invitations key is limited as it must be, and writes the keys to `.env.prod`:

```sh
make setup-stalwart DOMAIN=example.org URL=https://mail.example.org/jmap/ ADMIN=admin@example.org
```

It asks for the administrator's password and doesn't keep it. Safe to run again. It ends by printing the settings to
add to `config/imapio.yaml`; the sections below explain them.

## Letting people change their password

Stalwart only, so far. Add the mail server's adapter to the domain's `servers` entry and restart:

```yaml
servers:
  - domains: ["example.com"]
    # imap, smtp ...
    manage:
      type: stalwart
      url: "https://mail.example.com/jmap/"
```

This needs no key: Imapio acts as the person, with the password they just typed. The backend must
reach that address from its container. Use `https`, since the passwords travel to it; start-up warns
about anything else. Other mail apps need the new password, and Stalwart signs out the account's OAuth
apps. Don't give Imapio a key with `sysAccountUpdate`: on Stalwart 0.16 any credential holding it can
take over the administrator.

## Forgot password

Needs the above, plus a mailbox for Imapio's own mail (say `no-reply@example.com`, created on your
mail server like any other) and the site's address for the links in it:

```yaml
webmail: "https://mail.example.com"   # the default address for links
push: true                           # Web Push for new mail; false stops the always-on Inbox watching
systemMail:
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
  auth: token
```

Give that mailbox an **API key** and put it in `.env.prod` as `IMAPIO_SYSTEM_MAIL_SECRET`, then restart. Create the account first and add the key as a second step; it needs no password of its own. For a mail server without token sign-in, leave out `auth` and use a password or app password. The sign-in page then
offers "Forgot password?", and Settings → Security asks for a recovery address outside the mailbox.

A reset uses the password Imapio already keeps, not an admin key, so it only works for someone who has
signed in here since their password last changed. Administrators, of Imapio or of the mail server,
can't reset this way. Check the first mail lands in an outside inbox, not spam.

## Invitations

An invitation names the new mailbox and the person's current email, where it goes. The mailbox is created
when they open it and choose a password, and that email becomes its recovery address. Needs forgot
password's setup above, and a key that can create mailboxes and nothing else.

Start one with the command, for any domain you allow, which is how a new domain gets its first mailbox:

```sh
make invite ADDRESS=info@example.org EMAIL=client@example.net PROD=1
make invites PROD=1
make invite-resend ID=... PROD=1
make invite-cancel ID=... PROD=1
```

Or as an administrator in Settings → Invitations, from any address: pick the domain, type the user name. The
inviting administrator gets an email when it's accepted; the command's invitations send none.

`make setup-stalwart` does steps 1 and 2. By hand:

1. In Stalwart, create an account for Imapio alone, say `mail-invites`, with the **User** role, no
   password, and these permissions added, and no others: `sysAccountCreate`, `sysAccountQuery`,
   `sysDomainGet`, `sysDomainQuery`. Never `sysAccountUpdate`: with it, the key can take over the
   administrator.
2. Give it an API key through Stalwart's API (`x:ApiKey/set` with its `accountId`, as the script does):
   its account form refuses keys. Leave the key's permissions inherited, since narrowing them stops it
   creating, and limit it to the address Stalwart sees Imapio connect from.
3. Put the key in `.env.prod` as `IMAPIO_MAIL_ADMIN_KEY` (or a file named by
   `IMAPIO_MAIL_ADMIN_KEY_FILE`), add `invitations: true` to the domain's `manage`, and restart.

Before each mailbox it creates, Imapio checks the key can't change other accounts and refuses if it
can, logging why.

## Each domain at its own address

A client domain can have its own webmail address, served by this same Imapio. Point its DNS at the
machine, have the proxy serve it and pass the original `Host` on (Caddy does by default), and name it on the
domain's `servers` entry:

```yaml
servers:
  - domains: ["example.org"]
    # imap, smtp, manage ...
    webmail: "https://mail.example.org"
    brand:
      name: "Example Co"            # required
      logo: "brands/example.svg"    # optional, relative to this file; PNG, JPEG, WebP or SVG, 512 KB at most
      icon: "brands/example-app.png" # optional app icon for installing: a square PNG, 512×512 or more, 512 KB at most
      accent: "#0a66c2"             # optional
      radius: "0.375rem"            # optional, corner radius
      language: "de"                # optional, default language at this address (see docs/translating.md for codes)
      surfaces:                     # optional, dark mode only: background, card, sidebar, muted, highlight
        background: "#030303"
```

A domain whose mail server keeps address books can say so, and contacts then live there, so phones
see the same ones. Without it, Imapio keeps each person's contacts itself:

```yaml
servers:
  - domains: ["example.org"]
    contacts: {type: carddav, url: "https://mail.example.org/dav/card/"}
    # The name the server signs its sender checks with, if not its IMAP host name.
    authservId: "mail.example.org"
```

A brand shows on the sign-in page at its `webmail` address, in the app for people on its domains, and
as the name on system mail about them. Restart to apply. An invalid brand stops the start and names
the domain. A colour that would vanish against the page in light or dark mode uses the default there,
and the log says so. A brand `language` is the address's default until a person picks their own; one Imapio doesn't ship
is ignored with a warning.

With `webmail`, the domain's people sign in only there; elsewhere they're told where to go, before any password
is checked. Imapio's administrators sign in at every address. Their reset, confirmation and invitation links use
that address. Without `webmail`, a domain signs in anywhere and its links use the top-level `webmail`. An older
`signIn: any` is ignored, with a warning at start. Adding further mailboxes once signed in isn't limited.

## The client's address at the mail server

Every connection to the mail server comes from the backend, so to the server all your users are one
client, and one automatic ban locks out everyone. If the mail server speaks the PROXY protocol, Imapio
can name the real client on each connection, and only that client gets limited or banned.

Both sides must switch together, because a trusted network that sends no header is refused, and a
header the server doesn't expect fails sign-in. Expect a short outage for Imapio; other mail apps on
other networks are unaffected.

1. Make sure `trustProxy` is right first: the header carries the address Imapio works out from it.
2. Set `proxyProtocol: true` on that entry in `config/imapio.yaml`.
3. On the mail server, trust Imapio's network (`IMAPIO_SUBNET`, default `172.30.0.0/24`) and nothing
   wider. In Stalwart that is `SystemSettings.proxyTrustedNetworks`, followed by a restart.
4. `docker compose -f compose.prod.yaml --env-file .env.prod up -d`. Adopting a new `IMAPIO_SUBNET`
   needs a `down` first, which keeps the database.
5. Check it: a client that keeps failing sign-in appears on the server's ban list under its own address
   (Stalwart: `stalwart-cli query BlockedIp`), and another client still signs in.

If only one side is switched on, sign-in answers "Mail server not responding": after about 15 s with a
read timeout in the log when Imapio sends the header and the server doesn't expect it, and at once with
`unexpected EOF` the other way round. A `proxyproto` log line saying the server closed before answering
means a banned client, or a server that doesn't trust this network. Connections with no browser request
behind them (live updates, reconnects) say "no client" with the protocol's LOCAL command.

## Day to day

| Task | Command |
|---|---|
| Let a client domain sign in | `make domain-add DOMAIN=example.com PROD=1` |
| Remove it | `make domain-remove DOMAIN=example.com PROD=1` |
| Block or allow one address or pattern | `make block LIST=signin ENTRY=bob@example.com PROD=1` (`allow`, `unlist`; `LIST=addAccount` for added mailboxes) |
| Show the lists | `make access PROD=1` |
| Logs | `docker compose -f compose.prod.yaml --env-file .env.prod logs -f backend` |

Each change restarts the backend; editing `config/imapio.yaml` by hand works too, followed by
`docker compose -f compose.prod.yaml --env-file .env.prod restart backend`. An invalid file stops the backend from
starting and the log says which line.

## Keys

Stored mailbox passwords, two-factor secrets and the push key are sealed by the keys in
`keys/keyset.json`, each value bound to its own row. The newest key seals; the older ones still open.
The backend refuses to start without the file.

| Task | Command |
|---|---|
| Make the first keyset, from `IMAPIO_MASTER_KEY` (once) | `make keys-init PROD=1` (prints `raw <id>` and `primary <id>`) |
| Add a new key that seals from now on | `make keys-add PROD=1`, then restart the backend |
| Re-seal everything under the newest key | `make keys-rotate PROD=1` |
| Remove an old key | `make keys-retire ID=<id> PROD=1`, then restart the backend |

**Changing keys**, while Imapio runs:
1. Add a key and restart, so new values use it.
2. Rotate. It's safe to run again; a value changed meanwhile is counted, not overwritten.
3. Retire the old key and restart.

Retire refuses while any value still uses the key, and says where. A value no key opens is reported by
rotate as unreadable; it stays until that person enters their password again.

**Upgrading from before keysets:** stop the backend, `make keys-init PROD=1`, start the new image, then
`make keys-rotate PROD=1`. After a day of normal use, `make keys-retire ID=<the raw id> PROD=1` and
restart. Nobody needs to sign in again.

## Backups

Back up **the database and `keys/keyset.json` together**: the keys open the stored mailbox
passwords, so a database backup without them means every user re-enters theirs. Keep `.env.prod`
(with `IMAPIO_MASTER_KEY`) and `config/imapio.yaml` with them.

```sh
docker compose -f compose.prod.yaml --env-file .env.prod exec -T postgres \
  pg_dump -U imapio -d imapio --format=custom > imapio-$(date +%F).dump
```

Run it on a schedule and copy the files off the machine. For example, nightly at 03:00 from the
repository's folder (`%` must be escaped in a crontab):

```sh
0 3 * * * cd /path/to/imapio && docker compose -f compose.prod.yaml --env-file .env.prod exec -T postgres pg_dump -U imapio -d imapio --format=custom > backups/imapio-$(date +\%F).dump
```

Mail itself lives on the mail server and is backed up there.

**Restore:** start only Postgres, then
`docker compose -f compose.prod.yaml --env-file .env.prod exec -T postgres pg_restore -U imapio -d imapio --clean < file.dump`,
then start the rest with the same `keys/keyset.json` and `IMAPIO_MASTER_KEY`.

## Updates

```sh
git pull
docker compose -f compose.prod.yaml --env-file .env.prod up -d --build
```

Migrations run before the backend starts. Sessions survive; users stay signed in. A tab left open
across an update keeps working, and asks for a reload if it needs a file the update replaced.

## Optional: behind Cloudflare

Imapio doesn't need Cloudflare. If you put it in front:

1. Make your proxy trust Cloudflare's current ranges (<https://www.cloudflare.com/ips/>) and take the
   client address from `CF-Connecting-IP`. With the bundled Caddy, uncomment the `servers` block in
   `docker/Caddyfile` and paste the ranges there. With your own Caddy, one site can do it without
   touching the others; refusing everyone else is what makes the header safe to believe:

   ```caddyfile
   mail.example.com {
   	@not_cloudflare not remote_ip 173.245.48.0/20 2400:cb00::/32 # every current range
   	abort @not_cloudflare
   	reverse_proxy 127.0.0.1:8090 {
   		header_up X-Forwarded-For {http.request.header.CF-Connecting-IP}
   	}
   }
   ```

   Cloudflare's ranges change rarely, but a new one would be refused until it's added.
2. Keep `trustProxy` pointing at your proxy (step 5 above); the backend trusts the proxy, and the
   proxy trusts Cloudflare.
3. Use Cloudflare's "Full (strict)" TLS mode, since the proxy has a real certificate.
   Leave Rocket Loader, Web Analytics and other script injection off: the page's CSP blocks them.
   Cloudflare ends HTTPS at its edge, so it can read what passes through, passwords and mail included.
4. Suggested rate-limiting rule: requests to `/api/v1/auth/*` with method `POST`, per IP, e.g. 20
   per minute. It stops floods before they reach the server; Imapio's own limits
   (`limits` in `config/imapio.yaml`) still catch slow guessing of one client's password or 2FA code.
