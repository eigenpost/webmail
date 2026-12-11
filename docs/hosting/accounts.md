# Accounts

## Who may sign in

`signin.allow` and `signin.block` in `config/eigenpost.yaml` decide it ([patterns](configuration.md#address-patterns)).
Edit the file and restart, or use the `config` tool, which edits the file and leaves the restart to you:

```sh
eigenpost run --rm config show                                  # the lists and server domains
eigenpost run --rm config domain-add example.com                # add a domain to signin.allow
eigenpost run --rm config domain-remove example.com
eigenpost run --rm config allow  signin '*.example.net'         # or addAccount
eigenpost run --rm config block  signin bob@example.com
eigenpost run --rm config unlist signin bob@example.com         # remove from allow and block
eigenpost restart backend
```

From a checkout, with Docker, `make domain-add DOMAIN=example.com PROD=1` and friends (`allow`, `block`, `unlist` with
`LIST=` and `ENTRY=`, `access`) do both steps. An invalid file stops the backend, and the log names
the line.

## Administrators

`EIGENPOST_BOOTSTRAP_ADMIN_EMAIL` makes one address an administrator at start, once it has signed in
([Install](install.md#6-first-sign-in)). Administrators sign in at every webmail address and send
invitations from Settings → Invitations.

## Changing passwords

Stalwart only, so far. Add the mail server to the domain's `servers` entry and restart:

```yaml
servers:
  - domains: ["example.com"]
    # imap, smtp ...
    manage:
      type: stalwart
      url: "https://mail.example.com/jmap/"
```

People then change their mailbox password in Settings. Eigenpost needs no key for it: it acts as the
person, with the password they just typed. The backend must reach that address from its container. Use
`https`, since passwords travel to it. Other mail apps need the new password, and Stalwart signs out the
account's OAuth apps.

Never give Eigenpost a key with Stalwart's `sysAccountUpdate` permission: any credential holding it can
take over the administrator account.

## Forgot password

Needs the above, plus a mailbox for Eigenpost's own mail (say `no-reply@example.com`, created on the mail
server like any other) and the address for the links in it:

```yaml
webmail: "https://webmail.example.com"
systemMail:
  from: "Mail <no-reply@example.com>"
  host: "mail.example.com"
  port: 465
  tls: "tls"
  username: "no-reply@example.com"
  auth: token
```

Give that mailbox an API key, put it in `.env.prod` as `EIGENPOST_SYSTEM_MAIL_SECRET` and restart. With
Stalwart, create the account first and add the key as a second step; it needs no password. For a mail
server without token sign-in, leave out `auth` and use its password or an app password.

The sign-in page then offers "Forgot password?", and Settings → Security asks for a recovery address
outside the mailbox. A reset reuses the password Eigenpost already holds, sealed, not an admin key, so it
works only for someone who has signed in here since their password last changed. Administrators, of
Eigenpost or of the mail server, can't be reset this way. Check the first reset mail lands in an outside
inbox and not in spam.

## Invitations

An invitation names a new mailbox and the person's current email, where it is sent. The mailbox is
created when they open the link and choose a password, and that email becomes its recovery address.
It needs "Forgot password?" above and, except on the bundled mail server, a key that can create mailboxes
and nothing else. The invitation comes from the domain's own `noreply@` when it has one
([System addresses](#system-addresses)), else from `systemMail.invitations` when it is set
([Configuration](configuration.md#systemmail)), else from the system mailbox.

### Preparing Stalwart

The repository's `scripts/setup-stalwart.sh` (download it from the release tag like the other files)
creates both accounts Eigenpost uses (the system mailbox and a limited account for
invitations) with an API key each, checks the invitation key is limited as it must be, and writes the
keys to `.env.prod`. The domain must exist on the server already. It needs `bash` and `curl`:

```sh
scripts/setup-stalwart.sh --domain example.com --url https://mail.example.com/jmap/ \
  --admin admin@example.com --env-file .env.prod --allow-ip 203.0.113.7
```

It asks for the administrator's password and doesn't keep it (`STALWART_ADMIN_PASSWORD` supplies it
for an unattended run). `--allow-ip` limits the invitation key to the address Stalwart sees Eigenpost
connect from. Safe to run again. It ends by printing the settings to add to `config/eigenpost.yaml`.

By hand instead:

1. In Stalwart, create an account for Eigenpost alone, say `mail-invites`, with the **User** role, no
   password, and these permissions added and no others: `sysAccountCreate`, `sysAccountQuery`,
   `sysDomainGet`, `sysDomainQuery`. Never `sysAccountUpdate`.
2. Give it an API key through Stalwart's API (`x:ApiKey/set` with its `accountId`): its account form
   refuses keys. Leave the key's permissions inherited, since narrowing them stops it creating, and
   limit it to the address Stalwart sees Eigenpost connect from.

Then, either way:

3. Put the key in `.env.prod` as `EIGENPOST_MAIL_ADMIN_KEY`, or in a file named by
   `EIGENPOST_MAIL_ADMIN_KEY_FILE`.
4. Add `invitations: true` to the domain's `manage` and restart.

Before each mailbox it creates, Eigenpost checks the key can't change other accounts, and refuses with a
log line if it can.

### Sending them

From the machine, for any domain you allow, which is how a new domain gets its first mailbox:

```sh
eigenpost run --rm invite invite info@example.org alice@example.net   # new mailbox, their current email
eigenpost run --rm invite invites                                     # list, with ids
eigenpost run --rm invite invite-resend <id>
eigenpost run --rm invite invite-cancel <id>
```

From a checkout, with Docker: `make invite ADDRESS=... EMAIL=... PROD=1`, `make invites PROD=1`,
`make invite-resend ID=... PROD=1`, `make invite-cancel ID=... PROD=1`.

Or as an administrator, in Settings → Invitations: pick the domain, type the user name. The inviting
administrator gets an email when it's accepted; the command's invitations send none.

## Set-password links

With the bundled mail server and `systemMail` set up, an administrator can give someone a mailbox's password
without ever knowing it: on the mailbox's page in the admin app, **Send set-password link** emails a link to an
address outside the mailbox. The person opens it and chooses the password. The link works for 72 hours and once;
sending another cancels the first. Anyone signed in to Eigenpost with that mailbox is signed out and signs in again
with the new password.

## Mailboxes used by systems

A mailbox that only sends, such as the one behind `systemMail`, shouldn't have a password anyone can sign in with.
On its page in the admin app, turn on **System mailbox**: it then refuses every sign-in, on every protocol and on
the web, and sends only with a **send key**. Create one under **Send keys**, give it a name (the program that uses
it), and copy it: it is shown once. A send key works only for sending (SMTP submission, PLAIN or LOGIN inside
TLS), only from that mailbox's own addresses, and can be removed on its own. Its last use is shown next to it, and
its name appears in the mailbox's sign-ins.

For `systemMail`, put the key in `.env.prod` as `EIGENPOST_SYSTEM_MAIL_SECRET`, with `auth` left at `password`,
and restart. Without the admin app, mox's own commands in its container do the same:
`mox config account system <account> on`, `mox config sendkey add <account> <name>`, `mox config sendkey list
<account>`, `mox config sendkey rm <account> <id>`. Turning **System mailbox** off makes the password work again; disabling the mailbox stops its
send keys too.

This needs the Eigenpost build of mox; another mail server shows the switch disabled.

## System addresses

On the bundled mail server every domain has three addresses of its own, on its **System addresses** page in the admin
app and not among its mailboxes:

| Address | What it is for |
|---|---|
| `postmaster@` | Other mail servers' administrators write here about mail problems. |
| `abuse@` | Reports of spam or misuse. |
| `noreply@` | Eigenpost's mail about the domain's mailboxes is sent from it: invitations, password links, codes and security notices. |

`postmaster@` and `abuse@` deliver to the mailboxes you choose with **Edit…**, at first the administrator who added
the domain. Deleting a mailbox they deliver to hands them to the administrator who deletes it. Mail from a domain's own
`noreply@` carries its name and passes its own SPF, DKIM and DMARC. Until the domain's SPF, DKIM and DMARC pass
its DNS check, and whenever it can't send, the System emails sender sends instead and the page says why.

New domains get all three. For the ones you already have, select **Set up on all domains** once; a mailbox that
already uses one of the addresses keeps it.

## Second factors and app passwords

The bundled mail server keeps its mailboxes' second factors, so they guard the webmail and mail apps alike. On a
domain's **Access** page, **Require a second factor…** makes every mailbox of the domain set one up at its next
sign-in, and mail apps then need an app password: those using the main password stop working at once. A domain added
now starts out requiring one.

People add both in Settings → Security ([the user's guide](../guide/accounts.md#second-factor)). On a mailbox's page
in the admin app you can remove an app password, which signs that device out, or use **Reset second factor…** for
someone locked out.

This needs the Eigenpost build of mox.

## A webmail address per domain

One Eigenpost can serve each client domain at its own address. Point that name's DNS at the machine, have
the proxy serve it and pass the original `Host` on (Caddy does by default), and name it on the domain's
`servers` entry:

```yaml
servers:
  - domains: ["example.org"]
    # imap, smtp, manage ...
    webmail: "https://webmail.example.org"
    brand:
      name: "Example Co"
      logo: "brands/example.svg"       # in config/brands/
      icon: "brands/example-app.png"
      accent: "#0a66c2"
      radius: "0.375rem"
      language: "de"
      surfaces:
        background: "#030303"
```

With `webmail`, the domain's people sign in only there; at other addresses they're told where to go,
before any password is checked. Eigenpost's administrators sign in at every address. Reset, confirmation
and invitation links for the domain use its address. Without `webmail`, the domain signs in anywhere and
its links use the top-level `webmail`. Adding further mailboxes once signed in isn't limited by it.

A brand shows on the sign-in page at its address, in the app for people on its domains, and as the
sender name on Eigenpost's mail about them. [Every brand key](configuration.md#serversbrand).

## Contacts on the mail server

A domain whose mail server keeps address books (CardDAV) can say so, and contacts then live there, so
phones see the same ones. Without it, Eigenpost keeps each person's contacts in its database:

```yaml
servers:
  - domains: ["example.org"]
    contacts: {type: carddav, url: "https://mail.example.org/dav/card/"}
```
