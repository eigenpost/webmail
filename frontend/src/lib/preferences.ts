/**
 * The person's preferences and this
 * device's copy of them. Pure rules plus the `localStorage` copy; the
 * server sync lives in `context/preferences-provider.tsx`.
 */

import { isShipped } from '@/i18n'

export type Theme = 'light' | 'dark' | 'system'
export type Density = 'comfortable' | 'compact'
export type Clock = 'locale' | '12h' | '24h'
export type TextSize = 'small' | 'default' | 'large'
export type ReadingPane = 'right' | 'off'
export type Contrast = 'standard' | 'high'
export type ReduceMotion = 'system' | 'always'
/** `delay` = after `markReadSeconds`. */
export type MarkRead = 'open' | 'delay' | 'manual'
export type AfterMove = 'next' | 'previous' | 'list'
export type RemoteImages = 'ask' | 'always'
export type PlainTextFont = 'proportional' | 'monospace'
/** `last` = the last folder opened on this device. */
export type StartFolder = 'inbox' | 'last'
export type ConfirmDelete = 'always' | 'several' | 'never'
export type UndoSeconds = 5 | 10 | 20
export type SwipeAction = 'none' | 'archive' | 'delete' | 'read' | 'flag'
/** What a notification names. `none` is "New mail" with the account. */
export type NotifyDetail = 'full' | 'sender' | 'none'
/** How compose writes: formatted, or plain text as before. */
export type ComposeFormat = 'rich' | 'plain'
/** The expanded calendar's view. */
export type CalendarView = 'week' | 'month'
/** The day calendars start their weeks on; `locale` is the language's. */
export type CalendarWeekStart = 'locale' | 'monday' | 'sunday' | 'saturday'

export interface KnownPreferences {
  theme?: Theme
  density?: Density
  clock?: Clock
  /** CSS px, 192–320. */
  sidebarWidth?: number
  /** CSS px, 288–640. */
  listWidth?: number
  /** The right sheet's width, CSS px, 280–480. */
  sheetWidth?: number
  textSize?: TextSize
  senderPictures?: boolean
  previewLine?: boolean
  readingPane?: ReadingPane
  contrast?: Contrast
  reduceMotion?: ReduceMotion
  markRead?: MarkRead
  /** Whole seconds, 1–60. */
  markReadSeconds?: number
  afterMove?: AfterMove
  remoteImages?: RemoteImages
  recipientsExpanded?: boolean
  plainTextFont?: PlainTextFont
  startFolder?: StartFolder
  unreadCounts?: boolean
  confirmDelete?: ConfirmDelete
  undoSeconds?: UndoSeconds
  swipeLeft?: SwipeAction
  swipeRight?: SwipeAction
  shortcuts?: boolean
  composeFormat?: ComposeFormat
  /** Group replies into conversations; off is one row per message. */
  conversations?: boolean
  /** New-mail notifications, for every device of the person. */
  notifications?: boolean
  /** A short sound with each new-mail notification. */
  notifySound?: boolean
  /** A system notification while Imapio isn't focused. */
  notifySystem?: boolean
  /** A banner inside Imapio. With neither, only the tab's count shows. */
  notifyBanner?: boolean
  notifyDetail?: NotifyDetail
  /** A shipped language code. Absent: the brand's language, else the browser's. */
  language?: string
  calendarView?: CalendarView
  calendarWeekStart?: CalendarWeekStart
  /** A new event's reminder, minutes before it starts, 0–40,320; `-1` for none. */
  calendarReminder?: number
  /** A new event's length in minutes, 5–1,440. */
  calendarEventMinutes?: number
  /** Reminders show while Imapio is open. */
  calendarReminders?: boolean
}

export type PreferenceField = keyof KnownPreferences

/** A document: valid known fields, plus any field this version doesn't know (kept as sent). */
export type Preferences = KnownPreferences & { [key: string]: unknown }

/** Fields to change; `null` removes one. */
export type PreferencesPatch = Record<string, unknown>

export const WIDTH_BOUNDS = {
  sidebarWidth: { min: 192, max: 320 },
  listWidth: { min: 288, max: 640 },
  sheetWidth: { min: 280, max: 480 },
} as const

export const MARK_READ_SECONDS = { min: 1, max: 60 } as const

