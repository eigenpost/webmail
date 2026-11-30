# Administration

The dashboard of an Imapio install that runs its own mail server (the `bundled` block in
[server-config.md](server-config.md)). Domains, mailboxes, addresses and aliases live in that mail server and
are read and changed through it; Imapio stores only brands and sign-in provider settings.

Every route is under `/api/v1/admin/`, JSON, for administrators whose session finished two-factor (`403
administrator_required` otherwise). Without a `bundled` block, the mail routes answer `404 not_found`. Errors as in [errors.md](errors.md).

| Method and path | Body / answer |
|---|---|
| `GET domains` | `[{domain, ready, mailboxes}]` |
| `POST domains` | `{domain}` → 201; creates `postmaster@` |
| `DELETE domains/{domain}` | 409 `domain_not_empty` while it has mailboxes |
| `GET domains/{domain}/records` | `{records: [string], checks: [{area, ok, errors[], warnings[], instructions[]}]}` |
| `GET mailboxes?domain=` | `[{address, addresses[], disabled}]` |
| `POST mailboxes` | `{address, password}` → 201, or `{address, invite: email}` → 201 with the invitation |
| `POST mailboxes/{address}/password` | `{password}` → 204 |
| `POST mailboxes/{address}/disabled` | `{disabled: bool}` → 204 |
| `DELETE mailboxes/{address}` | `{confirm: address}` must equal the address (`400 confirm_mismatch`); `409 last_administrator` for one's own last admin mailbox |
| `POST mailboxes/{address}/addresses` | `{address}` → 201; `DELETE mailboxes/{address}/addresses/{extra}` → 204 |
| `GET aliases?domain=` | `[{address, members[], public}]` |
| `POST aliases` | `{address, members[], public}` → 201; `PUT aliases/{address}` same body; `DELETE aliases/{address}` |
| `GET brands/{domain}` | `{name, accent, radius, logoUrl, source: "dashboard"\|"file"\|"none"}` |
| `PUT brands/{domain}` | multipart: fields + optional `logo` → 200; `DELETE brands/{domain}` back to the file's |

| `GET providers` | `[{provider, configured, source: "dashboard"\|"file"\|"none", clientId, tenant, secretSetAt, redirectUris[], consoleUrl}]` |
| `POST providers/{provider}/test` | `{clientId, secret, tenant}` → `{ok, problem: "client_id"\|"secret"\|"unreachable"\|null}` |
| `PUT providers/{provider}` | `{clientId, secret?, tenant}` → 200; tests first, `422 provider_test_failed` with `problem` on failure; omitting `secret` keeps the stored one |
| `DELETE providers/{provider}` | back to the file's, or off |

`GET /api/v1/accounts` gains nothing; accounts on the bundled server report
`features: {"filters": false, "autoReply": false, "reason": "server"}`; `reason` is left out when
nothing is off for a server reason.

Answers in detail:

- `POST domains` → `201` with the domain object; `POST mailboxes` with a password → `201` with the mailbox
  object, with `invite` → `201` with the invitation (as `POST /api/v1/admin/invitations` answers);
  `POST mailboxes/{address}/addresses` → `201` with the mailbox; `POST aliases` and `PUT aliases/{address}` →
  `200`/`201` with the alias. Every `DELETE` → `204`.
- `GET mailboxes?domain=` lists mailboxes whose own address is in that domain; `addresses` are only the extra
  ones.
- `PUT brands/{domain}` takes multipart fields `name`, `accent`, `radius` (optional) and file `logo`
  (optional; `removeLogo=true` drops it), and answers the brand object. `radius` is a CSS length string;
  `logoUrl` is a string or `null`. In `GET`, `accent` and `radius` are `null` when unset, and `name` is `""`
  when `source` is `none`.
- Providers: `tenant` is `null` for Google; `clientId` and `secretSetAt` are `null` when it isn't set up. `POST providers/{provider}/test` without `secret` tests the stored
  one (`problem: "secret"` when none is stored).
- `GET domains`: `ready` is true when mox's required checks (`reverse_dns`, `mx`, `tls`, `spf`, `dkim`,
  `dmarc`) have no errors, from a result up to 5 minutes old; `mailboxes` counts every mailbox with any
  address in the domain (what blocks removing it), so it can exceed the domain's own list.
- `GET domains/{domain}/records` checks afresh. `records` are record lines only, each one string (DKIM
  joined). `checks[].area` is one of `dnssec`, `reverse_dns`, `mx`, `tls`, `dane`, `spf`, `dkim`, `dmarc`,
  `host_tls_rpt`, `domain_tls_rpt`, `mta_sts`, `srv`, `autoconfig`, `autodiscover`.
- The `postmaster@` mailbox a domain is created with belongs to the domain: not listed, not counted, removed
  with it.
- A body or path that fails validation, or a refusal from the mail server, answers `400 invalid_request` with
  `field` and the server's reason; a password it refuses, `422 password_rejected`; an address already there,
  `409 exists` (invitations too).
- An install without a bundled mail server answers `404 not_found` on the domain, mailbox and alias routes;
  the dashboard shows "No mail server to manage" there.

Which server serves an address, with its test vectors: [server-config.md](server-config.md#the-bundled-mail-server).
