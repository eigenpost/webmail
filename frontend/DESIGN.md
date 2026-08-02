---
name: Imapio
description: A self-hosted IMAP webmail client — enter your real mailbox, get buzzed straight in.
colors:
  patina-teal: "oklch(0.47 0.09 180)"
  patina-teal-dark: "oklch(0.66 0.10 180)"
  brass-accent: "oklch(0.64 0.13 58)"
  brass-accent-dark: "oklch(0.70 0.13 58)"
  wall-neutral: "oklch(0.965 0.006 180)"
  wall-neutral-dark: "oklch(0.10 0.008 180)"
  plate-neutral: "oklch(0.90 0.012 180)"
  plate-neutral-dark: "oklch(0.17 0.014 180)"
typography:
  body:
    fontFamily: "Geist Variable, sans-serif"
    fontWeight: 400
  label:
    fontFamily: "Geist Variable, sans-serif"
    fontSize: "0.6875rem"
    fontWeight: 600
    letterSpacing: "0.12em"
  technical:
    fontFamily: "ui-monospace, monospace"
    fontWeight: 400
rounded:
  panel: "1rem"
  control: "0.625rem"
components:
  button-primary:
    backgroundColor: "{colors.patina-teal}"
    textColor: "oklch(0.98 0.006 180)"
    rounded: "{rounded.control}"
---

# Design System: Imapio

## Overview

**Creative North Star: "The Buzzer Panel"**

Imapio's entry point is modeled on an apartment building's intercom/buzzer panel, not the centered white SaaS login card the category always ships. The mechanism it's standing in for is real: a person hands over their actual mailbox credentials — host, port, security mode, username, password — with no signup step, and either gets let straight into an inbox they already own, or doesn't. Pressing a buzzer to be let into a building you belong in is a closer, more honest metaphor for that than any "welcome back" card ever was.

This world currently governs the **auth surfaces only** — the login screen and the two-factor step that follows it (`login-form.tsx`, `two-factor-challenge.tsx`, both wrapped in `auth-shell.tsx`). The rest of the app (mailbox shell, sidebar, filters, security settings, admin) still runs on plain default shadcn tokens and has not been redesigned yet; extending this world to those surfaces is a deliberate later pass, not an oversight. Dark/light mode (see `use-theme.ts`, `theme-toggle.tsx`) is app-wide infrastructure and already works everywhere, independent of which visual world a given screen uses.

**Key Characteristics:**
- A calm, near-neutral "wall" and "plate" — legibility for a real data-entry form always wins over atmosphere.
- Saturation is spent deliberately on the one thing that matters: the buzzer (primary submit button) and its status LED.
- Engraved-nameplate labels (small, tracked, uppercase) and monospace numerals on the technical fields (host, port) — a restrained, literal echo of a panel's stamped lettering, not a themed font family.
- Physical details (corner rivets, a beveled plate edge) are load-bearing signals of "hardware," used once per panel, never repeated as decoration.

## Colors

Two roles carry the identity: a patinated teal-bronze primary (the panel's own material, aged copper/verdigris) and a warm brass accent (the buzzer's indicator light). Everything else — background, plate surface, borders — stays a very low-chroma neutral tinted toward the same 180° hue, so the two brand colors read as deliberate rather than diluted.

### Primary
Patina Teal — `oklch(0.47 0.09 180)` light / `oklch(0.66 0.10 180)` dark. The buzzer button fill and the "live" LED state. Always paired with near-white text (mid-luminance saturated fill; white text per the Helmholtz–Kohlrausch rule, dark text would read muddy).

### Secondary
Brass Accent — `oklch(0.64 0.13 58)` light / `oklch(0.70 0.13 58)` dark. Reserved for the status LED's idle-adjacent glow and any future "recovery code / secure" moments elsewhere in the system. Not used for body chrome.

### Neutral
Wall (background) — `oklch(0.965 0.006 180)` light / `oklch(0.10 0.008 180)` dark, chroma 0.006–0.008: deliberately not the warm cream AI default; the tint runs toward the brand's own cool hue.
Plate (card/panel) — `oklch(0.90 0.012 180)` light / `oklch(0.17 0.014 180)` dark: one step off the wall, just enough to read as a mounted object.

### Named Rules
- Destructive/error states reuse the app's existing default destructive token unchanged — errors should look like errors, not like a themed variant of the world.
- `--ring` and `--border` stay in the same 180° family at very low chroma; never introduce a third hue outside primary/accent on the auth surfaces.

## Typography