/**
 * Values used when a field is absent (today's behaviour). `listWidth` is 448 from 1440 px wide.
 * `language` is `''` when none is chosen: then the brand and the browser decide.
 */
export const DEFAULT_PREFERENCES = {
  theme: 'system',
  density: 'comfortable',
  clock: 'locale',
  sidebarWidth: 256,
  listWidth: 384,
  sheetWidth: 320,
  textSize: 'default',
  senderPictures: true,
  previewLine: true,
  readingPane: 'right',
  contrast: 'standard',
  reduceMotion: 'system',
  markRead: 'delay',
  markReadSeconds: 1,
  afterMove: 'next',
  remoteImages: 'ask',
  recipientsExpanded: false,
  plainTextFont: 'proportional',
  startFolder: 'inbox',
  unreadCounts: true,
  confirmDelete: 'several',
  undoSeconds: 5,
  swipeLeft: 'archive',
  swipeRight: 'read',
  shortcuts: true,
  composeFormat: 'rich',
  conversations: true,
  notifications: false,
  notifySound: false,
  notifySystem: true,
  notifyBanner: false,
  notifyDetail: 'full',
  language: '',
  calendarView: 'week',
  calendarWeekStart: 'locale',
  calendarReminder: 10,
  calendarEventMinutes: 60,
  calendarReminders: true,
} as const satisfies Required<KnownPreferences>

const SWIPE_ACTIONS: readonly SwipeAction[] = ['none', 'archive', 'delete', 'read', 'flag']

/** Whole-number fields and their bounds (the contract's). */
const RANGES = {
  calendarReminder: { min: -1, max: 40_320 },
  calendarEventMinutes: { min: 5, max: 1_440 },
} as const

type Rule = 'boolean' | 'width' | 'seconds' | 'language' | 'range' | readonly (string | number)[]

/** Each known field's rule (the contract's, same as the backend's). */
const RULES: { [K in PreferenceField]-?: Rule } = {
  theme: ['light', 'dark', 'system'],
  density: ['comfortable', 'compact'],
  clock: ['locale', '12h', '24h'],
  sidebarWidth: 'width',
  listWidth: 'width',
  sheetWidth: 'width',
  textSize: ['small', 'default', 'large'],
  senderPictures: 'boolean',
  previewLine: 'boolean',
  readingPane: ['right', 'off'],
  contrast: ['standard', 'high'],
  reduceMotion: ['system', 'always'],
  markRead: ['open', 'delay', 'manual'],
  markReadSeconds: 'seconds',
  afterMove: ['next', 'previous', 'list'],
  remoteImages: ['ask', 'always'],
  recipientsExpanded: 'boolean',
  plainTextFont: ['proportional', 'monospace'],
  startFolder: ['inbox', 'last'],
  unreadCounts: 'boolean',
  confirmDelete: ['always', 'several', 'never'],
  undoSeconds: [5, 10, 20],
  swipeLeft: SWIPE_ACTIONS,
  swipeRight: SWIPE_ACTIONS,
  shortcuts: 'boolean',
  composeFormat: ['rich', 'plain'],
  conversations: 'boolean',
  notifications: 'boolean',
  notifySound: 'boolean',
  notifySystem: 'boolean',
  notifyBanner: 'boolean',
  notifyDetail: ['full', 'sender', 'none'],
  language: 'language',
  calendarView: ['week', 'month'],
  calendarWeekStart: ['locale', 'monday', 'sunday', 'saturday'],
  calendarReminder: 'range',
  calendarEventMinutes: 'range',
  calendarReminders: 'boolean',
}

export function isKnownField(key: string): key is PreferenceField {
  return Object.hasOwn(RULES, key)
}

type WidthField = keyof typeof WIDTH_BOUNDS

function isWidthField(field: PreferenceField): field is WidthField {
  return Object.hasOwn(WIDTH_BOUNDS, field)
}

function isWidth(value: unknown, field: WidthField): value is number {
  const { min, max } = WIDTH_BOUNDS[field]
  return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
}

function isRangeField(field: PreferenceField): field is keyof typeof RANGES {
  return Object.hasOwn(RANGES, field)
}

