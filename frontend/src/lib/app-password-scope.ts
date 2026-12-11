import type { AppPasswordScope } from '@eigenpost/api/types'
import type { TranslationKey } from '@/i18n'

/** What an app password works with, as the list and the scope question name it. */
export const SCOPE_LABEL: Record<AppPasswordScope, TranslationKey> = {
  mail: 'settings.appPasswords.scope.mail',
  calendar: 'settings.appPasswords.scope.calendar',
  both: 'settings.appPasswords.scope.both',
}
