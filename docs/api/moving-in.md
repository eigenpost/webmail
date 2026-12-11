# Moving mailboxes in

Copies every mailbox of one domain from another IMAP server into the bundled mail server, for a move done in
a maintenance window. JSON; errors as in [errors.md](errors.md); times RFC 3339 UTC. Routes are under
`/api/v1/admin/`, for administrators, as in [administration.md](administration.md); without a bundled server
they answer `404 not_found`.

## Routes

| Method and path | Body / answer |
|---|---|
| `POST import` | the request below → `202` with the job; `409 import_running` while another job runs |
| `GET import` | `[job]`, every job since the server started, newest first |
| `GET import/{id}` | the job; `404 not_found` for an unknown id |
| `DELETE import/{id}` | stops the job → `204` once it has stopped; `204` for a job already ended |

The request (up to 1 MiB):

```json
{
  "source": {"host": "mail.example.org", "port": 993, "tls": "tls",
             "sieve": {"host": "mail.example.org", "port": 4190, "tls": "starttls"}},
  "login": {"kind": "master", "user": "admin@example.org", "password": "…", "form": "target%master",
            "mailboxes": ["alice@example.com", "bob@example.com"]},
  "domain": "example.com",
  "contacts": "https://mail.example.org/dav/card"
}
```

- `tls` is `tls`, `starttls` or `none`. The source's certificate is checked for `host`.
- `sieve` (optional) is the source's ManageSieve server, all three keys required when given. Without it, the
  import looks on `host` port 4190, with `starttls`, or `none` when the source's `tls` is `none`, except where
  that is this machine: it doesn't look when `host` is loopback (`localhost`, `127.0.0.1`, `::1`; a server
  moved onto this one), nor when `host` port 4190 is the bundled server's own ManageSieve (`bundled.sieve`'s
  port, with `host` loopback or the host of `bundled.sieve` or `bundled.imap`). There the source's login
  would be tried at the bundled server, so the operator gives `sieve`; without it, no filters are copied and
  `filters` stays `null` with no error.
