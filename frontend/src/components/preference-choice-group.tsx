/**
 * One preference as a segmented set of toggle buttons (`aria-pressed`) inside a labelled
 * group (spec 020 R7, R11). Booleans use the same control with On · Off (`ON_OFF` in lib/preference-choices.ts). Every
 * change goes through `usePreferences()`, which applies it at once and saves it in the
 * background.
 */
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import { usePreferences } from '@/context/preferences-context'
import type { Choice } from '@/lib/preference-choices'
import { preferenceOf, type PreferenceField } from '@/lib/preferences'
import { cn } from '@/lib/utils'

export function PreferenceChoiceGroup<K extends PreferenceField>({
  field,
  label,
  choices,
}: {
  field: K
  label: string
  choices: ReadonlyArray<Choice<K>>
}) {
  const { preferences, setPreference } = usePreferences()
  const current = preferenceOf(preferences, field)
  const labelId = useId()

  return (
    <div className="flex flex-col gap-2">
      <span id={labelId} className="text-sm font-medium">
        {label}
      </span>
      <div role="group" aria-labelledby={labelId} className="inline-flex w-fit flex-wrap gap-0.5 rounded-lg bg-muted p-0.5">
        {choices.map((choice) => {
          const pressed = current === choice.value
          return (
            <Button
              key={String(choice.value)}
              variant="ghost"
              aria-pressed={pressed}
              onClick={() => setPreference(field, choice.value)}
              className={cn(
                'px-3 text-muted-foreground hover:text-foreground',
                pressed && 'bg-background text-foreground shadow-sm hover:bg-background dark:bg-input/50 dark:hover:bg-input/50',
              )}
            >
              {choice.label}
            </Button>
          )
        })}
      </div>
    </div>
  )
}
