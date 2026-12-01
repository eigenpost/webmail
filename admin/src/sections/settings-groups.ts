import type { TranslationKey } from '@/i18n'

/** The Settings page's groups, in order; their ids are the anchors the command menu links to. */
export const SETTINGS_GROUPS = [
  { id: 'access', label: 'admin.settings.group.access' },
  { id: 'mail', label: 'admin.settings.group.mail' },
  { id: 'admin-app', label: 'admin.settings.group.adminApp' },
] as const satisfies ReadonlyArray<{ id: string; label: TranslationKey }>