- `login` is one of:
  - `{kind: "master", user, password, form, mailboxes}`: the source's administrator signs in as each mailbox.
    `form` is how ([below](#signing-in-as-each-mailbox)).
  - `{kind: "per_mailbox", passwords: {address: password}}`: each mailbox with its own password.
- Every address (`mailboxes`, the keys of `passwords`; 1–1000, no repeats) is at `domain`, which the bundled
  server must serve. The address is the login name at the source and the mailbox on the bundled server.
- `contacts` (optional) is the source's CardDAV address (`https`, or `http`); without it no contacts are copied.
- Validation fails with `400 invalid_request` and `field` (`source.host`, `source.port`, `source.tls`,
  `source.sieve.host`, `source.sieve.port`, `source.sieve.tls`, `login.kind`, `login.user`, `login.password`, `login.form`, `login.mailboxes`, `login.passwords`, `domain`,
  `contacts`).

The job:

```json
{
  "id": "4f1c…", "domain": "example.com", "state": "running",
  "startedAt": "2026-12-01T20:00:00Z", "finishedAt": null,
  "mailboxes": [
    {"address": "alice@example.com", "state": "copying", "folders": 6, "foldersDone": 2,
     "messages": 1200, "copied": 300, "skipped": 0, "contacts": null, "filters": null, "filtersRefused": [],
     "password": "kept", "error": null}
  ],
  "resetPasswords": []
}
```

- Job `state`: `running`, `stopped` (by `DELETE`) or `finished` (every mailbox ended, failed ones included).
- Mailbox `state`: `waiting`, `copying`, `done`, `failed` or `stopped`. Mailboxes are copied one at a time, in
  the request's order (`passwords` by address).
- `messages` counts the messages at the source; `copied` those copied by this job; `skipped` those already
  there. A mailbox done has `copied + skipped == messages`, less any removed at the source meanwhile.
- `contacts` is the number of cards copied, `null` when none were read.
- `filters` is the number of the source's Sieve scripts now on the bundled server, copied or already there;
  `null` when none were read. `filtersRefused` names the scripts the bundled server refused, `[]` for none.
- `password` is `kept`, `reset` or `null` before the mailbox is reached ([passwords](#passwords)).
  `resetPasswords` lists every `reset` address: the administrator sets those passwords or sends invitations
  in the admin app once the copy is over.
- `error` is `null` or one of: `source_sign_in_failed`, `source_unavailable`, `bundled_unavailable`,
  `password_changed`, `no_password`, `rejected` (the bundled server refused a message or folder, for
  example over its size limit), `internal_error`, `filters_failed`. A failed mailbox doesn't stop the others.
- `filters_failed` comes with `state: done`: the mail and contacts are in, the Sieve scripts aren't (the
  source's ManageSieve refused the sign-in or broke off, or the bundled server's didn't answer). The next run
  tries again.

A job lives in the server's memory; after a restart, start the import again and it carries on.

## What is copied

- Every folder that can be opened, with every message, its flags and keywords (but `\Recent`) and its
  internal date. Virtual folders (`\All`, `\Flagged`) are skipped: their messages are in other folders.
- A folder with a special use (`\Sent`, `\Drafts`, `\Trash`, `\Junk`, `\Archive`) goes into the bundled
  server's folder of that use, whatever either is called; others keep their name and hierarchy, created when
  missing (with the use, when the server takes one). `INBOX` goes to `INBOX`.
- Within a folder, messages are appended oldest first, so the new UIDs follow date order.
- **Resumable**: each finished folder is recorded per mailbox with its UIDVALIDITY and the last UID copied;
  the next run copies only later UIDs. A folder stopped part way, or whose UIDVALIDITY changed, is read again
  from the start.
- **Idempotent**: a message whose Message-ID, internal date and size match one already in the target folder
  is skipped, so a re-run copies nothing twice.
- Contacts: every address book of the mailbox at `contacts`, signed in as for IMAP (not possible with
  `form: "authzid"`, whose mailboxes copy no contacts). The cards join the address book Eigenpost keeps for that
  address the next time its owner opens it; a card whose UID is already there is left alone. A mailbox's
  contacts are copied once; later runs skip them. At most 10,000 cards a mailbox.
- Filters and auto-reply: every Sieve script of the mailbox at the source's ManageSieve, signed in as for
  IMAP (any `form`), goes into the bundled server's ManageSieve under its name, after the mail; the script
  active at the source is made active there. A source with no ManageSieve where it is looked for (nothing
  answers on 4190), or where it isn't looked for (this machine, above), copies none and is no error. A
  script the bundled server refuses (an extension it lacks) is named in `filtersRefused` and the others
  still go; when that is the active one, the active script there is left as it was. A script already there
  with the same name and content is left alone; one whose content differs is replaced. Without
  `bundled.sieve` ([server-config.md](server-config.md#the-bundled-mail-server)) no filters are read.

## Signing in as each mailbox

| `form` | Sent to the source | Servers |
|---|---|---|
| `target%master` | login name `<address>%<user>`, the master's password | Stalwart (an account holding `impersonate`; the System Administrator role has it) |
| `target*master` | login name `<address>*<user>`, the master's password | Dovecot with `auth_master_user_separator = *` |
| `authzid` | SASL PLAIN: authorization identity `<address>`, authentication identity `<user>` | Dovecot master users |

`form` may be left out, or be `"auto"`: the import then reads which server the source is (its IMAP `ID`
answer, else its greeting) and uses `target%master` for Stalwart, and for Dovecot `authzid`, then
`target*master` if that is refused. A source it can't name fails the job with error `form_unknown`; the
admin app then asks for the form. Each mailbox in the job reports the form it used as `form`.

`POST import/probe` with `{"source": {host, port, tls}}` (as in the request) answers
`{"server": "stalwart" | "dovecot" | "unknown", "sieve": bool, "contacts": string | null}` within 10 s: the
server kind as above, whether ManageSieve answers where the import would look, and the source's CardDAV address
when it publishes one (`/.well-known/carddav`). It signs in to nothing. A source that can't be reached answers
`422 source_unreachable`. The admin app uses it to fill the form and asks for `form` only on `unknown`.

ManageSieve gets the same login, always as SASL PLAIN; Stalwart 0.16 (`target%master`) and Dovecot
(`target*master`, `authzid`) take it there as for IMAP.

With a separator form, and with each mailbox's own password, the login goes as `LOGIN`, or as SASL PLAIN
when the source refuses `LOGIN` (`LOGINDISABLED`). Stalwart 0.16 takes an authorization identity but ignores
it, signing the master in to its own mailbox: use `target%master` there.

## Passwords

For each address, at the start of its copy:

| Eigenpost holds the mailbox's password (from someone signing in to the webmail with it) | Mailbox on the bundled server | Done | `password` |
|---|---|---|---|
| yes | missing | created with that password | `kept` |
| yes | present | that password is set | `kept` |
| no | missing | created with a new random password, kept sealed for later runs and never shown | `reset` |
| no | made by an earlier import | signs in with the password that import set; refused: `error: password_changed`, nothing changed | `reset` |
| no | present, not made by an import | nothing changed: `error: no_password` | `null` |

A held password is one of a mail account in Eigenpost whose login is the address, while Eigenpost last found it
working; it goes only to that mailbox. Every new password is random and given to one mailbox. Passwords never
appear in an answer, a log or the activity log.

On a bundled server with app passwords, the copy then signs in to the mailbox with an app password named
"Eigenpost import" (mail only), made for the run through the admin API and removed when it ends, however it ends;
one left by a run that stopped is removed first. The mailbox's password still follows the table, but
`password_changed` comes only from a server without app passwords. The mailbox gets the server's usual alert.

## Activity

`import.start` and `import.stop` join the activity log's actions: one entry per mailbox, its address the
`target`, when a job starts and for each mailbox not yet ended when it is stopped.

## The server command

For the maintenance window, the same copy runs on the server and prints its progress:

```
eigenpost import --domain example.com --host mail.example.org --port 993 --tls tls \
  --master-user admin@example.org --form 'target%master' --mailboxes alice@example.com,bob@example.com \
  [--contacts https://mail.example.org/dav/card] [--sieve-host mail.example.org --sieve-port 4190 --sieve-tls starttls]
eigenpost import --domain example.com --host mail.example.org --port 993 --tls tls --passwords <file>
```

`--sieve-host` is the request's `source.sieve` (`--sieve-port` 4190 and `--sieve-tls` `starttls` when left
out); without it, filters are looked for as above.

The master's password is read from the file named by `--password-file`, or from standard input; a
`--passwords` file holds one `address password` per line. Nothing secret goes on the command line. One line
per folder and per mailbox goes to standard output, the mailbox's line saying `N filters`, `no filters` or
`filters failed`, followed by `(refused: name, …)` when the bundled server refused any; the addresses to
reset are listed last. `filters_failed` alone doesn't make the exit status 1. Interrupting it
stops the copy where it is; running it again carries on. It exits 1 when a mailbox failed, 2 on bad
arguments. It writes no activity log entries.
