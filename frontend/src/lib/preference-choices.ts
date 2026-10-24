/** Choices for `PreferenceChoiceGroup` (components/preference-choice-group.tsx). */
import type { KnownPreferences, PreferenceField } from '@/lib/preferences'

export interface Choice<K extends PreferenceField> {
  value: NonNullable<KnownPreferences[K]>
  label: string
}

/** Choices for a boolean field. */
export const ON_OFF: ReadonlyArray<{ value: boolean; label: string }> = [
  { value: true, label: 'On' },
  { value: false, label: 'Off' },
]
