/**
 * The person's preferences. `PreferencesProvider`
 * (preferences-provider.tsx) holds them: this device's copy at once, the server's
 * document after sign-in, changes saved in the background.
 */
import { createContext, useContext } from 'react'
import type { CalendarAccountField, KnownPreferences, PreferenceField, Preferences } from '@/lib/preferences'

export interface PreferencesValue {
  /** Absent field = its default (`preferenceOf`). Unknown fields are carried. */
  preferences: Preferences
  /** Applies at once and saves in the background; `null` removes the field (default). Also takes
   * an account's default calendar id and its hidden calendar ids. */
  setPreference: {
    <K extends PreferenceField>(field: K, value: NonNullable<KnownPreferences[K]> | null): void
    (field: CalendarAccountField, value: string | string[] | null): void
  }
  /** Removes the pane widths. */
  resetLayout: () => void
  /** Stores `accountId`'s folder order; `null` removes it. */
  setFolderOrder: (accountId: string, names: string[] | null) => void
  /** Stores the folders `accountId` notifies for; `null` removes the choice (the Inbox again). */
  setNotifyFolders: (accountId: string, names: string[] | null) => void
}

export const PreferencesContext = createContext<PreferencesValue | null>(null)

export function usePreferences(): PreferencesValue {
  const value = useContext(PreferencesContext)
  if (value === null) {
    throw new Error('usePreferences must be used within a PreferencesProvider')
  }
  return value
}
