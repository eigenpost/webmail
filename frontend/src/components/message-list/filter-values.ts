/** Changing the list's filters, and the date filter's choices. A preset is stored as its dates, so
 * an address means the same days whenever it's opened; the choice is read back from the dates. */
import type { SearchFilters } from '@eigenpost/api/types'
import { hasFilters } from '@/lib/mail-route'

/** `filters` with `patch` applied, or `undefined` once nothing is left on. */
export function patchFilters(filters: SearchFilters | undefined, patch: Partial<SearchFilters>): SearchFilters | undefined {
  const next: SearchFilters = { ...filters, ...patch }
  for (const key of Object.keys(next) as (keyof SearchFilters)[]) {
    const value = next[key]
    if (value === undefined || value === false || value === '' || value === 0) delete next[key]
  }
  return hasFilters(next) ? next : undefined
}

export type DateChoice = 'any' | 'today' | 'last7' | 'last30' | 'custom'

/** How many days back each preset starts, today counting as one. */
const PRESET_DAYS: Record<'today' | 'last7' | 'last30', number> = { today: 1, last7: 7, last30: 30 }

/** `date` as a local `YYYY-MM-DD`. */
export function dayOf(date: Date): string {
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${date.getFullYear()}-${month}-${day}`
}

/** The range a preset covers on `now`'s day. */
export function presetRange(preset: keyof typeof PRESET_DAYS, now: Date = new Date()): { since: string; until: string } {
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - (PRESET_DAYS[preset] - 1))
  return { since: dayOf(start), until: dayOf(now) }
}

/** The choice `filters`' dates make on `now`'s day: a preset only while they are still that preset's
 * days, else custom. */
export function dateChoiceOf(filters: SearchFilters | undefined, now: Date = new Date()): DateChoice {
  const since = filters?.since
  const until = filters?.until
  if (!since && !until) return 'any'
  for (const preset of ['today', 'last7', 'last30'] as const) {
    const range = presetRange(preset, now)
    if (range.since === since && range.until === until) return preset
  }
  return 'custom'
}
