/**
 * `formatCompactTimestamp` renders a message's envelope date the way standard desktop
 * mail clients (Gmail/Outlook) do in a list view: a bare time for something received
 * today, a short month+day once it's no longer today but still this calendar year, and
 * a month+day+year once the year itself needs disambiguating — never the full verbose
 * date-and-time string `message-list.tsx` used to show via `Date.prototype.toLocaleString`.
 *
 * Deliberately built on `Intl.DateTimeFormat` alone (research.md §6) — no date library —
 * since none of this needs timezone conversion, recurrence, or locale-negotiation beyond
 * what the browser already gives for free. "Today" and "this year" are evaluated against
 * the *local* calendar day/year (via `Date`'s local getters), matching what a person
 * actually sees on their own clock, not UTC.
 */

const TIME_ONLY = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })
const MONTH_DAY = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' })
const MONTH_DAY_YEAR = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', year: 'numeric' })

/**
 * Formats `dateInput` (a parseable date string, e.g. a message envelope's `date` field)
 * into a compact, age-appropriate label. Falls back to `dateInput` itself, unchanged,
 * when it doesn't parse as a valid date — matching `message-list.tsx`'s pre-existing
 * fallback behavior for an unparseable envelope date, so a broken/missing date never
 * renders as blank or "Invalid Date".
 */
export function formatCompactTimestamp(dateInput: string): string {
  const parsed = new Date(dateInput)
  if (Number.isNaN(parsed.getTime())) return dateInput

  const now = new Date()
  const sameDay =
    parsed.getFullYear() === now.getFullYear() &&
    parsed.getMonth() === now.getMonth() &&
    parsed.getDate() === now.getDate()
  if (sameDay) return TIME_ONLY.format(parsed)

  const sameYear = parsed.getFullYear() === now.getFullYear()
  return sameYear ? MONTH_DAY.format(parsed) : MONTH_DAY_YEAR.format(parsed)
}
