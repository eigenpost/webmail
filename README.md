# Imapio

An IMAP webmail client: Go backend, React + shadcn/ui frontend.

## Layout

- `backend/` — Go module (`github.com/jimmy-yazji/imapio/backend`). IMAP access via
  `go-imap`; exposes a structured RPC/REST API to the frontend.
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
make test    # run backend tests
make lint    # vet backend, lint frontend
```
