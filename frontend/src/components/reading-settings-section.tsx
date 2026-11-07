/**
 * Settings → Reading (spec 020 R11): how messages are opened and read. This section only
 * stores the choices; their effects are elsewhere (T021/T022).
 */
import { useEffect, useId, useState } from 'react'
import { Button } from '@/components/ui/button'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { usePreferences } from '@/context/preferences-context'
import { keepsMail, setKeepsMail } from '@/lib/mail-cache/db'
import { cacheSize, emptyCache } from '@/lib/mail-cache/store'
import { formatBytes } from '@/lib/mime'
import { MARK_READ_SECONDS, preferenceOf } from '@/lib/preferences'
import { ON_OFF, type Choice } from '@/lib/preference-choices'
import { cn } from '@/lib/utils'
import { brand } from '@/lib/brand'

const AFTER_MOVE: Array<Choice<'afterMove'>> = [
  { value: 'next', label: 'Next message' },
  { value: 'previous', label: 'Previous message' },
  { value: 'list', label: 'Back to list' },
]

const REMOTE_IMAGES: Array<Choice<'remoteImages'>> = [
  { value: 'ask', label: 'Ask' },
  { value: 'always', label: 'Always show' },
]

const RECIPIENTS: Array<Choice<'recipientsExpanded'>> = [
  { value: false, label: 'Collapsed' },
  { value: true, label: 'Expanded' },
]

const PLAIN_TEXT_FONTS: Array<Choice<'plainTextFont'>> = [
  { value: 'proportional', label: 'Proportional' },
  { value: 'monospace', label: 'Monospace' },
]

const START_FOLDERS: Array<Choice<'startFolder'>> = [
  { value: 'inbox', label: 'Inbox' },
  { value: 'last', label: 'Last folder' },
]

/** The whole seconds typed, or `null` when they can't be stored. */
function parseSeconds(value: string): number | null {
  const seconds = Number(value)
  if (value === '' || !Number.isInteger(seconds) || seconds < 0 || seconds > MARK_READ_SECONDS.max) return null
  return seconds
}

/** A switch (off = only by hand) and how long a message shows first; 0 = as soon as it opens. */
function MarkReadSetting() {
  const { preferences, setPreference } = usePreferences()
  const id = useId()
  const markRead = preferenceOf(preferences, 'markRead')
  const seconds = markRead === 'open' ? 0 : preferenceOf(preferences, 'markReadSeconds')
  // What's being typed: saved on blur or Enter, so typing 61 never stores 6 on the way.
  const [draft, setDraft] = useState<string | null>(null)
  const shown = draft ?? String(seconds)
  const invalid = parseSeconds(shown) === null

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
        Mark as read
      </span>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">
        Mark a message read once it has shown this long, so skimming past doesn&apos;t. 0 is as soon as it opens.
      </p>
      <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm pointer-coarse:min-h-11">
        <Switch
          aria-label="Mark as read automatically"
          checked={markRead !== 'manual'}
          onCheckedChange={(checked) => setPreference('markRead', checked ? 'delay' : 'manual')}
        />
        {markRead !== 'manual' && (
          <>
            <Label id={`${id}-after`} htmlFor={`${id}-seconds`} className="font-normal">
              After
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
            <span id={`${id}-unit`}>{Number(shown) === 1 ? 'second' : 'seconds'}</span>
          </>
        )}
      </div>
    </div>
  )
}

/** Whether this device keeps mail (specs/024), its size and Empty; no confirm, since nothing
 * is lost. */
function OfflineStorageSetting() {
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
    await setKeepsMail(on)
    setSize(await cacheSize())
  }

  return (
    <div role="group" aria-labelledby={`${id}-label`} aria-describedby={`${id}-description`} className="flex flex-col gap-1.5">
      <span id={`${id}-label`} className="text-sm font-medium">
        Offline storage
      </span>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">
        Mail kept on this device so it opens faster. Removed when you sign out.
      </p>
      <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm pointer-coarse:min-h-11">
        <Switch id={`${id}-keep`} checked={keep} onCheckedChange={(on) => void changeKeep(on)} />
        <Label htmlFor={`${id}-keep`} className="font-normal">
          Keep mail on this device
        </Label>
        {keep && (
          <>
            {size !== null && <span className="tabular-nums text-muted-foreground">{formatBytes(size)}</span>}
            <Button type="button" variant="outline" size="sm" disabled={emptying || size === 0} onClick={() => void empty()}>
              Empty
            </Button>
          </>
        )}
      </div>
    </div>
  )
}

export function ReadingSettingsSection() {
  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Reading</h2>
      <PreferenceChoiceGroup
        field="conversations"
        label="Conversations"
        description="Group replies into conversations."
        choices={ON_OFF}
      />
      <MarkReadSetting />
      <PreferenceChoiceGroup
        field="afterMove"
        label="After archive or delete"
        description="What opens after you move a message away."
        choices={AFTER_MOVE}
      />
      <PreferenceChoiceGroup
        field="remoteImages"
        label="Remote images"
        description="Load images from the web in every email, or ask each time. Trusted senders always load."
        choices={REMOTE_IMAGES}
      />
      <PreferenceChoiceGroup
        field="recipientsExpanded"
        label="Recipients"
        description="Show the full To and Cc list when a message opens."
        choices={RECIPIENTS}
      />
      <PreferenceChoiceGroup
        field="plainTextFont"
        label="Plain-text font"
        description="Font for emails sent as plain text."
        choices={PLAIN_TEXT_FONTS}
        renderChoice={(choice) => (
          <span className={cn(choice.value === 'monospace' && 'font-mono')}>{choice.label}</span>
        )}
      />
      <PreferenceChoiceGroup
        field="startFolder"
        label="Start in"
        description={`The folder ${brand.name} opens when you sign in. Last folder is remembered on this device.`}
        choices={START_FOLDERS}
      />
      <PreferenceChoiceGroup
        field="unreadCounts"
        label="Unread counts"
        description="Show how many unread messages each folder has."
        choices={ON_OFF}
      />
      <OfflineStorageSetting />
    </div>
  )
}
