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

## To 0.12: signing in with tokens

0.12 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15-eigenpost.3` or later, which has the
identity service. With it, Eigenpost keeps no password for mailboxes on the bundled server.

If the [install script](server.md) set your server up, run it again instead of the steps below.

**Check the connection first.** mox takes tokens over TLS, or without TLS from the same machine on a listener with
`NoRequireSTARTTLS`. If the webmail's `bundled` entries say `tls: none` and mox runs anywhere else, or is older than
`v0.0.15-eigenpost.3`, set up TLS before step 3: mox would refuse the tokens after the stored passwords are gone, and
nobody could sign in. Importing a mailbox needs the same.

1. Back up mox (`mox backup` to a folder outside its data) and the webmail's database.
2. Make the webmail a client at mox: `mox config identity client add eigenpost-webmail "Eigenpost webmail"`. It
   prints the secret once; put it in `.env.prod` as `EIGENPOST_IDENTITY_CLIENT_SECRET`.
3. Add `identity` to the `bundled` block of the operator file, with the URL of the listener that serves mox's admin
   pages, `/identity/` instead of `/admin/`, and `clientId: eigenpost-webmail`.
4. Upgrade mox and the webmail together. Each account moves at its next use: its stored password is traded for
   tokens once and deleted. Nobody signs in again; an account whose stored password the server already refuses
   asks for the password, as before.

Passwords keep working for mail apps. To go back, restore the previous images and files; moved accounts then ask
for their password once.

Once upgraded, open a domain in the admin app, then System addresses, and choose **Set up on all domains**. It gives
every domain its `postmaster@`, `abuse@` and `noreply@`; nothing already there changes. New domains get them by
themselves.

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
