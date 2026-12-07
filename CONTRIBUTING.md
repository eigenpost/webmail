# Contributing to Eigenpost webmail

Thanks for wanting to help. This page covers how a change gets in: proposing it, the checks it has to pass,
how commits are written, and the conventions the code keeps.

## Proposing a change

- **Small fixes** (a typo, a clear bug with an obvious fix): open a pull request straight away.
- **Anything larger** (a feature, a change in behaviour, a new API field, a refactor across files): open an
  issue first and describe what you want to change and why. Agreeing on the shape before the code saves
  rewriting it.
- **Security problems** never go in a public issue. See [SECURITY.md](SECURITY.md).

Pull requests go into `development`. `main` takes releases only.

```sh
git switch development && git pull
git switch -c feat/my-change
# ...commit...
git push -u origin feat/my-change
# open a pull request into development
```

Keep a branch to one change and short-lived. Rebase it on `development` rather than merging `development`
into it.

### Branches

| Branch | Purpose | Merges from |
|---|---|---|
| `main` | Released code only. Every commit on `main` is a tagged release. | `development`, `hotfix/*` |
| `development` | Integration branch and the target for pull requests. Always builds and passes the checks. | `feat/*`, `fix/*`, `docs/*`, `chore/*`, `refactor/*`, `test/*` |
| `feat/<short-name>` | New features. | branched from `development` |
| `fix/<short-name>` | Bug fixes for unreleased code. | branched from `development` |
| `hotfix/<short-name>` | Urgent fixes to a released version. | branched from `main`, merged into `main` **and** `development` |

## Running it

See [README.md](README.md) for setup. In short, `make up` starts the database, a test mail server, the
backend and the frontend with hot reload; open `http://localhost:8080` and sign in as `test@localhost` /
`testpass`. `make seed` fills the test mailbox with folders and sample mail.

The dev mox runs in its local mode, without DNS or certificates, so the admin app's domain checks fail on
it. `make local-up`, after `make up`, adds a pretend internet beside the stack (`local/compose.yaml`): mox
in real mode at `mail.example.test`, a DNS server holding the records mox asks for, and a test certificate
authority. The dev backend uses that mox until `make local-down` or the next `make up`. `make local-dns`
writes the records again after a domain is added or a key rotated. Every check passes except DNSSEC,
because the zones aren't signed. Mail to real outside domains doesn't leave the machine.

To open it in a browser, point `mail.example.test` and `admin.example.test` at this machine (the hosts
file) and have a local web server forward them to `localhost:8080` with a certificate the browser trusts
(Caddy with an mkcert certificate, say). `admin.localhost:8080` keeps hot reload; over HTTPS the page
loads the current code on each reload.

## Checks

A pull request has to pass the same checks GitHub runs on it:

```sh
make test              # backend tests with the race detector, the frontend tests, translation checks
make test-integration  # backend against real mail and database servers, in containers
make test-image        # the production image builds and starts: migrate, keys, the server
make lint              # go vet and the frontend linter
```

The frontend also has to typecheck: `pnpm --filter frontend exec tsc -b`. Go code is formatted with `gofmt`.

`make hooks` installs a pre-push hook that runs the test suites before every push, so a failure shows up on
your machine first. The suites are slow; while working, run only the tests you touch
(`go test ./internal/x -run Name`, `pnpm exec vitest run <file>`) and the full set once before pushing.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/), with a scope:

```
<type>(<scope>): <summary>
```

Types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`, `perf`, `revert`. Scopes name the area:
`backend`, `frontend`, `api`, `imap`, `smtp`, `sieve`, `auth`, `i18n`, `dev`, and so on.

The summary says what changes; the body, when there is one, says why. Stage only the files that belong to the
change.

## Conventions

- **The API is the contract.** The backend and frontend share no source files. A new endpoint or field is
  described in [docs/api/](docs/api/README.md) first, and a rule both sides need is implemented on each side
  and held to the test vectors written there.
- **Never silence a check.** No `eslint-disable`/`oxlint-disable`, `@ts-ignore`, `@ts-expect-error`,
  `//nolint` or `as any` to get past lint or types. Fix the code, or change the rule once in its config with a
  reason.
- **Errors are handled**: shown, logged or returned, never swallowed by an empty `catch`.
- **Comments explain why**, in plain words. What the code does should be readable from the code.
- **UI copy is minimal**: labels and the errors that matter. No explanatory or reassuring prose.
- **Privacy.** No real addresses, hostnames, mail content or personal names anywhere in the repository: code,
  tests, fixtures or docs. Use `example.com`, `example.org` and `example.net`, the names `alice` and `bob`, and
  the test server's `test@localhost`. Secrets live only in gitignored files (`backend/.env` and the like); only
  the `*.example` files are committed.

[docs/architecture.md](docs/architecture.md) explains how each area works and the traps in it. Read the
section for the area you're changing before you change it.

## Translations

Adding or correcting a language touches only that language's files. See
[docs/translating.md](docs/translating.md).

## Releases

For maintainers.

1. Open a pull request from `development` into `main` titled `release: vX.Y.Z`.
2. Merge it with a merge commit (not squash), so `main` and `development` share history.
3. Tag the merge commit on `main`: `git tag -a vX.Y.Z -m "vX.Y.Z" && git push origin vX.Y.Z`.
4. Once the release workflow has published the image, rebuild the site so its docs follow:
   `gh workflow run pages --repo eigenpost/eigenpost.github.io`.

Versions follow [Semantic Versioning](https://semver.org/). Until 1.0.0, a minor version may contain breaking
changes.

Hotfixes branch from `main` as `hotfix/<name>`, go into `main` by pull request as a patch release, and `main`
is then merged back into `development`.
