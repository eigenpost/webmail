/**
 * Settings → Reading: the message list, opening and reading a message, remote images with the
 * trusted senders, and moving and deleting. This page only stores the choices; their effects are
 * elsewhere.
 */
import { useId, useState } from 'react'
import { useLocation } from 'react-router'
import { ChevronDownIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import { Input } from '@eigenpost/ui/components/input'
import { Switch } from '@eigenpost/ui/components/switch'
import { PreferenceChoiceRow, PreferenceSwitchRow, ROW, SettingRow, SettingsGroup, SettingsPage } from '@/components/settings/rows'
import { TrustedSendersList } from '@/components/trusted-senders-section'
import { useTrustedSenders } from '@/context/trusted-senders-context'
import { usePreferences } from '@/context/preferences-context'
import { useFound } from '@/hooks/use-found'
import { formatCount } from '@/lib/format-count'
import { MARK_READ_SECONDS, preferenceOf, type SwipeAction } from '@/lib/preferences'
import { choice, type Choice } from '@/lib/preference-choices'
import { rowAnchor, SETTINGS } from '@/lib/settings-index'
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

const DENSITIES: Array<Choice<'density'>> = [
  choice('comfortable', 'settings.appearance.density.comfortable'),
  choice('compact', 'settings.appearance.density.compact'),
]

const READING_PANES: Array<Choice<'readingPane'>> = [
  choice('right', 'settings.appearance.readingPane.right'),
  choice('off', 'settings.appearance.readingPane.off'),
]

const CONFIRM_DELETE: Array<Choice<'confirmDelete'>> = [
  choice('always', 'settings.actions.confirmDelete.always'),
  choice('several', 'settings.actions.confirmDelete.several'),
  choice('never', 'settings.actions.confirmDelete.never'),
]

const UNDO_SECONDS: Array<Choice<'undoSeconds'>> = [
  choice(5, 'settings.actions.undo.seconds', { count: 5 }),
  choice(10, 'settings.actions.undo.seconds', { count: 10 }),
  choice(20, 'settings.actions.undo.seconds', { count: 20 }),
]

const SWIPES: ReadonlyArray<{ value: SwipeAction; label: string }> = [
  choice('none', 'settings.actions.swipe.none'),
  choice('archive', 'settings.actions.swipe.archive'),
  choice('delete', 'settings.actions.swipe.delete'),
  choice('read', 'settings.actions.swipe.read'),
  choice('flag', 'settings.actions.swipe.flag'),
]

/** A switch (off = only by hand) and how long a message shows first; 0 = as soon as it opens. */
function MarkReadRow() {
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
    <SettingRow
      anchor="markRead"
      label={t(SETTINGS.markRead.label)}
      labelId={`${id}-label`}
      description={t('settings.reading.markRead.description')}
      descriptionId={`${id}-description`}
    >
      {markRead !== 'manual' && (
        <span className="flex items-center gap-2 text-sm">
          <label id={`${id}-after`} htmlFor={`${id}-seconds`}>
            {beforeField.trim()}
          </label>
          <Input
            id={`${id}-seconds`}
            type="number"
            min={0}
            max={MARK_READ_SECONDS.max}
            className="w-16"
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
        </span>
      )}
      <Switch
        aria-label={t('settings.reading.markRead.automatic')}
        aria-describedby={`${id}-description`}
        checked={markRead !== 'manual'}
        onCheckedChange={(checked) => setPreference('markRead', checked ? 'delay' : 'manual')}
      />
    </SettingRow>
  )
}

