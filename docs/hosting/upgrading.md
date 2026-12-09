# Upgrading

Each release publishes `ghcr.io/eigenpost/webmail:<version>` and moves `latest`. Pin the version in
`EIGENPOST_VERSION`, so the machine changes only when you say. Read the release notes first.

## Upgrade

1. Dump the database ([Backup](backup.md#dump-the-database)) and keep it until the new version has run
   for a while. It is the only way back.
2. If the release notes say `compose.prod.yaml` or `.env.prod.example` changed, download the new
   `compose.prod.yaml` from the release tag, as in [Install](install.md#1-get-the-files), and compare
   the new `.env.prod.example` and `eigenpost.example.yaml` with your copies for new settings.
3. Set `EIGENPOST_VERSION=0.5.1` in `.env.prod`.
4. Pull and start:

   ```sh
   eigenpost pull
   eigenpost up -d
   ```

`migrate` runs that version's migrations before the backend starts. If one fails, the backend doesn't
start, and `eigenpost logs migrate` says why. Sessions survive, so people stay signed in. A tab left open
across the upgrade keeps working, and asks for a reload when it needs a file the upgrade replaced.

## To 0.10 with the bundled mox

0.10 goes with the mox build that has system mailboxes and send keys. That build can't carry passwords
over from a server mox replaced: anyone still signing in that way needs a new password.

1. Before the upgrade, list the mailboxes with no mox password yet. In the admin app, each gets a
   set-password link (Access tab), or becomes a system mailbox with a send key when software sends from it.
2. Take `LegacyAuth` and `AuthPlainOnly` out of `mox.conf`: the new build doesn't start with them.
3. Upgrade mox and the webmail together, then send the links and put the send keys into the software.

CRAM-MD5 is gone. A mail app set to it signs in with the normal password, over TLS.

## From Imapio

The first release named Eigenpost reads only the new names, so an install from before the rename changes
three things in the same upgrade:

1. In `.env.prod`, rename every `IMAPIO_` variable to `EIGENPOST_`, keeping its value. Keep the database,
   its user and `POSTGRES_*` as they are; only the variable that points at them is renamed.
2. Rename `config/imapio.yaml` to `config/eigenpost.yaml`.
3. Take the release's `compose.prod.yaml`: it runs `ghcr.io/eigenpost/webmail` and mounts the new file.
   Its project name stays `imapio-prod`, so the certificate volumes carry over.

Cookies, assistant tokens and saved preferences keep their old names, so people stay signed in. Older images
moved to `ghcr.io/eigenpost/webmail` under their old tags, which is where going back finds them.

## Going back

Migrations only move forward, and an older version's `migrate` refuses a database a newer one has changed,
so the stack won't start on the old version alone. Go back with the dump from step 1:

1. Set `EIGENPOST_VERSION` back to the release you came from in `.env.prod`, and put back that release's `compose.prod.yaml` if you
   replaced it.
2. [Restore](backup.md#restore) the dump. Restoring drops the database first, which also removes what
   the newer migrations added.
3. `eigenpost pull` and `eigenpost up -d`.

Mail is untouched. What changed in Eigenpost since the dump is lost, such as new settings, contacts or
sign-ins; people who signed in since may need to sign in again.

A migration that fails halfway leaves the database marked dirty, and `migrate` refuses to run again.
Go back the same way.
