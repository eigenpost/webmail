# Errors

Every error body is `{"error": "<code>", "message": "<text>"}`. Some add fields: `field` (the request field a
validation error is about), `rejected` (`send_rejected`), `signInAt` (`wrong_address`), `id`
(`contact_exists`), `event` (`event_changed`). `Retry-After` accompanies every `429`.

`message` is for logs and display. Clients branch on `error`; the frontend shows its own translation of the
code where it has one, else `message`.

## Mail, folder, send, draft and Sieve routes

| Code | Status | When |
|---|---|---|
| `bad_request` | 400 | Malformed path or query parameter (UID, `limit`, cursor, flags, previews, events, search filters), or a malformed body on the message and folder routes |
| `invalid_request` | 400 | A send, draft, schedule, signature, preference, filter, auto-reply, contact or push body fails validation; usually with `field` |
| `not_found` | 404 | Folder, message UID, part, Sieve script, schedule, signature or contact does not exist, or the account isn't the caller's. **Only** for these |
| `mail_server_unavailable` | 503 | The bundled mail server didn't answer an administration call; nothing is known to have changed |
| `exists` | 409 | A domain, mailbox, address, alias or send key name being added is already there |
| `domain_not_empty` | 409 | Removing a domain that still has mailboxes |
| `last_administrator` | 409 | Deleting the caller's own mailbox when it is the last administrator's |
| `confirm_mismatch` | 400 | Deleting a mailbox without its address typed as `confirm` |
| `host_in_use` | 409 | `PUT admin/settings/adminHosts` names a host the bundled mail server's web server already serves as another site (a handler for that domain that isn't Eigenpost's, or a whole-domain redirect); carries `field` (`hosts[i]`) and nothing is saved |
| `webmail_site_missing` | 409 | `PUT admin/settings/adminHosts` adds a host while the bundled mail server's web server has no site for the webmail (the install's `imapio` forward, a stored name) to copy; carries `field: "hosts"`, the message is "The mail server has no site for the webmail yet, so the admin app can't be added beside it." and nothing is saved |
| `web_server_refused` | 409 | `PUT admin/settings/adminHosts`: the bundled mail server refused to save its web server's new configuration (it changed meanwhile, or failed its own check); its reason goes to the log only, and nothing is saved |
| `spare_not_published` | 409 | Rotating a domain's signing key before the spare's DNS record is seen; carries `record` |
| `signing_key` | 409 | Removing the key that signs a domain's mail |
| `needs_bundled_server` | 409 | Junk settings for an account on a server other than the bundled one |
| `import_running` | 409 | Starting an import while another runs ([moving-in.md](moving-in.md)) |
| `provider_test_failed` | 422 | Saving sign-in provider settings that the provider refuses; `problem` is `client_id`, `secret` or `unreachable` |
| `unsupported_extension` | 404 | The server lacks a capability the action needs (for example no UIDPLUS for a safe single-message delete, no ManageSieve, live updates turned off). `422` on `PUT .../auto-reply` |
| `sieve_not_configured` | 404 | The account has no Sieve server |
| `draft_gone` | 409 | The draft being replaced, or a draft named by `draftUid` with `keepAttachments`, no longer exists |
| `conflict` | 409 | The mail server refused a folder name (already exists, naming policy) |
| `protected_folder` | 409 | Rename or delete of a special-use folder |
| `reauth_required` | 409 | The mail server refused the stored credentials; the account needs a new password. **Not** an Eigenpost session problem: clients must not refresh their token on it |
| `uid_validity_changed` | 409 | The request's `uidValidity` differs from the folder's current one; nothing changed |
| `smtp_not_configured` | 409 | The account has no outgoing server |
| `filter_action_unavailable` | 409 | A filter rule uses an action the server can't run |
| `schedule_busy` | 409 | Send now or cancel on a scheduled message that is being sent |
| `too_many_signatures` | 409 | A 21st signature |
| `batch_too_large` | 413 | A bulk action over 500 targets, or previews for over 100 UIDs |
| `payload_too_large` | 413 | A request body over its limit (64 KiB JSON, 1 MiB Sieve script, 35 MiB compose, 768 KiB signatures) |
| `send_rejected` | 422 | The SMTP server refused the message or every recipient; carries `rejected` |
| `script_rejected` | 422 | The Sieve server refused the script |
| `no_junk_folder` | 422 | A spam action on an account with no junk folder |
| `imap_unavailable` | 502 | The mail server is unreachable or timed out; returned at once while the account's server is known not to answer; also a draft saved whose new UID the server didn't report |
| `internal_error` | 500 | Anything not listed: database, decryption, a closed pool, an unexpected server reply |

### Bulk per-target errors

Bulk actions answer `200` with one result per target. A failed target's `error` is one of:

- `uid_validity_changed: …` (starts with the code);
- `already_there`: the target is already in the destination (spam, not spam);
- `not_in_trash`: a permanent delete outside the account's Trash;
- otherwise one of the fixed messages below.

## Account, sign-in and access routes

