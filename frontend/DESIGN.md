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
`border`, `primary`, `destructive`. Errors use `destructive`; inline messages use
`ui/notice.tsx` tones.

## Typography

Geist Variable throughout. Labels are the default `Label`: sentence case, no tracking.
Monospace only for values the user reads as codes (2FA codes, recovery codes).

## Surfaces

- Cards and dialogs: `rounded-xl`, `ring-1 ring-foreground/10`, no drop shadow (`ui/card.tsx`,
  `ui/dialog.tsx`).
- Signed-out screens (`auth-shell.tsx`): the sidebar's brand (mail icon + "Imapio") above a
  centred `Card` (`max-w-sm`) titled with the step; the theme toggle top right. Fields stack
  in one column; the submit `Button` is full width; errors are a danger `Notice` above the
  fields.

## Rules

- Compose from `src/components/ui/`; no reskinned controls or decorative ornaments.
- Full-height screens use `h-app` / `min-h-app`, not `h-svh` (connection banner offset).
