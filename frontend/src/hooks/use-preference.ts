import { useContext } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import { DEFAULT_PREFERENCES, preferenceOf, type PreferenceField } from '@/lib/preferences'

/**
 * One preference's value (spec 020 R11), or its default outside a `PreferencesProvider`,
 * so components rendered alone keep today's behaviour.
 */
export function usePreference<K extends PreferenceField>(field: K): ReturnType<typeof preferenceOf<K>> {
  const value = useContext(PreferencesContext)
  if (value === null) return DEFAULT_PREFERENCES[field]
  return preferenceOf(value.preferences, field)
}
