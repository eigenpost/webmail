/**
 * Settings → Actions: deleting, Undo, phone swipes, keyboard shortcuts and
 * how compose writes.
 * This section only stores the choices; their effects are elsewhere.
 */
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { choice, ON_OFF, type Choice } from '@/lib/preference-choices'
import { useT } from '@/i18n'
import type { SwipeAction } from '@/lib/preferences'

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

const COMPOSE_FORMAT: Array<Choice<'composeFormat'>> = [
  choice('rich', 'settings.actions.composeFormat.rich'),
  choice('plain', 'settings.actions.composeFormat.plain'),
]

const SWIPES: ReadonlyArray<{ value: SwipeAction; label: string }> = [
  choice('none', 'settings.actions.swipe.none'),
  choice('archive', 'settings.actions.swipe.archive'),
  choice('delete', 'settings.actions.swipe.delete'),
  choice('read', 'settings.actions.swipe.read'),
  choice('flag', 'settings.actions.swipe.flag'),
]

export function ActionsSettingsSection() {
  const t = useT()
  return (
    <div className="flex max-w-xl flex-col gap-6">
      <h2 className="text-lg font-semibold">{t('settings.section.actions')}</h2>
      <PreferenceChoiceGroup
        field="confirmDelete"
        label={t('settings.actions.confirmDelete.label')}
        description={t('settings.actions.confirmDelete.description')}
        choices={CONFIRM_DELETE}
      />
      <PreferenceChoiceGroup
        field="undoSeconds"
        label={t('settings.actions.undo.label')}
        description={t('settings.actions.undo.description')}
        choices={UNDO_SECONDS}
      />
      <PreferenceChoiceGroup
        field="swipeLeft"
        label={t('settings.actions.swipeLeft.label')}
        description={t('settings.actions.swipeLeft.description')}
        choices={SWIPES}
      />
      <PreferenceChoiceGroup
        field="swipeRight"
        label={t('settings.actions.swipeRight.label')}
        description={t('settings.actions.swipeRight.description')}
        choices={SWIPES}
      />
      <PreferenceChoiceGroup
        field="composeFormat"
        label={t('settings.actions.composeFormat.label')}
        description={t('settings.actions.composeFormat.description')}
        choices={COMPOSE_FORMAT}
      />
      <PreferenceChoiceGroup
        field="shortcuts"
        label={t('settings.actions.shortcuts.label')}
        description={t('settings.actions.shortcuts.description')}
        choices={ON_OFF}
      />
    </div>
  )
}
