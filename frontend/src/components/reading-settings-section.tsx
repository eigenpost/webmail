/**
 * Settings → Reading (spec 020 R11): how messages are opened and read. This section only
 * stores the choices; their effects are elsewhere (T021/T022).
 */
import { useId, useState } from 'react'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { usePreferences } from '@/context/preferences-context'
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

/** A switch (off = only by hand) and how long a message shows first; 0 = as soon as it opens. */
function MarkReadSetting() {
  const { preferences, setPreference } = usePreferences()
  const id = useId()
  const markRead = preferenceOf(preferences, 'markRead')
  const seconds = markRead === 'open' ? 0 : preferenceOf(preferences, 'markReadSeconds')
  // What's being typed; an empty or out-of-range value isn't saved and goes back on blur.
  const [draft, setDraft] = useState<string | null>(null)

  function change(value: string) {
    setDraft(value)
    const next = Number(value)
    if (value === '' || !Number.isInteger(next) || next < 0 || next > MARK_READ_SECONDS.max) return
    if (next === 0) {
      setPreference('markRead', 'open')
      return
    }
    setPreference('markReadSeconds', next)
    setPreference('markRead', 'delay')
  }

  return (
    <div role="group" aria-labelledby={`${id}-label`} aria-describedby={`${id}-description`} className="flex flex-col gap-1.5">
      <span id={`${id}-label`} className="text-sm font-medium">
        Mark as read
      </span>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">
        Mark a message read once it has shown this long, so skimming past doesn&apos;t. 0 is as soon as it opens.
      </p>
      <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm">
        <Switch
          aria-label="Mark as read automatically"
          checked={markRead !== 'manual'}
          onCheckedChange={(checked) => setPreference('markRead', checked ? 'delay' : 'manual')}
        />
        {markRead !== 'manual' && (
          <>
            <Label htmlFor={`${id}-seconds`} className="font-normal">
              After
            </Label>
            <Input
              id={`${id}-seconds`}
              type="number"
              min={0}
              max={MARK_READ_SECONDS.max}
              className="w-20"
              value={draft ?? String(seconds)}
              onChange={(event) => change(event.target.value)}
              onBlur={() => setDraft(null)}
            />
            <span aria-hidden>{seconds === 1 ? 'second' : 'seconds'}</span>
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
    </div>
  )
}
