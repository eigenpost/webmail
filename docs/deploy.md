# Deploying Imapio

One machine with Docker runs everything: Postgres, the backend, and Caddy, which serves the app
and gets the HTTPS certificate. Mail stays on your mail server; Imapio stores only its users,
sessions and encrypted mailbox passwords.

## First run

1. Point a DNS name (e.g. `mail.example.com`) at the machine; open ports 80 and 443 (443 over UDP
   too, for HTTP/3). Caddy needs both free. If something else already uses them, see
   [Sharing the machine](#sharing-the-machine).
2. Clone the repository on the machine.
3. `cp .env.prod.example .env.prod` and fill it in:
   - `IMAPIO_SITE` and `IMAPIO_ALLOWED_ORIGINS` (`https://` + the same name);
   - a long random `POSTGRES_PASSWORD`, repeated inside `IMAPIO_DATABASE_URL`;
   - `IMAPIO_MASTER_KEY` from `openssl rand -base64 32`.
4. `mkdir config && cp backend/imapio.example.yaml config/imapio.yaml` and set your mail server under `default` (or a
   `servers` entry) and who may sign in, e.g. `make domain-add DOMAIN=example.com PROD=1` after
   the first start. Without a `signin.allow` list anyone with a mailbox anywhere can sign in, and
   the backend says so at start.
5. If your proxy sits in front of the backend (the stack's Caddy), set `trustProxy` in
   `config/imapio.yaml` to the Docker network Caddy talks from, so failed sign-ins are counted per real
   client: `docker network inspect imapio-prod_default` shows the subnet (e.g. `172.18.0.0/16`).
6. `docker compose -f compose.prod.yaml up -d --build`. Open `https://mail.example.com`.
7. Check it: `curl -I https://mail.example.com` shows a `content-security-policy` header and a
   certificate your browser trusts; sign in, open a message, and send yourself one.

## Sharing the machine

Imapio's Caddy normally owns ports 80 and 443. To run it behind a proxy you already have, set
`IMAPIO_HTTP_PORT` and `IMAPIO_HTTPS_PORT` and pass the file to Compose, since Compose reads port
settings from the shell or `--env-file`, not from `env_file`:

```sh
docker compose -f compose.prod.yaml --env-file .env.prod up -d --build
```

Your proxy then has to pass the site through to those ports, and the certificate needs a plan: Caddy
can't complete its usual challenge on other ports. Keep a stream (TLS passthrough) proxy so Caddy still
holds the certificate, and don't compress or buffer `/api/.../events`, the live update stream.

## Day to day

| Task | Command |
|---|---|
| Let a client domain sign in | `make domain-add DOMAIN=example.com PROD=1` |
| Remove it | `make domain-remove DOMAIN=example.com PROD=1` |
| Block or allow one address or pattern | `make block LIST=signin ENTRY=bob@example.com PROD=1` (`allow`, `unlist`; `LIST=addAccount` for added mailboxes) |
| Show the lists | `make access PROD=1` |
| Logs | `docker compose -f compose.prod.yaml logs -f backend` |

Each change restarts the backend; editing `config/imapio.yaml` by hand works too, followed by
`docker compose -f compose.prod.yaml restart backend`. An invalid file stops the backend from
starting and the log says which line.

## Backups

Back up **the database and `IMAPIO_MASTER_KEY` together**: the key decrypts the stored mailbox
passwords, so a database backup without it means every user re-enters theirs. Keep `.env.prod`
and `config/imapio.yaml` with them.

```sh
docker compose -f compose.prod.yaml exec -T postgres \
  pg_dump -U imapio -d imapio --format=custom > imapio-$(date +%F).dump
```

Run it on a schedule and copy the files off the machine. For example, nightly at 03:00 from the
repository's folder (`%` must be escaped in a crontab):

```sh
0 3 * * * cd /path/to/imapio && docker compose -f compose.prod.yaml exec -T postgres pg_dump -U imapio -d imapio --format=custom > backups/imapio-$(date +\%F).dump
```

Mail itself lives on the mail server and is backed up there.

**Restore:** start only Postgres, then
`docker compose -f compose.prod.yaml exec -T postgres pg_restore -U imapio -d imapio --clean < file.dump`,
then start the rest with the same `IMAPIO_MASTER_KEY`.

## Updates

```sh
git pull
docker compose -f compose.prod.yaml up -d --build
```

Migrations run before the backend starts. Sessions survive; users stay signed in. A tab left open
across an update keeps working, and asks for a reload if it needs a file the update replaced.

## Optional: behind Cloudflare

Imapio doesn't need Cloudflare. If you put it in front:

1. In `docker/Caddyfile`, uncomment the `servers` block and paste Cloudflare's current ranges from
   <https://www.cloudflare.com/ips/>, so Caddy passes on the real client address.
2. Keep `trustProxy` pointing at Caddy's network (step 5 above); the backend trusts Caddy, and
   Caddy trusts Cloudflare.
3. Use Cloudflare's "Full (strict)" TLS mode, since Caddy has a real certificate.
   Leave Rocket Loader, Web Analytics and other script injection off: the page's CSP blocks them.
4. Suggested rate-limiting rule: requests to `/api/v1/auth/*` with method `POST`, per IP, e.g. 20
   per minute. It stops floods before they reach the server; Imapio's own limits
   (`limits` in `config/imapio.yaml`) still catch slow guessing of one client's password or 2FA code.
