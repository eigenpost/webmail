# Eigenpost webmail architecture notes

How each area works and the traps in it, one section per area. Read the section for an area before changing
it. The REST API the backend and frontend share is described in [api/](api/README.md).

## Message list

The list (`frontend/src/components/message-list/`) runs on one reducer (`list-state.ts`) and loads more
through an IntersectionObserver as it scrolls. Keep state changes going through the reducer; don't write
back a list read before an `await`.

**Don't use `useEffectEvent` in a `forwardRef` component.** In React 19.2.8 its function is only refreshed
for plain function components, so inside `forwardRef` it keeps the first render's props forever (this once
left the list stuck on "Loading messages…"). Data that belongs to a request carries what it was requested
for (`useMessages`' `dataFor`), and effects compare that instead of reading "current" props.

**A message is its folder plus its UID.** Rows, selection, the open message, Prev/Next and Undo carry
`{folder, uid, uidValidity}`, keyed by `rowKey(folder, uid)`; never compare bare UIDs. Every action sends
the folder's `uidValidity`, and a 409 `uid_validity_changed` reloads the list (or re-runs the search). The
mailbox is keyed by account, so switching account remounts it instead of resetting state piece by piece.

## Connection health

Each account's health lives in the IMAP pool (`imap/pool/health.go`): a server-caused failure marks it
unreachable and requests then fail at once with 502 `imap_unavailable`; only a reply from the server to an
attempt made during the outage ends it. While a mailbox is open the hub probes every 30 s
(`live/prober.go`), and a command silent for 5 s starts an early probe (`imap/pool/probe.go`). Streams send
a `server` event with the state at start and on every change. The frontend's one `ConnectionBanner` (on the
shared `ui/notice.tsx`) pushes the app down via `--app-top-offset`; use `h-app`/`min-h-app` instead of
`h-svh` for full-height screens.

## Telling the user something

Report the result of an action with `useNotify()` (`context/notify-context.ts`): one bottom message at a
time, tones danger/warning/success/neutral, optional action (Undo, Retry); it returns a close function.
Errors inside an open dialog, form field errors, loading and empty states, and anything the user must read
or copy in place (recovery codes, the 2FA secret) stay inline. No green message for a result the user can
already see. Conditions (offline, server down) belong to the top `ConnectionBanner`, not to `notify()`.

## Layout by width

`useLayoutMode()` (`hooks/use-layout-mode.ts`) gives `phone` (< 768), `tablet` (768–1023) or `desktop`
(≥ 1024); use it only to decide *what* renders, and Tailwind breakpoints or container queries for sizing.
Below 1024 one pane shows at a time (list, message or compose) and the hidden one stays mounted
(`invisible` + `inert`, never `display: none`, so the list keeps its scroll). Opening a message or compose
there pushes a history entry (`state.pane`); Back and the browser's back pop it. Phones reach folders
through the sidebar sheet from the Menu button. Toolbars fold extra actions into More by their own pane's
width (`@container`), never the viewport; each action is defined once. On coarse pointers targets are
44 px (`pointer-coarse:` in `ui/button.tsx`/`ui/checkbox.tsx`). Tests set widths with
`test-utils/match-media.ts`; the default jsdom stub matches nothing, i.e. phone.

## Sign-in and the operator config

People sign in with email and password only. The operator's YAML file (`EIGENPOST_CONFIG`;
`backend/eigenpost.example.yaml`, dev `backend/eigenpost.dev.yaml`) is read **once at start**; edits apply on
restart, and an invalid file stops start-up. It holds the sign-in and add-account allow/block lists
(domains or addresses, `*` wildcards, block wins, empty allow = open), mail servers per domain plus a
default, `limits` (0 = off, warned) and `trustProxy`. Edit it with
`make domain-add|domain-remove|allow|block|unlist|access` (`PROD=1` for production), which run
`eigenpost config` and restart the backend. Servers come from a matching `servers` entry, then `default`,
then discovery (`internal/discovery`); a `servers` entry overrides an account's stored settings, so moving
a domain to another mail server is a config edit. Lists are checked before any lookup or connection and on
every authenticated request. Session tokens are stored only as SHA-256 hashes, and changing 2FA needs a
code (or the password to turn it on), not just a session.

**Every connection to a host not named in the config goes through the guarded dialer** (no
private/loopback addresses); keep it that way for any new protocol code. 5xx bodies carry generic messages;
details go to the log only.

Production runs `compose.prod.yaml` and the images from `docker/`; the [hosting guide](hosting/) covers
setting it up. The backend image carries the built frontend and serves it itself (`internal/web`,
`EIGENPOST_WEB_DIR`) on one loopback port behind the server's own proxy; the bundled Caddy
(`COMPOSE_PROFILES=caddy`) only adds HTTPS on a bare server. All screens use the dashboard's shadcn look
([`frontend/DESIGN.md`](../frontend/DESIGN.md)).

## Reading mail

