# Upgrading

Each release publishes `ghcr.io/imapio/webmail:<version>` and `ghcr.io/imapio/webmail-migrate:<version>`,
and moves `latest`. Pin the version in `IMAPIO_VERSION`, so the machine changes only when you say. Read
the release notes first.

## Upgrade

1. Dump the database ([Backup](backup.md#dump-the-database)) and keep it until the new version has run
   for a while. It is the only way back.
2. If the release notes say `compose.prod.yaml` or `.env.prod.example` changed, download the new
   `compose.prod.yaml` from the release tag, as in [Install](install.md#1-get-the-files), and compare
   the new `.env.prod.example` and `imapio.example.yaml` with your copies for new settings.
3. Set `IMAPIO_VERSION=0.5.0` in `.env.prod`.
4. Pull and start:

   ```sh
   imapio pull
   imapio up -d
   ```

`migrate` runs that version's migrations before the backend starts. If one fails, the backend doesn't
start, and `imapio logs migrate` says why. Sessions survive, so people stay signed in. A tab left open
across the upgrade keeps working, and asks for a reload when it needs a file the upgrade replaced.

## Going back

Migrations only move forward, and an older `migrate` image refuses a database a newer one has changed,
so the stack won't start on the old version alone. Go back with the dump from step 1:

1. Set `IMAPIO_VERSION` back to the release you came from in `.env.prod`, and put back that release's `compose.prod.yaml` if you
   replaced it.
2. [Restore](backup.md#restore) the dump. Restoring drops the database first, which also removes what
   the newer migrations added.
3. `imapio pull` and `imapio up -d`.

Mail is untouched. What changed in Imapio since the dump is lost, such as new settings, contacts or
sign-ins; people who signed in since may need to sign in again.

A migration that fails halfway leaves the database marked dirty, and `migrate` refuses to run again.
Go back the same way.
