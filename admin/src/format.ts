/** Sizes as people read them, in the language showing: "1.2 GB", "340 kB". */
import { formatLocale, timeOptions } from '@eigenpost/i18n/format-date'

const UNITS = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte'] as const

export function formatSize(bytes: number): string {
  let value = bytes
  let unit = 0
  while (value >= 1000 && unit < UNITS.length - 1) {
    value /= 1000
    unit += 1
  }
  return new Intl.NumberFormat(formatLocale(), {
    style: 'unit',
    unit: UNITS[unit],
    unitDisplay: 'short',
    maximumFractionDigits: value < 10 && unit > 0 ? 1 : 0,
  }).format(value)
}

/** A count in the language showing. */
export function formatCount(value: number): string {
  return new Intl.NumberFormat(formatLocale()).format(value)
}

/** A day with its year, in the language showing: "7 Nov 2026". */
export function formatDay(iso: string): string {
  const parsed = new Date(iso)
  if (Number.isNaN(parsed.getTime())) return iso
  return new Intl.DateTimeFormat(formatLocale(), { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}

/** Two moments as one short range of days, in the language showing: "3–4 Dec 2026". */
export function formatPeriod(start: string, end: string): string {
  const from = new Date(start)
  const to = new Date(end)
  if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) return `${start} – ${end}`
  // A range must run forwards; a report with its ends swapped still reads.
  if (from > to) return formatPeriod(end, start)
  return new Intl.DateTimeFormat(formatLocale(), { day: 'numeric', month: 'short', year: 'numeric' }).formatRange(from, to)
}

/** A clock time, "14:05" or "2:05 PM" as the language has it: when a list was last loaded. */
export function formatClock(at: Date): string {
  const locale = formatLocale()
  return new Intl.DateTimeFormat(locale, timeOptions(locale)).format(at)
}

const AGE_UNITS: ReadonlyArray<[Intl.RelativeTimeFormatUnit, number]> = [
  ['day', 86_400_000],
  ['hour', 3_600_000],
  ['minute', 60_000],
]

/** How long ago `at` was, in words ("5 min. ago"), in the language showing. */
export function formatAge(at: string, now: number = Date.now()): string {
  const elapsed = Date.parse(at) - now
  const format = new Intl.RelativeTimeFormat(formatLocale(), { numeric: 'auto', style: 'short' })
  for (const [unit, size] of AGE_UNITS) {
    if (Math.abs(elapsed) >= size) return format.format(Math.round(elapsed / size), unit)
  }
  return format.format(0, 'minute')
}