/** Whether `value` is valid for the known `field` (the contract's rules). */
export function isValidPreference(field: PreferenceField, value: unknown): boolean {
  const rule = RULES[field]
  if (rule === 'boolean') return typeof value === 'boolean'
  if (rule === 'width') return isWidthField(field) && isWidth(value, field)
  if (rule === 'language') return typeof value === 'string' && isShipped(value)
  if (rule === 'range') {
    if (!isRangeField(field)) return false
    const { min, max } = RANGES[field]
    return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
  }
  if (rule === 'seconds') {
    return typeof value === 'number' && Number.isInteger(value) && value >= MARK_READ_SECONDS.min && value <= MARK_READ_SECONDS.max
  }
  return (typeof value === 'string' || typeof value === 'number') && rule.includes(value)
}

/** One field per mail account: the person's own folders, in the order they chose. */
export const FOLDER_ORDER_PREFIX = 'folderOrder:'

export function folderOrderKey(accountId: string): string {
  return `${FOLDER_ORDER_PREFIX}${accountId}`
}

/** The contract's rule: up to 500 distinct names of 1 to 1,000 characters. */
export function isValidFolderOrder(value: unknown): value is string[] {
  if (!Array.isArray(value) || value.length > 500) return false
  const seen = new Set<string>()
  for (const name of value) {
    if (typeof name !== 'string' || name.length === 0 || [...name].length > 1000 || seen.has(name)) return false
    seen.add(name)
  }
  return true
}

/** The folder order stored for `accountId`, or `null`. */
export function folderOrderOf(prefs: Preferences, accountId: string): string[] | null {
  const value = prefs[folderOrderKey(accountId)]
  return isValidFolderOrder(value) ? value : null
}

/** One field per mail account: the folders whose new mail notifies. Absent is the Inbox
 * alone; `[]` is none. */
export const NOTIFY_FOLDERS_PREFIX = 'notifyFolders:'

/** What an account notifies for when it has no choice stored. */
export const DEFAULT_NOTIFY_FOLDERS: readonly string[] = ['INBOX']

export function notifyFoldersKey(accountId: string): string {
  return `${NOTIFY_FOLDERS_PREFIX}${accountId}`
}

/** The contract's rule: up to 100 distinct names of 1 to 1,000 characters. */
export function isValidNotifyFolders(value: unknown): value is string[] {
  return Array.isArray(value) && value.length <= 100 && isValidFolderOrder(value)
}

/** The folders `accountId` notifies for: its stored choice, else the Inbox. */
export function notifyFoldersOf(prefs: Preferences, accountId: string): readonly string[] {
  const value = prefs[notifyFoldersKey(accountId)]
  return isValidNotifyFolders(value) ? value : DEFAULT_NOTIFY_FOLDERS
}

/** One field per account: the calendar new events go to. */
export const CALENDAR_DEFAULT_PREFIX = 'calendarDefault:'
/** One field per account: the calendars whose events don't show. */
export const CALENDAR_HIDDEN_PREFIX = 'calendarHidden:'

/** A per-account calendar field's name. */
export type CalendarAccountField = `${typeof CALENDAR_DEFAULT_PREFIX}${string}` | `${typeof CALENDAR_HIDDEN_PREFIX}${string}`

export function calendarDefaultKey(accountId: string): `${typeof CALENDAR_DEFAULT_PREFIX}${string}` {
  return `${CALENDAR_DEFAULT_PREFIX}${accountId}`
}

export function calendarHiddenKey(accountId: string): `${typeof CALENDAR_HIDDEN_PREFIX}${string}` {
  return `${CALENDAR_HIDDEN_PREFIX}${accountId}`
}

/** The contract's rule for a calendar id kept in preferences: up to 200 characters. */
function isCalendarId(value: unknown): value is string {
  return typeof value === 'string' && [...value].length <= 200
}

/** The contract's rule: a calendar id. */
export function isValidCalendarDefault(value: unknown): value is string {
  return isCalendarId(value)
}

/** The contract's rule: up to 100 calendar ids. */
export function isValidCalendarHidden(value: unknown): value is string[] {
  return Array.isArray(value) && value.length <= 100 && value.every(isCalendarId)
}

