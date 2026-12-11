# Pages, branding and the installable app

The backend serves the app's page and static files besides the API. The routes here live outside `/api` and need no
sign-in. This file also lists what the app keeps in the browser.

## Routes outside `/api`

| Route | Answer | Cache-Control |
|---|---|---|
| `GET /brand.js` | The [brand script](#brand-script) for the request's host. `Content-Type: text/javascript` | `no-store` |
| `GET /brand/logo/{hash}` | A brand's logo, with its type, and `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox`. 404 for an unknown hash | `public, max-age=31536000, immutable` |
| `GET /brand/icon/{hash}` | A brand's app icon (PNG). 404 for an unknown hash | `public, max-age=31536000, immutable` |
| `GET /manifest.webmanifest` | The [web app manifest](#manifest) for the request's host. `Content-Type: application/manifest+json` | `no-store` |
| `GET /apple-touch-icon.png` | The host's brand icon, else Eigenpost's 180×180 icon | `no-store` |
| `GET /sw.js` | The service worker built with the frontend | `no-store` |
| `GET /healthz` | `200` while the server runs and its database answers (within 2 s), else `503`; for container health checks | |

## The admin app

With `admin.hosts` set ([server-config.md](server-config.md#the-admin-app)), a request whose host is one of them
gets the admin app's page and assets; every other host gets the webmail. `/api/v1` answers the same on both.

- Sessions are per host: the session cookie has no `Domain`, so signing in on one host never signs in on the
  other.
- Every sign-in on an admin host admits administrators only: `POST /api/v1/auth/login` and the two-factor step
  answer anyone else `403 administrator_required`, and Google or Microsoft sign-in ends with that refusal; no
  session is made. Adding or re-signing a mail account through a provider isn't offered there.
- The webmail host serves no administration pages; the `/api/v1/admin/` routes still check the role, not the
  host.
- Without `admin.hosts`, no host serves the admin app.

### Test vectors: which app a host gets

`admin.hosts` is `["admin.example.com", "manage.example.org"]`.

| Request host | Page |
|---|---|
| `admin.example.com` | admin app |
| `ADMIN.example.com` | admin app |
| `admin.example.com:8080` | admin app |
| `mail.example.com` | webmail |
| `example.com` | webmail |
| `manage.example.org` | admin app |
| `admin.example.org` | webmail |

## Branding

An operator makes named brands (a name, a logo, an accent colour, surfaces and a corner radius) and gives each to
web addresses (hosts), mail domains and people ([administration.md](administration.md)). The most specific one
wins: the person's own brand, then their mailbox's domain's, then the host's, then the default. Before anyone
signs in only the host is known. A host with no brand of its own uses the brand of the longest assigned domain it
equals or ends with (`mail.example.com` gets `example.com`'s).

### Brand script

`GET /brand.js` is loaded before the app. It picks the brand by the request's host against each server entry's
`webmail`, then:

- sets `window.eigenpostHostLanguage = "<code>" | null` (the brand's language, if set;
  [preferences.md](preferences.md#languages));
- sets `window.eigenpostBrand` to the [brand object](#brand-object) or `null`;
- adds a `<style>` setting `--brand` and `--brand-foreground` for light (`:root:not(.dark)`) and dark (`.dark.dark`),
  and the brand's surfaces. `--muted-foreground`, `--border`, `--sidebar-border` and `--input` are set under
  `:not([data-contrast=high])`, so high contrast's stronger values show under any brand.

With no brand (`null`), the same `<style>` carries Eigenpost's own look, as if it were a brand: light accent `#1f3d34`
on `#ffffff`, highlight `#e4572e` in light and `#ff6b42` in dark, and warm surfaces (light background `#f7f5f0`,
dark `#141514`). The stylesheet's own values stay neutral, so a brand that sets only some colours keeps neutral ones
for the rest, never Eigenpost's.

With no match, it applies only a brand the app stored earlier under `imapio-brand` in `localStorage`, if any. Which
brand wins is pinned by the [brand choice vectors](#test-vectors-brand-choice).

### Brand object

```json
{
  "name": "Example Co",
  "logoUrl": "/brand/logo/4f2a9c",
  "logoDarkUrl": "/brand/logo/9b1e07",
  "iconUrl": "/brand/icon/3c8d11",
  "faviconUrl": "/brand/favicon/7d20aa",
  "light": { "brand": "#0a66c2", "foreground": "#ffffff", "text": "#0a66c2" },
  "dark": null,
  "radius": "0.375rem",
  "logoHeight": 28,
  "language": "de",
  "surfacesLight": { "background": "#fbfaf7", "card": "#ffffff", "sidebar": "#f3f1ec" },
  "surfaces": { "background": "#030303", "card": "#080b0a", "sidebar": "#030706", "muted": "#121212", "highlight": "#009d90", "foreground": "#e8e8e8", "mutedForeground": "#949494", "sidebarForeground": "#b0b0b0", "border": "#222827", "input": "#2b3230" }
}
```

- `logoUrl`, `logoDarkUrl`, `iconUrl`, `faviconUrl`, `radius`, `logoHeight`, `language`, `surfaces` and `surfacesLight` are absent when
  not set, and so is any key of either surfaces object.
- `surfaces` are the dark mode colours (as before); `surfacesLight`, the same keys, are light mode's. Besides the colours
  above, either may set `logoBackground`: a plate drawn behind the logo and the app's compact mark (padding and the
  brand's radius), for a logo that doesn't show on the page's own background. `/brand.js` sets it as
  `--logo-background` for its mode, dark falling back to light's; unset in both, the logo sits on the page as before. Anything unset keeps
  the default for that mode. In light mode the accent pair and `text` are judged against `surfacesLight.background`
  when set, instead of `#ffffff`.
- `logoHeight` is the logo's height in CSS pixels where the full logo shows (sidebar, sign-in page), 16 to
  64; the logo keeps its proportions and is never wider than 240. Default 24.
- In dark mode the app shows `logoDarkUrl`, else `logoUrl`; in light mode always `logoUrl`. Where there is no room
  for a logo (a collapsed sidebar, a phone's top bar) it shows `iconUrl`, else the logo, else the name's first letter.
- The browser tab's icon is `faviconUrl`, else `iconUrl`, else Eigenpost's; never the wide logo. `/brand/favicon/{hash}`
  is served like `/brand/logo/{hash}` (its type, the same sandboxing policy, immutable).
- `dark` comes from the brand's dark accent when it has one, else from its accent, by the same reading rule.
- `light` or `dark` is `null` where the default applies: an accent pair is used in a mode only when it reads there
  ([vectors](#test-vectors-accent-pair)).
- `text` is the brand colour for use as text: the accent when it reads at 4.5:1 on that mode's page and surfaces, else
  the highlight (dark mode) when it does, else `#fafafa` in dark and `#18181b` in light.
- With `surfaces.background` set, the dark column of the vectors below is judged against it instead of `#0a0a0a`.

`GET /api/v1/auth/session` carries the signed-in person's brand as `brand` ([accounts.md](accounts.md#session)).

### Test vectors: accent pair

| Accent | Text colour on it | Light (against `#ffffff`) | Dark (against `#0a0a0a`) |
|---|---|---|---|
| `#0a66c2` | `#ffffff` | used | used |
| `#001f3f` | `#ffffff` | used | default |
| `#ffd500` | `#000000` | default | used |
| `#000000` | `#ffffff` | used | default |

### Test vectors: brand choice

`/brand.js` and the app pick the brand like this (both sides implement it):

The session's `brand` is already the person's choice (their own brand, else their domain's); the host's
brand is the one `/brand.js` gives.

| Host has a brand | Signed-in person's brand (own or domain's) | Shown | Stored in the browser |
|---|---|---|---|
| yes | no one signed in | stored, else host's | unchanged |
| yes | yes (other brand) | person's | person's |
| yes | none | host's | removed |
| no | no one signed in | stored, else default | unchanged |
| no | yes | person's | person's |
| no | none | default | removed |

Storage is per origin, so a stored brand only shows again at the host where that person signed in; sign-out
removes it.

### System mail

Reset links, codes, confirmations and invitations are sent from `systemMail.from`
([server-config.md](server-config.md#system-mail-and-the-mail-server-adapter)).

- The sender name and heading are the brand name of the account's domain, then the name in `systemMail.from`, then
  `Mail`. The address is always `systemMail.from`'s.
- The action button uses the brand's light pair, and its dark pair in dark mode. In dark mode the page, card, border,
  code box and text use the brand's surfaces. Corners use its radius. Anything a brand doesn't set keeps the default.
- No logo: most mail apps won't show an SVG, and embedded images can hurt delivery.
- The language is chosen as in [preferences.md](preferences.md#system-mail).

## Installable app

### Manifest

```json
{
  "id": "/",
  "name": "<brand name or Eigenpost>",
  "short_name": "<brand name or Eigenpost>",
  "start_url": "/mail",
  "scope": "/",
  "display": "standalone",
  "theme_color": "<brand light accent, else #1F3D34>",
  "background_color": "#F7F5F0",
  "icons": [
    { "src": "/brand/icon/<hash>", "sizes": "512x512", "type": "image/png", "purpose": "any" }
  ],
  "protocol_handlers": [{ "protocol": "mailto", "url": "/compose?mailto=%s" }]
}
```

Without a brand icon, `icons` lists `/icons/icon-192.png` (192×192), `/icons/icon-512.png` (512×512, any) and
`/icons/icon-maskable-512.png` (512×512, maskable).

### Test vectors: mailto links

`/compose?mailto=<link>` opens compose with the fields below. Fields not listed are dropped. Values are plain text.
Addresses are split on commas.

| Link | to | cc | bcc | subject | body |
|---|---|---|---|---|---|
| `mailto:alice@example.com` | alice@example.com | | | | |
| `mailto:alice@example.com,bob@example.org?subject=Hi%20there` | alice@example.com, bob@example.org | | | Hi there | |
| `mailto:?to=alice@example.com&cc=bob@example.org&bcc=carol@example.net` | alice@example.com | bob@example.org | carol@example.net | | |
| `mailto:alice@example.com?body=Line%201%0D%0ALine%202` | alice@example.com | | | | Line 1⏎Line 2 |
| `mailto:alice@example.com?to=bob@example.org` | alice@example.com, bob@example.org | | | | |
| `mailto:alice@example.com?in-reply-to=%3Cx%40example.com%3E&subject=Re` | alice@example.com | | | Re | |
| `MAILTO:Alice%40example.com` | Alice@example.com | | | | |
| `https://example.com` | (not a mailto link: compose opens empty) | | | | |
| `mailto:alice@example.com?subject=%E0%A4` (bad encoding) | alice@example.com | | | (field dropped) | |

## Page security policy

Sent on the page and static files only; API replies keep their own headers.

| Directive | Value | Why |
|---|---|---|
| `default-src` | `'none'` | nothing not listed |
| `script-src` | `'self'` | no inline or remote script; the pre-paint script is `/theme-init.js` |
| `connect-src` | `'self'` | requests only to Eigenpost |
| `style-src` | `'self' 'unsafe-inline' https: http:` | React style attributes; mail frames inherit this for "Load images" |
| `img-src` | `'self' data: blob: https: http:` | embedded pictures, "Load images", a picked file measured before upload |
| `font-src` | `'self' data: https: http:` | the same |
| `frame-src` | `'self' blob:` | mail and print frames |
| `worker-src` | `'self'` | the service worker |
| `manifest-src` | `'self'` | the app manifest |
| `object-src`, `base-uri` | `'none'` | no plugins, no moved base |
| `form-action`, `frame-ancestors` | `'self'`, `'none'` | no form posts away, no framing |

Script could still leak data through an image URL if it ever ran, since `img-src` must stay open; the policy's job is
that it doesn't run.

## Browser storage

The `imapio` in these keys is a stored name, kept from before the rename so browsers keep what they hold.

| Key | Where | Holds | Removed |
|---|---|---|---|
| `imapio-brand` | localStorage | The signed-in person's brand, so it shows before sign-in next time | As the [brand choice vectors](#test-vectors-brand-choice) say |
| `imapio-offline-session` | localStorage | `{ userId, isAdministrator, twoFactorEnabled, lastAnswerAt }` | On session end, and when "Keep mail on this device" goes off |
| `imapio.keepMail` | localStorage | `off` when the person turned the mail cache off; never stored as on | — |
| `imapio.notifyOfferDismissed` | localStorage | `"1"` after the notification offer's Not now | — |
| `meta` store, key `accounts` | mail cache (IndexedDB) | The last `GET /accounts` reply | With the cache |
| `open` in the IndexedDB database `imapio-push` | worker and app | The message a tapped notification opens | Read once, then deleted |
| `imapio-reopen-drafts` | sessionStorage | Draft UIDs to reopen after an update reload | Read once, then removed |
| `imapio-shell-<version>` | Cache Storage | The app's own files | When a newer version takes over |

"Keep mail" is per device, not a synced preference: a shared computer's choice must not change the person's other
devices. Unreadable storage counts as on.

## Local mail cache

The app keeps recently read mail in IndexedDB so it opens without waiting for the server. There is no API for it; it
caches the API's own replies.

The database is `imapio-cache-<userId>`. Every `imapio-cache-*` database is deleted when a session ends (sign-out,
expiry, a 401 at start), since nobody is signed in then. Every operation is guarded: a failure logs once and behaves as
a miss or a no-op, and a read slower than 1 s counts as a miss. Each value also carries its `size`.

| Store | Key | Value |
|---|---|---|
| `folders` | `accountId` | the folders reply |
| `rows` | `accountId`, folder, view (`conversations`/`messages`) | first page as list rows, its `uidValidity`, `savedAt` |
| `conversations` | `accountId`, folder, anchor UID, `uidValidity` | the conversation reply |
| `structures` | `accountId`, folder, `uidValidity`, UID | the structure reply, `readAt` |
| `parts` | `accountId`, folder, `uidValidity`, UID, path | bytes, content type, `size`, `readAt` |

### Test vectors: local mail cache

| Situation | Result |
|---|---|
| Part read, entry present | bytes returned, no request, `readAt` updated |
| Part read, entry absent | fetched, stored when `size` ≤ 1 MB and not an attachment role, returned |
| Same folder and UID, other `uidValidity` | miss |
| List reply with a new `uidValidity` | the folder's old entries deleted |
| `parts/-` (whole message) | never cached |
| Stored bytes over 500 MB | oldest `readAt` messages deleted until under 450 MB |
| Sign-out | database deleted before the sign-in screen shows |
| Account removed | that account's entries deleted |
| IndexedDB unavailable | every read misses, every write is a no-op, nothing is shown |
| Prefetch of a message | only GET structure and parts (Peek); no flag request |
| `saveData` true | no prefetch, no folder first pages |
| Keep mail off | every read misses, every write is a no-op, no prefetch, no folder first pages |
| Keep mail turned off | every `imapio-cache-*` database deleted; other tabs stop using theirs |
| Sign-out with keep mail off | stays off on this device |
| Signed in, folders known | first page read for each Sent, Drafts, Archive, Spam, Trash with none kept, one at a time, after fetching ahead has finished, each once per session |
| That read fails | logged once; unreachable or re-auth stops the run, anything else moves on |
