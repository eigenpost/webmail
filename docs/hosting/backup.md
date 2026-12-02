# Backup and restore

Mail lives on the mail server and is backed up there. Imapio's part is small, but its pieces only work
together:

| What | Where | Why |
|---|---|---|
| The database | the `pgdata` volume | Users, sessions, settings, contacts, scheduled mail, sealed passwords. |
| The keyset | `keys/keyset.json` | Opens the sealed passwords. A dump without it is no use for them. |
| `.env.prod` | next to the compose file | `IMAPIO_MASTER_KEY` and the other secrets. |
| `config/` | next to the compose file | The operator file and brand images. |

Keep them together, off the machine, and as private as the passwords they protect.

## Dump the database

```sh
imapio exec -T postgres pg_dump -U imapio -d imapio --format=custom > imapio-$(date +%F).dump
```

Copy the keyset, `.env.prod` and `config/` alongside it:

```sh
sudo tar -czf imapio-files-$(date +%F).tar.gz keys .env.prod config
```

Run both on a schedule and copy the files off the machine. For example, nightly at 03:00 in root's
crontab, from the install folder (`%` must be escaped in a crontab; `-f` and `--env-file` spelled out,
since cron has no alias):

```sh
0 3 * * * cd /opt/imapio && docker compose -f compose.prod.yaml --env-file .env.prod exec -T postgres pg_dump -U imapio -d imapio --format=custom > backups/imapio-$(date +\%F).dump && tar -czf backups/imapio-files-$(date +\%F).tar.gz keys .env.prod config
```

## Restore

Restore with `IMAPIO_VERSION` set to the release you dumped from ([Upgrading](upgrading.md) takes it
forward from there).

1. Put back `keys/`, `.env.prod` and `config/` from the same backup as the dump.
2. Stop the backend and start only Postgres: `imapio stop backend`, then `imapio up -d postgres`.
3. Replace the database with the dump. Dropping it first also removes tables a newer release added:

   ```sh
   imapio exec -T postgres dropdb -U imapio --force imapio
   imapio exec -T postgres createdb -U imapio imapio
   imapio exec -T postgres pg_restore -U imapio -d imapio --no-owner < imapio-2026-01-01.dump
   ```

4. `imapio up -d`. People stay signed in, with the sessions the dump holds.

## Test a backup

A backup you never restored is a guess. This loads one into a throwaway Postgres, away from the running
stack, and checks the keyset in it opens the stored passwords:

```sh
mkdir restore-test && tar -xzf imapio-files-2026-01-01.tar.gz -C restore-test

docker run -d --name imapio-restore-test -e POSTGRES_PASSWORD=test postgres:16-alpine
until docker exec imapio-restore-test pg_isready -U postgres; do sleep 1; done
docker exec imapio-restore-test createdb -U postgres imapio
docker exec -i imapio-restore-test pg_restore -U postgres -d imapio --no-owner < imapio-2026-01-01.dump
docker exec imapio-restore-test psql -U postgres -d imapio -c 'SELECT count(*) FROM users'

docker run --rm --network container:imapio-restore-test --user 0 \
  -v "$PWD/restore-test/keys:/k:ro" -e IMAPIO_KEYSET_FILE=/k/keyset.json \
  -e IMAPIO_DATABASE_URL='postgres://postgres:test@localhost:5432/imapio?sslmode=disable' \
  ghcr.io/imapio/webmail:0.5.1 keys rotate

docker rm -f imapio-restore-test && sudo rm -rf restore-test
```

With Podman, write `podman` for `docker`. The user count should match production. `keys rotate` lists
each stored column; any `unreadable by any key` means that keyset doesn't belong to that dump. It writes
only to the throwaway copy.
