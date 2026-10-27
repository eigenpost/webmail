/**
 * Settings → Reading (spec 020 R11): how messages are opened and read. This section only
 * stores the choices; their effects are elsewhere (T021/T022).
 */
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF, type Choice } from '@/lib/preference-choices'
import { cn } from '@/lib/utils'
import { brand } from '@/lib/brand'

const MARK_READ: Array<Choice<'markRead'>> = [
  { value: 'open', label: 'When opened' },
  { value: 'delay', label: 'After 3 seconds' },
  { value: 'manual', label: 'Manually' },
]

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
      <PreferenceChoiceGroup
        field="markRead"
        label="Mark as read"
        description="When an opened message counts as read. After 3 seconds: skimming past doesn't mark it."
        choices={MARK_READ}
      />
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