Never download a whole message to show it. The pane reads `GET .../structure` (headers and parts with roles
text/html/inline/attachment; the list's paperclip uses the same backend role rule), then fetches the body
part and the `cid:` images it references through `parts/{path}`, which the backend decodes while
streaming. `parts/-` (the whole message) is only for "Download original", "View raw source" and drafts.

HTML is safe in two layers: `lib/sanitize-mail.ts` moves every remote reference aside and removes anything
executable, and the frame's CSP forbids remote loads until "Load images" (per message) or a trusted sender
(`/api/v1/trusted-senders`, per user). Embedded images are `data:` URLs. Mail frames get
`allow-same-origin` so the app can measure them, and never `allow-scripts`.

Mail laid out at a fixed width (a 600 or 742 px table, often kept by a forward) reflows as in Gmail's app:
the sanitizer turns a width of 320 px or more on a box into its `max-width`, and drops it on a cell. A
`max-width` rule alone can't do it, since a table keeps the width it is given. Whatever is still wider than
the frame is scaled down with CSS `zoom` as a last resort.

Attachments open in a tab only for safe types; HTML, SVG and anything unknown are downloaded, never shown
under Eigenpost's origin. Text parts decode through `decodePartText` (`lib/mime.ts`), never a bare
`TextDecoder` label: browsers read `iso-8859-1` as windows-1252.

## Reply and forward

Every reply and forward sends `inReplyTo`/`references` (the backend validates and trims them) so it
threads in other mail apps, and `origin {folder, uid, uidValidity, action}` so the original is marked
`\Answered`/`$Forwarded` after delivery (best effort, read back; never fails the send). Recipients,
subjects, the attribution line and the conversation chain come only from `lib/reply.ts`; "own addresses"
are every account's `address` (fallback `imapUsername`), because a `username: localpart` server logs in as
`alice`, so the login alone isn't an address. Forward as attachment sends `attachOriginal`, which the
backend streams from IMAP into the message (and into drafts); the browser never downloads the original for
it.

## Mail design

The only brand inputs are the `--brand`/`--brand-foreground` pair in `index.css` (always set together,
≥ 4.5:1) and `lib/brand.ts` (`name`, optional `logoUrl`, shown through `BrandLogo` and used as the tab
icon); the default stays black and white. Contrast minimums: muted text 4.5:1 on every surface, focus rings
3:1 using the full `ring` colour, never `ring/50`; the measurements are in
[`frontend/DESIGN.md`](../frontend/DESIGN.md). Folder names on screen go through `folderDisplayName` (the
server name stays the key). Every displayed time goes through `lib/format-date.ts`, which takes an optional
`Clock` for a 12/24-hour setting; don't format times elsewhere.

Selection has no clear button: select-all ticks everything, unticking clears every selection. While rows
are ticked the selection owns the actions: the open message's toolbar keeps only navigation and the reply
group. The message fills the pane like Gmail (an HTML mail centres itself; there is no reading column of
our own; plain text keeps 72ch). A list whose loaded rows are all removed reloads from its first page.

`prefers-reduced-motion` stops all motion (`index.css`). Animate with `transform`, `opacity` or
`clip-path`, never layout properties (width, height, top, left), so nothing is laid out per frame; the
compose tiles' FLIP motion in `hooks/use-tile-motion.ts` follows the same rule.

## Settings and preferences

Each person's choices live in one JSON document per Eigenpost user (`user_preferences`,
`GET/PATCH /api/v1/preferences`; PATCH merges, `null` removes, unknown fields are kept, 4 KiB, known fields
validated on both sides as described in [api/preferences.md](api/preferences.md)). The frontend keeps a
local copy (`imapio-preferences`: `prefs`, `pending`, `owner`) for the first paint (`index.html` sets
theme, density, text size, contrast and motion before React) and for changes made offline; a person's own
pending changes win at sign-in, a signed-out choice only fills gaps, another user's is dropped; saves retry
after 5/15/60 s even while Eigenpost is marked down. Read options with `usePreferences()` /
`usePreference(field)`; each default is the behaviour from before the option existed.

Every screen and selection is in the URL (`/settings/:page`, `/mail/:folder/:uid`, `?q=`); compose and
dialogs are not. The router runs without transitions so keys and typing land on the screen the URL shows.

Keyboard: J/K move, single keys work anywhere on the mail screen and act on the open message (else the
focused row), Esc closes the topmost thing, Z undoes, Shift + / lists them; arrows only move list focus. An
Undo pressed while its move is still in flight waits for it, and the notice closes only once the message is
back (Retry on failure).

The resize handle is `ui/resize-handle.tsx` (a WAI-ARIA splitter; it disables iframe pointer events while
dragging). Hard-reload before any hands-on browser check: hot reload can leave a page half on old code.

### The Settings screen

Eight pages hold what is the person's on every account (General, Reading, Writing, Notifications,
Calendar, Contacts, Security and devices, Assistants when the operator has them on), then one page per
account (`/settings/accounts/:id`): a summary, one row per thing with its state now (Auto-reply · Off,
Filters · 3), each opening the account's own page (`/settings/accounts/:id/:page`: auto-reply, filters,
junk, folders, notifications). The states load when the page opens; an unreachable server says so on its
rows. A list beside the page (on a phone, the first screen) leads to all of them; "Find a setting" above
it searches `lib/settings-index.ts`, where every row takes its name, so what is found is what the page
says, and opens the page at the row (`#setting-<id>`, `hooks/use-found.ts`). The addresses of the pages
Settings had before forward to where their settings went (`MOVED_PAGES`, `MOVED_TO_ACCOUNT`).

Every page is built from `components/settings/rows.tsx`: groups with a heading and hairlines between rows;
a row is its label left and its control right, under the label where both don't fit. On or off is a
switch, two or three short choices are segments, more or longer ones a menu. A description only where the
label can't say it. Changes save at once, except Auto-reply's text and a filter being edited.

## Rich compose

Compose is TipTap (`components/compose/rich-editor.tsx`, loaded lazily); the editor schema is the safety
boundary (paragraphs, marks, lists, quotes, http/https/mailto links, `data:` PNG/JPEG/GIF pictures). Every
formatted message is HTML plus a text part from `lib/html-to-text.ts`; Settings → Actions → Compose format
`plain` sends text only. An HTML reply or forward shows the original in a framed, read-only quote node and
sends it as `blockquote.imapio-quote type=cite`; its `cid:` pictures and any `data:` picture in the body go
out as inline parts (`contentId`, `multipart/related`).

Drafts autosave (`hooks/use-draft-autosave.ts`: 3 s debounce, 30 s cap, one save in flight, a 409 saves as
new) and reopen from Drafts through `lib/draft-loader.ts`; kept attachments travel by part path
(`keepAttachments`) and are never re-uploaded.

Signatures are named per Eigenpost user (`/api/v1/signatures`); each account has a default for new messages
and one for replies. Compose's Signature menu swaps the `signature` node, and changing From swaps to the
new account's default unless the person picked or edited one. Recipient suggestions come from the account's
recent ENVELOPEs (`.../correspondents`, cached 10 min).

On desktop up to three composes tile with the message (`lib/tiling.ts`: the first goes below the open
message, later ones dwindle; drag with a ghost, resize handles, FLIP motion in `hooks/use-tile-motion.ts`);
below 1024 px compose fills the pane. The editor reports each live instance through `onReady` (StrictMode
destroys the first), so keep editor commands on that ref.

## Conversation view

