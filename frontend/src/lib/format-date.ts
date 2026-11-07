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

// A user setting will supply this; until then callers pass nothing.
/** 12- or 24-hour time; undefined follows the locale. */
export type Clock = '12h' | '24h'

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

/**
 * The time options every time in this module is printed with. A 24-hour clock pads the
 * hour ("09:02"), a 12-hour one doesn't ("9:02 AM"). With no clock the locale decides
 * both the cycle and the padding, as its own short time does (en-GB "09:02", en-US
 * "9:02 AM"); `hour: 'numeric'` alone would print en-GB as "9:02".
 */
export function timeOptions(locale: string | undefined, clock?: Clock): Intl.DateTimeFormatOptions {
  if (clock) {
    return {
      hour: clock === '24h' ? '2-digit' : 'numeric',
      minute: '2-digit',
      hourCycle: clock === '24h' ? 'h23' : 'h12',
    }
  }
  const nine = formatter(locale, { timeStyle: 'short' }).formatToParts(new Date(2000, 0, 1, 9))
  const padded = nine.find((part) => part.type === 'hour')?.value.length === 2
  return { hour: padded ? '2-digit' : 'numeric', minute: '2-digit' }
}

/**
 * Formats `dateInput` (a parseable date string, e.g. a message envelope's `date` field)
 * into a compact, age-appropriate label. Falls back to `dateInput` itself, unchanged,
 * when it doesn't parse as a valid date — matching `message-list.tsx`'s pre-existing
 * fallback behavior for an unparseable envelope date, so a broken/missing date never
 * renders as blank or "Invalid Date".
 */
export function formatCompactTimestamp(dateInput: string, clock?: Clock): string {
  const parsed = new Date(dateInput)
  if (Number.isNaN(parsed.getTime())) return dateInput

  const now = new Date()
  const sameDay =
    parsed.getFullYear() === now.getFullYear() &&
    parsed.getMonth() === now.getMonth() &&
    parsed.getDate() === now.getDate()
  if (sameDay) return formatter(undefined, timeOptions(undefined, clock)).format(parsed)

  const sameYear = parsed.getFullYear() === now.getFullYear()
  return sameYear
    ? formatter(undefined, { month: 'short', day: 'numeric' }).format(parsed)
    : formatter(undefined, { month: 'short', day: 'numeric', year: 'numeric' }).format(parsed)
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
export function formatMessageDate(date: string, now: Date = new Date(), locale?: string, clock?: Clock): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date

  const time = formatter(locale, timeOptions(locale, clock)).format(parsed)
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
export function formatFullDate(date: string, locale?: string, clock?: Clock): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date
  return formatter(locale, {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    year: 'numeric',
    ...timeOptions(locale, clock),
  }).format(parsed)
}

/** A calendar day (`YYYY-MM-DD`, no time or zone) as "13 Nov 2026" in the local format: the
 * auto-reply's first and last days (specs/023). Other input is returned unchanged. */
export function formatCalendarDay(day: string, locale?: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (match === null) return day
  const parsed = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
  return formatter(locale, { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}