| Code | Status | When |
|---|---|---|
| `unauthenticated` | 401 | Missing, expired or invalid session or access token, or a user the sign-in lists now refuse (their session is deleted). The only code that should trigger a token refresh |
| `invalid_credentials` | 401 | Sign-in or its second step failed; one generic answer for a wrong password, an unknown address, a refused address and a domain with no servers. `422` on `PUT .../accounts/{accountID}/password` |
| `too_many_attempts` | 429 | A sign-in, two-factor, forgotten-password, emailed-link or password-check limit is reached; with `Retry-After` |
| `wrong_address` | 403 | The mailbox's domain signs in at its own address; carries `signInAt` |
| `administrator_required` | 403 | An administrator route called by someone else |
| `account_not_allowed` | 403 | Adding a mailbox the add-account lists, or the [access rules](access.md), refuse |
| `external_account_off` | 403 | Adding an account of an external service an administrator turned off for adding; carries `service` |
| `signin_locks_you_out` | 422 | Saving sign-in lists or [access rules](access.md) that would refuse the administrator saving them; carries `field` |
| `verification_required` | 403 | An action that needs a `grant` got none or an invalid one |
| `primary_account_immutable` | 400 | Removing the primary account |
| `invalid_account` | 422 | Connection details failed the live check, or a secret was sent for a protocol the account has no settings for |
| `discovery_failed` | 422 | No servers found for the address being added |
| `invalid_code` | 422 | A wrong two-factor, recovery or emailed code |
| `invalid_password` | 422 | A wrong mail password where the session is otherwise valid |
| `password_needed` | 422 | A password change verified without the password while Eigenpost's stored copy is out of date |
| `password_rejected` | 422 | The mail server refused the new password; `message` is its reason |
| `two_factor_required` | 422 | A password reset that needs the person's two-factor code |
| `invalid_address` | 422 | A recovery, invitation or set-password address that is empty, malformed or one of the person's (or the mailbox's) own addresses |
| `domain_not_allowed` | 422 | An invitation for a domain that isn't on the mail server or that the sign-in lists refuse |
| `no_recovery_address` | 409 | An emailed code asked for with no confirmed recovery address |
| `reset_unavailable` | 409 | A reset on a server other than the bundled one whose stored password is out of date, or whose credential has administrator power |
| `address_taken` | 409 | An invitation or acceptance for a mailbox that already exists |
| `link_invalid` | 410 | An emailed link that is expired, used, superseded or unknown, all alike |
| `unsupported` | 404 | The server can't do this here: no system mail, no password change for this mailbox, no invitations set up |
| `system_mailbox` | 409 | A set-password link for a system mailbox, which signs in only with send keys |
| `not_supported` | 409 | System mailboxes and send keys on a mail server that isn't the Eigenpost build of mox |

`two_factor_required` is also a login `status` value, and `needs_update` an account's `credentialStatus`; neither
is an error code there.

## Assistant routes

| Code | Status | When |
|---|---|---|
| `assistants_off` | 404 | The operator turned assistant connections off |
| `invalid_name` | 400 | A connection name that is empty or over 80 characters after trimming; with `field` |
| `invalid_permission` | 400 | A permission other than `read` or `draft`; with `field` |
| `invalid_accounts` | 400 | No account, or one that isn't the person's; with `field` |
| `revoked` | 409 | Changing the accounts or permission of a revoked connection |
| `request_expired` | 404 | A web assistant's sign-in request that expired or was already answered |

