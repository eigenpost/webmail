---
name: Eigenpost
description: A self-hosted IMAP webmail client.
---

# Design System: Eigenpost

## Overview

One look across the whole app, including the signed-out screens: shadcn/ui (`base-nova`
style, neutral base colour) on its default tokens from `packages/ui/src/styles.css` (`@eigenpost/ui`). Light and dark
follow `use-theme.ts` / `theme-toggle.tsx` everywhere. No per-screen token overrides.

## Colours

Only the default tokens: `background`, `foreground`, `card`, `muted`, `muted-foreground`,
`border`, `primary` (the brand), `destructive`. Errors use `destructive`; inline messages use
`ui/notice.tsx` tones.

## Brand

A client brand is set per domain in the operator file ([brand settings](../docs/hosting/configuration.md#serversbrand)): name, logo, accent, and
optionally dark-mode surfaces, text, borders, a highlight and the radius. It reaches the page through
`/brand.js`, which sets these tokens:

- **The brand pair** `--brand` / `--brand-foreground` per theme (`packages/ui/src/styles.css`; default
  light `oklch(0.205 0 0)` / `oklch(0.985 0 0)`, dark `oklch(0.922 0 0)` / `oklch(0.205 0 0)`).
  `--primary`, `--ring`, `--sidebar-primary` (and their foregrounds; `--sidebar-ring` reads
  `--ring`) read from it, so primary buttons, checked/selected states and focus rings follow.
  Set the two together: `--brand-foreground` on `--brand` ≥ 4.5:1, and `--brand` ≥ 3:1 on
  `--background` and `--muted` (it is the focus ring).
- **The logo slot**: `src/lib/brand.ts` (`name`, optional `logoUrl`, set at run time), shown only by
  `BrandLogo` (sidebar header; the rail shows the logo or the name's first letter).
- **The tab icon**: `public/favicon.svg`, Eigenpost's neutral mark (black on light, white on dark
  tab bars); a set `logoUrl` replaces it.
- **`--brand-text`**: the brand as text. Use `text-brand-text`, never `text-primary`: an accent can reach
  3:1 as a button and still be unreadable as small text.
- **`--selection` / `--selection-bar`**: the open message; **`--scrim`**: behind dialogs.

Contrast, measured (WCAG 2 relative luminance from the oklch values):

| Pair | Light | Dark | Minimum |
|---|---|---|---|
| `--muted-foreground` on `--background` | 0.5 on 1: 6.00 | 0.708 on 0.145: 7.63 | 4.5 |
| `--muted-foreground` on `--muted` (row avatar initials) | 0.5 on 0.97: 5.50 | 0.708 on 0.269: 5.83 | 4.5 |
| `--muted-foreground` on `--sidebar` | 0.5 on 0.985: 5.75 | 0.708 on 0.205: 6.91 | 4.5 |
| `--foreground` on `--background` / `--card` / `--popover` | 19.79 | 18.96 / 17.16 / 17.16 | 4.5 |
| `--foreground` on `--muted` / `--sidebar` | 18.15 / 18.96 | 14.48 / 17.16 | 4.5 |
| `--ring` on `--background` | 0.205 on 1: 17.91 | 0.922 on 0.145: 15.72 | 3 |
| `--ring` on `--muted` | 0.205 on 0.97: 16.42 | 0.922 on 0.269: 12.00 | 3 |
| `--brand-foreground` on `--brand` | 17.16 | 14.22 | 4.5 |

Destructive, measured in the running app (the browser's own colours, layered on a canvas, so the
tint is composited on its surface; the dialog action, the Settings alert and Empty… also on the
real element, hovered, with the same numbers). `--destructive` is light
`oklch(0.5 0.22 27)`, dark `oklch(0.75 0.17 22)`. The button tints are lower than shadcn's default
(light 10/15, dark 15/20; hover at 20/30 measured 4.18 light and 3.82 dark on a dialog footer), so
a hover never drops under the minimum.

| Destructive text on | Light | Dark | Minimum |
|---|---|---|---|
| `--background` / `--card` / `--popover` (inline errors) | 6.38 / 6.38 / 6.38 | 7.94 / 7.19 / 7.19 | 4.5 |
| `--muted` (ghost hover in light) / `--sidebar` | 5.85 / 6.11 | 6.07 / 7.19 | 4.5 |
| Alert and danger notice (`/10`) on `--background` / `--popover` | 5.26 / 5.26 | 7.08 / 6.19 | 4.5 |
| Button rest (light `/10`, dark `/15`) on `--background` / `--popover` | 5.26 / 5.26 | 6.49 / 5.65 | 4.5 |
| Button rest on the dialog footer (`--muted`/50 on `--popover`) | 5.07 | 5.20 | 4.5 |
| Button hover (light `/15`, dark `/20`) on `--background` / `--popover` | 4.81 / 4.81 | 5.86 / 5.11 | 4.5 |
| Button hover on the dialog footer | 4.63 | 4.68 | 4.5 |
| Ghost hover (Empty…: `--muted`, dark `--muted`/50) on `--background` | 5.85 | 7.12 | 4.5 |
| Menu item focus (light `/10`, dark `/20`) on `--popover` | 5.26 | 5.11 | 4.5 |
| Ring and invalid border (full `--destructive`) on every surface above | ≥ 5.85 | ≥ 6.07 | 3 |

No destructive button sits on full `--muted`: a hover there would measure 4.41 light, 4.28 dark.

Rings and outlines use the full `ring` colour, never `ring/50`.

## Typography

Geist Variable throughout. Labels are the default `Label`: sentence case, no tracking.
Monospace only for values the user reads as codes (2FA codes, recovery codes).

## Surfaces

- Cards and dialogs: `rounded-xl`, `ring-1 ring-foreground/10`, no drop shadow (`ui/card.tsx`,
  `ui/dialog.tsx`).
- Signed-out screens (`auth-shell.tsx`): the brand (`BrandLogo`) above a
  centred `Card` (`max-w-sm`) titled with the step; the labelled theme toggle ("Theme") top right. Fields stack
  in one column; the submit `Button` is full width; errors are a danger `Notice` above the
  fields.

## Rules

- Compose from `@eigenpost/ui` (`packages/ui/src/components/`); no reskinned controls or decorative ornaments.
- Full-height screens use `h-app` / `min-h-app`, not `h-svh` (connection banner offset).
- A feature that isn't there shows disabled with a short visible reason, never hidden. The one
  exception is a feature the operator turned off for everyone (Assistants): nobody can turn it on from
  the webmail, so it doesn't appear.
- Settings: the list and the page are one block, centred on a wide screen (`max-w-5xl`, `79.5rem` from `xl`: the list and a page column
  exactly); the page is one column (`max-w-2xl`, 920px from `xl`, as GitHub's settings) beside the
  list on every page; a page's add button is outline and sits
  beside the page's title or the group's heading; while the list is empty it moves into the empty
  card, under a line saying what would be there. The scroller keeps the scrollbar's space, so the
  block never moves between long and short pages. Every list row has a row's height and padding
  (`min-h-14`, `px-4`). What an account can't have is one line per reason at the end of its group
  ("Auto-reply, Filters and Junk · Not available on this server"), never grey rows first.
  Motion: a page arrives with a fade and a 4px rise (`--motion-base`); the selection eases between
  items and search results fade in (`--motion-fast`); with less motion they simply appear.

## Pane bars

Panes side by side line up, so the eye reads one grid, not three screens.

- Every pane on the mail screen starts with a bar of `h-pane-bar` (`--pane-bar`: 48 px, 40 compact,
  56 on touch), its controls centred, `px-3`, and `border-b` as its only line. Bars are the sidebar's
  logo row, the list's title or selection row, and the message or conversation toolbar. Their lines
  run straight across.
- A bar holds one row of fixed-height controls. Anything that grows (the subject, search, banners,
  recipients) goes below the line, never inside the bar.
- The first thing below a bar starts `pt-3` under it in every pane, so the list's search and the
  open message's subject share a top edge.
- Nothing gives a pane a border, padding or banner above its bar: that drops its line below its
  neighbours'. A compose tile is a window, not a pane, and keeps its own title bar.
- A new pane, or a new header in one, uses `h-pane-bar`; never a hand-set height or padding.

## Reading pane

One message reads the same wherever it opens.

- Everything sits on the pane's edge, 12 px in (`px-3`) on both sides: the toolbar's first and last
  buttons, the subject, the sender block, the body, the attachments. An HTML body gets there as `p-1`
  plus the mail's own 8 px.
- Every folder reads a message the same way: a message alone (Trash, Spam, Drafts, conversations off)
  is a conversation of one. The pane bar holds what acts on the item; Reply, Reply all, Forward and
  More sit on each message's header.
- Top to bottom: the subject 12 px under the bar, the sender block 20 px under the subject, then a line,
  then the body 12 px under it.
- A conversation is the same component, newest first: the newest open exactly as a single message,
  earlier ones below it, each a hairline apart. Inside one of its open messages space, not a line,
  parts the header from the body; the line is between messages. The newest never folds. A folded
  message is its header line, the avatar, name and date in the same places and a one-line preview
  where the recipients sit. No cards or boxes.
- With several open, the one R, A and F answer is marked at its header's edge like the list's row in use.

## Actions and menus

One action has one label everywhere: its toolbar button, tooltip, row menu, right-click menu and
Settings button. Menus (right-click, More, row, account) follow the same rules:

- **Words.** Sentence case, verb first. Name the object only when it isn't what was clicked, or when two
  items would share a verb ("Edit contact…" on a person; "Delete all…" and "Delete folder…" on a folder).
  "Delete" destroys or moves to Trash; "Remove" takes something out of a list (a recipient, a trusted
  sender). No "them", no explanations.
- **Ellipsis** only when the item opens a dialog that asks for input or confirmation.
- **Icons** on every action item, the same icon as that action's button. Items in a picker (Move to's
  folders) are choices, not actions, and carry none.
- **Red** only for what can't be undone: Delete forever…, Empty Trash…, Delete folder…, contact and filter
  Delete…. Delete, Delete all… and Discard have Undo and stay neutral.
- **Settings stay in Settings.** A menu offers what you do to the thing, not preferences about it
  (images from a sender are decided on the blocked-images bar).

The message vocabulary: Reply, Reply all, Forward, Forward as attachment, Mark as read, Mark as unread,
Flag, Unflag, Archive, Unarchive, Report spam, Not spam, Move to, Copy to, Delete, Delete forever…,
Restore, Select, Download, Print, View source. Pickers (Move to, Copy to) are submenus. "Restore" means
only out of Trash; compose uses Minimise, Full size, Exit full size and Expand. Creating is "New …"
(New message, New folder…).

In Trash a message offers Restore and Delete forever…, never Delete. A right-click on ticked rows offers
what the selection bar does. A message's right-click menu groups: answer (Reply, Reply all, Forward,
Forward as attachment), mark (Mark as read or unread, Flag), file (Move to, Copy to, Archive or Restore,
Report spam), remove (Delete), keep (Download, Print, View source); Select last on a row.