/** "Trusted senders · 3", opening in place to the list, each with Remove. */
function TrustedSendersRow() {
  const t = useT()
  const { state } = useTrustedSenders()
  const { hash } = useLocation()
  const found = useFound('trustedSenders')
  const [open, setOpen] = useState(hash === `#${rowAnchor('trustedSenders')}`)
  const count = state.status === 'ready' ? formatCount(state.senders.length) : null

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div {...found} className={cn(ROW, 'p-0')}>
        <CollapsibleTrigger className="flex min-h-14 w-full items-center gap-3 rounded-[inherit] px-4 py-3 text-start text-sm outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset">
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="font-medium">{t(SETTINGS.trustedSenders.label)}</span>
            <span className="text-xs text-muted-foreground">{t('settings.trustedSenders.description')}</span>
          </span>
          {count !== null && <span className="text-muted-foreground tabular-nums">{count}</span>}
          <ChevronDownIcon
            aria-hidden="true"
            className={cn('size-4 shrink-0 text-muted-foreground transition-transform duration-(--motion-fast) ease-motion', open && 'rotate-180')}
          />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <TrustedSendersList />
        </CollapsibleContent>
      </div>
    </Collapsible>
  )
}

export function ReadingSettingsSection() {
  const t = useT()
  const { preferences, resetLayout } = usePreferences()
  const layoutSet =
    preferences.sidebarWidth !== undefined || preferences.listWidth !== undefined || preferences.sheetWidth !== undefined

  return (
    <SettingsPage title={t('settings.section.reading')}>
      <SettingsGroup title={t('settings.appearance.messageList')}>
        <PreferenceChoiceRow setting="density" field="density" choices={DENSITIES} />
        <PreferenceSwitchRow setting="senderPictures" field="senderPictures" />
        <PreferenceSwitchRow setting="previewLine" field="previewLine" />
        <PreferenceSwitchRow setting="unreadCounts" field="unreadCounts" />
        <PreferenceChoiceRow setting="readingPane" field="readingPane" choices={READING_PANES} />
        <PreferenceChoiceRow
          setting="startFolder"
          field="startFolder"
          description={t('settings.reading.startFolder.description', { brand: brand.name })}
          choices={START_FOLDERS}
        />
        <SettingRow anchor="resetLayout" label={t(SETTINGS.resetLayout.label)} description={t('settings.appearance.resetLayout.description')}>
          <Button type="button" variant="outline" size="sm" disabled={!layoutSet} onClick={resetLayout}>
            {t('settings.appearance.resetLayout.action')}
          </Button>
        </SettingRow>
      </SettingsGroup>

      <SettingsGroup title={t('settings.group.messages')}>
        <PreferenceSwitchRow setting="conversations" field="conversations" />
        <MarkReadRow />
        <PreferenceChoiceRow
          setting="recipients"
          field="recipientsExpanded"
          description={t('settings.reading.recipients.description')}
          choices={RECIPIENTS}
        />
        <PreferenceChoiceRow
          setting="plainTextFont"
          field="plainTextFont"
          description={t('settings.reading.plainTextFont.description')}
          choices={PLAIN_TEXT_FONTS}
          renderChoice={(choice) => <span className={cn(choice.value === 'monospace' && 'font-mono')}>{choice.label}</span>}
        />
      </SettingsGroup>

      <SettingsGroup title={t('settings.reading.remoteImages.label')}>
        <PreferenceChoiceRow
          setting="remoteImages"
          field="remoteImages"
          description={t('settings.reading.remoteImages.description')}
          choices={REMOTE_IMAGES}
        />
        <TrustedSendersRow />
      </SettingsGroup>

      <SettingsGroup title={t('settings.group.moving')}>
        <PreferenceChoiceRow setting="afterMove" field="afterMove" choices={AFTER_MOVE} />
        <PreferenceChoiceRow
          setting="confirmDelete"
          field="confirmDelete"
          description={t('settings.actions.confirmDelete.description')}
          choices={CONFIRM_DELETE}
        />
        <PreferenceChoiceRow setting="undo" field="undoSeconds" choices={UNDO_SECONDS} />
        <PreferenceChoiceRow setting="swipeLeft" field="swipeLeft" description={t('settings.actions.swipeLeft.description')} choices={SWIPES} />
        <PreferenceChoiceRow setting="swipeRight" field="swipeRight" description={t('settings.actions.swipeRight.description')} choices={SWIPES} />
      </SettingsGroup>
    </SettingsPage>
  )
}
