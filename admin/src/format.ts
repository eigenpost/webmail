/** Sizes as people read them, in the language showing: "1.2 GB", "340 kB". */
import { formatLocale } from '@imapio/i18n/format-date'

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
