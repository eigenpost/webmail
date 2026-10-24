/**
 * One preference as a segmented set of toggle buttons (`aria-pressed`) inside a labelled
 * group (spec 020 R7, R11). Booleans use the same control with On · Off (`ON_OFF` in lib/preference-choices.ts). Every
 * change goes through `usePreferences()`, which applies it at once and saves it in the
 * background. `description` is the one muted line under the label (contracts/ui.md
 * "Settings copy"); `renderChoice` replaces a choice's label with its own content (examples).
 */
import { useId, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { usePreferences } from '@/context/preferences-context'
import type { Choice } from '@/lib/preference-choices'
import { preferenceOf, type PreferenceField } from '@/lib/preferences'
import { cn } from '@/lib/utils'

export function PreferenceChoiceGroup<K extends PreferenceField>({
  field,
  label,
  description,
  choices,
  renderChoice,
}: {
  field: K
  label: string
  description?: string
  choices: ReadonlyArray<Choice<K>>
  renderChoice?: (choice: Choice<K>) => ReactNode
}) {
  const { preferences, setPreference } = usePreferences()
  const current = preferenceOf(preferences, field)
  const labelId = useId()
  const descriptionId = useId()

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-col gap-0.5">
        <span id={labelId} className="text-sm font-medium">
          {label}
        </span>
        {description && (
          <p id={descriptionId} className="text-xs text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      <div
        role="group"
        aria-labelledby={labelId}
        aria-describedby={description ? descriptionId : undefined}
        className="inline-flex w-fit max-w-full flex-wrap gap-0.5 rounded-lg bg-muted p-0.5"
      >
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
              {renderChoice ? renderChoice(choice) : choice.label}
            </Button>
          )
        })}
      </div>
    </div>
  )
}
