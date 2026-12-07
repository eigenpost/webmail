# Filters and auto-reply

Filters and the auto-reply are Sieve scripts on the account's ManageSieve server (RFC 5804). Eigenpost writes its own
parts into marked blocks of one script and leaves any other text alone. The mail server is the only validator of a
script.

Every route is under `/api/v1/accounts/{accountID}` and needs the access token. Every route here may also answer:

- `404 sieve_not_configured`: the account has no Sieve server (checked before connecting; how one is found is in
  [server-config.md](server-config.md#sieve-discovery));
- `404 unsupported_extension`: the server was reached but doesn't offer ManageSieve or a needed extension;
- `409 reauth_required`, `502 imap_unavailable` (the Sieve server didn't answer).

## Sieve scripts

### List scripts

`GET .../sieve/scripts` →

```json
{"scripts": [{"name": "my-filters", "active": true, "imapio": false}, {"name": "imapio", "active": false, "imapio": true}]}
```

`imapio` is true for Eigenpost's own script, which the "other filter scripts" list leaves out. The script's name
`imapio`, its `# imapio:` markers and this field are stored names, kept from before the rename (see
[Stored names](../architecture.md#stored-names)).

### Read a script

`GET .../sieve/scripts/{name}` →

```json
{"name": "my-filters", "content": "require [\"fileinto\"];\nif header :contains \"subject\" \"spam\" {\n  fileinto \"Junk\";\n}\n", "active": true}
```

`content` leaves out the auto-reply block. `404 not_found` when the script doesn't exist.

### Write a script

`PUT .../sieve/scripts/{name}`, body the raw script (`Content-Type: application/sieve`, at most 1 MiB), not wrapped in
JSON. Creates or overwrites it. **204 No Content**. On the active script, the current auto-reply block is put back in.

**Errors**: `422 script_rejected` with the server's own reason (`sieve: script "x" rejected: …`), for bad syntax, a
quota or a name conflict; `413 payload_too_large`.

### Delete a script

`DELETE .../sieve/scripts/{name}`. **204 No Content**. The server refuses to delete the active script:
`422 script_rejected`.

### Activate a script

`POST .../sieve/scripts/{name}/activate`. **204 No Content**. The auto-reply block moves to the newly active script.

The reserved name `-` deactivates Sieve entirely without deleting any script (RFC 5804's `SETACTIVE ""`). With no
active script, the auto-reply reads as off.

## Filter rules

Eigenpost's own rules, kept in its script's `# imapio:rules` block.

| Method and path | Request | Response |
|---|---|---|
| `GET .../filters` | — | `200 { "rules": Rule[], "extensions": { "mailbox": bool, "imap4flags": bool, "copy": bool }, "active": bool, "otherActive": "<name>" \| null }` |
| `PUT .../filters` | `{ "rules": Rule[] }` | `200`, with the same body as `GET` |
| `POST .../filters/activate` | — | `200`, with the same body as `GET` |

- `active`: Eigenpost's script is the active one.
- `otherActive`: another script is active instead, so Eigenpost's rules don't run; activate makes Eigenpost's script the
  active one.

**Errors**:

- `400 invalid_request`: the rule shape (limits below), or `rules` missing;
- `409 filter_action_unavailable`: an action the server lacks (`imap4flags` for read and flag, `fileinto` for move and
  delete, or no Trash for delete);
- `422 script_rejected`: the server's own message.

### Rule

```json
{
  "id": "r1",
  "name": "Newsletters",
  "on": true,
  "match": "all",
  "conditions": [ { "field": "from", "op": "contains", "value": "newsletter@example.com" } ],
  "actions": [ { "type": "move", "folder": "Newsletters" }, { "type": "read" } ]
}
```

- `match`: `all` or `any` of the conditions.
- `field`: `from`, `to_cc`, `subject` or `list`.
- `op`: `contains`, `not_contains` or `is`.
- `type`: `move` (needs `folder`, the server name), `read`, `flag`, `delete`, `forward` (needs `address`, one valid
  address) or `stop`.

**Limits**: 1–10 conditions and 1–6 actions per rule; at most 200 rules; a value of 1–500 characters with no control
characters; a name of at most 100 characters; at most one `move` or `delete` per rule; `stop` only last.

### Script layout

```
require ["fileinto", "imap4flags", …]; # imapio:require   (the rules' needs only; first line; gone when none)
require ["vacation", …];                                  (the auto-reply's own, unchanged inside its block)
# imapio:auto-reply {…}
…
# imapio:auto-reply end
# imapio:rules {"v":1,"rules":[…]}
<generated rules>
# imapio:rules end
<any other text, unchanged>
```

### Test vectors: rule generation

Lines end in CRLF in the script. They're shown here without the CRLF. The vectors assume the server offers
`comparator-i;unicode-casemap`, which then joins the `# imapio:require` line.

| Rule | Generated Sieve |
|---|---|
| `from contains "a@example.com"` → move `News` (mailbox offered) | `if address :all :comparator "i;unicode-casemap" :contains "from" "a@example.com" {`<br>`  fileinto :create "News";`<br>`}` |
| `subject is "Invoice \"Q1\""` → read and flag | `if header :comparator "i;unicode-casemap" :is "subject" "Invoice \"Q1\"" {`<br>`  addflag "\\Seen";`<br>`  addflag "\\Flagged";`<br>`}` |
| `to_cc not_contains "x"` → stop | `if not address :all :comparator "i;unicode-casemap" :contains ["to", "cc"] "x" {`<br>`  stop;`<br>`}` |
| `list contains "dev.example.org"` → forward `bob@example.org` (copy offered) | `if header :contains "list-id" "dev.example.org" {`<br>`  redirect :copy "bob@example.org";`<br>`}` |
| any of `from is "a@example.org"`, `from is "b@example.org"` → delete (Trash is `Trash`) | `if anyof (address :all :comparator "i;unicode-casemap" :is "from" "a@example.org", address :all :comparator "i;unicode-casemap" :is "from" "b@example.org") {`<br>`  fileinto "Trash";`<br>`}` |
| the same rule off | `if false {`, the rule's `if` indented two spaces, then `}`: the text stays and never runs |
| forward without `copy` | `redirect "bob@example.org";`<br>`keep;` |
| move `News` then flag (in that order) | `  addflag "\\Flagged";` comes before `  fileinto :create "News";`: read and flag always come first, since `addflag` only marks what's filed after it |
| move `News` then flag (listed in that order) | `addflag "\\Flagged";` before `fileinto :create "News";`: read and flag always come first, since `addflag` only marks what's filed after it |
| a value `a\b*?` | `"a\\b*?"` (`:contains` and `:is` don't treat `*` or `?` as wildcards) |
| any `address` or `header` test when the server doesn't offer `comparator-i;unicode-casemap` | the same without `:comparator "i;unicode-casemap"` (the server's default case folding applies) |

## Auto-reply

### Read the auto-reply

`GET .../auto-reply` →

```json
{ "available": true, "dates": true, "on": true, "ended": false, "scheduled": false,
  "subject": "Away", "body": "Back on the 13th.", "start": "2026-11-02", "end": "2026-11-13", "days": 7 }
```

- `available: false`: the account has no Sieve server, or it lacks `vacation`. The other fields are absent. This is a
  `200`, not an error.
- `dates: false`: the server lacks `date` or `relational`, so `start` and `end` are never set.
- No block yet: `{"available": true, "dates": …, "on": false, "subject": "", "body": "", "days": 7}`.
- `ended`: on, with `end` before today's date in UTC on Eigenpost's clock. The mail server's own Sieve date decides the
  real cut-off; `ended` only drives the display.
- `scheduled`: on, with `start` after today (same clock).

### Save the auto-reply

`PUT .../auto-reply`, body `{on, subject, body, start?, end?, days}`. Answers `200` with the GET shape as read back.
`on: false` keeps the text.

**Errors**:

- `400 invalid_request` when `subject` is empty, has a line break or is over 200 characters; `body` is empty or over
  4,000 characters; `days` is outside 1–30; a date is not `YYYY-MM-DD`, `start > end`, or a date is sent when `dates`
  is false;
- `422 unsupported_extension` when the server lacks `vacation` (the script routes answer `404` for the same);
- `422 script_rejected` with the fixed message `The mail server rejected the auto-reply`.

### The block

Header: `# imapio:auto-reply ` followed by compact JSON of `{on, subject, body, start?, end?, days}`. Footer:
`# imapio:auto-reply end`. Strings use Sieve quoted-string escaping: `\` → `\\`, `"` → `\"`. Body line breaks are kept
as CRLF inside the quoted string.

The block goes in the active script, or in a new script `imapio` when none is active. Its test always includes these
guards; with `dates`, the two `currentdate` tests come first:

```sieve
not exists "list-id",
not header :contains "precedence" ["bulk", "list", "junk"],
not header :matches "auto-submitted" "auto-*"
```

Without `dates`, the test is `allof (` these three `)`. `:from` and `:addresses` are the account's `address` (else
`imapUsername` when it contains `@`).

### Test vectors: auto-reply block

| Script before | Saved | Script after |
|---|---|---|
| (none active) | on | new script `imapio` = block only, activated |
| `require ["fileinto"];\r\nif … { fileinto "X"; }` | on | `require ["fileinto"];` + block + `if … { fileinto "X"; }` |
| `# my rules\r\nrequire "fileinto";\r\nrequire "imap4flags";\r\nkeep;` | on | both requires, then block, then `keep;` |
| script with block | off | same block with `if false {` as its test |
| script with block, markers broken | GET | `on: false` (block not recognised) |

- Body `He said "hi"\ ok` → `"He said \"hi\"\\ ok"`.

### Test vectors: script routes

- `GET .../sieve/scripts/{name}` returns content without the block.
- `PUT .../sieve/scripts/{name}` on the active script re-inserts the current block.
- `POST .../activate` moves the block to the newly active script.
- Deactivating (`-`) leaves no active script, so the auto-reply reads as off.