With Settings → Reading → Conversations on (the default), the list shows one row per conversation and the
pane its messages, newest first; Drafts, Trash and Spam always stay per message, and off is the plain list.
The backend links messages by `Message-ID`, `In-Reply-To` and `References` only (never subjects) in
`internal/conversation/`, over an in-memory index per account and folder (`api/conversations_handlers.go`:
the newest 2,000 of the folder and of Sent, grown by 500 as the list pages, updated incrementally, dropped
after 10 minutes). Servers whose `HEADER.FIELDS` fetch returns nothing (Greenmail) are detected once per
server with a one-message probe (`imap.ServerQuirks`, shared by the pool's sessions) and read whole
headers instead, still never bodies. A row's actions expand to its members: moves take the members in the
folder being read (Sent copies stay), read and flag take all.

**One layout.** A message read alone is a conversation of one, drawn by the same view
(`conversation-view.tsx`): every open message is the single message's header, a hairline and its body, with
no cards or boxes. The newest and the unread start open; the rest are the same header line with a preview
where the recipients sit, and open in place. Past four messages, those between the second and the last fold
into one "N earlier messages" line. Each open message has its own Reply, Reply all and Forward, the newest
at the top; the pane bar acts on the whole conversation. A reply's trailing quote hides when its parent is
a member (`lib/quoted-history.ts`).

**Dark mode.** HTML whose only colours are a mail app's defaults (`setsColours`: black or grey text, white
backgrounds, link colours) loses them and draws in the theme; mail with its own
`prefers-color-scheme: dark` rules gets a dark frame and uses them. Other designed mail is recoloured in
its frame by `lib/mail-colours.ts`. It reads the browser's computed colours, so stylesheets, `bgcolor` and
`<font color>` are all covered, maps each colour on its own as Gmail's app does, and checks every text
colour for 4.5:1 contrast. The frame stays hidden until it is done; the document itself stays as sent, so
printing keeps the sender's colours. Keeping designed mail on a white page instead looks broken on every
Outlook and Gmail message that sets a single colour.

`make seed ONLY=colours` adds Outlook, Gmail, newsletter and notice samples for checking it.
`make seed ONLY=022` adds the test threads without reseeding everything.

## Auto-reply, spam and bulk actions