/** Whether `value` is valid for a per-account calendar field. */
export function isValidCalendarAccountField(field: CalendarAccountField, value: unknown): boolean {
  return field.startsWith(CALENDAR_DEFAULT_PREFIX) ? isValidCalendarDefault(value) : isValidCalendarHidden(value)
}

/** The calendar id stored as `accountId`'s default, or `null`. Whether it still exists is the caller's to check. */
export function calendarDefaultOf(prefs: Preferences, accountId: string): string | null {
  const value = prefs[calendarDefaultKey(accountId)]
  return isValidCalendarDefault(value) ? value : null
}

/** The calendar ids `accountId` hides; none when nothing is stored. */
export function calendarHiddenOf(prefs: Preferences, accountId: string): readonly string[] {
  const value = prefs[calendarHiddenKey(accountId)]
  return isValidCalendarHidden(value) ? value : []
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * A language this build doesn't ship, kept so a newer build that does ship it still finds it, and so
 * saving another field doesn't erase it. `languageOf` treats it as absent.
 */
function isKeptAsSent(field: PreferenceField, value: unknown): boolean {
  return field === 'language' && typeof value === 'string'
}

/** Valid known fields kept, invalid known fields dropped, unknown fields carried
 * through. Anything but an object is `{}`. */
export function parsePreferences(doc: unknown): Preferences {
  const result: Preferences = {}
  if (!isRecord(doc)) return result
  for (const [key, value] of Object.entries(doc)) {
    if (isKnownField(key) && !isValidPreference(key, value) && !isKeptAsSent(key, value)) continue
    if (key.startsWith(FOLDER_ORDER_PREFIX) && !isValidFolderOrder(value)) continue
    if (key.startsWith(NOTIFY_FOLDERS_PREFIX) && !isValidNotifyFolders(value)) continue
    if (key.startsWith(CALENDAR_DEFAULT_PREFIX) && !isValidCalendarDefault(value)) continue
    if (key.startsWith(CALENDAR_HIDDEN_PREFIX) && !isValidCalendarHidden(value)) continue
    if (value === null || value === undefined) continue
    result[key] = value
  }
  return result
}

/** `patch` applied to `prefs` (`null` removes), then parsed. */
export function applyPatch(prefs: Preferences, patch: PreferencesPatch): Preferences {
  const next: Record<string, unknown> = { ...prefs }
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete next[key]
    else next[key] = value
  }
  return parsePreferences(next)
}

/** The field's value, or its default when absent. */
export function preferenceOf<K extends PreferenceField>(
  prefs: Preferences,
  field: K,
): NonNullable<KnownPreferences[K]> | (typeof DEFAULT_PREFERENCES)[K] {
  if (field === 'language' && languageOf(prefs) === null) return DEFAULT_PREFERENCES[field]
  return prefs[field] ?? DEFAULT_PREFERENCES[field]
}

/** The chosen language if this build ships it, else `null` (the brand and the browser decide). */
export function languageOf(prefs: Preferences): string | null {
  const value = prefs.language
  return typeof value === 'string' && isShipped(value) ? value : null
}

// --- This device's copy ----------------------------------------------------------

/** Keep in sync with the pre-paint script, `frontend/public/theme-init.js`. */
export const LOCAL_KEY = 'imapio-preferences'
/** Before preferences, the theme lived alone here. Read once into the copy, then removed. */
export const LEGACY_THEME_KEY = 'imapio-theme'
/** Fired in this tab after the copy is written (other tabs get `storage`). */
export const PREFERENCES_EVENT = 'imapio:preferences-change'

/** `prefs`: the last known server document; `pending`: changes not yet saved, merged
 * over `prefs` when read; `owner`: the user id who made them, `null` when made signed
 * out (the sign-in screen, the old theme key). */
export interface LocalCopy {
  prefs: Preferences
  pending: PreferencesPatch
  owner: string | null
}

/** Pending entries kept only when valid (`null` removes, so it is valid too). */
function parsePending(value: unknown): PreferencesPatch {
  const result: PreferencesPatch = {}
  if (!isRecord(value)) return result
  for (const [key, entry] of Object.entries(value)) {
    if (entry === null || !isKnownField(key) || isValidPreference(key, entry)) result[key] = entry
  }
  return result
}

