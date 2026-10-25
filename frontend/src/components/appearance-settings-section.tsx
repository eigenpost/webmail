/**
 * Settings → Appearance (spec 020 US1, US2 AS3, research R7, R11): theme, density, clock,
 * text size, sender pictures, preview line, reading pane, contrast and motion, each a
 * `PreferenceChoiceGroup`, and "Reset layout" for the pane widths.
 */
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF, type Choice } from '@/lib/preference-choices'
import { usePreferences } from '@/context/preferences-context'
import { formatCompactTimestamp } from '@/lib/format-date'
import { cn } from '@/lib/utils'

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

const TEXT_SIZES: Array<Choice<'textSize'>> = [
  { value: 'small', label: 'Small' },
  { value: 'default', label: 'Default' },
  { value: 'large', label: 'Large' },
]

const READING_PANES: Array<Choice<'readingPane'>> = [
  { value: 'right', label: 'Right' },
  { value: 'off', label: 'Off' },
]

const CONTRASTS: Array<Choice<'contrast'>> = [
  { value: 'standard', label: 'Standard' },
  { value: 'high', label: 'High' },
]

const MOTIONS: Array<Choice<'reduceMotion'>> = [
  { value: 'system', label: 'System' },
  { value: 'always', label: 'Always' },
]

/** "Aa" at each text size, relative to the default (not through the global attribute). */
const TEXT_SIZE_SAMPLE: Record<Choice<'textSize'>['value'], string> = {
  small: 'text-[0.875em]',
  default: 'text-[1em]',
  large: 'text-[1.125em]',
}

/** 14:05 today, printed with the choice's clock (Automatic follows the locale). */
function sampleTime(clock: Choice<'clock'>['value']): string {
  const now = new Date()
  const sample = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 14, 5)
  return formatCompactTimestamp(sample.toISOString(), clock === 'locale' ? undefined : clock)
}

export function AppearanceSettingsSection() {
  const { preferences, resetLayout } = usePreferences()
  const resetId = useId()
  const layoutSet = preferences.sidebarWidth !== undefined || preferences.listWidth !== undefined

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Appearance</h2>
      <PreferenceChoiceGroup
        field="theme"
        label="Theme"
        description="Light, dark, or follow your device."
        choices={THEMES}
      />
      <PreferenceChoiceGroup
        field="density"
        label="Density"
        description="How much space the message list uses. Compact hides the preview line"
        choices={DENSITIES}
      />
      <PreferenceChoiceGroup
        field="clock"
        label="Clock"
        description="How times are shown everywhere."
        choices={CLOCKS}
        renderChoice={(choice) => (
          <>
            {choice.label}
            {/* For the accessible name "Automatic · 14:05"; flex drops the space on screen. */}{' '}
            <span className="tabular-nums">· {sampleTime(choice.value)}</span>
          </>
        )}
      />
      <PreferenceChoiceGroup
        field="textSize"
        label="Text size"
        description="Size of text across Imapio. Emails keep their own sizes."
        choices={TEXT_SIZES}
        renderChoice={(choice) => (
          <>
            <span aria-hidden="true" className={cn('leading-none', TEXT_SIZE_SAMPLE[choice.value])}>
              Aa
            </span>
            {choice.label}
          </>
        )}
      />
      <PreferenceChoiceGroup
        field="senderPictures"
        label="Sender pictures"
        description="Show the sender's initials beside each message."
        choices={ON_OFF}
      />
      <PreferenceChoiceGroup
        field="previewLine"
        label="Preview line"
        description="Show the first words of each message in the list."
        choices={ON_OFF}
      />
      <PreferenceChoiceGroup
        field="readingPane"
        label="Reading pane"
        description="Open messages next to the list, or on their own."
        choices={READING_PANES}
      />
      <PreferenceChoiceGroup
        field="contrast"
        label="Contrast"
        description="Darker secondary text and borders."
        choices={CONTRASTS}
      />
      <PreferenceChoiceGroup
        field="reduceMotion"
        label="Reduce motion"
        description="Turn off animations, even if your device allows them."
        choices={MOTIONS}
      />
      <div className="flex flex-col items-start gap-2">
        <Button variant="outline" disabled={!layoutSet} onClick={resetLayout} aria-describedby={resetId}>
          Reset layout
        </Button>
        <p id={resetId} className="text-xs text-muted-foreground">
          Return the folder and message list widths to their defaults.
        </p>
      </div>
    </div>
  )
}
