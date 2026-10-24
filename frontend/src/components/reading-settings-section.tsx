/**
 * Settings → Reading (spec 020 R11): how messages are opened and read. This section only
 * stores the choices; their effects are elsewhere (T021/T022).
 */
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF, type Choice } from '@/lib/preference-choices'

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
      <PreferenceChoiceGroup field="markRead" label="Mark as read" choices={MARK_READ} />
      <PreferenceChoiceGroup field="afterMove" label="After archive or delete" choices={AFTER_MOVE} />
      <PreferenceChoiceGroup field="remoteImages" label="Remote images" choices={REMOTE_IMAGES} />
      <PreferenceChoiceGroup field="recipientsExpanded" label="Recipients" choices={RECIPIENTS} />
      <PreferenceChoiceGroup field="plainTextFont" label="Plain-text font" choices={PLAIN_TEXT_FONTS} />
      <PreferenceChoiceGroup field="startFolder" label="Start in" choices={START_FOLDERS} />
      <PreferenceChoiceGroup field="unreadCounts" label="Unread counts" choices={ON_OFF} />
    </div>
  )
}
