/**
 * Settings → Reading: how messages are opened and read. This section only
 * stores the choices; their effects are elsewhere.
 */
import { useEffect, useId, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Switch } from '@eigenpost/ui/components/switch'
import { usePreferences } from '@/context/preferences-context'
import { keepsMail, setKeepsMail } from '@/lib/mail-cache/db'
import { cacheSize, emptyCache } from '@/lib/mail-cache/store'
import { clearOfflineSession } from '@/lib/offline-session'
import { formatBytes } from '@/lib/mime'
import { MARK_READ_SECONDS, preferenceOf } from '@/lib/preferences'
import { choice, ON_OFF, type Choice } from '@/lib/preference-choices'
import { cn } from '@eigenpost/ui/lib/utils'
import { brand } from '@eigenpost/session/brand'
import { useT } from '@/i18n'

const AFTER_MOVE: Array<Choice<'afterMove'>> = [
  choice('next', 'settings.reading.afterMove.next'),
  choice('previous', 'settings.reading.afterMove.previous'),
  choice('list', 'settings.reading.afterMove.list'),
]

const REMOTE_IMAGES: Array<Choice<'remoteImages'>> = [
  choice('ask', 'settings.reading.remoteImages.ask'),
  choice('always', 'settings.reading.remoteImages.always'),
]

const RECIPIENTS: Array<Choice<'recipientsExpanded'>> = [
  choice(false, 'settings.reading.recipients.collapsed'),
  choice(true, 'settings.reading.recipients.expanded'),
]

const PLAIN_TEXT_FONTS: Array<Choice<'plainTextFont'>> = [
  choice('proportional', 'settings.reading.plainTextFont.proportional'),
  choice('monospace', 'settings.reading.plainTextFont.monospace'),
]

const START_FOLDERS: Array<Choice<'startFolder'>> = [
  choice('inbox', 'settings.reading.startFolder.inbox'),
  choice('last', 'settings.reading.startFolder.last'),
]

/** Where the seconds field sits in the "After N seconds" phrase. */
const SECONDS_SLOT = /\{\{\s*seconds\s*\}\}/

/** The whole seconds typed, or `null` when they can't be stored. */
function parseSeconds(value: string): number | null {
  const seconds = Number(value)
  if (value === '' || !Number.isInteger(seconds) || seconds < 0 || seconds > MARK_READ_SECONDS.max) return null
  return seconds
}

/** A switch (off = only by hand) and how long a message shows first; 0 = as soon as it opens. */
function MarkReadSetting() {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  const id = useId()
  const markRead = preferenceOf(preferences, 'markRead')
  const seconds = markRead === 'open' ? 0 : preferenceOf(preferences, 'markReadSeconds')
  // What's being typed: saved on blur or Enter, so typing 61 never stores 6 on the way.
  const [draft, setDraft] = useState<string | null>(null)
  const shown = draft ?? String(seconds)
  const invalid = parseSeconds(shown) === null
  // One phrase around the field, its plural form picked by the number typed.
  const [beforeField, afterField = ''] = t('settings.reading.markRead.after', { count: Number(shown) }).split(SECONDS_SLOT)

  function save(next: number) {
    if (next === seconds) return
    if (next === 0) {
      setPreference('markRead', 'open')
      return
    }
    setPreference('markReadSeconds', next)
    setPreference('markRead', 'delay')
  }

  /** Enter: an invalid value stays in the field, marked, to be corrected. */
  function commit() {
    const next = parseSeconds(shown)
    if (next === null) return
    save(next)
    setDraft(null)
  }

  /** Blur: an invalid or empty value goes back to what's stored. */
  function commitOrRevert() {
    const next = parseSeconds(shown)
    if (next !== null) save(next)
    setDraft(null)
  }

  return (
    <div role="group" aria-labelledby={`${id}-label`} aria-describedby={`${id}-description`} className="flex flex-col gap-1.5">
      <span id={`${id}-label`} className="text-sm font-medium">
        {t('settings.reading.markRead.label')}
      </span>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">
        {t('settings.reading.markRead.description')}
      </p>
      <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm pointer-coarse:min-h-11">
        <Switch
          aria-label={t('settings.reading.markRead.automatic')}
          checked={markRead !== 'manual'}
          onCheckedChange={(checked) => setPreference('markRead', checked ? 'delay' : 'manual')}
        />
        {markRead !== 'manual' && (
          <>
            <Label id={`${id}-after`} htmlFor={`${id}-seconds`} className="font-normal">
              {beforeField.trim()}
            </Label>
            <Input
              id={`${id}-seconds`}
              type="number"
              min={0}
              max={MARK_READ_SECONDS.max}
              className="w-20"
              aria-labelledby={`${id}-label ${id}-after ${id}-unit`}
              aria-invalid={invalid || undefined}
              value={shown}
              onChange={(event) => setDraft(event.target.value)}
              onBlur={commitOrRevert}
              onKeyDown={(event) => {
                if (event.key === 'Enter') commit()
              }}
            />
            <span id={`${id}-unit`}>{afterField.trim()}</span>
          </>
        )}
      </div>
    </div>
  )
}

