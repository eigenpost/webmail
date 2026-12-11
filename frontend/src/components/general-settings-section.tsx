/**
 * Settings → General: how Eigenpost looks and reads the time on every account (language, theme, text
 * size, contrast, motion, clock, the day weeks start), then the app itself (keyboard shortcuts, mail
 * links, the mail kept on this device).
 */
import { useEffect, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { ChoiceRow, PreferenceChoiceRow, PreferenceSwitchRow, SettingRow, SettingsGroup, SettingsPage, SwitchRow } from '@/components/settings/rows'
import { choice, type Choice } from '@/lib/preference-choices'
import { usePreferences } from '@/context/preferences-context'
import { formatCompactTimestamp } from '@eigenpost/i18n/format-date'
import { keepsMail, setKeepsMail } from '@/lib/mail-cache/db'
import { cacheSize, emptyCache } from '@/lib/mail-cache/store'
import { clearOfflineSession } from '@/lib/offline-session'
import { formatBytes } from '@/lib/mime'
import { preferenceOf } from '@/lib/preferences'
import { SETTINGS } from '@/lib/settings-index'
import { cn } from '@eigenpost/ui/lib/utils'
import { brand } from '@eigenpost/session/brand'
import { getLanguage, languages, useT } from '@/i18n'

const THEMES: Array<Choice<'theme'>> = [
  choice('light', 'settings.appearance.theme.light'),
  choice('dark', 'settings.appearance.theme.dark'),
  choice('system', 'settings.appearance.theme.system'),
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

const WEEK_STARTS: Array<Choice<'calendarWeekStart'>> = [
  choice('monday', 'settings.calendar.weekStart.monday'),
  choice('sunday', 'settings.calendar.weekStart.sunday'),
  choice('saturday', 'settings.calendar.weekStart.saturday'),
]

/**
 * Each language by its own name, never translated, with `lang` set so a screen reader pronounces
 * it in that language. Without a choice of the person's own it shows the language in use (from the
 * address or the browser); picking one keeps it.
 */
function LanguageRow() {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  return (
    <ChoiceRow
      anchor="language"
      label={t(SETTINGS.language.label)}
      menu
      choices={languages.map((language) => ({ value: language.code, label: language.name }))}
      value={preferenceOf(preferences, 'language') || getLanguage()}
      onChange={(code) => setPreference('language', code)}
      renderChoice={(choice) => <span lang={choice.value}>{choice.label}</span>}
    />
  )
}

/** Makes this address the browser's handler for `mailto:` links, where the browser offers it; the
 * browser then asks the person itself. */
function MailLinksRow() {
  const t = useT()
  const offered = 'registerProtocolHandler' in navigator

  function register() {
    try {
      navigator.registerProtocolHandler('mailto', `${window.location.origin}/compose?mailto=%s`)
    } catch (err) {
      console.warn('The browser refused to take this address for mail links', err)
    }
  }

  return (
    <SettingRow
      anchor="mailLinks"
      label={t(SETTINGS.mailLinks.label)}
      description={offered ? undefined : t('settings.reading.mailLinks.unsupported')}
    >
      <Button type="button" variant="outline" size="sm" disabled={!offered} onClick={register}>
        {t('settings.reading.mailLinks.open', { brand: brand.name })}
      </Button>
    </SettingRow>
  )
}

/** Whether this device keeps mail, how much, and Empty; no confirm, since nothing is lost. */
function OfflineStorageRows() {
  const t = useT()
  const [keep, setKeep] = useState(keepsMail)
  const [size, setSize] = useState<number | null>(null)
  const [emptying, setEmptying] = useState(false)

  useEffect(() => {
    let cancelled = false
    void cacheSize().then((bytes) => {
      if (!cancelled) setSize(bytes)
    })
    return () => {
      cancelled = true
    }
  }, [])

  async function empty() {
    setEmptying(true)
    await emptyCache()
    setSize(await cacheSize())
    setEmptying(false)
  }

  async function changeKeep(on: boolean) {
    setKeep(on)
    // Nothing kept means nothing to open offline with, so the signed-in record goes too.
    if (!on) clearOfflineSession()
    await setKeepsMail(on)
    setSize(await cacheSize())
  }

  return (
    <>
      <SwitchRow
        anchor="offline"
        label={t(SETTINGS.offline.label)}
        description={t('settings.reading.offline.description')}
        checked={keep}
        onChange={(on) => void changeKeep(on)}
      />
      {keep && (
        <SettingRow
          label={t('settings.reading.offline.stored')}
          description={t('settings.reading.offline.used', { size: size === null ? '…' : formatBytes(size) })}
        >
          <Button type="button" variant="outline" size="sm" disabled={emptying || size === 0} onClick={() => void empty()}>
            {t('settings.reading.offline.remove')}
          </Button>
        </SettingRow>
      )}
    </>
  )
}

export function GeneralSettingsSection() {
  const t = useT()
  return (
    <SettingsPage title={t('settings.section.general')}>
      <SettingsGroup title={t('settings.group.display')}>
        <LanguageRow />
        <PreferenceChoiceRow setting="theme" field="theme" choices={THEMES} />
        <PreferenceChoiceRow
          setting="textSize"
          field="textSize"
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
        <PreferenceChoiceRow
          setting="contrast"
          field="contrast"
          description={t('settings.appearance.contrast.description')}
          choices={CONTRASTS}
        />
        <PreferenceChoiceRow
          setting="reduceMotion"
          field="reduceMotion"
          description={t('settings.appearance.reduceMotion.description')}
          choices={MOTIONS}
        />
      </SettingsGroup>

      <SettingsGroup title={t('settings.group.time')}>
        <PreferenceChoiceRow
          setting="clock"
          field="clock"
          choices={CLOCKS}
          choiceExtraEm={3.5}
          renderChoice={(choice) => (
            <>
              {choice.label}
              {/* For the accessible name "Automatic · 14:05"; flex drops the space on screen. */}{' '}
              <span className="text-muted-foreground tabular-nums">· {sampleTime(choice.value)}</span>
            </>
          )}
        />
        <PreferenceChoiceRow setting="weekStart" field="calendarWeekStart" choices={WEEK_STARTS} />
      </SettingsGroup>

      <SettingsGroup title={t('settings.group.app')}>
        <PreferenceSwitchRow setting="shortcuts" field="shortcuts" description={t('settings.actions.shortcuts.description')} />
        <MailLinksRow />
        <OfflineStorageRows />
      </SettingsGroup>
    </SettingsPage>
  )
}
