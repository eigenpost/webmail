/**
 * Settings → Appearance (spec 020 US1, US2 AS3, research R7): theme, density and clock,
 * each a segmented set of toggle buttons (`aria-pressed`) inside a labelled group, and
 * "Reset layout" for the pane widths. Every change goes through `usePreferences()`, which
 * applies it at once and saves it in the background.
 */
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import { usePreferences } from '@/context/preferences-context'
import { preferenceOf, type KnownPreferences } from '@/lib/preferences'
import { cn } from '@/lib/utils'

type ChoiceField = 'theme' | 'density' | 'clock'

interface Choice<K extends ChoiceField> {
  value: NonNullable<KnownPreferences[K]>
  label: string
}

const THEMES: Array<Choice<'theme'>> = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'System' },
]

const DENSITIES: Array<Choice<'density'>> = [
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'compact', label: 'Compact' },
]

const CLOCKS: Array<Choice<'clock'>> = [
  { value: 'locale', label: 'Automatic' },
  { value: '12h', label: '12-hour' },
  { value: '24h', label: '24-hour' },
]

export function AppearanceSettingsSection() {
  const { preferences, resetLayout } = usePreferences()
  const layoutSet = preferences.sidebarWidth !== undefined || preferences.listWidth !== undefined

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Appearance</h2>
      <ChoiceGroup field="theme" label="Theme" choices={THEMES} />
      <ChoiceGroup field="density" label="Density" choices={DENSITIES} />
      <ChoiceGroup field="clock" label="Clock" choices={CLOCKS} />
      <div>
        <Button variant="outline" disabled={!layoutSet} onClick={resetLayout}>
          Reset layout
        </Button>
      </div>
    </div>
  )
}

function ChoiceGroup<K extends ChoiceField>({
  field,
  label,
  choices,
}: {
  field: K
  label: string
  choices: Array<Choice<K>>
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
              key={choice.value}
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
