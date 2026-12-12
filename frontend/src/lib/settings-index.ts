/**
 * Every page of Settings and every setting on one, by the name its row shows. The rows take their
 * names from here and "Find a setting" searches it, so what is found is always what the page says.
 */
import type { TranslationKey } from '@/i18n'

export const SETTINGS_PAGES = [
  'general',
  'reading',
  'writing',
  'notifications',
  'calendar',
  'contacts',
  'security',
  'assistants',
] as const

export type SettingsPageId = (typeof SETTINGS_PAGES)[number]

export const PAGE_LABEL: Record<SettingsPageId, TranslationKey> = {
  general: 'settings.section.general',
  reading: 'settings.section.reading',
  writing: 'settings.section.writing',
  notifications: 'settings.section.notifications',
  calendar: 'settings.section.calendar',
  contacts: 'settings.section.contacts',
  security: 'settings.section.securityDevices',
  assistants: 'settings.section.assistants',
}

interface SettingEntry {
  page: SettingsPageId
  label: TranslationKey
  /** Found on its page as a whole (a button at the top), not as a row of it. */
  wholePage?: true
  /** Other phrases that find it: what its choices are called. */
  words?: readonly TranslationKey[]
}

export const SETTINGS = {
  language: { page: 'general', label: 'settings.appearance.language.label' },
  theme: {
    page: 'general',
    label: 'settings.appearance.theme.label',
    words: ['settings.appearance.theme.light', 'settings.appearance.theme.dark', 'settings.search.words.theme'],
  },
  textSize: { page: 'general', label: 'settings.appearance.textSize.label' },
  contrast: { page: 'general', label: 'settings.appearance.contrast.label' },
  reduceMotion: { page: 'general', label: 'settings.appearance.reduceMotion.label' },
  clock: {
    page: 'general',
    label: 'settings.appearance.clock.label',
    words: ['settings.appearance.clock.hour12', 'settings.appearance.clock.hour24'],
  },
  weekStart: { page: 'general', label: 'settings.calendar.weekStart.label' },
  shortcuts: { page: 'general', label: 'settings.actions.shortcuts.label' },
  mailLinks: { page: 'general', label: 'settings.reading.mailLinks.label' },
  offline: { page: 'general', label: 'settings.reading.offline.label' },

  density: {
    page: 'reading',
    label: 'settings.appearance.density.label',
    words: ['settings.appearance.density.comfortable', 'settings.appearance.density.compact', 'settings.search.words.density'],
  },
  senderPictures: { page: 'reading', label: 'settings.appearance.senderPictures.label' },
  previewLine: { page: 'reading', label: 'settings.appearance.previewLine.label' },
  readingPane: { page: 'reading', label: 'settings.appearance.readingPane.label' },
  unreadCounts: { page: 'reading', label: 'settings.reading.unreadCounts.label' },
  startFolder: { page: 'reading', label: 'settings.reading.startFolder.label', words: ['settings.reading.startFolder.inbox'] },
  resetLayout: { page: 'reading', label: 'settings.appearance.resetLayout.label' },
  conversations: { page: 'reading', label: 'settings.reading.conversations.label' },
  markRead: { page: 'reading', label: 'settings.reading.markRead.label' },
  recipients: { page: 'reading', label: 'settings.reading.recipients.label' },
  plainTextFont: {
    page: 'reading',
    label: 'settings.reading.plainTextFont.label',
    words: ['settings.reading.plainTextFont.monospace'],
  },
  remoteImages: { page: 'reading', label: 'settings.reading.remoteImages.label', words: ['settings.search.words.remoteImages'] },
  trustedSenders: { page: 'reading', label: 'settings.section.trustedSenders' },
  afterMove: { page: 'reading', label: 'settings.reading.afterMove.label' },
  confirmDelete: { page: 'reading', label: 'settings.actions.confirmDelete.label' },
  undo: { page: 'reading', label: 'settings.actions.undo.label' },
  swipeLeft: { page: 'reading', label: 'settings.actions.swipeLeft.label' },
  swipeRight: { page: 'reading', label: 'settings.actions.swipeRight.label' },

  composeFormat: {
    page: 'writing',
    label: 'settings.actions.composeFormat.label',
    words: ['settings.actions.composeFormat.plain'],
  },
  signatures: { page: 'writing', label: 'settings.section.signatures' },

  notifyDevice: { page: 'notifications', label: 'settings.notifications.device.label' },
  notifyNewMail: { page: 'notifications', words: ['settings.search.words.notifications'], label: 'settings.notifications.newMail.label' },
  notifySystem: { page: 'notifications', label: 'settings.notifications.system.label' },
  notifyBanner: { page: 'notifications', label: 'settings.notifications.banner.label' },
  notifyDetail: { page: 'notifications', label: 'settings.notifications.detail.label' },
  notifySound: { page: 'notifications', label: 'settings.notifications.sound.label' },

  calendarLink: { page: 'calendar', label: 'settings.calendar.linkEllipsis', wholePage: true },
  calendarSubscribe: { page: 'calendar', label: 'settings.calendar.subscribeEllipsis', wholePage: true },
  calendarSubscriptions: { page: 'calendar', label: 'settings.calendar.subscriptions' },

  contactsAdd: { page: 'contacts', label: 'settings.contacts.addEllipsis', wholePage: true, words: ['settings.search.words.addressBook'] },
  contactsImport: { page: 'contacts', label: 'settings.contacts.import', wholePage: true },
  contactsExport: { page: 'contacts', label: 'settings.contacts.export', wholePage: true },

  password: { page: 'security', label: 'settings.security.password.title', words: ['settings.accounts.changePassword'] },
  recoveryAddress: { page: 'security', label: 'settings.security.recovery.title' },
  secondFactors: {
    page: 'security',
    label: 'settings.security.twoFactor.title',
    words: ['settings.factors.title', 'settings.factors.passkeys', 'settings.search.words.twoFactor'],
  },
  recoveryCodes: { page: 'security', label: 'settings.factors.recoveryCodes' },
  addDevice: { page: 'security', label: 'settings.devices.add', words: ['settings.search.words.device'] },
  appPasswords: { page: 'security', label: 'settings.appPasswords.title' },
  sessions: { page: 'security', label: 'settings.security.sessions.title', words: ['settings.search.words.sessions'] },

  assistantsAdd: { page: 'assistants', label: 'settings.assistants.add', wholePage: true },
} as const satisfies Record<string, SettingEntry>