/** Whether this device keeps mail, its size and Empty; no confirm, since nothing
 * is lost. */
function OfflineStorageSetting() {
  const t = useT()
  const id = useId()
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
    <div role="group" aria-labelledby={`${id}-label`} aria-describedby={`${id}-description`} className="flex flex-col gap-1.5">
      <span id={`${id}-label`} className="text-sm font-medium">
        {t('settings.reading.offline.label')}
      </span>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">
        {t('settings.reading.offline.description')}
      </p>
      <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm pointer-coarse:min-h-11">
        <Switch id={`${id}-keep`} checked={keep} onCheckedChange={(on) => void changeKeep(on)} />
        <Label htmlFor={`${id}-keep`} className="font-normal">
          {t('settings.reading.offline.keep')}
        </Label>
        {keep && (
          <>
            {size !== null && <span className="tabular-nums text-muted-foreground">{formatBytes(size)}</span>}
            <Button type="button" variant="outline" size="sm" disabled={emptying || size === 0} onClick={() => void empty()}>
              {t('settings.reading.offline.empty')}
            </Button>
          </>
        )}
      </div>
    </div>
  )
}

/** Makes this address the browser's handler for `mailto:` links. Only where the browser offers it;
 * the browser then asks the person itself. */
function MailLinksSetting() {
  const t = useT()
  if (!('registerProtocolHandler' in navigator)) return null

  function register() {
    try {
      navigator.registerProtocolHandler('mailto', `${window.location.origin}/compose?mailto=%s`)
    } catch (err) {
      console.warn('The browser refused to take this address for mail links', err)
    }
  }

  return (
    <div className="flex min-h-8 items-center pointer-coarse:min-h-11">
      <Button type="button" variant="outline" size="sm" onClick={register}>
        {t('settings.reading.mailLinks.open', { brand: brand.name })}
      </Button>
    </div>
  )
}

export function ReadingSettingsSection() {
  const t = useT()
  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">{t('settings.section.reading')}</h2>
      <PreferenceChoiceGroup
        field="conversations"
        label={t('settings.reading.conversations.label')}
        description={t('settings.reading.conversations.description')}
        choices={ON_OFF}
      />
      <MarkReadSetting />
      <PreferenceChoiceGroup
        field="afterMove"
        label={t('settings.reading.afterMove.label')}
        description={t('settings.reading.afterMove.description')}
        choices={AFTER_MOVE}
      />
      <PreferenceChoiceGroup
        field="remoteImages"
        label={t('settings.reading.remoteImages.label')}
        description={t('settings.reading.remoteImages.description')}
        choices={REMOTE_IMAGES}
      />
      <PreferenceChoiceGroup
        field="recipientsExpanded"
        label={t('settings.reading.recipients.label')}
        description={t('settings.reading.recipients.description')}
        choices={RECIPIENTS}
      />
      <PreferenceChoiceGroup
        field="plainTextFont"
        label={t('settings.reading.plainTextFont.label')}
        description={t('settings.reading.plainTextFont.description')}
        choices={PLAIN_TEXT_FONTS}
        renderChoice={(choice) => (
          <span className={cn(choice.value === 'monospace' && 'font-mono')}>{choice.label}</span>
        )}
      />
      <PreferenceChoiceGroup
        field="startFolder"
        label={t('settings.reading.startFolder.label')}
        description={t('settings.reading.startFolder.description', { brand: brand.name })}
        choices={START_FOLDERS}
      />
      <PreferenceChoiceGroup
        field="unreadCounts"
        label={t('settings.reading.unreadCounts.label')}
        description={t('settings.reading.unreadCounts.description')}
        choices={ON_OFF}
      />
      <OfflineStorageSetting />
      <MailLinksSetting />
    </div>
  )
}
