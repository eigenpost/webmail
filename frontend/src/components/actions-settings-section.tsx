/**
 * Settings → Actions (spec 020 R11): deleting, Undo, phone swipes, keyboard shortcuts and
 * how compose writes (spec 021 R10).
 * This section only stores the choices; their effects are elsewhere (T022).
 */
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ON_OFF, type Choice } from '@/lib/preference-choices'
import type { SwipeAction } from '@/lib/preferences'

const CONFIRM_DELETE: Array<Choice<'confirmDelete'>> = [
  { value: 'always', label: 'Always' },
  { value: 'several', label: 'Several messages' },
  { value: 'never', label: 'Never' },
]

const UNDO_SECONDS: Array<Choice<'undoSeconds'>> = [
  { value: 5, label: '5 seconds' },
  { value: 10, label: '10 seconds' },
  { value: 20, label: '20 seconds' },
]

const COMPOSE_FORMAT: Array<Choice<'composeFormat'>> = [
  { value: 'rich', label: 'Formatted' },
  { value: 'plain', label: 'Plain text' },
]

const SWIPES: ReadonlyArray<{ value: SwipeAction; label: string }> = [
  { value: 'none', label: 'None' },
  { value: 'archive', label: 'Archive' },
  { value: 'delete', label: 'Delete' },
  { value: 'read', label: 'Read or unread' },
  { value: 'flag', label: 'Flag' },
]

export function ActionsSettingsSection() {
  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">Actions</h2>
      <PreferenceChoiceGroup
        field="confirmDelete"
        label="Confirm before deleting"
        description="Ask before moving messages to Trash. Several messages: more than 20."
        choices={CONFIRM_DELETE}
      />
      <PreferenceChoiceGroup
        field="undoSeconds"
        label="Undo time"
        description="How long you can undo a move or delete."
        choices={UNDO_SECONDS}
      />
      <PreferenceChoiceGroup
        field="swipeLeft"
        label="Swipe left"
        description="What swiping a message to the left does on touch screens."
        choices={SWIPES}
      />
      <PreferenceChoiceGroup
        field="swipeRight"
        label="Swipe right"
        description="What swiping a message to the right does on touch screens."
        choices={SWIPES}
      />
      <PreferenceChoiceGroup
        field="composeFormat"
        label="Compose format"
        description="How new messages are written."
        choices={COMPOSE_FORMAT}
      />
      <PreferenceChoiceGroup
        field="shortcuts"
        label="Keyboard shortcuts"
        description="Single-key shortcuts like C and R. Shift + / lists them all."
        choices={ON_OFF}
      />
    </div>
  )
}
