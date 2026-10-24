import { useContext } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import type { Clock } from '@/lib/format-date'
import { preferenceOf } from '@/lib/preferences'

/**
 * The person's clock for the `format-date.ts` helpers and `attributionLine` (spec 020
 * R4): `12h`/`24h`, or undefined to follow the locale. Undefined outside a
 * `PreferencesProvider` too, so components rendered alone keep working.
 */
export function useClock(): Clock | undefined {
  const value = useContext(PreferencesContext)
  if (value === null) return undefined
  const clock = preferenceOf(value.preferences, 'clock')
  return clock === 'locale' ? undefined : clock
}
