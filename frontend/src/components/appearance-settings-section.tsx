/**
 * Settings → Appearance (spec 020 US1, US2 AS3, research R7, R11, R14): the language select on top,
 * then each option a `PreferenceChoiceGroup`, under two sub-headings: "Theme and text" (theme, clock, text size,
 * contrast, reduce motion) and "Message list" (density, sender pictures, preview line,
 * reading pane, and "Reset layout" for the pane widths).
 */
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { choice, ON_OFF, type Choice } from '@/lib/preference-choices'
import { usePreferences } from '@/context/preferences-context'
import { formatCompactTimestamp } from '@/lib/format-date'
import { preferenceOf } from '@/lib/preferences'
import { cn } from '@/lib/utils'
import { brand } from '@/lib/brand'
import { languages, useT } from '@/i18n'

const THEMES: Array<Choice<'theme'>> = [
  choice('light', 'settings.appearance.theme.light'),
  choice('dark', 'settings.appearance.theme.dark'),
  choice('system', 'settings.appearance.theme.system'),
]

const DENSITIES: Array<Choice<'density'>> = [
  choice('comfortable', 'settings.appearance.density.comfortable'),
  choice('compact', 'settings.appearance.density.compact'),
]

const CLOCKS: Array<Choice<'clock'>> = [
  choice('locale', 'settings.appearance.clock.automatic'),
  choice('12h', 'settings.appearance.clock.hour12'),
  choice('24h', 'settings.appearance.clock.hour24'),
]

const TEXT_SIZES: Array<Choice<'textSize'>> = [
  choice('small', 'settings.appearance.textSize.small'),
  choice('default', 'settings.appearance.textSize.default'),
  choice('large', 'settings.appearance.textSize.large'),
]

const READING_PANES: Array<Choice<'readingPane'>> = [
  choice('right', 'settings.appearance.readingPane.right'),
  choice('off', 'settings.appearance.readingPane.off'),
]

const CONTRASTS: Array<Choice<'contrast'>> = [
  choice('standard', 'settings.appearance.contrast.standard'),
  choice('high', 'settings.appearance.contrast.high'),
]

const MOTIONS: Array<Choice<'reduceMotion'>> = [
  choice('system', 'settings.appearance.reduceMotion.system'),
  choice('always', 'settings.appearance.reduceMotion.always'),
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

/**
 * Each language by its own name, never translated, with `lang` set so a screen reader pronounces
 * it in that language. "Default" is the empty value and clears the preference: then the brand and
 * the browser decide.
 */
function LanguageSelect() {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  const id = useId()
  const value = preferenceOf(preferences, 'language')

  return (
    <div className="flex flex-col gap-2">
      <label htmlFor={id} className="text-sm font-medium">
        {t('settings.appearance.language.label')}
      </label>
      <Select
        value={value}
        onValueChange={(next) => setPreference('language', next ? next : null)}
      >
        <SelectTrigger id={id} className="w-full max-w-60">
          <SelectValue>
            {(code: string) => {
              const language = languages.find((l) => l.code === code)
              return language ? (
                <span lang={language.code}>{language.name}</span>
              ) : (
                t('settings.appearance.language.default')
              )
            }}
          </SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="">{t('settings.appearance.language.default')}</SelectItem>
          {languages.map((language) => (
            <SelectItem key={language.code} value={language.code} lang={language.code}>
              {language.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

export function AppearanceSettingsSection() {
  const t = useT()
  const { preferences, resetLayout } = usePreferences()
  const resetId = useId()
  const layoutSet = preferences.sidebarWidth !== undefined || preferences.listWidth !== undefined

  return (
    <div className="flex max-w-xl flex-col gap-8">
      <h2 className="text-lg font-semibold">{t('settings.section.appearance')}</h2>
      <LanguageSelect />
      <section className="flex flex-col gap-6">
        <h3 className="text-sm font-semibold">{t('settings.appearance.themeAndText')}</h3>
        <PreferenceChoiceGroup
          field="theme"
          label={t('settings.appearance.theme.label')}
          description={t('settings.appearance.theme.description')}
          choices={THEMES}
        />
        <PreferenceChoiceGroup
          field="clock"
          label={t('settings.appearance.clock.label')}
          description={t('settings.appearance.clock.description')}
          choices={CLOCKS}
          choiceExtraEm={3.5}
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
          label={t('settings.appearance.textSize.label')}
          description={t('settings.appearance.textSize.description', { brand: brand.name })}
          choices={TEXT_SIZES}
          choiceExtraEm={1.75}
          renderChoice={(choice) => (
            <>
              <span aria-hidden="true" className={cn('leading-none', TEXT_SIZE_SAMPLE[choice.value])}>
                {t('settings.appearance.textSize.sample')}
              </span>
              {choice.label}
            </>
          )}
        />
        <PreferenceChoiceGroup
          field="contrast"
          label={t('settings.appearance.contrast.label')}
          description={t('settings.appearance.contrast.description')}
          choices={CONTRASTS}
        />
        <PreferenceChoiceGroup
          field="reduceMotion"
          label={t('settings.appearance.reduceMotion.label')}
          description={t('settings.appearance.reduceMotion.description')}
          choices={MOTIONS}
        />
      </section>
      <section className="flex flex-col gap-6">
        <h3 className="text-sm font-semibold">{t('settings.appearance.messageList')}</h3>
        <PreferenceChoiceGroup
          field="density"
          label={t('settings.appearance.density.label')}
          description={t('settings.appearance.density.description')}
          choices={DENSITIES}
        />
        <PreferenceChoiceGroup
          field="senderPictures"
          label={t('settings.appearance.senderPictures.label')}
          description={t('settings.appearance.senderPictures.description')}
          choices={ON_OFF}
        />
        <PreferenceChoiceGroup
          field="previewLine"
          label={t('settings.appearance.previewLine.label')}
          description={t('settings.appearance.previewLine.description')}
          choices={ON_OFF}
        />
        <PreferenceChoiceGroup
          field="readingPane"
          label={t('settings.appearance.readingPane.label')}
          description={t('settings.appearance.readingPane.description')}
          choices={READING_PANES}
        />
        <div className="flex flex-col items-start gap-2">
          <Button variant="outline" disabled={!layoutSet} onClick={resetLayout} aria-describedby={resetId}>
            {t('settings.appearance.resetLayout.label')}
          </Button>
          <p id={resetId} className="text-xs text-muted-foreground">
            {t('settings.appearance.resetLayout.description')}
          </p>
        </div>
      </section>
    </div>
  )
}
