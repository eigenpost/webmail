# Install

This puts Eigenpost webmail on one machine, behind HTTPS, at `webmail.example.com`, for mailboxes on
`mail.example.com`. Replace both with your own names.

## Compose commands

Every command passes the compose file and `--env-file .env.prod`. Compose reads the published port,
the image version and the profiles only from there, not from the services' `env_file`. Set a shell
alias once, for the engine you run:

```sh
# Docker
alias eigenpost='docker compose -f compose.prod.yaml --env-file .env.prod'

# Podman
alias eigenpost='podman compose -f compose.prod.yaml --env-file .env.prod'
```

The rest of the guide writes `eigenpost ...` for either. Without the alias, type the whole line. In a
checkout of the repository, its `make ... PROD=1` targets run the same commands with Docker.

## 1. Get the files

One image holds the program, `ghcr.io/eigenpost/webmail`, with the database migrations built in. The rest
are a few files from the release you run. Download them from
the release tag, here `v0.5.1` (or take them from the release's source archive):

```sh
mkdir -p /opt/eigenpost && cd /opt/eigenpost
base=https://raw.githubusercontent.com/eigenpost/webmail/v0.5.1
curl -fsSLO "$base/compose.prod.yaml"
curl -fsSLO "$base/.env.prod.example"
curl -fsSLO "$base/backend/eigenpost.example.yaml"
mkdir -p docker && curl -fsSL -o docker/Caddyfile "$base/docker/Caddyfile"   # only for the bundled Caddy
curl -fsSL -o docker/register-microsoft.sh "$base/docker/register-microsoft.sh"   # only for Microsoft sign-in
```

Run everything below from this folder. `compose.prod.yaml` mounts these from it:

| Path | Mounted into | What it needs |
|---|---|---|
| `.env.prod` | every service, as `env_file` | Your settings; step 2. |
| `config/` | `backend` (read-only), `config`, `invite` | `eigenpost.yaml`, and any brand images it names; step 2. A folder, not a file, so the `config` tool can replace the file. |
| `keys/` | `backend` (read-only), `invite` (read-only), `keys` | `keyset.json`, made in step 3. Owned by user 65532. |
| `docker/Caddyfile` | `caddy` | Only with `COMPOSE_PROFILES=caddy`. Unchanged, unless you put Cloudflare in front ([Network](network.md#behind-cloudflare-optional)). |
| `docker/register-microsoft.sh` | `microsoft` | Only to register Microsoft sign-in ([Providers](providers.md#microsoft)). |

The database and Caddy's certificates live in named volumes (`pgdata`, `caddy-data`, `caddy-config`).

### From a checkout, with your own image

To run an image you built, clone the repository, check out the release, and build it:

```sh
docker build -f docker/backend.Dockerfile -t eigenpost-webmail:0.5.1 .
```

Then set `EIGENPOST_IMAGE=eigenpost-webmail` in `.env.prod`. The tag must match `EIGENPOST_VERSION`.

## 2. Settings

```sh
cp .env.prod.example .env.prod
chmod 600 .env.prod
```

Fill in `.env.prod` ([every setting](configuration.md#environment-envprod)):

- `EIGENPOST_VERSION`: the release you downloaded the files from, without the `v` (`0.5.1`).
- `POSTGRES_PASSWORD`: a long random password (`openssl rand -hex 24`). Put the same one in
  `EIGENPOST_DATABASE_URL`.
- `EIGENPOST_MASTER_KEY`: `openssl rand -base64 32`. Set it once and keep it.
- HTTPS, one of:
  - **Your own proxy:** leave `EIGENPOST_PUBLISH=127.0.0.1:8090`, or pick another free loopback port.
  - **The bundled Caddy:** uncomment `COMPOSE_PROFILES=caddy` and set `EIGENPOST_SITE=webmail.example.com`.
    Open ports 80 and 443 (443 over UDP too, for HTTP/3).

Then the operator file:

```sh
mkdir config
cp eigenpost.example.yaml config/eigenpost.yaml
```

Edit `config/eigenpost.yaml`. At least:

```yaml
signin:
  allow: ["example.com"]        # who may sign in; empty means anyone with a mailbox anywhere
servers:
  - domains: ["example.com"]
    imap:  {host: "mail.example.com", port: 993,  tls: "tls"}
    smtp:  {host: "mail.example.com", port: 465,  tls: "tls"}
    sieve: {host: "mail.example.com", port: 4190, tls: "starttls"}   # optional
trustProxy: ["172.16.0.0/12"]
```

Delete the example's other entries you don't use. [Configuration](configuration.md#operator-file-configeigenpostyaml)
explains each key. An unknown key or a bad value stops the backend, and the log names the line.

## 3. The keyset

Stored passwords are sealed with the keys in `keys/keyset.json`. The backend won't start without it.
The image runs as user 65532, which must own the folder:

```sh
mkdir -m 700 keys
sudo chown 65532:65532 keys              # Docker, or rootful Podman
podman unshare chown 65532:65532 keys    # rootless Podman instead
```

Pull the images and create the keyset:

```sh
eigenpost pull
eigenpost run --rm keys init --out /etc/eigenpost-keys/keyset.json
```

It prints two key ids, `raw <id>` and `primary <id>`. Keep them with your notes; [Keys](keys.md)
explains them. `init` refuses to overwrite a keyset that exists.

## 4. Start

```sh
eigenpost up -d
eigenpost logs -f backend
```

`migrate` creates the database tables and exits, then the backend starts. The log is JSON; look for
`operator configuration loaded` and any `operator configuration:` warnings, such as open sign-in.

Check it answers:

```sh
curl -fsS http://127.0.0.1:8090/healthz     # prints ok
```

With the bundled Caddy, skip to [step 6](#6-first-sign-in).

## 5. Reverse proxy

Point the site at `EIGENPOST_PUBLISH`. The proxy handles HTTPS and HSTS; the backend sets the page's
other headers, its content security policy included. For Caddy:

```caddyfile
webmail.example.com {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy 127.0.0.1:8090
}
```

Any other proxy must:

- pass the original `Host` header, and the client's address in `X-Forwarded-For`;
- not buffer the live update stream, `/api/v1/.../events` (nginx: `proxy_buffering off` on those
  paths, or the whole site);
- allow long-lived requests on that stream (nginx: a `proxy_read_timeout` of several minutes).

For nginx, the core of it:

```nginx
location / {
    proxy_pass http://127.0.0.1:8090;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

`trustProxy` in `config/eigenpost.yaml` must cover the address the proxy reaches the backend from, so
failed sign-ins are counted per real client. `172.16.0.0/12` covers Eigenpost's own network
(`EIGENPOST_SUBNET`, `172.30.0.0/24`), which is where the bundled Caddy, and with Docker a host proxy
through the published loopback port, reach the backend from. More in [Network](network.md).

## 6. First sign-in

1. `curl -I https://webmail.example.com` shows a `content-security-policy` header and a certificate
   your browser trusts.
2. Open `https://webmail.example.com` and sign in with a mailbox address and its password. Eigenpost picks
   the mail server from `servers`, then `default`, then the domain's DNS.
3. Open a message, and send yourself one.
4. To make that address Eigenpost's administrator, add it to `.env.prod` and restart:

   ```sh
   echo 'EIGENPOST_BOOTSTRAP_ADMIN_EMAIL=alice@example.com' >> .env.prod
   eigenpost up -d backend
   ```

   The log says `promoted matching User to administrator`. Administrators see Settings → Invitations
   and sign in at every webmail address.

If sign-in fails with "Mail server not responding" and the mail server runs on this same machine, see
[Network](network.md#a-mail-server-on-the-same-machine).

## Podman notes

- The image is a standard OCI image; `podman pull ghcr.io/eigenpost/webmail:0.5.1` needs no sign-in.
- `podman compose` runs an installed compose provider, `docker-compose` or `podman-compose`. The file
  uses `depends_on` conditions and `extra_hosts: host-gateway`; use a provider recent enough for both.
- Rootless Podman can't bind ports below 1024. The default `127.0.0.1:8090` is fine. The bundled Caddy
  on 80 and 443 needs rootful Podman, or `sysctl net.ipv4.ip_unprivileged_port_start=80`.
- `restart: unless-stopped` brings containers back only while Podman's restart service runs after a
  reboot: `systemctl --user enable podman-restart.service` for rootless, and `loginctl enable-linger`
  for the user.

## Next

- [Accounts](accounts.md): the access lists, password changes, "Forgot password?", invitations.
- [Backup](backup.md): set up the nightly dump before people rely on it.
