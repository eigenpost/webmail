# Hosting Eigenpost webmail

Eigenpost webmail is a webmail for mail you already have. People sign in with their email address and
mailbox password, and Eigenpost talks to their mail server for them. The mail stays on the mail server;
Eigenpost keeps only its own users, sessions, settings and the mailbox passwords, sealed with keys only
your machine holds.

Starting with no mail server at all? [Eigenpost with its own mail server](server.md) installs one with the webmail.

## What you need

- **A mail server** that speaks IMAP and SMTP (submission), with TLS. ManageSieve (port 4190) is
  optional and gives people filters and auto-reply. Any standards-following server works; Stalwart also
  gives password changes, "Forgot password?" and invitations ([Accounts](accounts.md)). See the
  [mail servers](mail-servers.md) it has been tested with.
- **A Linux machine** with Docker and Docker Compose, or Podman with `podman compose`, on x86-64 or
  ARM64. A small one is enough: Eigenpost holds no mail.
- **A DNS name** for the webmail, such as `webmail.example.com`, pointing at that machine.
- **HTTPS in front.** Either the reverse proxy the machine already runs (Caddy, nginx, Traefik, ...)
  or the Caddy that comes with the compose file, which gets its own certificate.

Postgres comes with the compose file; you don't install it.

## The pieces

```
 browser ──HTTPS──▶ reverse proxy ──HTTP──▶ backend (:8080 in the container) ──IMAP/SMTP/Sieve──▶ mail server
                    (yours, or the          serves the app and its API
                     bundled Caddy)                 │
                                                    ▼
                                                 Postgres
```

`compose.prod.yaml` runs these services:

| Service | What it does |
|---|---|
| `postgres` | Eigenpost's database, in the `pgdata` volume. |
| `migrate` | The webmail image run as `migrate`: brings the database schema up to the same version, then exits. Runs before every start of the backend. |
| `backend` | The image `ghcr.io/eigenpost/webmail`: the API and the app on one port, published on `127.0.0.1:8090` by default. |
| `caddy` | Optional (`COMPOSE_PROFILES=caddy`): takes ports 80 and 443 and gets the certificate. |
| `keys`, `config`, `invite` | One-off tools (`run --rm`): the keyset, the access lists, invitations. |

Three things on the machine belong to you and are never in the image:

| File | Holds |
|---|---|
| `.env.prod` | The database password, `EIGENPOST_MASTER_KEY` and other secrets. |
| `config/eigenpost.yaml` | Your mail servers, who may sign in, limits, brands. |
| `keys/keyset.json` | The keys that seal stored passwords. Back it up with the database. |

## The guide

1. [Install](install.md): first start, keyset, reverse proxy, first sign-in.
2. [Configuration](configuration.md): every setting, its default and what it does.
3. [Network](network.md): proxies, a mail server on the same machine, the client's address at the mail
   server, Cloudflare.
4. [Accounts](accounts.md): who may sign in, administrators, password changes, "Forgot password?",
   invitations, a webmail address and brand per domain.
5. [Keys](keys.md): the keyset, adding and rotating keys, retiring old ones.
6. [Backup and restore](backup.md).
7. [Upgrading](upgrading.md), and going back.
8. [Mail servers](mail-servers.md): which ones are tested, and what works on each.
9. [Google and Microsoft sign-in](providers.md): registering Eigenpost with each provider.
10. [Protecting sign-in](security.md): the limits, a human check, and bans for password guessers.
