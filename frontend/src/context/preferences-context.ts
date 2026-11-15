/**
 * The person's preferences (spec 020 FR-001, research R2). `PreferencesProvider`
 * (preferences-provider.tsx) holds them: this device's copy at once, the server's
 * document after sign-in, changes saved in the background.
 */
import { createContext, useContext } from 'react'
import type { KnownPreferences, NotifyDetail, NotifyStyle, PreferenceField, Preferences } from '@/lib/preferences'

export interface PreferencesValue {
  /** Absent field = its default (`preferenceOf`). Unknown fields are carried. */
  preferences: Preferences
  /** Applies at once and saves in the background; `null` removes the field (default). */
  setPreference: <K extends PreferenceField>(field: K, value: NonNullable<KnownPreferences[K]> | null) => void
  /** Removes both pane widths. */
  resetLayout: () => void
  /** Stores `accountId`'s folder order; `null` removes it. */
  setFolderOrder: (accountId: string, names: string[] | null) => void
  /** Stores the folders `accountId` notifies for; `null` removes the choice (the Inbox again). */
  setNotifyFolders: (accountId: string, names: string[] | null) => void
  /** Stores how `accountId`'s new mail is shown; a `null` field removes it (its default). */
  setNotifyChoice: (accountId: string, choice: { style?: NotifyStyle | null; detail?: NotifyDetail | null }) => void
}

export const PreferencesContext = createContext<PreferencesValue | null>(null)

export function usePreferences(): PreferencesValue {
  const value = useContext(PreferencesContext)
  if (value === null) {
    throw new Error('usePreferences must be used within a PreferencesProvider')
  }
  return value
}
