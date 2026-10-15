/**
 * DIRECTION CONTRACT — auth surface (login + two-factor)
 *
 * THESIS: signing in to Imapio is being buzzed into a building you already belong
 * to, not filling out a signup form — refuses the centered-white-card SaaS login
 * the category always ships.
 * OWN-WORLD: an apartment intercom/buzzer panel — a patinated teal-bronze plate
 * mounted on a plain wall, engraved nameplate labels, a brass buzzer accent, four
 * corner rivets, a status LED that tracks the request live.
 * STORY: a person reads their own real connection details off the plate, presses
 * the buzzer, watches the LED confirm the call went through, and is let straight
 * into their own inbox.
 * FIRST VIEWPORT: one centered plate on a quiet wall; nameplate + title at the
 * plate's head, fields stacked as engraved rows, the buzzer (submit) anchored at
 * the foot beside its LED; the theme toggle sits free on the wall, not inside the
 * plate.
 * FORM: assigned direction #5 of a 7-candidate resonance-ordered list (apartment
 * intercom/buzzer panel), concept-seed key 11014761 — beat dealt challengers #2
 * (oscilloscope signal bench) and #3 (creator-hardware keycap grid) on audience
 * identification and product clarity for a general-consumer login moment.
 *
 * See DESIGN.md for the full token set. This world currently governs the auth
 * surfaces only — the mailbox shell and everything past login is unchanged.
 */
import { type ReactNode } from 'react'
import { ThemeToggle } from '@/components/theme-toggle'

export interface AuthShellProps {
  title: string
  subtitle?: string
  children: ReactNode
}

export function AuthShell({ title, subtitle, children }: AuthShellProps) {
  return (
    <div className="auth-scene relative flex min-h-app items-center justify-center bg-background p-4 sm:p-6">
      <div className="absolute top-4 right-4 sm:top-6 sm:right-6">
        <ThemeToggle />
      </div>

      <div className="w-full max-w-sm">
        <div className="auth-panel-bevel relative rounded-2xl border border-border bg-card p-6 sm:p-8">
          <span className="auth-rivet auth-rivet-tl" aria-hidden="true" />
          <span className="auth-rivet auth-rivet-tr" aria-hidden="true" />
          <span className="auth-rivet auth-rivet-bl" aria-hidden="true" />
          <span className="auth-rivet auth-rivet-br" aria-hidden="true" />

          <header className="mb-6 flex flex-col items-center gap-1.5 text-center">
            <p className="text-[0.6875rem] font-semibold tracking-[0.12em] text-muted-foreground uppercase">
              Imapio
            </p>
            <h1 className="text-lg font-semibold text-foreground">{title}</h1>
            {subtitle && <p className="text-sm text-muted-foreground">{subtitle}</p>}
          </header>

          {children}
        </div>
      </div>
    </div>
  )
}
