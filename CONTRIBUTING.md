# Contributing to Imapio

## Branches

| Branch | Purpose | Merges from |
|---|---|---|
| `main` | Released code only. Every commit on `main` is a tagged release. | `development`, `hotfix/*` |
| `development` | Integration branch and default target for pull requests. Should always build and pass tests. | `feat/*`, `fix/*`, `docs/*`, `chore/*`, `refactor/*`, `test/*` |
| `feat/<short-name>` | New features. | branched from `development` |
| `fix/<short-name>` | Bug fixes for unreleased code. | branched from `development` |
| `hotfix/<short-name>` | Urgent fixes to a released version. | branched from `main`, merged into `main` **and** `development` |

Spec Kit feature work uses the spec's directory name, e.g. `feat/008-message-actions-frontend`.

### Day-to-day flow

```sh
git switch development && git pull
git switch -c feat/my-change
# ...commit...
git push -u origin feat/my-change
# open a pull request into development
```

Keep branches short-lived and focused on one change. Rebase on `development` rather
than merging it into your branch.

### Releases

1. Open a pull request from `development` into `main` titled `release: vX.Y.Z`.
2. Merge it with a merge commit (not squash), so `main` and `development` share history.
3. Tag the merge commit on `main`: `git tag -a vX.Y.Z -m "vX.Y.Z" && git push origin vX.Y.Z`.

Versions follow [Semantic Versioning](https://semver.org/). Until 1.0.0, minor
versions may contain breaking changes.

### Hotfixes

Branch `hotfix/<name>` from `main`, open a pull request into `main`, tag a patch
release, then merge `main` back into `development`.

## Commits

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<scope>): <summary>
```

Types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`, `perf`, `revert`.
Common scopes: `backend`, `frontend`, `api`, `imap`, `dev`, or a spec number such as `008`.

## Before opening a pull request

See [README.md](README.md) for setup. Make sure backend and frontend tests pass and
the frontend type-checks.

## Translations

Adding or correcting a language touches only that language's files. See
[docs/translating.md](docs/translating.md).
