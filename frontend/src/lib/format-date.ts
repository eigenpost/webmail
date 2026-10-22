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

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(locale: string | undefined, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const key = `${locale ?? ''}|${JSON.stringify(options)}`
  let cached = formatters.get(key)
  if (!cached) {
    cached = new Intl.DateTimeFormat(locale, options)
    formatters.set(key, cached)
  }
  return cached
}

/** Whole local calendar days from `earlier` to `later` (DST-safe). */
function calendarDaysBetween(earlier: Date, later: Date): number {
  const a = new Date(earlier.getFullYear(), earlier.getMonth(), earlier.getDate())
  const b = new Date(later.getFullYear(), later.getMonth(), later.getDate())
  return Math.round((b.getTime() - a.getTime()) / 86_400_000)
}

/**
 * The message pane's date (contract `specs/019-mail-design-pass/contracts/ui.md`):
 * "Today 11:21", "Yesterday 09:02", weekday and time within the last 6 days ("Tue 14:05"),
 * day and short month this year ("12 Oct"), else with the year ("12 Oct 2025"). Local
 * calendar days; times and names per `locale` (default the user's). Unparseable input is
 * returned unchanged.
 */
export function formatMessageDate(date: string, now: Date = new Date(), locale?: string): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date

  const time = formatter(locale, { hour: '2-digit', minute: '2-digit' }).format(parsed)
  const days = calendarDaysBetween(parsed, now)
  if (days === 0) return `Today ${time}`
  if (days === 1) return `Yesterday ${time}`
  if (days > 1 && days <= 6) return `${formatter(locale, { weekday: 'short' }).format(parsed)} ${time}`
  if (parsed.getFullYear() === now.getFullYear()) {
    return formatter(locale, { day: 'numeric', month: 'short' }).format(parsed)
  }
  return formatter(locale, { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}

/** Full date and time, for a date's `title`. Unparseable input is returned unchanged. */
export function formatFullDate(date: string, locale?: string): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date
  return formatter(locale, { dateStyle: 'full', timeStyle: 'short' }).format(parsed)
}
