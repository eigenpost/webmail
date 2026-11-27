# Imapio Webmail

The webmail of Imapio, a self-hosted mail solution: a browser inbox for the mail accounts people
already have, on any IMAP server. Go backend, React + shadcn/ui frontend.

## Layout

- `backend/` — Go module (`github.com/imapio/webmail/backend`). IMAP access via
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
make dev-backend    # open http://localhost:8080
make dev-frontend   # Vite, behind the backend
```

Other common tasks:

```sh
make build   # build both backend binary and frontend bundle
make test              # backend (with -race) and frontend tests
make test-integration  # integration tests against disposable Greenmail, Mailpit, Postgres
make lint    # vet backend, lint frontend
```

### Docker (no local Go, Node or Postgres needed)

```sh
make up      # start the stacks: database, mail, backend, frontend
make logs    # follow the backend's logs (STACK=frontend|mail|database for others)
make seed    # sample folders and mail (FORCE=1 adds more)
make down    # stop everything except the database (make db-down stops it)
```

Each stack is its own compose project (`database/`, `mail/`, `backend/`, `frontend/`),
joined on the `imapio` network. Open http://localhost:8080: the backend answers the API
and proxies the page to Vite, which keeps `:5173` only for its hot reload socket. Both
hot-reload. Greenmail, a disposable IMAP server, is on
`localhost:3143` (`test` / `testpass`); in the app, sign in with host `greenmail`,
port 3143, no TLS. `make test-integration` runs the integration tests in their own
stack (`backend/compose.test.yaml`), which publishes no ports.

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
