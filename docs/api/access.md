# Who may use this webmail

One set of rules decides, for every address, whether it may **sign in** to the webmail and whether it may be
**added** as another account. It replaces reading the sign-in lists, the add-account lists and the outside
services' rules ([external-accounts.md](external-accounts.md)) side by side: those are still read from the
operator file and older stored values, as rules ([Older values](#older-values)).

## The setting

A settings key ([setup-and-settings.md](setup-and-settings.md#settings-administrators)), `access`, with the usual
`{value, source, fileSet}`, `PUT` and `DELETE`:

```json
{"rules": [
  {"match": "own", "signIn": true, "addAccount": true},
  {"match": "service:google", "signIn": false, "addAccount": true},
  {"match": "alice@example.net", "signIn": true, "addAccount": true},
  {"match": "*", "signIn": false, "addAccount": false}
],
 "blocklist": ["example.com", "service:yahoo"]}
```

| `match` | Covers |
|---|---|
| `own` | the domains the bundled mail server serves (only with a bundled server) |
| `service:<service>` | the addresses of one outside service, recognised as in [external-accounts.md](external-accounts.md#the-services) |
| a pattern | `example.com`, `*.example.org`, `alice@example.net`, as in [server-config.md](server-config.md#test-vectors-address-patterns) |
| `*` | every address no other rule covers ("Everything else") |

`signIn` and `addAccount` are booleans. **`GET`** always answers, in this order: `own` (with a bundled server),
every service in the table order of external-accounts.md, the pattern rules in their stored order, then `*`; a
built-in rule not stored has both true. **`PUT`** takes any rules; a built-in rule left out takes both true.
`400 invalid_request` with `field: "rules[i]"` for a pattern that doesn't parse, an unknown service, `own` without
a bundled server, a pattern covering everyone other than `*` itself (`*@*`), or a `match` given twice (patterns
compared lower-cased). `DELETE` drops the stored rules, back to [Older values](#older-values). Activity:
`settings.access`.

## The blocklist

`blocklist` lists what may neither sign in nor be added, whatever the rules or a domain's own add list say. It
is read before them: an address it covers is refused both uses, and nothing more specific lets it back in.

- **Entries:** a pattern (`example.com`, `*.example.org`, `alice@example.net`, as in the rules) or a service
  (`service:google`), compared lower-cased and kept in the order sent. `own` and `*` are not entries, nor is a
  pattern covering everyone.
- **A service** is recognised as in the rules: by its domains, and Google and Microsoft also by MX, looked up
  only when the blocklist names one of them and no pattern entry covers the address. A failed lookup counts as
  not the service; on a request from someone already signed in it never signs them out. An address proven at a
  service (its sign-in page) is that service's.
- **`GET`** answers `blocklist`, `[]` when none. **`PUT`** without it, or with `[]`, blocks nothing.
- **`400 invalid_request`** with `field: "blocklist[i]"`: a pattern that doesn't parse, an unknown service,
  `own`, `*` or a pattern covering everyone, or an entry given twice.
- **Where:** everywhere the rules apply ([Where it applies](#where-it-applies)), and over a domain's own add list.
  Refused adding answers `403 external_account_off` with `service` when a service entry covered the address,
  else `403 account_not_allowed`. `GET /api/v1/auth/options` leaves out a provider whose service is on it.
- **Not locking oneself out:** a `PUT access` whose blocklist covers the administrator saving it answers `422
  signin_locks_you_out` with `field: "blocklist[i]"`, and saves nothing.

### Test vectors: the blocklist

Rules: `own` (serves `example.org`) both; `alice@example.net` both; `*` both. Blocklist: `example.net`,
`bob@example.org`, `service:yahoo`. `example.com`'s MX is Google's.

| Address | Sign in | Add | Decided by |
|---|---|---|---|
| alice@example.net | no | no | `blocklist[0]` (the rule naming her doesn't let her back in) |
| bob@example.org | no | no | `blocklist[1]` |
| alice@example.org | yes | yes | `own` |
| alice@yahoo.com | no | no (`external_account_off`, `yahoo`) | `blocklist[2]` |
| alice@example.com | yes | yes | `*` (no Google or Microsoft entry, so no lookup) |

## Which rule decides

Every rule covering the address is looked at; the most specific decides each use:

1. an address without `*` (`alice@example.net`)
2. an address with `*` (`a*@example.net`); `*@example.net` counts as the domain `example.net`
3. a domain without `*`, and `own` for each of its domains
4. a domain with `*` (`*.example.org`)
5. a service
6. `*`

Between rules equally specific, the one refusing the use wins. A value that is not an address (an older IMAP
username) is covered by `*` alone. A service is recognised by its domains, and Google and Microsoft also by MX,
looked up only when a service rule could decide (no rule of levels 1–4 covers the address) and that service's
rule differs from the `*` rule. A failed MX lookup counts as not the service at sign-in and adding; on a request
from someone already signed in it never signs them out.

### Test vectors

Rules: `own` (serves `example.org`) both; `service:google` add only; `example.net` both; `bob@example.org` off;
`*` off. `example.com`'s MX is Google's; `example.edu`'s is not.

| Address | Sign in | Add | Decided by |
|---|---|---|---|
| alice@example.org | yes | yes | `own` |
| Alice@Example.ORG | yes | yes | `own` |
| bob@example.org | no | no | `bob@example.org` |
| alice@sub.example.org | no | no | `*` |
| alice@example.net | yes | yes | `example.net` |
| alice@gmail.com | no | yes | `service:google` |
| alice@example.com | no | yes | `service:google` (MX) |
| alice@example.edu | no | no | `*` |
| alice (not an address) | no | no | `*` |

Added rule `example.com` both: alice@example.com signs in and adds (level 3 beats the service). Added rule
`example.org` off beside `own`: alice@example.org is refused both (equal level, refusal wins).

## Where it applies

As the lists did: password sign-in (`401 invalid_credentials`), provider sign-in, adding an account (`403
account_not_allowed`; `403 external_account_off` with `service` when a service rule decided), and a signed-in
person whose address the rules now refuse to sign in is signed out on their next request
([accounts.md](accounts.md#refused-users)). `GET /api/v1/auth/options` lists in `signIn` (and `addAccount`) a
provider set up here when its service rule allows that use, or a rule of levels 1–4 allowing it covers one of the
service's domains (by the table, or by MX for a domain rule without `*`); on the admin app `signIn` stays `[]`.

**Not locking oneself out:** a `PUT access` whose rules would refuse sign-in to the administrator saving it
answers `422 signin_locks_you_out` with `field: "rules[i]"`, the rule that decides, and saves nothing.

**Brands:** a pattern rule naming a plain domain with `signIn` true can be branded, as a plain domain in
`signIn.allow` could.

## Each domain's own lists

The value may also carry `domains`: a domain's own sign-in addresses and add list, for its people. A person's
domain is the domain of the address they signed in with.

```json
{"rules": [ … ],
 "domains": [
   {"domain": "example.org", "signInAt": ["https://mail.example.com"], "add": null, "blocklist": ["bob@example.org"]},
   {"domain": "example.net", "signInAt": [], "add": [
     {"match": "service:yahoo", "addAccount": true},
     {"match": "*", "addAccount": false}
   ]}
 ]}
```

- **`domain`:** a plain domain (no `*`, not an address), given once (compared lower-cased).
- **`signInAt`:** webmail addresses (`https://` and a host, no path) where the domain's people may sign in, besides
  its own ([server-config.md](server-config.md#system-mail-and-the-mail-server-adapter)). Only a domain with an own
  address is limited, so for one without, the list changes nothing. Refused elsewhere: `403 wrong_address` as now,
  `signInAt` still the own address. Administrators sign in anywhere, as before.
- **`add`:** `null` means the rules decide what the domain's people may add. A list means it alone decides, even
  where the rules refuse. Entries are `{match, addAccount}`, `match` as in the rules (`own` only with a bundled
  server); the most specific decides, as in [Which rule decides](#which-rule-decides). `GET` answers every built-in
  (`own` with a bundled server, every service, `*`) in the rules' order, with the patterns in stored order before `*`.
  A built-in left out takes the rules' `addAccount` for it as the value is saved, and keeps it after (a later change to the rules doesn't change a stored list). `add: []` is a list too: built-ins from the rules, no patterns.
- **`blocklist`:** what the domain's people may not add, and which of its own addresses may not sign in: entries
  as in [The blocklist](#the-blocklist), read the same way, after the access blocklist and before `add` and the
  rules. A person signing in is checked against their own domain's list; someone adding, against the adder's.
  Refused: `401 invalid_credentials` signing in, and signed out on their next request; adding, `403
  external_account_off` with `service` for a service entry, else `403 account_not_allowed`. The lock-out check
  reads it too (`field: "domains[i].blocklist[j]"`). Left out, or `[]`: nothing; `GET` answers `[]`.
- **Where:** adding an account (`403 account_not_allowed`, or `external_account_off` with `service` when a service
  entry decided), and `addAccount` in `GET /api/v1/auth/options` from a request with a session cookie, which then follows that person's list (the cookie only chooses whose list; without a valid one, the rules).
  Sign-in, signing out refused people, and the lock-out check read the rules alone (and the blocklist, which
  also comes before a domain's list).
- **`400 invalid_request`**, `field` a path: `domains[i].domain` (not a plain domain, or given twice),
  `domains[i].signInAt[j]` (not an `https://` address with a host alone), `domains[i].add[j]` (as for `rules[i]`),
  `domains[i].blocklist[j]` (as for `blocklist[i]`).
  `domains` left out, or `[]`: no domain has lists of its own.

### Test vectors: a domain's lists

Rules: `own` (serves `example.org`, `example.net`) both; `service:google` off; `service:yahoo` off; `*` off.
`example.org`'s own address is `https://mail.example.org`; `example.net` has none.
Domains: `example.org` with `signInAt` `["https://mail.example.com"]`; `example.net` with `add`
`service:yahoo` add, `*` off.

| Who | Does | At / adds | Result |
|---|---|---|---|
| alice@example.org | signs in | mail.example.org | yes (own address) |
| alice@example.org | signs in | mail.example.com | yes (`signInAt`) |
| alice@example.org | signs in | mail.example.edu | `403 wrong_address`, `signInAt` `https://mail.example.org` |
| bob@example.net | signs in | anywhere | yes (no own address) |
| bob@example.net | adds | alice@yahoo.com | yes (its list, though the rules say off) |
| bob@example.net | adds | alice@gmail.com | `403 external_account_off`, `service` `google` (its list, Google taken from the rules) |
| bob@example.net | adds | carol@example.edu | `403 account_not_allowed` (its `*`) |
| bob@example.net | adds | alice@example.org | yes (its list, `own` taken from the rules) |
| alice@example.org | adds | alice@yahoo.com | `403 external_account_off`, `service` `yahoo` (the rules) |
| alice@example.org | adds | carol@example.net | yes (the rules: `own`) |

Add to the above: `example.org` with `blocklist` `["bob@example.org", "example.edu"]`.

| Who | Does | At / adds | Result |
|---|---|---|---|
| bob@example.org | signs in | mail.example.org | `401 invalid_credentials` (its blocklist) |
| alice@example.org | adds | carol@example.edu | `403 account_not_allowed` (its blocklist, before the rules) |
| bob@example.net | adds | carol@example.edu | `403 account_not_allowed` (its own `*`; example.org's blocklist isn't its) |

## Older values

Without a stored `access`, the rules in force are read from the stored or file `signIn`, `addAccount` and
`externalAccounts`, and `GET` answers them (`source` that of the newest of the three):

- `*`: a use is on when its list's `allow` is empty (or holds an entry covering everyone) and no `block` entry
  covers everyone;
- `own` (with a bundled server): as if named in both `allow` lists, so a `block` entry covering everyone turns it
  off;
- each pattern of `allow` or `block` of either list, once, in that order: a use is on when the pattern is in that
  list's `allow` (or the `allow` is empty), not in its `block`, and no `block` entry of that list covers everyone;
- each service: its rule, a use on only where `*`'s is (the lists had to allow a service's address too).

Read this way, `blocklist` is `[]`. A stored `access` alone decides; `signIn`, `addAccount` and `externalAccounts` are still accepted (setup writes
`signIn`) and apply again after `DELETE access`. Read this way, the rules decide as the lists did except where the
older reading was "a block entry always wins" or "the lists and the service must both allow": now the more
specific rule decides (an allowed `alice@example.org` beside a blocked `example.org`, or an allowed `example.com`
hosted at Google with Google's sign-in off, now pass).

`GET /api/v1/admin/settings/externalAccounts/effect` is gone: nothing else decides beside the rules.
