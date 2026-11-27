/**
 * `formatCompactTimestamp` renders a message's envelope date the way standard desktop
 * mail clients (Gmail/Outlook) do in a list view: a bare time for something received
 * today, a short month+day once it's no longer today but still this calendar year, and
 * a month+day+year once the year itself needs disambiguating — never the full verbose
 * date-and-time string `message-list.tsx` used to show via `Date.prototype.toLocaleString`.
 *
 * Deliberately built on `Intl.DateTimeFormat` alone — no date library —
 * since none of this needs timezone conversion or recurrence, and `Intl` already knows
 * every language's month names and orders. Printed in `formatLocale()`. "Today" and "this year" are evaluated against
 * the *local* calendar day/year (via `Date`'s local getters), matching what a person
 * actually sees on their own clock, not UTC.
 */

import { getLanguage, t } from '@/i18n'

// A user setting will supply this; until then callers pass nothing.
/** 12- or 24-hour time; undefined follows the locale. */
export type Clock = '12h' | '24h'

/**
 * The locale dates and numbers are printed in: the active language, with the browser's region when
 * the browser speaks that same language, so an English reader in Britain still sees "12 Oct" and
 * 24-hour times while a German one sees German month names. Read on every call, never once at load,
 * because the language can change while the page is open.
 */
export function formatLocale(): string {
  const language = getLanguage()
  const base = language.split('-')[0].toLowerCase()
  const browser = navigator.languages.length > 0 ? navigator.languages : [navigator.language]
  return browser.find((tag) => tag.split('-')[0].toLowerCase() === base) ?? language
}

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(requested: string | undefined, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const locale = requested ?? formatLocale()
  const key = `${locale}|${JSON.stringify(options)}`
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
  const locale = formatLocale()
  if (sameDay) return formatter(locale, timeOptions(locale, clock)).format(parsed)

  const sameYear = parsed.getFullYear() === now.getFullYear()
  return sameYear
    ? formatter(locale, { month: 'short', day: 'numeric' }).format(parsed)
    : formatter(locale, { month: 'short', day: 'numeric', year: 'numeric' }).format(parsed)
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
 * calendar days; times and names per `locale` (default `formatLocale()`). Unparseable input is
 * returned unchanged.
 */
export function formatMessageDate(date: string, now: Date = new Date(), locale?: string, clock?: Clock): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date

  const time = formatter(locale, timeOptions(locale, clock)).format(parsed)
  const days = calendarDaysBetween(parsed, now)
  // Whole phrases, not a word glued to the time, because languages order and inflect them differently.
  if (days === 0) return t('common.date.today', { time })
  if (days === 1) return t('common.date.yesterday', { time })
  if (days > 1 && days <= 6) {
    return t('common.date.weekdayTime', { weekday: formatter(locale, { weekday: 'short' }).format(parsed), time })
  }
  if (parsed.getFullYear() === now.getFullYear()) {
    return formatter(locale, { day: 'numeric', month: 'short' }).format(parsed)
  }
  return formatter(locale, { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}

/**
 * When a scheduled message goes out, always with its time: "Today 08:00", "Tomorrow 08:00", weekday and
 * time within the next 6 days ("Mon 08:00"), else the day, short month and time, with the year when it
 * isn't this one. Local calendar days, as `formatMessageDate`. Unparseable input is returned unchanged.
 */
export function formatSendTime(date: string, now: Date = new Date(), locale?: string, clock?: Clock): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date

  const time = formatter(locale, timeOptions(locale, clock)).format(parsed)
  const days = calendarDaysBetween(now, parsed)
  if (days === 0) return t('common.date.today', { time })
  if (days === 1) return t('common.date.tomorrow', { time })
  if (days > 1 && days <= 6) {
    return t('common.date.weekdayTime', { weekday: formatter(locale, { weekday: 'short' }).format(parsed), time })
  }
  const sameYear = parsed.getFullYear() === now.getFullYear()
  return formatter(locale, {
    day: 'numeric',
    month: 'short',
    ...(sameYear ? {} : { year: 'numeric' }),
    ...timeOptions(locale, clock),
  }).format(parsed)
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
 * auto-reply's first and last days. Other input is returned unchanged. */
export function formatCalendarDay(day: string, locale?: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (match === null) return day
  const parsed = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
  return formatter(locale, { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}

/** A local calendar day (`YYYY-MM-DD`) as a `Date` at its midnight, or `null` when it isn't one. */
function localDay(day: string): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  return match === null ? null : new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
}

/** Two calendar days (`YYYY-MM-DD`) as one short range in the local format, "20–27 Nov", with the
 * year only when either day is outside this one. Equal days print once. Other input is returned
 * joined unchanged. */
export function formatDayRange(start: string, end: string, now: Date = new Date(), locale?: string): string {
  const from = localDay(start)
  const to = localDay(end)
  if (from === null || to === null) return `${start} – ${end}`
  const thisYear = from.getFullYear() === now.getFullYear() && to.getFullYear() === now.getFullYear()
  const options: Intl.DateTimeFormatOptions = thisYear
    ? { day: 'numeric', month: 'short' }
    : { day: 'numeric', month: 'short', year: 'numeric' }
  return formatter(locale, options).formatRange(from, to)
}

/** A calendar day (`YYYY-MM-DD`) as "20 Nov", with the year only outside this one. Other input is
 * returned unchanged. */
export function formatShortDay(day: string, now: Date = new Date(), locale?: string): string {
  const parsed = localDay(day)
  if (parsed === null) return day
  const options: Intl.DateTimeFormatOptions =
    parsed.getFullYear() === now.getFullYear()
      ? { day: 'numeric', month: 'short' }
      : { day: 'numeric', month: 'short', year: 'numeric' }
  return formatter(locale, options).format(parsed)
}
