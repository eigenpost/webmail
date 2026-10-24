/**
 * Settings → Appearance (spec 020 US1, US2 AS3, research R7, R11): theme, density, clock,
 * text size, sender pictures, preview line, reading pane, contrast and motion, each a
 * `PreferenceChoiceGroup`, and "Reset layout" for the pane widths.
 */
import { Button } from '@/components/ui/button'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF, type Choice } from '@/lib/preference-choices'
import { usePreferences } from '@/context/preferences-context'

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

export function AppearanceSettingsSection() {
  const { preferences, resetLayout } = usePreferences()
  const layoutSet = preferences.sidebarWidth !== undefined || preferences.listWidth !== undefined

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Appearance</h2>
      <PreferenceChoiceGroup field="theme" label="Theme" choices={THEMES} />
      <PreferenceChoiceGroup field="density" label="Density" choices={DENSITIES} />
      <PreferenceChoiceGroup field="clock" label="Clock" choices={CLOCKS} />
      <PreferenceChoiceGroup field="textSize" label="Text size" choices={TEXT_SIZES} />
      <PreferenceChoiceGroup field="senderPictures" label="Sender pictures" choices={ON_OFF} />
      <PreferenceChoiceGroup field="previewLine" label="Preview line" choices={ON_OFF} />
      <PreferenceChoiceGroup field="readingPane" label="Reading pane" choices={READING_PANES} />
      <PreferenceChoiceGroup field="contrast" label="Contrast" choices={CONTRASTS} />
      <PreferenceChoiceGroup field="reduceMotion" label="Reduce motion" choices={MOTIONS} />
      <div>
        <Button variant="outline" disabled={!layoutSet} onClick={resetLayout}>
          Reset layout
        </Button>
      </div>
    </div>
  )
}