The sign-in routes outside `/api/v1` answer in OAuth's own `{error, error_description}` form; see
[assistants.md](assistants.md#signing-in-from-a-web-assistant). Tool refusals on `/mcp` are listed in
[mcp.md](mcp.md#refusal-reasons).

## Calendar

| Code | Status | When |
|---|---|---|
| `calendar_unavailable` | 502 | The calendar server can't be reached |
| `event_changed` | 409 | The event changed on the server since it was loaded; carries `event`, the server's copy |
| `calendar_read_only` | 409 | Writing to a calendar the server keeps read-only |
| `last_calendar` | 409 | Deleting an account's last writable calendar |
| `calendar_kept` | 409 | The mail server refuses to delete this calendar |
| `calendar_managed_elsewhere` | 409 | Creating, renaming, recolouring or deleting a Google account's calendar |
| `not_a_google_account` | 409 | Asking for calendar access on an account that isn't Google's |
| `link_needs_password` | 409 | A linked calendar account's stored password stopped working |
| `link_exists` | 409 | Linking the same calendar server and user name twice |
| `too_many_links` | 409 | Linking an eleventh calendar account |
| `calendar_server_not_found` | 422 | No calendar server found for the address |
| `sign_in_failed` | 422 | The calendar server refused the address and password |
| `subscription_exists` | 409 | Subscribing to the same link twice |
| `too_many_subscriptions` | 409 | Subscribing to a twenty-first link |
| `feed_unreachable` | 422, 502 | A calendar link couldn't be fetched, or is a private address |
| `not_a_calendar` | 422, 400 | A calendar link or imported file isn't a calendar |
| `too_large` | 413 | An imported file over 5 MB |
| `too_many_events` | 400 | An imported file with over 5,000 events |
| `no_calendar_server` | 409 | Answering an invitation on an account without a calendar server |
| `invitation_outdated` | 409 | Answering or applying an invitation the calendar already holds a newer version of |
| `invalid_invitation` | 422 | The message has no invitation, the request doesn't fit its method, or the sender can't change that event |

## Contacts and push

| Code | Status | When |
|---|---|---|
| `contacts_unavailable` | 502 | The server's address book can't be reached |
| `contact_exists` | 409 | An address is already saved; carries the existing contact's `id` |
| `too_many_contacts` | 409 | The address book already holds 10,000 contacts |
| `too_large` | 413 | An import over 5,000 cards or 5 MB |
| `push_endpoint_refused` | 400 | A push endpoint that isn't https or isn't an allowed push service |
| `push_disabled` | 409 | The operator turned push off |

## Messages that never name a mail server

No response body names a mail server: not `message`, not `sentCopyError`, not any other field. Errors the mail
server caused carry a fixed message, and the underlying error goes only to the server log. Every 5xx carries a
generic text instead: `internal error` for a 500, `Mail server not responding.` for other 5xx (so a
`502 imap_unavailable` reads `Mail server not responding.`). The texts in the tables below reach clients through
4xx bodies, bulk per-target errors and `sentCopyError`.

The fixed messages, by code:

| Code | `message` |
|---|---|
| `reauth_required` | `Sign-in to the mail server failed` |
| `unsupported_extension` | `Not supported by the mail server` |
| `not_found` | `Not found` |
| `protected_folder` | `System folders can't be changed` |
| `conflict` (folder create/rename refused) | `The mail server refused this name` |
| `draft_gone` | `Draft no longer exists` |
| `invalid_account` | by its cause: did not respond / sign-in failed / not supported / `Refused by the mail server` |
| `send_rejected` | `Refused by the mail server`; `rejected` keeps the addresses, each reason `Refused by the mail server` (also in a partly delivered send's `rejected`) |
| `sieve_not_configured` | `No filter server for this account` |
| `calendar_read_only` | `This calendar can't be changed` |
| `last_calendar` | `An account keeps at least one calendar` |
| `calendar_kept` | `The mail server keeps this calendar` |
| `calendar_managed_elsewhere` | `Managed at Google` |
| `not_a_google_account` | `Not a Google account` |
| `link_needs_password` | `Enter the password again` |
| `link_exists` | `Already linked` |
| `too_many_links` | `At most 10 linked calendars` |
| `calendar_server_not_found` | `No calendar server found` |
| `sign_in_failed` | `Wrong address or password` |
| `subscription_exists` | `Already subscribed` |
| `too_many_subscriptions` | `At most 20 subscriptions` |
| `feed_unreachable` | `Couldn't open the link` |
| `not_a_calendar` | `Not a calendar` |
| `too_large` | `The file is over 5 MB` |
| `too_many_events` | `The file has over 5,000 events` |
| `event_changed` | `The event changed elsewhere` |
| `no_calendar_server` | `No calendar server for this account` |
| `invitation_outdated` | `The calendar holds a newer version` |
| `invalid_invitation` | `This invitation can't be answered that way` |
| bulk per-target `error` | `uid_validity_changed: …`, `already_there`, else one of the messages above |
| `sentCopyError` | `Sent, but not saved to Sent` |
| any 5xx | generic, as before (`writeJSON`) |

Two exceptions keep text the person needs:

- `PUT .../auto-reply` refused by the server answers the fixed `The mail server rejected the auto-reply`.
- On the Sieve script routes, `script_rejected` keeps the server's reason about the script
  (`sieve: script "x" rejected: …`), so the person can fix the script they wrote.

### Test vectors: no server names

| Underlying error (log only) | Body `message` |
|---|---|
| `dial tcp mail.example.net:993: i/o timeout` | `Mail server did not respond` |
| `dial tcp 192.0.2.7:4190: connection refused` | `Mail server did not respond` |
| `NO [AUTHENTICATIONFAILED] mail.example.net rejected` | `Sign-in to the mail server failed` |
| sent, then APPEND to Sent fails at `imap.example.net` | `sentCopyError`: `Sent, but not saved to Sent` |

A test runs every error writer with these inputs and checks that the body contains neither `example.net` nor
`192.0.2.7`.

## Google and Microsoft sign-in

The sign-in callback redirects with `error=<code>` (to `/login` or `/settings/accounts`) instead of answering JSON:
`cancelled`, `scope_missing`, `invalid_credentials`, `wrong_address` (with `signInAt`), `account_exists`,
`account_mismatch`, `imap_unavailable`, `provider_unavailable`, `expired`, `too_many_attempts`
([accounts.md](accounts.md#coming-back)).

| Code | Status | When |
|---|---|---|
| `provider_account` | 400 | A password or connection-settings change on an account that signs in through Google or Microsoft |
| `no_password` | 400 | A password change, reset or recovery-address route for a user who signs in through Google or Microsoft |
| `system_mail_failed` | 422 | A test of Eigenpost's sender didn't go through; `stage` says where: `connect`, `tls`, `auth` or `send`. |
