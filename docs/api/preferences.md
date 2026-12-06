# Preferences

One JSON document per signed-in Imapio user, not per mail account, so a person's choices follow them across devices.
Same authentication and error conventions as the rest of `/api/v1`.

## Read

`GET /api/v1/preferences` → `200 {"preferences": {…}, "updatedAt": "2026-10-24T10:00:00Z"}`. A user with nothing saved
gets `{"preferences": {}, "updatedAt": null}`.

## Change

`PATCH /api/v1/preferences`, body a JSON object of the fields to change. Each known field must be valid; `null` removes a
field; unknown fields are stored as sent, so an older app never erases a newer app's choice. Answers `200` with the
merged document, in the GET shape.

**Errors**: `400 invalid_request`, with `field` naming the field when one is at fault, for: a request body over
32 KiB (32,768 bytes); a body that isn't an object; an invalid known field; a merged document over 16 KiB
(16,384 bytes, measured as compact JSON).

## Fields

A field that is absent takes the default the app uses.

| Field | Values |
|---|---|
| `theme` | `light`, `dark`, `system` |
| `density` | `comfortable`, `compact` |
| `clock` | `locale`, `12h`, `24h` |
| `sidebarWidth` | whole number 192–320 (pixels) |
| `listWidth` | whole number 288–640 (pixels) |
| `sheetWidth` | whole number 280–480 (pixels), the right sheet |
| `textSize` | `small`, `default`, `large` |
| `senderPictures` | boolean |
| `previewLine` | boolean |
| `readingPane` | `right`, `off` |
| `contrast` | `standard`, `high` |
| `reduceMotion` | `system`, `always` |
| `markRead` | `open`, `delay`, `manual` |
| `markReadSeconds` | whole number 1–60 (with `delay`) |
| `afterMove` | `next`, `previous`, `list` |
| `remoteImages` | `ask`, `always` |
| `recipientsExpanded` | boolean |
| `plainTextFont` | `proportional`, `monospace` |
| `startFolder` | `inbox`, `last` |
| `unreadCounts` | boolean |
| `confirmDelete` | `always`, `several`, `never` |
| `undoSeconds` | `5`, `10` or `20` |
| `swipeLeft`, `swipeRight` | `none`, `archive`, `delete`, `read`, `flag` |
| `shortcuts` | boolean |
| `composeFormat` | `rich` (default), `plain` |
| `conversations` | boolean, default `true` |
| `notifications`, `notifySound`, `notifySystem`, `notifyBanner`, `notifyDetail` | see [Notifications](#notifications) |
| `notifyFolders:<accountId>` | see [Notifications](#notifications) |
| `folderOrder:<accountId>` | see [Folder order](#folder-order) |
| `calendarView` | `week` (default), `month`: the calendar page's view |
| `calendarWeekStart` | `locale` (default), `monday`, `sunday`, `saturday` |
| `calendarReminder` | minutes before a new event, whole number 0–40,320, default `10`; `null` removes the field, the default applies; `-1` for none |
| `calendarEventMinutes` | a new event's length, whole number 5–1,440, default `60` |
| `calendarReminders` | boolean, default `true`: reminders show while Imapio is open |
| `calendarDefault:<accountId>` | the calendar id new events go to, a string of up to 200 characters |
| `calendarHidden:<accountId>` | calendar ids whose events don't show: a list of up to 100 strings of up to 200 characters |
| `language` | a language code, a string of up to 35 characters; see [Languages](#languages) |
| `adminSkippedSteps` | the admin app's next steps this administrator skipped: a list of step ids (`webmail`, `twoFactor`, `domainDns`, `brand`, `providers`); kept as sent |

Booleans must be JSON `true` or `false`; `"true"` and `1` are refused. Whole numbers may not have a fraction (`400.0`
counts as `400`; `400.5` and `"400"` are refused).

### Test vectors: preferences

| PATCH body (stored before) | Result |
|---|---|
| `{"theme":"dark"}` (`{}`) | 200 `{"theme":"dark"}` |
| `{"clock":"24h"}` (`{"theme":"dark"}`) | 200 `{"theme":"dark","clock":"24h"}` |
| `{"theme":null}` (`{"theme":"dark","clock":"24h"}`) | 200 `{"clock":"24h"}` |
| `{"theme":"blue"}` | 400 `invalid_request`, field `theme` |
| `{"density":"cozy"}` | 400, field `density` |
| `{"sidebarWidth":191}` / `{"sidebarWidth":321}` | 400, field `sidebarWidth` |
| `{"listWidth":288}` / `{"listWidth":640}` | 200 |
| `{"listWidth":400.5}` | 400, field `listWidth` |
| `{"sheetWidth":280}` / `{"sheetWidth":481}` | 200 / 400, field `sheetWidth` |
| `{"calendarView":"day"}` | 400, field `calendarView` |
| `{"calendarWeekStart":"friday"}` | 400, field `calendarWeekStart` |
| `{"calendarReminder":-1}` / `{"calendarReminder":40320}` | 200 |
| `{"calendarReminder":-2}` / `{"calendarReminder":40321}` | 400, field `calendarReminder` |
| `{"calendarEventMinutes":4}` / `{"calendarEventMinutes":1441}` | 400, field `calendarEventMinutes` |
| `{"calendarHidden:a1":["x","y"]}` | 200 |
| `{"calendarHidden:a1":"x"}` | 400, field `calendarHidden:a1` |
| `{"future":{"x":1}}` (`{"theme":"dark"}`) | 200 `{"theme":"dark","future":{"x":1}}` |
| `{"textSize":"large","senderPictures":false}` | 200, both stored |
| `{"textSize":"huge"}` | 400, field `textSize` |
| `{"previewLine":"no"}` | 400, field `previewLine` (booleans must be JSON booleans) |
| `{"undoSeconds":7}` | 400, field `undoSeconds` |
| `{"swipeLeft":"delete","swipeRight":"none"}` | 200 |
| `{"confirmDelete":"sometimes"}` | 400, field `confirmDelete` |
| `{"markReadSeconds":1}` / `{"markReadSeconds":60}` | 200 |
| `{"markReadSeconds":0}` / `{"markReadSeconds":61}` / `{"markReadSeconds":1.5}` | 400, field `markReadSeconds` |
| `[]` or `"x"` | 400 |
| a body making the document > 16384 bytes | 400 |
| a request body over 32768 bytes | 400 |

`composeFormat` and `conversations` have vectors in [compose-and-drafts.md](compose-and-drafts.md#test-vectors-compose)
and [conversations.md](conversations.md#test-vectors-conversations).

## Folder order

One field per account, `folderOrder:<accountId>`: the person's own folders as server names, in order. Any field
starting `folderOrder:` must be an array of at most 500 distinct strings, each 1 to 1,000 characters. `null` removes
it, as with every field. How it sorts the folder list is in
[folders-and-search.md](folders-and-search.md#folder-order).

### Test vectors: folder order

| PATCH body | Result |
|---|---|
| `{"folderOrder:a1":["Work","Bills"]}` | 200, stored |
| `{"folderOrder:a1":[]}` | 200, stored |
| `{"folderOrder:a1":null}` | 200, removed |
| `{"folderOrder:a1":"Work"}` | 400, field `folderOrder:a1` |
| `{"folderOrder:a1":["Work",1]}` | 400, field `folderOrder:a1` |
| `{"folderOrder:a1":["Work","Work"]}` | 400, field `folderOrder:a1` |
| `{"folderOrder:a1":[""]}` | 400, field `folderOrder:a1` |
| an array of 501 names | 400, field `folderOrder:a1` |
| a body making the document > 16384 bytes | 400 |
| a request body over 32768 bytes | 400 |

## Notifications

| Key | Value | Absent |
|---|---|---|
| `notifications` | boolean | off |
| `notifySound` | boolean | off |
| `notifyFolders:<accountId>` | array of up to 100 distinct folder names, 1–1000 characters | `["INBOX"]` |
| `notifySystem` | boolean | on |
| `notifyBanner` | boolean | off |
| `notifyDetail` | `"full"`, `"sender"` or `"none"` | `"full"` |

- `[]` in `notifyFolders:<accountId>` means the account notifies for nothing. Folders that never notify (Spam, Trash,
  Sent, Drafts, `\All`, `\Flagged`, `\Important`) are dropped by the server when it watches, not refused, since a
  folder's role can change.
- `notifySystem`: a system notification while Imapio isn't focused. `notifyBanner`: an in-app banner, focused or not.
  With neither, there is no sound and only the tab's count.
- `notifyDetail`: `full` shows sender and subject, `sender` the sender only, `none` "New mail" with the account.
- Only a system notification needs the browser's permission. Turning notifications on asks for it when `notifySystem`
  is on, and so does turning `notifySystem` on later; a refusal leaves notifications on, with the banner and the tab
  count working.
- Turning `notifications` off ends an open new-mail stream with `event: off`
  ([live-and-notifications.md](live-and-notifications.md#new-mail-stream)).

## Languages

### Codes

`en` (source), `ar` (right to left), `de`, `es`, `fr`, `pt-BR`, `zh-Hans`, `ja`, `ru`, `tr`, `it`, `ko`, `pl`. Right-to-left
codes: `ar`. A language is shipped when both its frontend translation and its backend file exist.

- Preferences: `"language": "<code>"`. A code that isn't shipped is kept as sent and treated as absent.
- A brand may set a host language; `/brand.js` gives it as `window.imapioHostLanguage = "<code>" | null`
  ([pages-and-branding.md](pages-and-branding.md#brand-script)).

### Choosing the language

`choose(preference, hostLanguage, browserLanguages) → code`. The first that applies:

1. `preference` if shipped;
2. `hostLanguage` if shipped;
3. the first of `browserLanguages` that matches a shipped code exactly (case-insensitive), else by primary subtag,
   using these aliases: `pt` → `pt-BR`; `zh`, `zh-CN`, `zh-SG`, `zh-Hans-*` → `zh-Hans`;
4. `en`.

For system mail, `browserLanguages` is always empty.

### Test vectors: language choice

| # | preference | host | browser | → |
|---|---|---|---|---|
| 1 | `de` | `ar` | `fr` | `de` |
| 2 | — | `ar` | `de-DE` | `ar` |
| 3 | — | — | `de-AT, en` | `de` |
| 4 | — | — | `pt-PT` | `pt-BR` |
| 5 | — | — | `zh-TW, ja` | `ja` |
| 6 | — | — | `zh-CN` | `zh-Hans` |
| 7 | — | — | `nl, sv` | `en` |
| 8 | `xx` | — | `es-MX` | `es` |
| 9 | — | `xx` | — | `en` |
| 10 | — | — | `AR-eg` | `ar` |

### Test vectors: plural forms

A plural phrase has `key_<category>` for each category `Intl.PluralRules(code)` (CLDR) gives. Both sides pick the
category with CLDR rules; the backend uses the same rules for the codes above.

| code | n → category |
|---|---|
| `en`, `de`, `es`, `it` | 1 → one; 0, 2, 5 → other |
| `fr`, `pt-BR` | 0, 1 → one; 2 → other |
| `fr`, `es`, `it`, `pt-BR` | also 1,000,000 → many |
| `ar` | 0 → zero; 1 → one; 2 → two; 3, 10 → few; 11, 99 → many; 100, 102 → other |
| `ru` | 1, 21 → one; 2, 4, 22 → few; 5, 11, 12 → many |
| `pl` | 1 → one; 2, 4, 22 → few; 5, 12, 21 → many |
| `tr` | 1 → one; 2 → other |
| `zh-Hans`, `ja`, `ko` | 0, 1, 2 → other |

### System mail

| email | language from |
|---|---|
| reset, confirmation, verification code, reset notice | the person: the choice above with their preference and their address's brand |
| invitation | the invited domain's brand language, else the inviting administrator's preference, else `en` (the reader isn't the administrator, so the domain comes first) |
| acceptance | the choice above with the inviting administrator's preference, no host |

### Test vectors: system mail language

- **Reset**: a person with `de` gets a German reset.
- **Arabic default**: a person with no preference at an address whose brand is `ar` gets Arabic, with `dir="rtl"` in
  the HTML.
- **Invitation**: an administrator with `de` inviting to a domain whose brand is `ar` sends an Arabic invitation. The
  same administrator inviting to a domain with no brand language sends German.

### Error text

The app shows `errors.<error code>` from the active language when it has one, else the response's `message`. Responses
themselves don't change with the language.
