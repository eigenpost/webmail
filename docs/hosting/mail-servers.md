# Mail servers

Eigenpost webmail works with any mail server that speaks IMAP and SMTP. Some features need more from the
server: filters and auto-reply need ManageSieve; password changes, "Forgot password?" and invitations
need a server Eigenpost can manage accounts on; contacts live on the server where it offers CardDAV, and in
Eigenpost otherwise.

These are the servers it has been run against, and how.

| Server | How it is tested | Works | Not confirmed yet |
|---|---|---|---|
| **Stalwart 0.16** | Used every day in production; the real-server test suite; integration tests | Mail, live updates, password change and "Forgot password?", invitations, contacts on the server | Filters and auto-reply firing on delivery |
| **Gmail** (Google sign-in) | Unit tests against a stand-in provider | Sign-in through Google is built ([setup](providers.md)) | Everything on a real mailbox |
| **Gmail** (app password) | The real-server test suite | Mail, drafts, live updates | Gmail offers no ManageSieve (no filters or auto-reply) and no password change; contacts are kept by Eigenpost |
| **Dovecot 2.3** | Integration tests | Filters and auto-reply over ManageSieve | Day-to-day use as a full mailbox |
| **Greenmail 2.1** | Integration tests | Mail | A test server, not for real mail |
| **Outlook, Microsoft 365** (Microsoft sign-in) | Unit tests against a stand-in provider | Sign-in through Microsoft is built ([setup](providers.md)); no ManageSieve (no filters or auto-reply) | Everything on a real mailbox; personal Outlook.com accounts in particular |
| **Fastmail, iCloud, Yahoo, mox and others** | — | Expected to work over IMAP and SMTP with an app password | Everything |

"The real-server test suite" sends, reads and deletes real mail on a real mailbox: folders, paging, sent
mail, drafts and autosave, connection limits, live updates and recovery. The integration tests run on
every change against servers started for the run.

## Another server

Run it with yours? Tell us how it went in an [issue](https://github.com/eigenpost/webmail/issues): the
server and its version, what worked, and what didn't. It joins this table.