One family throughout (Geist Variable, already the app's sans) — per Operate-mode guidance, product UI rarely needs a second display face, and a "buzzer panel" earns its character from material and composition, not from a novelty typeface.

### Hierarchy
- **Title** (`h1`, "Sign in" / "Two-factor verification"): base sans, `text-lg`, `font-semibold`.
- **Nameplate** ("Imapio" wordmark in the header): `0.6875rem`, `font-semibold`, `uppercase`, `tracking-[0.12em]`, muted-foreground — reads like stamped panel lettering.
- **Field labels**: same nameplate treatment, scoped to the auth forms only (not a global `Label` change yet).
- **Technical fields** (mail server host, port): `font-mono tabular-nums` — the one deliberate second-family use, justified because these are literally connection-string values, not decoration.

### Named Rules
- Never use the nameplate/uppercase-tracked treatment outside the auth surfaces without extending this DESIGN.md first.

## Layout

Single centered plate on an otherwise empty wall, `max-w-sm`, vertically and horizontally centered in the viewport (`min-h-svh`). The theme toggle sits free on the wall beside the plate (`absolute`, top-right), never inside it — it's a property of the room, not the intercom. Fields stack in a single column; there is no multi-column form on this surface at any breakpoint.

## Elevation & Depth

No floating drop shadows. Depth comes from a beveled plate edge only: a 1px solid border plus two zero-blur inset hairlines (`inset 0 1px 0` highlight, `inset 0 -1px 0` shadow) simulating a stamped metal edge. Explicitly not the "1px border + wide soft drop-shadow" combination — that pattern is banned project-wide.

## Shapes

- Panel radius: `1rem` (`rounded-2xl`) — within the product ceiling (12–16px), reads as a mounted plate rather than a soft SaaS card.
- Controls (inputs, buttons): unchanged from the app's existing shadcn radius (`--radius: 0.625rem`) — the auth world does not reinvent standard form-control shape.
- Four 6px corner rivets on the plate only, once per panel — the single permitted "hardware" ornament; never per-field, never repeated as a decorative border pattern.

## Components

### Buttons
Standard shadcn `Button` component, unmodified. The submit ("Sign in" / "Verify") button uses the `default` variant, which now resolves to the patina-teal primary within the auth scene. No custom button shape or new variant was introduced — the "buzzer" identity comes from the adjacent status LED, not from reshaping the button itself.

### Inputs / Fields
Standard shadcn `Input`/`Label`, unmodified components. Host/port fields add `font-mono tabular-nums` at the call site. Labels add the nameplate utility classes at the call site (see Typography). No new form-control primitives were created. The login form's identity field is labeled "Email address" (still `type="text"`, not `type="email"` — some real IMAP servers authenticate with a bare non-email username, and the stricter input type would block submitting one), not "Username" — true for the overwhelming majority of IMAP providers by label alone — while the underlying request field stays `imapUsername` per the backend contract.

### Advanced disclosure
Host/port/security are real, required fields (the backend does a live IMAP connection with exactly what's submitted — no server-side default or autodiscovery exists), but most people never need to see them. They're tucked behind a closed-by-default shadcn `Collapsible` labeled "Advanced" on the login form, using the same nameplate typography as field labels. This is the one place on the auth surface that hides a required field by default; don't extend the pattern to email/password.

### Auth Status LED (signature component)
`auth-status-led` — an 8px dot beside the submit button reflecting request state: off/idle (border-toned), pulsing patina-teal while a request is in flight (`prefers-reduced-motion` swaps the pulse for a steady lit dot), and destructive-toned briefly on error, timed with the existing error banner. This is the one signature interaction on the surface; it exists to convey real state, not for decoration.

## Do's and Don'ts

### Do:
- Keep the plate substrate calm and legible; spend saturation only on the buzzer button and its LED.
- Reuse standard shadcn primitives (`Button`, `Input`, `Label`) everywhere; express the world through layout, tone, and the one signature LED, not through reinvented controls.
- Extend this exact token set (not a reinterpretation of it) when a later pass brings the mailbox shell, filters, and security screens into the same world.

### Don't:
- Don't add a second decorative font family beyond the one deliberate monospace use on technical fields.
- Don't add drop shadows to the plate; the bevel is inset-only.
- Don't repeat the corner-rivet motif per field or as a border pattern — it is a once-per-panel signature, not a texture.
- Don't reskin the mailbox/sidebar/filters/security surfaces under this token set without deliberately extending this file first — they are still on default shadcn tokens by choice.
