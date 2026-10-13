# Imapio

An IMAP webmail client: Go backend, React + shadcn/ui frontend.

## Layout

- `backend/` — Go module (`github.com/imapio/imapio/backend`). IMAP access via
  `go-imap`; exposes a typed REST API to the frontend.
- `frontend/` — React + TypeScript, built with Vite, styled with Tailwind CSS and
  shadcn/ui.
- `.specify/` — Spec Kit workflow config and templates.
- `specs/` — feature specs.

See [.specify/memory/constitution.md](.specify/memory/constitution.md) for the project's
architectural principles.

## Development

Prereqs: Go 1.25+, Node 22+, [pnpm](https://pnpm.io/).

```sh
# install frontend deps (run once, or after pulling dependency changes)
pnpm install

# run backend and frontend dev servers (separate terminals)
make dev-backend    # http://localhost:8080
make dev-frontend   # http://localhost:5173
```

Other common tasks:

```sh
make build   # build both backend binary and frontend bundle
make test              # backend (with -race) and frontend tests
make test-integration  # integration tests against disposable Greenmail, Mailpit, Postgres
make lint    # vet backend, lint frontend
```

### Docker (full stack, no local Go/Node/Postgres needed)

```sh
make dev-docker       # builds and starts everything in the background
make dev-docker-logs  # follow the stack's logs (Ctrl+C stops following, not the stack)
make dev-docker-down  # stop and remove the containers (data persists in named volumes)
```

Starts Postgres, a disposable Greenmail IMAP server (pre-seeded with the default
folder set and sample messages), and the backend + frontend themselves — backend and
frontend both hot-reload on source changes, same as `make dev-backend`/`dev-frontend`.
Frontend at http://localhost:5173, backend at http://localhost:8080, IMAP at
`localhost:3143` (`test`/`testpass`). See
[docker-compose.dev.yml](docker-compose.dev.yml) for details; it's dev-only — not used
by tests or CI.

### Local IMAP test server

The dev stack's `greenmail` service is a disposable IMAP server for local dev
(`docker compose -f docker-compose.dev.yml up -d greenmail`; plaintext IMAP on
`localhost:3143`, account `test`/`testpass`). The test stack in
`backend/docker-compose.test.yml` publishes no ports; `make test-integration` runs the
tests inside its network. It only provisions
`INBOX` for that account — real accounts show whatever folders their actual mail
server has. Imapio creates only `Drafts` when saving a draft needs one, so a fresh
Greenmail login has just `INBOX`. Run `make seed` once after starting it to create the usual
`Sent`/`Drafts`/`Trash`/`Junk`/`Archive` set and populate a handful of sample
messages (idempotent — safe to re-run; `FORCE=1 make seed` reseeds messages into
folders that already have some).

## Running behind a proxy

- **Live updates** use a long-lived `text/event-stream` response
  (`GET /api/v1/accounts/{id}/events`). The backend sends
  `X-Accel-Buffering: no`, flushes every event and writes a heartbeat every 25 s,
  but a proxy in front of it must not buffer responses or close idle ones sooner
  than about a minute. For nginx: `proxy_buffering off;` and
  `proxy_read_timeout 120s;` on that path.
- **One instance.** Kept-open IMAP connections and live-update watches live in
  the backend process's memory. Running several backend instances works, but each
  keeps its own connections (more per mail account) and a browser's live stream
  must stay on one instance; there is no coordination between them.
- Settings: see `backend/server.env.example` (`IMAPIO_IMAP_POOL=off` turns both
  features off).

## License

Imapio is licensed under the [GNU Affero General Public License v3.0](LICENSE).
If you run a modified version as a network service, you must make your modified source
available to its users.