The auto-reply is a Sieve vacation rule the mail server runs, so it answers while Eigenpost is closed; Eigenpost
only writes it. It's one marked block (`# imapio:auto-reply`, `internal/sieve/autoreply.go`) in the
account's active script: the script routes hide it from the editor, re-insert it on save and move it on
activate, and off keeps the text under `if false`. Markers count only outside quoted strings. The mail
screen's line (`auto-reply-notice.tsx`) only reminds: Settings opens the section, Dismiss hides it until a
refresh. Dev mail for Greenmail's test user never runs Sieve; the dev mox mailbox (mox@localhost) does: its
ManageSieve is on mox:4190 and mail sent to mox:1025 is filtered and answered, the reply landing back in its
own inbox (mox's local mode delivers everything locally). `make test-integration` runs the same cases on
Dovecot (LMTP in, replies counted in Mailpit) and on mox (SMTP in, replies read over IMAP). The bundled
server offers filters and auto-reply only when the operator file's `bundled.sieve` names its ManageSieve;
the install's mox enables it. The API is in
[api/filters-and-auto-reply.md](api/filters-and-auto-reply.md).

Spam and Not spam are bulk actions (keywords where allowed, then a move); the junk-role folder shows as
Spam. Delete all and Empty work from a snapshot (`uidValidity`, `uidNext`), so mail arriving meanwhile
survives; Undo of a move to Trash uses `move-uids`. Mark as read is a switch plus a delay in seconds
(`markRead`, `markReadSeconds`), counted from when the body has loaded.

Error bodies never name a mail server (`api/public_errors.go`); any 5xx is generic
([api/errors.md](api/errors.md)). `make seed ONLY=023` adds Spam mail and 5,000 messages in Bulk.

## Local mail cache

Mail seen in the browser stays there, so opening it again asks the server nothing (`lib/mail-cache/`). One
IndexedDB database per Eigenpost user, disposable: every access goes through `withCache`/`readCache`
(`db.ts`), so a failure, a browser without IndexedDB or a read over 1 s is a miss and never shows. Structure
and parts never change for folder + UIDVALIDITY + UID, so a hit needs no check (`read-through.ts`);
folders, first-page rows and conversations paint from the cache, then the server's answer replaces them.
Attachments, `parts/-` and parts over 1 MB are never kept; past 500 MB the oldest-read messages go. Every
`imapio-cache-*` database is deleted when a session ends. "Keep mail on this device" (Settings → Reading)
is per device in `localStorage`, not a synced preference.

Background work gives way to the person: requests through `authorizedFetch` count as asking,
`background: true` ones don't (`request-activity.ts`). A first page fetches its newest 20 messages ahead,
2 at a time (`prefetch.ts`), then Sent, Drafts, Archive, Spam and Trash get their first pages, one at a
time (`warm-folders.ts`); only GETs and Peek, so nothing is marked read. Measure with a production build:
dev is 3–4 times slower.

**The page's CSP.** Production's page has a CSP (`internal/web`, set by the backend): scripts and requests
only to Eigenpost, so no inline script (the pre-paint script is `public/theme-init.js`). It allows a worker and
a manifest from Eigenpost only. The dev server sends none, so check new third-party scripts, workers or
request hosts against it. Mail frames inherit it, which is why `img-src`, `style-src` and `font-src` stay
open for "Load images"; the frame's own CSP blocks them until then. Playwright's `wait_for_function` needs
`eval` and fails under it; poll with `evaluate`.

## Client address at the mail server

Without this the mail server sees every Eigenpost user as the backend, so one ban locks out everyone. A
`servers[]`/`default` entry with `proxyProtocol: true` makes every connection to its hosts start with a
PROXY protocol v2 header (`internal/proxyproto`, added in `dialPolicy`, the one place dialers are chosen).
The address comes from `ClientIP` through the request context (`api.WithClientAddress`); a context with no
client, such as the pool's background work and live watches, sends LOCAL. A host named both with and
without it stops start-up. The mail server trusts `EIGENPOST_SUBNET` and then refuses connections without the
header, so both sides switch together (see the [hosting guide](hosting/)). On Stalwart, bans show in its
`BlockedIp` list, since its default log level shows no auth events. CalDAV gets no PROXY header (its
connections are shared across users): to the same hosts it sends `X-Forwarded-For` with the visitor's address,
and none without a visitor (`internal/calendar/client_name.go`). Every CalDAV request says
`User-Agent: Eigenpost webmail/<version>`; the version is baked in at build (`internal/version`).

## Account access

Three layers, so other mail servers and other ways of starting things can be added without touching the
rest:

- **Core** (`internal/auth`): recovery addresses, one-use links, reset and invitation rules. Knows nothing
  about any particular mail server.
- **Adapters** (`internal/mailadmin`, chosen per domain by `manage` in the operator file): what one kind of
  mail server can do. A new kind is a new adapter and one case in `cmd/server/account_access.go`. Stalwart
  is the only one so far.
- **Triggers**: how an invitation starts. `eigenpost invite` and Settings today, each a thin caller of the
  same service; an operator API for a server dashboard would be a third.

The API is in [api/accounts.md](api/accounts.md).

Traps:

- On Stalwart 0.16 **any credential with `sysAccountUpdate` can take over the administrator**, so Eigenpost
  holds none. A reset uses the person's stored password; invitations use a key that can only create. Before
  using either, `HasAccountPower` asks for an update of an account that doesn't exist: nothing changes, and
  only `forbidden` passes.
- A wrong password sent to Stalwart's JMAP counts against the caller's address, so passwords are tried over
  IMAP first, which states the client's address.
- A domain with its own `webmail` signs in only there, decided by the address's domain and the request's
  host after the sign-in limit and before any password. An administrator is let through anywhere after a
  lookup, which tells an administrator's address apart at a client's address; that is accepted, since the
  other order would reveal when a client's password is right. `signIn: any` is ignored with a warning.
  Links are never built from the request.
- Invitations: any administrator invites for any domain in the list's `domains`, from any address; the link
  uses the invited domain's address. Accepting mails the inviter, if they're still an administrator.
- Every action needing verification goes through `verify-dialog.tsx`: verify, then the action, in one
  modal. Verifying gives a grant for one person and one action, once, for 5 minutes, held in memory. An
  emailed code goes only to the confirmed recovery address, never the mailbox, which a stolen session can
  read.
- Security notices go to the recovery address, else the mailbox, and a changed recovery address tells the
  old one. Whoever makes a change sends its notice: two-factor is Eigenpost's own, while password and recovery
  notices move to the mail server once it can send them.
- Features that can't be used stay visible with the reason. Administrator-only screens stay hidden from
  others.
- Set-password links (bundled mox only) are a fourth link kind, `set_password`: the administrator sends one to
  an outside address and never sees the password. Using it calls mox's `SetPassword` through the admin
  interface, never signs in and keeps no copy; whoever holds that mailbox in Eigenpost is signed out, so the
  next sign-in stores the new password. The link is spent only after mox took the password, so a mail server
  that didn't answer leaves it usable.
- System mailboxes and send keys live in Eigenpost's build of mox: a system account refuses every sign-in,
  and sends only with a send key (`epsk_…`, stored hashed by mox, shown once). The webmail only switches them
  and lists keys through the admin interface; an upstream mox answers an unknown function, which becomes
  `409 not_supported`.

## Branding

A `servers` entry's `brand` is read at start. `/brand.js`, chosen by the request's host, runs before the
page paints, and it owns applying a brand: the app calls its `eigenpostApplyBrand` too. The session response
carries the primary account's brand, but the host's brand wins wherever it has one: the person's is shown
and kept under `imapio-brand` (so a reload doesn't flash) only at an address without a brand, and a branded
address removes it. Storage is per origin, so one address's brand never reaches another. Sign-out removes
it. System mail takes the name from `SystemMessage.Account`, the address the mail is about, because it
often goes to a recovery address on another domain.

## Contacts

An address book per person behind one interface (`internal/contacts`): the mail server's over CardDAV when
the servers entry names one, else a `contacts` table. Each contact is its whole vCard, so fields Eigenpost
doesn't show survive an edit. Requests carry only the user's id, so the source loads the user before
choosing. Compose lists contacts before recent correspondents. A contact's remote images load only when
`senderVerified`: the first `Authentication-Results` with a `Received` above it and the server's own name.
Stalwart writes its `Received` and verdict above everything the sender wrote, keeps forged verdicts below
them, and writes none for mail between its own mailboxes (checked on 0.16.14).

## Header actions

Each part of a message header does one thing: the sender's name opens the person's card
(`person-menu.tsx`), the recipients line opens the details, and a chevron collapses a card only in a
conversation of several. The card shows the name and address in full, what the contacts know, and the same
actions as the person menu, which a right-click opens. The details list one person a line, and each name
there opens the same card. The card and the menu mount only while open, so contacts load when someone
looks, and the header renders without those providers in tests. Clicking the compose title bar does
nothing; dragging it still moves the tile.

A draft or a reply opens in one compose at most. Each compose remembers every UID its draft has had
(`draftUids`), because a Drafts row can still show the one from before the last autosave. Reply, Reply
all, Forward and Forward as attachment set `openedAs` with the message's `origin`; the same button on the
same message brings that compose back instead of opening a second. A reply and a forward of one message
are different emails, so both may be open.

## Right-click menus

`ActionMenu` (`action-menu.tsx`) wraps an element in Base UI's ContextMenu and lists its actions in groups;
Move-like pickers are submenus. It opens at the pointer, on a long press on touch, and on Shift+F10 or the
context-menu key. Inside a trigger the browser's own menu never opens, so wrap the element alone: never a
text field, a compose body or the mail's content. The innermost menu wins; the person menu stops the event
itself. A menu needs two or more actions that already exist elsewhere, or there is none. Message rows keep
their own menu, because their long press selects. Folder actions and their dialogs are shared by the
sidebar and Settings through `useFolderDialogs`.

A message row's menu leads with Reply, Reply all and Forward. Choosing one opens the row, and the reading
view starts compose in an effect once that message (or a conversation's newest open card) has loaded; the
load is reported before the view re-renders as ready, so the mailbox can't start it itself. A right-click
on ticked rows offers the selection bar's actions. Move to and Copy to are both folder submenus
(`use-copy-to.ts`).

### Drafts are kept only with content

The autosave asks compose `keep()` before every save: a recipient, a subject, an attachment, or body text
beyond the signature and quote it started with. Without one nothing is saved, and a draft this compose
made earlier is deleted, so opening, touching and closing compose leaves no empty draft. A draft reopened
from Drafts is never deleted for being empty.

## Pane bars

Every pane on the mail screen starts with a bar of `h-pane-bar` (`--pane-bar` in `index.css`: 48 px, 40
compact, 56 on touch) whose `border-b` is its only line, so the lines run straight across the sidebar, list
and message. What grows sits below the line: the list's search and banners (`notices` on `MessageList`),
the subject. The reading pane has no border of its own until it becomes a tile; a clear one would push its
bar 1 px lower. The subject scrolls with the message, so a conversation skips its opening scroll when the
card to show is already the first.

## Folder actions and dragging

**Mark all as read** (`use-mark-all-read.ts`) is one folder action like Delete all: the folder's `uidNext`
is the line, so new mail stays unread, and the reply's UID ranges are what Undo marks unread through
`flags-uids`. The sidebar's menu runs it through the list's handle, so the rows shown follow; Settings runs
it alone. In the header it shows, labelled, only while the folder has unread mail, and not in Trash or
Spam; the folder menu always has it. **Delete forever…** for ticked rows is the bulk `permanent_delete`,
Trash only, asked first.

**Mark as unread** from the open message or conversation means "later": the mailbox closes it and focuses
its row once the list has it (it may be reloading), giving up after 3 s.

**Dragging** uses the browser's drag and drop (`lib/drag.ts`). A row sets `draggable` only after a mouse or
pen press, so touch keeps long press. The list keeps what is dragged (the ticked rows if the drag began on
one); the sidebar asks `canDropOn` while over a folder and `dropOn` runs that folder's own action: Trash is
Delete, Spam is Report spam, Archive is Archive, else Move. The person's own folders drag into order too,
and Move up and Move down in their menu do the same. The order is a preference per account
(`folderOrder:<id>`, `use-folder-order.ts`) applied by `sortFolders` after the special folders.

**A missing folder is made.** Archive, Delete and Report spam show on every account once its folders are
known. The first use without that folder calls `special-folders/{role}` (`use-ensure-folder.ts`); the
engine's `EnsureSpecialFolder` makes `Archive`, `Trash` or `Junk`, with its special use where the server
allows, the folder list refetches, and the action runs on the returned name, so Undo knows where the mail
went. A pending delete confirm keeps its Trash name for the same reason. An action that means nothing where
it is (Mark as unread in Sent) stays hidden.

The folder API is in [api/folders-and-search.md](api/folders-and-search.md); message actions in
[api/messages.md](api/messages.md).

## New-mail notifications

One stream per browser, `GET /api/v1/notifications/events`, across every account. The server's notifier
(`internal/live/notifier.go`, one per user with an open stream) rides each account's Inbox watch, shared
with the screen and evicted last, and checks other chosen folders with a STATUS round every 30 s; it decides
what notifies (new, unread, not from any of the person's addresses, never Spam, Trash, Sent or Drafts) and
sends `arrived` and `counts`. Preference and account changes reach it through `api.AfterChange`. The stream
is described in [api/live-and-notifications.md](api/live-and-notifications.md).

In the browser one tab holds the Web Lock `eigenpost-notifier` and the stream (`hooks/use-notifier.ts`); the
others get the total, focus and banners over the BroadcastChannel of the same name. Two switches,
`notifySystem` and `notifyBanner`, and one `notifyDetail` (full, sender, none) for every account decide
what shows (with neither switch on, only the tab's count); only the folders are per account. Only
`notifySystem` needs the browser's permission, so only it asks.

Traps:

- Headless browsers always report focus, so notifications never show there; tests override
  `Document.prototype.hasFocus`.
- A banner is held while no Eigenpost tab has focus and shown in the tab the person returns to, so it doesn't
  time out unseen. Held banners go if the holder tab closes meanwhile.
- With notifications off there's no stream: the tab shows the open account's Inbox unread, which the mail
  screen feeds to `lib/tab-badge.ts`.
- The first `counts` after connecting replaces the browser's map; mail that arrived while no stream was
  open shows in the counts, never as a late notification.

## Languages and direction

- **Text lives in catalogs, not code.** The app's words are in
  `frontend/src/i18n/locales/<code>/<area>.json` (areas: auth, shell, list, reading, compose, settings,
  notices, common); system mail's in `backend/internal/i18n/locales/<code>.json`. Same format on both sides
  (i18next JSON v4: `{{placeholders}}`, `key_<plural form>`), no shared files. `t()` keys are typed from the
  English files listed in `i18n/keys.ts`: a new English area file needs its line there. A phrase missing in
  a language falls back to English.
- **A language is only its files.** Both sides discover languages from the folders; there is no list.
  `pnpm i18n:check` and `go run ./cmd/i18ncheck` fail on unknown keys, placeholder drift and unused plural
  forms, and list what's missing. How to add one: [translating.md](translating.md).
- **Choosing.** The person's `language` preference, else the address's brand `language`, else the browser,
  else English; the test vectors are in [api/preferences.md](api/preferences.md). `/brand.js` sets
  `<html lang dir>` from the device's preferences copy before the app starts, so Arabic never paints left to
  right first. Settings has no "Default" entry: it shows the language in use until one is picked.
- **Right to left.** Layout classes are logical (`ms-`, `pe-`, `start-`, `text-start`, `border-e`…); a lint
  rule (`scripts/oxlint-logical-classes.ts`) rejects physical ones. Icons that point mirror with
  `rtl:-scale-x-100`. JS positioning (resize handles, the tiled compose layout) reads the direction.
- **Mail keeps its own direction.** Subjects, names, snippets and plain bodies get `dir="auto"`; names
  inside an app sentence sit in `<bdi>`. List and header text also gets `bidi-start` so it lines up with
  the interface's side. The HTML mail frame gets no `dir` from the app. The editor shows each paragraph in
  its own direction without writing `dir` into the HTML that is sent.
- **Traps.** `cn()` (tailwind-merge) drops a custom utility named `text-*` next to a text colour: hence
  `bidi-start`. Chrome only knows `text-align: -webkit-match-parent`. Plain functions that call `t()`
  (folder names, list helpers) refresh when their screen re-renders, which a language change in Settings
  always causes. Arabic's font loads only for Arabic, before the switch. The "Undo" notice label must stay
  `notices.undo`: the Z shortcut matches it.

## Addresses, drags and tiles

- **Mail addresses carry no account.** `/mail/<folder>[/<uid>]` (`lib/mail-route.ts`). The account is the
  tab's: `lib/tab-account.ts` keeps it in `sessionStorage` (inherited by tabs opened from this one) and the
  device's last-used in `localStorage`. `MailEntry` in `App.tsx` is the one place that fetches the account
  list; it replaces a uid that isn't a number with the folder's address and settles the tab's account
  before `Mailbox` renders. UIDVALIDITY isn't in the address: the open message's is remembered per tab, so a reload of
  a live tab still catches a rebuilt folder.
- **Switching accounts** goes through the session's `setActiveAccountId`, which also remembers it.
  Notifications for another account switch the tab first.
- **Every drag can end.** `lib/drag-cancel.ts` `whileDragging(cancel)`: Esc, window blur, the page hiding
  or a lost pointer cancel once. Native drags (rows, folders) reset the app state `dragend` would have;
  pointer drags (tiles) must call the returned `stop()` on `pointerup` before releasing capture, or
  `lostpointercapture` cancels the drop. The folder list also clears drop highlights left by a message drag
  it never heard end.
- **Unavailable, not hidden.** `components/unavailable.tsx` shows a control disabled with its reason;
  `MenuAction`, the pane toolbar and the list's menus take an `unavailableReason`. A menu whose items are
  all disabled still opens when they carry reasons. Permission-hidden items (administrator) stay hidden.
- **One scrollbar look.** A single rule in `index.css` themes every scrollbar (`--scroll-thumb` per theme;
  `::-webkit-scrollbar` only where `scrollbar-color` is missing). The message list scrolls a plain element,
  not a scroll area. Mail content keeps its own.
- **Tiles.** Messages dropped from the list on the reading area become tiles beside compose tiles, at most
  `MAX_TILES` (4) of any kind (`lib/tiling.ts`). The address names the focused message tile.

## Installable app

The app installs from the browser and opens offline.

- **The worker** (`src/sw/sw.ts`, rules in `sw/routes.ts`) keeps only the app's own files, never mail:
  - page loads go to the network first, and fall back to the stored `index.html`;
  - `/assets/*` come from the store first, and so do icons and logos;
  - `/brand.js` goes to the network first and keeps its last answer;
  - `/api` and the manifest are never touched.
- **Built and registered only in production.** A Vite plugin builds the worker into `dist/sw.js`, with the
  built file list and a version made from it. It's registered only in production builds
  (`lib/sw-register.ts`), so dev has no worker; check it on the production image.
- **Updates wait for the person.** A new version installs and waits. "Update available" saves open drafts,
  then lets it take over and reloads. Old stores go when it takes over, and until then an old tab still
  loads its lazy chunks from them.
- **Per-address manifest and icons.** The manifest, `/brand/icon/{hash}` and `/apple-touch-icon.png` come
  from `internal/brand`, chosen by host like `/brand.js`. A brand's optional `icon` is a square PNG; without
  one, the icons are Eigenpost's from `public/icons/`.
- **Opening offline.** A successful session check writes `imapio-offline-session` (ids and flags, only
  while "Keep mail on this device" is on). When the check gets no answer, that record opens the app
  `authenticated` with `offline: true`, painting from the mail cache, which also keeps the account list in
  its `meta` store. Going online, or the tab coming into view, checks again. Signing out or turning
  keep-mail off removes the record.

Traps:

- `sw.js` and the manifest are `no-store`: a proxy that caches by file extension would otherwise keep an
  old worker or another address's manifest.
- The worker's update check also runs when a tab comes back into view, at most once an hour, because an
  installed app can stay open for days.

## Web Push

New-mail notifications with Eigenpost closed. The API is in
[api/live-and-notifications.md](api/live-and-notifications.md).

- **Watching.** The push manager (`internal/push/manager.go`) holds a notification stream of its own from
  `Hub.Notifications` for every user with a push device. That keeps the new-mail notifier, and so its
  watching, running with every tab closed. Its `arrived` events become pushes and its `counts` give the
  badge. The folders, own addresses, `\Seen` and burst rules are the notifier's, unchanged.
- **Resuming.** A notifier started with `NotifyChoices.Resume` reads what arrived since the saved UIDNEXT,
  at most the newest 200, so a restart loses nothing. The progress hook saves each folder's position
  (`push_folder_state`) at most once a minute, for watched users only.
- **Delivery.** `webpush-go` encrypts (RFC 8291 `aes128gcm`) and signs (RFC 8292 VAPID), with one key pair
  per install in `push_keys`, sealed by the keyset. Eigenpost's own HTTP client sends it, and only to known
  push services: `CheckEndpoint` runs before every send as well as at subscription. The library appends its
  padding to the slice it's given, so the payload is passed with its capacity capped (one payload goes to
  several devices). A 404 or 410 deletes the device.
- **Devices.** A device belongs to the session that subscribed it (`push_devices.session_id` →
  `sessions.token_hash`, cascading), so every way a session ends removes it.
- **The text.** It's built on the server in the person's language and `notifyDetail`. The worker has no
  translations.
- **The worker** (`sw/sw.ts`, pure rules in `sw/push-decision.ts`) shows nothing when a window is in front,
  except on Apple, where every push must show. A tap hands the message to the app through IndexedDB
  (`lib/push-target.ts`), never the address.
- **One notification per message.** A device with push on gets system notifications only from push; the
  page keeps banners and the tab count.
- **A refused password.** It sends one "Sign in again" push (`push_reauth_notices`), cleared when the
  account works again.

Traps:

- The worker can't call the API (the bearer token lives in the page). After `pushsubscriptionchange`, the
  next app start's `syncPushDevice` sends the new subscription.
- iOS allows push only in the installed app, and permission only from a tap.
- `push: false` in the operator file turns everything off; devices stay in the table, unused.

## Scheduled send

A message can be scheduled to go out later. The API is in
[api/compose-and-drafts.md](api/compose-and-drafts.md).

- **Storage.** Scheduling composes the message exactly as Send does (`decodeComposeInto`,
  `checkSendFields`, the same extras and checks). It stores it, Bcc included, in the `Scheduled` folder on
  the mail server, which is found by name and made on first use. `scheduled_sends` holds only when and
  where: no subject, body or address.
- **Sending.** `internal/schedule/scheduler.go` claims due rows with `FOR UPDATE SKIP LOCKED` every 15 s (at
  most 10 sends at a time), then:
  1. fetches the stored bytes;
  2. sets `Date` and removes Bcc (`PrepareForSending`, on raw bytes);
  3. sends with `smtp.SendRaw`;
  4. marks the row sent;
  5. files Sent, with Bcc kept;
  6. marks the original;
  7. deletes the copy from Scheduled.
- **Never twice.** A send cut off after SMTP started, or a `sending` row older than 10 minutes, becomes
  `failed`/`uncertain` and is never retried by itself.
- **Failures.** An unreachable server is retried for 24 h. Refused mail, or a refused password, fails at
  once. A failure sends one push notice to devices with push on.
- **Changing a scheduled message.** Edit and Cancel move it to Drafts (`MoveToDrafts` adds `\Draft`, so the
  draft can be saved again) and end the schedule. Send now claims the row and runs the same path.
- **The frontend.** Scheduled is a folder role: always single messages, sorted by send time, never a move
  target. The reader's bar (`scheduled-bar.tsx`) replaces reply and move actions there.

Traps:

- Nothing says ahead of time whether an account can send through Eigenpost, so "No outgoing server" shows in
  the Schedule menu only after a send has been refused for it.
- A message moved into Scheduled by another mail app has no schedule and isn't sent. One deleted there ends
  its schedule quietly.

## Filters

Settings → Filters edits rules, not Sieve. The API and the generation vectors are in
[api/filters-and-auto-reply.md](api/filters-and-auto-reply.md).

- **Where rules live.** They're one marked block in the account's `imapio` script, after the auto-reply
  block: `# imapio:rules {"v":1,"rules":[…]}`, then the generated Sieve, then `# imapio:rules end`.
- **Reading back.** Rules are read only from that header's JSON, so they round-trip exactly and
  hand-written Sieve is never parsed.
- **Splicing** (`internal/sieve/script.go`) keeps every byte outside the rules block and the marked first
  line, `require […]; # imapio:require`, which holds only what the rules need. The auto-reply's own
  `require` stays inside its block, unchanged. Markers count only outside strings, bracket comments and
  `text:` literals.
- **Generation** (`rules.go`) follows the API reference's vectors.
  - Off rules sit inside `if false { … }`.
  - Delete is `fileinto` to the resolved Trash.
  - `:comparator "i;unicode-casemap"` is used only when the server offers it; otherwise the default case
    folding applies, so a server never rejects the script for it.
- **Scripts written elsewhere** can be viewed, made active or deleted, never edited. The script list marks
  Eigenpost's own with `imapio: true`.
- **Filter mail like this** opens the rule dialog over the mail screen with the sender filled in. It rereads
  the rules when it opens, so it never overwrites changes made in Settings.

Trap: the raw `PUT …/sieve/scripts/imapio` would still replace the whole script, rules and auto-reply
included. The UI doesn't call it for any script.

**Connections.** ManageSieve goes through `sieve.Pool` (`internal/sieve/pool.go`): one connection per account,
used by one call at a time, closed after a minute unused, after anything but success or a plain NO, and when
the credentials change. A kept connection the server dropped is reopened once and the call retried. A filters
page used to sign in three times; now it signs in once.

## Mail list filters

The Filter button beside search narrows the list. The query parameters are in
[api/folders-and-search.md](api/folders-and-search.md).

- **One search.** Filters are more criteria on the same `UID SEARCH` as the search words
  (`SearchQuery.Filters`, ANDed in `matchCriteria`). Paging, the all-folders cursor and the result rows
  don't change, and filters alone count as a search.
- **When the server refuses some.** After a BAD, each filter is tried alone. The refused ones are dropped
  and come back as `skipped`, and the list names them ("Couldn't apply: Has attachments").
- **The panel.** It opens beside the list (Shift + F), over the reading pane, so the list it filters stays
  in view; on a phone it's a sheet with Done. Switches, dates and size apply at once; From and To apply on
  Enter, the ↵ button or closing, and show the ↵ while typed text is waiting. Results open with their
  count.
- **Attachments are approximate.** The filter is `HEADER Content-Type "multipart/mixed"`, or
  `$HasAttachment` where the folder lists that keyword. So mail with only an inline image usually doesn't
  count, and mail with an attachment nobody sees might.
- **In the address.** Filters live in the address next to `q` (`unread`, `flagged`, `att`, `from`, `to`,
  `since`, `until`, `larger`), so reload, Back and links keep them, and leaving the folder clears them. Date
  presets are stored as days, so a link means the same days later.

Traps:

- Greenmail matches FROM, TO and CC only against a whole address, so `from=alice` finds nothing in dev.
  Real servers match any part.
- `until` is inclusive: it's sent as `BEFORE` the next day. Dates are pinned to their calendar day in UTC,
  because go-imap writes the value's own time zone.

## Assistants (MCP)

AI assistants reach a person's mail through `/mcp`, with a connection made in Settings or by signing in from a
web assistant. The routes and tools are in [api/assistants.md](api/assistants.md) and [api/mcp.md](api/mcp.md).

- **Its own credential.** A connection secret is `imapio_ac_` plus 32 random bytes; only its SHA-256 is stored,
  looked up by hash on every call, so a revoke stops the next call. `/mcp` accepts nothing else, and the app's
  API never accepts a secret. Password change and reset revoke them where they end sessions.
- **Narrow by type.** `internal/mcp` holds a `MailReader`, the read methods of the engine plus `SaveDraft` and
  `ReplaceDraft`. No tool can move, flag or delete, because nothing it holds can. Sessions come from the same
  pool as the app's, opened for the connection's user.
- **Same results as the app.** Search builds its query through `internal/searchfilter`, shared with the REST
  search, and drafts through `internal/compose`, shared with the drafts handlers, so an assistant finds and
  writes what the app would.
- **Stateless.** The official Go SDK runs in stateless Streamable HTTP, so any instance answers any call. The
  rate limiter is per instance and in memory: a guard against loops, not an exact quota.
- **Own drafts by UID.** `assistant_drafts` records the UID each connection wrote. An edit in the app saves a new
  UID, so the draft stops being the assistant's, and the `madeBy` marker goes with it.
- **Sign-in.** `internal/oauth` is the authorization server for `/mcp`. The issuer is the webmail address
  configured for the request's host; pending requests and codes are in memory, registered clients in
  `oauth_clients`. The token is an ordinary connection secret.

Traps:

- A host with no configured webmail address has no sign-in (404): the issuer must be exactly the origin the
  assistant connected to, and the Host header is never echoed.
- The SDK's localhost protection is off: behind a proxy on loopback it refuses every request, and `/mcp` never
  reads cookies anyway.
- Message text is cut at about 100,000 characters per call; `fullLength` counts at most the first 4 MiB of a
  body.

## Google and Microsoft accounts (spec 046)

Accounts at Google and Microsoft hold a provider grant (a refresh token, sealed in
`mail_accounts.provider_grant_encrypted`) instead of passwords; `sign_in_kind` says which. The backend runs the
OAuth code flow (`internal/provider`, routes in `internal/api/provider_handlers.go`): PKCE, state and nonce in a
sealed, 10-minute `imapio_provider_flow` cookie, which also carries the user id since the session cookie is
SameSite=Strict and doesn't come back on the provider's redirect. The address comes from the ID token and is
**proved by an IMAP XOAUTH2 login before anything is stored**, so an unverified claim can't take over a user.

IMAP and SMTP get a `Token` source instead of a `Secret`: `provider.Tokens` keeps access tokens in memory,
renews a minute early, one renewal per account at a time (Microsoft rotates refresh tokens, so two renewals with
one token would spend it), and stores a rotated grant. `invalid_grant`, or a fresh token the mail server refuses,
sets `needs_update`, as a refused password does.

Traps:

- Sieve and CardDAV are never tried for provider accounts; their routes answer as for an account without them.
- Consent is forced for add, reauth and switch, never decided from the typed address at sign-in, so the consent
  screen can't hint whether Eigenpost holds a grant for an address.
- A user whose primary account is a provider account has no password: password, reset and recovery routes answer
  `no_password`.

## Bundled mailboxes sign in with tokens

With `bundled.identity` and `EIGENPOST_IDENTITY_CLIENT_SECRET` set, a mailbox on the bundled server signs in
through mox's identity service (`internal/identity`) instead of a stored password: `sign_in_kind` `eigenpost`,
holding only the sealed refresh token (`identity_refresh_encrypted`) and the session id. IMAP, SMTP and ManageSieve
use XOAUTH2 and CalDAV `Bearer`, all from one `identity.Tokens` source, as for Google and Microsoft accounts.

- **Rotation is unforgiving:** every refresh replaces the refresh token, and sending a spent one ends the session
  (`reused`). So one renewal per account at a time, never retried, and a rotated token that failed to save is kept
  in memory for the next renewal. This holds within one process: **never run two backends on one database.**
- **Moving existing accounts:** a password account on the bundled host trades its stored password once, at its
  next token request, and becomes `eigenpost` with its passwords deleted; the write is conditional on the password
  being unchanged, else the new session is ended.
- **Refusals:** a refused refresh or password sets `needs_update` (409 `reauth_required`) and isn't sent again until
  something new is stored. An unreachable service is `imap_unavailable`, never `needs_update`.
- **Session life:** removing the account ends its identity session; webmail sign-out doesn't, since push,
  scheduled send and assistants run with nobody signed in. Password change and reset on the bundled server set the
  password as the server's administrator (`SetMailboxPassword`), never from a stored copy.
- Without `identity`, `eigenpost` accounts ask to sign in again and that sign-in stores a password as before.

### Add a device

An iPhone, iPad or Mac is set up by a configuration profile the mail server builds and signs around a new app
password (`app-passwords/profile`): only mox holds the certificates and knows each domain's client settings host.
The webmail keeps the profile, sealed, in `device_setup_links` under the SHA-256 of the link's token, and hands it
out at `/device-setup/{token}` for 10 minutes (2 after the first download). `internal/devicesetup.Closer` runs
every minute with the other background jobs: a closed link's row goes, and its app password too when it was never
used. The profile's sender name is empty: nothing stores one yet.

## Stored secrets

Mailbox passwords (IMAP, SMTP, Sieve), provider grants, two-factor secrets and the push key are sealed by
`internal/secrets`, a Tink AEAD keyset read from `EIGENPOST_KEYSET_FILE`.

- **Bound to their place.** Associated data is `<table>.<column>:<row id>`, so a value copied to another
  row or column doesn't open. The password a verification grant holds uses `grant:<user id>`. Account ids
  are made in Go before the insert, so they're known when sealing.
- **Old values.** A keyset starts with the old master key imported as a RAW key. A value that doesn't open
  with its associated data is tried once more through the RAW keys alone with none, which is how values
  sealed before keysets still open. Rotation re-seals them, and retiring the RAW key ends the fallback.
- **Keys change while running.** `eigenpost keys add|rotate|retire` (the [hosting guide](hosting/) covers
  keys). Rotation is compare-and-set per value, so a password changed meanwhile is never overwritten.
- **The master key** only signs access tokens (`auth.TokenSigner`) and seeds `keys init`.

Traps:

- Each column has its own associated data, so the same password stored for IMAP and SMTP is sealed twice;
  copying the bytes from one column to another makes them unreadable.
- The running server keeps the keyset it loaded; after `keys add` or `keys retire`, restart it.

## Stored names

Eigenpost was called Imapio. These values still say "imapio" because they are saved in browsers, on mail
servers, in sent mail or in production, and changing them would sign people out or orphan their data. Each
keeps a comment in the code saying it is a stored name; don't rename them.

- **On people's mail servers:** the Sieve filter script `imapio`, its `# imapio:` markers, and the JSON
  field `imapio` on a script summary; the address book kind `imapio`; the calendar profile identifier
  `imapio.calendar.<id>`; the mox web handler names `imapio` and `imapio-admin-…`.
- **In mail already sent:** the classes `imapio-quote`, `data-imapio-quote` and `imapio-signature`.
- **Sign-in:** the cookies `imapio_session`, `imapio_setup` and `imapio_provider_flow`; the assistant secret
  prefix `imapio_ac_` and the access token key label `imapio-access-token-v1`.
- **In browsers:** storage keys `imapio-*` and `imapio.*`; the IndexedDB databases `imapio-cache-<user>` and
  `imapio-push`; the service worker cache prefix `imapio-shell-`; the drag types `application/x-imapio-*`.
- **In production:** the compose project `imapio-prod`, which names the certificate volumes.
- **On contributors' machines:** the dev network `imapio`; the compose projects `imapio-backend`,
  `imapio-frontend`, `imapio-mail`, `imapio-local` and `imapio-database`; the volumes `imapio-go-mod`,
  `imapio-go-build` and `imapio-postgres`; the dev Postgres user and database `imapio`.
