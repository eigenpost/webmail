/** Choices for `PreferenceChoiceGroup` (components/preference-choice-group.tsx). */
import { t, type TranslationKey, type TranslationValues } from '@/i18n'
import type { KnownPreferences, PreferenceField } from '@/lib/preferences'

export interface Choice<K extends PreferenceField> {
  value: NonNullable<KnownPreferences[K]>
  label: string
}

/**
 * A choice whose label is looked up in the active language each time it's read, so the lists
 * below can be constants without freezing English in at load; the section showing them re-renders
 * on a language change.
 */
export function choice<V extends string | number | boolean>(
  value: V,
  key: TranslationKey,
  values?: TranslationValues,
): { value: V; readonly label: string } {
  return {
    value,
    get label() {
      return t(key, values)
    },
  }
}

/** Choices for a boolean field. */
export const ON_OFF: ReadonlyArray<{ value: boolean; label: string }> = [
  choice(true, 'settings.choice.on'),
  choice(false, 'settings.choice.off'),
]