export type SettingId = keyof typeof SETTINGS

/** An account's own pages, each opened from a row of the account's page. */
export const ACCOUNT_PAGES = ['auto-reply', 'filters', 'junk', 'folders', 'notifications'] as const

export type AccountPageId = (typeof ACCOUNT_PAGES)[number]

export const ACCOUNT_PAGE_LABEL: Record<AccountPageId, TranslationKey> = {
  'auto-reply': 'settings.section.autoReply',
  filters: 'settings.section.filters',
  junk: 'settings.section.junk',
  folders: 'settings.section.folders',
  notifications: 'settings.accounts.notifyFolders',
}

/** Other words people search an account's page by. */
export const ACCOUNT_PAGE_WORDS: Partial<Record<AccountPageId, TranslationKey>> = {
  'auto-reply': 'settings.search.words.autoReply',
  filters: 'settings.search.words.filters',
  junk: 'settings.search.words.junk',
}

/** Rows of the account's own page. */
export const ACCOUNT_ROWS = {
  signature: 'settings.accounts.signature.legend',
  connection: 'settings.accounts.connectionDetails',
  changePassword: 'settings.security.password.title',
  remove: 'settings.accounts.removeAccount',
} as const satisfies Record<string, TranslationKey>

export type AccountRowId = keyof typeof ACCOUNT_ROWS

export function isSettingsPage(value: string | undefined): value is SettingsPageId {
  return SETTINGS_PAGES.some((page) => page === value)
}

export function isAccountPage(value: string | undefined): value is AccountPageId {
  return ACCOUNT_PAGES.some((page) => page === value)
}

/** A row's id on its page, and so the address's `#` part that opens Settings at it. */
export function rowAnchor(id: string): string {
  return `setting-${id}`
}

export function settingPath(id: SettingId): string {
  const entry: SettingEntry = SETTINGS[id]
  return entry.wholePage ? `/settings/${entry.page}` : `/settings/${entry.page}#${rowAnchor(id)}`
}

export function accountPath(accountId: string, page?: AccountPageId): string {
  const path = `/settings/accounts/${encodeURIComponent(accountId)}`
  return page === undefined ? path : `${path}/${page}`
}

/** Where the pages Settings had before went, so old links and bookmarks still work. */
export const MOVED_PAGES: Partial<Record<string, string>> = {
  appearance: '/settings/general',
  actions: '/settings/reading',
  signatures: settingPath('signatures'),
  'trusted-senders': settingPath('trustedSenders'),
}

/** The pages that became each account's own; `null` is the account's page itself. */
export const MOVED_TO_ACCOUNT: Partial<Record<string, AccountPageId | null>> = {
  accounts: null,
  'auto-reply': 'auto-reply',
  filters: 'filters',
  junk: 'junk',
  folders: 'folders',
}