/** What the copy says now: `pending` over `prefs`. */
export function mergedPreferences(copy: LocalCopy): Preferences {
  return applyPatch(copy.prefs, copy.pending)
}

function emptyCopy(): LocalCopy {
  return { prefs: {}, pending: {}, owner: null }
}

/** `copy` with `patch` added to `pending` by `owner`. Pending fields of a different
 * owner are dropped first: they are not this person's choices. */
export function withChange(copy: LocalCopy, patch: PreferencesPatch, owner: string | null): LocalCopy {
  const pending = copy.owner === owner ? copy.pending : {}
  return { ...copy, pending: { ...pending, ...patch }, owner }
}

/**
 * Reads the copy; empty when there is none, it is unreadable, or storage is blocked
 * (private modes, disabled site data). A theme under the old key that the copy lacks
 * becomes a pending change, and the old key is removed.
 */
export function readLocalCopy(): LocalCopy {
  if (typeof window === 'undefined') return emptyCopy()
  let raw: string | null
  let legacy: string | null
  try {
    raw = window.localStorage.getItem(LOCAL_KEY)
    legacy = window.localStorage.getItem(LEGACY_THEME_KEY)
  } catch {
    return emptyCopy()
  }
  let copy = emptyCopy()
  if (raw !== null) {
    try {
      const stored: unknown = JSON.parse(raw)
      if (isRecord(stored)) {
        copy = {
          prefs: parsePreferences(stored.prefs),
          pending: parsePending(stored.pending),
          owner: typeof stored.owner === 'string' ? stored.owner : null,
        }
      }
    } catch (err) {
      console.warn('Ignoring an unreadable preferences copy', err)
    }
  }
  if (legacy !== null) {
    if (
      isValidPreference('theme', legacy) &&
      copy.owner === null &&
      !('theme' in copy.prefs) &&
      !('theme' in copy.pending)
    ) {
      copy = withChange(copy, { theme: legacy }, null)
    }
    if (writeLocalCopy(copy, false)) {
      try {
        window.localStorage.removeItem(LEGACY_THEME_KEY)
      } catch (err) {
        console.warn('Removing the old theme key failed', err)
      }
    }
  }
  return copy
}

/** Writes the copy; false when storage is blocked. `notify` fires `PREFERENCES_EVENT`. */
export function writeLocalCopy(copy: LocalCopy, notify = true): boolean {
  try {
    window.localStorage.setItem(LOCAL_KEY, JSON.stringify(copy))
  } catch {
    return false
  }
  if (notify) window.dispatchEvent(new Event(PREFERENCES_EVENT))
  return true
}

// --- Theme on <html> ---------------------------------------------------------------

export function systemPrefersDark(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches
}

export function resolveTheme(theme: Theme): 'light' | 'dark' {
  return theme === 'system' ? (systemPrefersDark() ? 'dark' : 'light') : theme
}

export function applyTheme(theme: Theme): void {
  document.documentElement.classList.toggle('dark', resolveTheme(theme) === 'dark')
}

/** Keeps a `system` theme following the OS while mounted; returns the cleanup. */
export function followSystemTheme(): () => void {
  const mql = window.matchMedia('(prefers-color-scheme: dark)')
  const handleChange = () => applyTheme('system')
  mql.addEventListener('change', handleChange)
  return () => mql.removeEventListener('change', handleChange)
}

// --- Density on <html> -------------------------------------------------------------

/** Sets `data-density` on `<html>`; the `compact:` variant in the shared theme (`@imapio/ui` styles.css) reads it. */
export function applyDensity(density: Density): void {
  document.documentElement.dataset.density = density
}

// --- Text size, contrast and motion on <html> ---------------------

/** Sets `data-text-size` on `<html>`; the shared theme scales the root font size from it. */
export function applyTextSize(textSize: TextSize): void {
  document.documentElement.dataset.textSize = textSize
}

/** Sets `data-contrast` on `<html>`; the shared theme raises the muted and border tokens for `high`. */
export function applyContrast(contrast: Contrast): void {
  document.documentElement.dataset.contrast = contrast
}

/** Sets `data-motion` on `<html>`; `always` turns motion off as the system setting does. */
export function applyMotion(reduceMotion: ReduceMotion): void {
  document.documentElement.dataset.motion = reduceMotion
}
