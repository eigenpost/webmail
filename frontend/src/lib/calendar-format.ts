/**
 * How the calendar prints dates and times: in the locale `format-date.ts` prints mail in, with the
 * person's clock. Built on the same `formatLocale` and `timeOptions`, so a time reads the same in the
 * calendar as in the message list.
 */
import { formatLocale, timeOptions, type Clock } from '@eigenpost/i18n/format-date'

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const locale = formatLocale()
  const key = `${locale}|${JSON.stringify(options)}`
  let cached = formatters.get(key)
  if (!cached) {
    cached = new Intl.DateTimeFormat(locale, options)
    formatters.set(key, cached)
  }
  return cached
}

/** "09:00", or "9:00 AM" on a 12-hour clock. */
export function formatTime(date: Date, clock?: Clock): string {
  return formatter(timeOptions(formatLocale(), clock)).format(date)
}

/** The same in another time zone. */
export function formatTimeIn(date: Date, timeZone: string, clock?: Clock): string {
  return formatter({ ...timeOptions(formatLocale(), clock), timeZone }).format(date)
}

/** An hour mark in the week view's gutter: "09:00" or "9 AM". */
export function formatHour(hour: number, clock?: Clock): string {
  const date = new Date(2000, 0, 1, hour)
  const options = timeOptions(formatLocale(), clock)
  // A 12-hour clock reads its marks without ":00".
  const twelve = clock === '12h' || (clock === undefined && formatter({ hour: 'numeric' }).resolvedOptions().hourCycle?.startsWith('h1'))
  return formatter(twelve ? { hour: 'numeric', hourCycle: 'h12' } : options).format(date)
}

/** "Thursday 4 December", the agenda's heading; with the year outside this one. */
export function formatDayHeading(date: Date, now: Date = new Date()): string {
  return formatter({
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    ...(date.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }),
  }).format(date)
}

/** "December 2026" */
export function formatMonthTitle(date: Date): string {
  return formatter({ month: 'long', year: 'numeric' }).format(date)
}

/** "1–7 December 2026", a week's title. */
export function formatWeekTitle(start: Date, end: Date): string {
  return formatter({ day: 'numeric', month: 'long', year: 'numeric' }).formatRange(start, end)
}

/** "Thu" */
export function formatWeekdayShort(date: Date): string {
  return formatter({ weekday: 'short' }).format(date)
}

/** "T", a narrow column heading in the small month. */
export function formatWeekdayNarrow(date: Date): string {
  return formatter({ weekday: 'narrow' }).format(date)
}

/** "Thursday" */
export function formatWeekdayLong(date: Date): string {
  return formatter({ weekday: 'long' }).format(date)
}

/** "4" */
export function formatDayNumber(date: Date): string {
  return formatter({ day: 'numeric' }).format(date)
}

/** "4 December" */
export function formatDayMonth(date: Date): string {
  return formatter({ day: 'numeric', month: 'long' }).format(date)
}

/** "4 December 2026", a day's full name for screen readers. */
export function formatFullDay(date: Date): string {
  return formatter({ weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }).format(date)
}

/** "4 Dec 2026", a short day in the editor's read-only lines. */
export function formatShortDate(date: Date): string {
  return formatter({ day: 'numeric', month: 'short', year: 'numeric' }).format(date)
}

/** "Tue 12 May, 13:00 – 14:00", an event's days and times on one line; all-day as its days, `end`
 * being the day after the last. With the year outside this one. */
export function formatEventWhen(start: Date, end: Date, allDay: boolean, clock?: Clock, now: Date = new Date()): string {
  const day: Intl.DateTimeFormatOptions = {
    weekday: 'short',
    day: 'numeric',
    month: 'short',
    ...(start.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }),
  }
  if (allDay) {
    const last = new Date(end.getFullYear(), end.getMonth(), end.getDate() - 1)
    return last <= start ? formatter(day).format(start) : formatter(day).formatRange(start, last)
  }
  if (end <= start) return formatter({ ...day, ...timeOptions(formatLocale(), clock) }).format(start)
  return formatter({ ...day, ...timeOptions(formatLocale(), clock) }).formatRange(start, end)
}
