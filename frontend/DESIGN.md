---
name: Imapio
description: A self-hosted IMAP webmail client.
---

# Design System: Imapio

## Overview

One look across the whole app, including the signed-out screens: shadcn/ui (`base-nova`
style, neutral base colour) on its default tokens from `src/index.css`. Light and dark
follow `use-theme.ts` / `theme-toggle.tsx` everywhere. No per-screen token overrides.

## Colours

Only the default tokens: `background`, `foreground`, `card`, `muted`, `muted-foreground`,
`border`, `primary` (the brand), `destructive`. Errors use `destructive`; inline messages use
`ui/notice.tsx` tones.

## Brand

A client brand sets three things and nothing else:

- **The brand pair** `--brand` / `--brand-foreground` per theme (`src/index.css`; default
  light `oklch(0.205 0 0)` / `oklch(0.985 0 0)`, dark `oklch(0.922 0 0)` / `oklch(0.205 0 0)`).
  `--primary`, `--ring`, `--sidebar-primary` (and their foregrounds; `--sidebar-ring` reads
  `--ring`) read from it, so primary buttons, checked/selected states and focus rings follow.
  Set the two together: `--brand-foreground` on `--brand` ≥ 4.5:1, and `--brand` ≥ 3:1 on
  `--background` and `--muted` (it is the focus ring).
- **The logo slot**: `src/lib/brand.ts` (`name`, optional `logoUrl`), shown only by
  `BrandLogo` (sidebar header; the rail shows the logo or the name's first letter).
- **The tab icon**: `public/favicon.svg`, Imapio's neutral mark (black on light, white on dark
  tab bars); a set `logoUrl` replaces it at start-up (`main.tsx`).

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

- Compose from `src/components/ui/`; no reskinned controls or decorative ornaments.
- Full-height screens use `h-app` / `min-h-app`, not `h-svh` (connection banner offset).
