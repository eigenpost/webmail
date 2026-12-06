# Backup and restore

Mail lives on the mail server and is backed up there. Eigenpost's part is small, but its pieces only work
together:

| What | Where | Why |
|---|---|---|
| The database | the `pgdata` volume | Users, sessions, settings, contacts, scheduled mail, sealed passwords. |
| The keyset | `keys/keyset.json` | Opens the sealed passwords. A dump without it is no use for them. |
| `.env.prod` | next to the compose file | `EIGENPOST_MASTER_KEY` and the other secrets. |
| `config/` | next to the compose file | The operator file and brand images. |

Keep them together, off the machine, and as private as the passwords they protect.

## Dump the database

```sh
eigenpost exec -T postgres pg_dump -U eigenpost -d eigenpost --format=custom > eigenpost-$(date +%F).dump
```

Copy the keyset, `.env.prod` and `config/` alongside it:

```sh
sudo tar -czf eigenpost-files-$(date +%F).tar.gz keys .env.prod config
```

Run both on a schedule and copy the files off the machine. For example, nightly at 03:00 in root's
crontab, from the install folder (`%` must be escaped in a crontab; `-f` and `--env-file` spelled out,
since cron has no alias):

```sh
0 3 * * * cd /opt/eigenpost && docker compose -f compose.prod.yaml --env-file .env.prod exec -T postgres pg_dump -U eigenpost -d eigenpost --format=custom > backups/eigenpost-$(date +\%F).dump && tar -czf backups/eigenpost-files-$(date +\%F).tar.gz keys .env.prod config
```

## Restore

Restore with `EIGENPOST_VERSION` set to the release you dumped from ([Upgrading](upgrading.md) takes it
forward from there).

1. Put back `keys/`, `.env.prod` and `config/` from the same backup as the dump.
2. Stop the backend and start only Postgres: `eigenpost stop backend`, then `eigenpost up -d postgres`.
3. Replace the database with the dump. Dropping it first also removes tables a newer release added:

   ```sh
   eigenpost exec -T postgres dropdb -U eigenpost --force eigenpost
   eigenpost exec -T postgres createdb -U eigenpost eigenpost
   eigenpost exec -T postgres pg_restore -U eigenpost -d eigenpost --no-owner < eigenpost-2026-01-01.dump
   ```

4. `eigenpost up -d`. People stay signed in, with the sessions the dump holds.

## Test a backup

A backup you never restored is a guess. This loads one into a throwaway Postgres, away from the running
stack, and checks the keyset in it opens the stored passwords:

```sh
mkdir restore-test && tar -xzf eigenpost-files-2026-01-01.tar.gz -C restore-test

docker run -d --name eigenpost-restore-test -e POSTGRES_PASSWORD=test postgres:16-alpine
until docker exec eigenpost-restore-test pg_isready -U postgres; do sleep 1; done
docker exec eigenpost-restore-test createdb -U postgres eigenpost
docker exec -i eigenpost-restore-test pg_restore -U postgres -d eigenpost --no-owner < eigenpost-2026-01-01.dump
docker exec eigenpost-restore-test psql -U postgres -d eigenpost -c 'SELECT count(*) FROM users'

docker run --rm --network container:eigenpost-restore-test --user 0 \
  -v "$PWD/restore-test/keys:/k:ro" -e EIGENPOST_KEYSET_FILE=/k/keyset.json \
  -e EIGENPOST_DATABASE_URL='postgres://postgres:test@localhost:5432/eigenpost?sslmode=disable' \
  ghcr.io/eigenpost/webmail:0.5.1 keys rotate

docker rm -f eigenpost-restore-test && sudo rm -rf restore-test
```

With Podman, write `podman` for `docker`. The user count should match production. `keys rotate` lists
each stored column; any `unreadable by any key` means that keyset doesn't belong to that dump. It writes
only to the throwaway copy.
