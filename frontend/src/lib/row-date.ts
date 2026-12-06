import { formatCompactTimestamp, formatLocale, type Clock } from '@eigenpost/i18n/format-date'
import { t } from '@/i18n'

/** One weekday formatter per language: a list builds many rows. */
const weekdays = new Map<string, Intl.DateTimeFormat>()
function weekday(date: Date): string {
  const locale = formatLocale()
  let format = weekdays.get(locale)
  if (format === undefined) {
    format = new Intl.DateTimeFormat(locale, { weekday: 'short' })
    weekdays.set(locale, format)
  }
  return format.format(date)
}

/** Whole local calendar days from `earlier` to `later`. */
function daysBetween(earlier: Date, later: Date): number {
  const a = new Date(earlier.getFullYear(), earlier.getMonth(), earlier.getDate())
  const b = new Date(later.getFullYear(), later.getMonth(), later.getDate())
  return Math.round((b.getTime() - a.getTime()) / 86_400_000)
}

/** A list row's date in the reading pane's words, without the time the pane adds after them:
 * today's time, "Yesterday", the weekday within the last six days, else the day (with the year
 * when it isn't this one). Unparseable input is returned unchanged. */
export function formatRowDate(date: string, clock?: Clock, now: Date = new Date()): string {
  const parsed = new Date(date)
  if (Number.isNaN(parsed.getTime())) return date
  const days = daysBetween(parsed, now)
  if (days === 1) return t('list.row.yesterday')
  if (days > 1 && days <= 6) return weekday(parsed)
  return formatCompactTimestamp(date, clock)
}
