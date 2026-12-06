/**
 * The frontend's preference rules:
 * the contract's test vectors, defaults, and this device's copy.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  applyContrast,
  applyDensity,
  applyMotion,
  applyPatch,
  applyTextSize,
  applyTheme,
  DEFAULT_PREFERENCES,
  folderOrderKey,
  folderOrderOf,
  isValidFolderOrder,
  isValidPreference,
  LEGACY_THEME_KEY,
  LOCAL_KEY,
  mergedPreferences,
  notifyFoldersKey,
  notifyFoldersOf,
  isValidNotifyFolders,
  parsePreferences,
  preferenceOf,
  PREFERENCES_EVENT,
  readLocalCopy,
  withChange,
  writeLocalCopy,
  type PreferenceField,
  type Preferences,
  type PreferencesPatch,
} from '@/lib/preferences'

/** One contract row: the PATCH applied to what was stored, as the frontend reads it. */
function patched(stored: Preferences, patch: PreferencesPatch): Preferences {
  return applyPatch(stored, patch)
}

describe('contract test vectors (docs/api/preferences.md#test-vectors-preferences)', () => {
  it('{"theme":"dark"} on {} stores the theme', () => {
    expect(patched({}, { theme: 'dark' })).toEqual({ theme: 'dark' })
  })

  it('{"clock":"24h"} on {"theme":"dark"} merges', () => {
    expect(patched({ theme: 'dark' }, { clock: '24h' })).toEqual({ theme: 'dark', clock: '24h' })
  })

  it('{"theme":null} removes the field', () => {
    expect(patched({ theme: 'dark', clock: '24h' }, { theme: null })).toEqual({ clock: '24h' })
  })

  it.each<[string, PreferenceField, unknown]>([
    ['{"theme":"blue"}', 'theme', 'blue'],
    ['{"density":"cozy"}', 'density', 'cozy'],
    ['{"sidebarWidth":191}', 'sidebarWidth', 191],
    ['{"sidebarWidth":321}', 'sidebarWidth', 321],
    ['{"listWidth":400.5}', 'listWidth', 400.5],
    ['{"textSize":"huge"}', 'textSize', 'huge'],
    ['{"previewLine":"no"}', 'previewLine', 'no'],
    ['{"undoSeconds":7}', 'undoSeconds', 7],
    ['{"confirmDelete":"sometimes"}', 'confirmDelete', 'sometimes'],
    ['{"markReadSeconds":0}', 'markReadSeconds', 0],
    ['{"markReadSeconds":61}', 'markReadSeconds', 61],
    ['{"markReadSeconds":1.5}', 'markReadSeconds', 1.5],
  ])('%s is invalid for %s and dropped when parsed', (_body, field, value) => {
    expect(isValidPreference(field, value)).toBe(false)
    expect(parsePreferences({ [field]: value })).toEqual({})
  })

  it.each([288, 640])('{"listWidth":%i} is valid', (width) => {
    expect(isValidPreference('listWidth', width)).toBe(true)
    expect(patched({}, { listWidth: width })).toEqual({ listWidth: width })
  })

  it.each([1, 60])('{"markReadSeconds":%i} is valid', (seconds) => {
    expect(isValidPreference('markReadSeconds', seconds)).toBe(true)
    expect(patched({}, { markReadSeconds: seconds })).toEqual({ markReadSeconds: seconds })
  })

  it('{"future":{"x":1}} is kept as sent', () => {
    expect(patched({ theme: 'dark' }, { future: { x: 1 } })).toEqual({ theme: 'dark', future: { x: 1 } })
  })

  it('{"textSize":"large","senderPictures":false} stores both', () => {
    expect(patched({}, { textSize: 'large', senderPictures: false })).toEqual({
      textSize: 'large',
      senderPictures: false,
    })
  })

  it('{"swipeLeft":"delete","swipeRight":"none"} stores both', () => {
    expect(patched({}, { swipeLeft: 'delete', swipeRight: 'none' })).toEqual({
      swipeLeft: 'delete',
      swipeRight: 'none',
    })
  })

  it.each<[string, unknown]>([
    ['[]', []],
    ['"x"', 'x'],
    ['null', null],
    ['7', 7],
  ])('a document that is %s is read as {}', (_label, doc) => {
    expect(parsePreferences(doc)).toEqual({})
  })
})

describe('parsePreferences', () => {
  it('keeps valid known fields and unknown ones, drops invalid known ones', () => {
    expect(
      parsePreferences({ theme: 'dark', density: 'cozy', future: 'x', nested: { a: [1] }, previewLine: 1 }),
    ).toEqual({ theme: 'dark', future: 'x', nested: { a: [1] } })
  })

  it('drops null fields', () => {
    expect(parsePreferences({ theme: null, other: null })).toEqual({})
  })

  it('accepts every documented value of every enumerated field', () => {
    const values: Record<string, readonly unknown[]> = {
      theme: ['light', 'dark', 'system'],
      density: ['comfortable', 'compact'],
      clock: ['locale', '12h', '24h'],
      textSize: ['small', 'default', 'large'],
      readingPane: ['right', 'off'],
      contrast: ['standard', 'high'],
      reduceMotion: ['system', 'always'],
      markRead: ['open', 'delay', 'manual'],
      afterMove: ['next', 'previous', 'list'],
      remoteImages: ['ask', 'always'],
      plainTextFont: ['proportional', 'monospace'],
      startFolder: ['inbox', 'last'],
      confirmDelete: ['always', 'several', 'never'],
      undoSeconds: [5, 10, 20],
      swipeLeft: ['none', 'archive', 'delete', 'read', 'flag'],
      swipeRight: ['none', 'archive', 'delete', 'read', 'flag'],
    }
    for (const [field, list] of Object.entries(values)) {
      for (const value of list) {
        expect(isValidPreference(field as PreferenceField, value), `${field}=${String(value)}`).toBe(true)
      }
    }
  })

  it.each<PreferenceField>(['senderPictures', 'previewLine', 'recipientsExpanded', 'unreadCounts', 'shortcuts'])(
    '%s takes JSON booleans only',
    (field) => {
      expect(isValidPreference(field, true)).toBe(true)
      expect(isValidPreference(field, false)).toBe(true)
      expect(isValidPreference(field, 'true')).toBe(false)
      expect(isValidPreference(field, 0)).toBe(false)
    },
  )

  it('checks width bounds and integers', () => {
    expect(isValidPreference('sidebarWidth', 192)).toBe(true)
    expect(isValidPreference('sidebarWidth', 320)).toBe(true)
    expect(isValidPreference('listWidth', 287)).toBe(false)
    expect(isValidPreference('listWidth', 641)).toBe(false)
    expect(isValidPreference('listWidth', '400')).toBe(false)
  })

  it('treats undoSeconds as a number, not a string', () => {
    expect(isValidPreference('undoSeconds', '5')).toBe(false)
  })
})

describe('defaults (data-model.md)', () => {
  it('match the table', () => {
    expect(DEFAULT_PREFERENCES).toEqual({
      language: '',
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
      calendarView: 'week',
      calendarWeekStart: 'locale',
      calendarReminder: 10,
      calendarEventMinutes: 60,
      calendarReminders: true,
    })
  })

  it('preferenceOf gives the stored value, else the default', () => {
    expect(preferenceOf({ theme: 'dark' }, 'theme')).toBe('dark')
    expect(preferenceOf({}, 'theme')).toBe('system')
    expect(preferenceOf({ senderPictures: false }, 'senderPictures')).toBe(false)
  })
})

describe('local copy', () => {
  beforeEach(() => window.localStorage.clear())
  afterEach(() => {
    window.localStorage.clear()
    vi.restoreAllMocks()
  })

  it('is empty when nothing is stored', () => {
    expect(readLocalCopy()).toEqual({ prefs: {}, pending: {}, owner: null })
  })

  it('round-trips and fires the change event', () => {
    const listener = vi.fn()
    window.addEventListener(PREFERENCES_EVENT, listener)
    const copy = { prefs: { theme: 'dark' as const }, pending: { clock: '24h' }, owner: 'user-1' }
    expect(writeLocalCopy(copy)).toBe(true)
    window.removeEventListener(PREFERENCES_EVENT, listener)

    expect(listener).toHaveBeenCalledTimes(1)
    expect(readLocalCopy()).toEqual(copy)
  })

  it('drops invalid stored fields, keeps pending nulls and unknown pending fields', () => {
    window.localStorage.setItem(
      LOCAL_KEY,
      JSON.stringify({
        prefs: { theme: 'blue', density: 'compact' },
        pending: { clock: 'sundial', listWidth: null, future: 1, textSize: 'large' },
        owner: 42,
      }),
    )
    expect(readLocalCopy()).toEqual({
      prefs: { density: 'compact' },
      pending: { listWidth: null, future: 1, textSize: 'large' },
      owner: null,
    })
  })

  it('reads an unreadable copy as empty', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    window.localStorage.setItem(LOCAL_KEY, '{not json')
    expect(readLocalCopy()).toEqual({ prefs: {}, pending: {}, owner: null })
  })

  it('moves the old theme key into a signed-out pending change and removes it', () => {
    window.localStorage.setItem(LEGACY_THEME_KEY, 'dark')
    expect(readLocalCopy()).toEqual({ prefs: {}, pending: { theme: 'dark' }, owner: null })
    expect(window.localStorage.getItem(LEGACY_THEME_KEY)).toBeNull()
    expect(JSON.parse(window.localStorage.getItem(LOCAL_KEY) ?? 'null')).toEqual({
      prefs: {},
      pending: { theme: 'dark' },
      owner: null,
    })
  })

  it('ignores the old theme key when the copy has a theme', () => {
    writeLocalCopy({ prefs: { theme: 'light' }, pending: {}, owner: null }, false)
    window.localStorage.setItem(LEGACY_THEME_KEY, 'dark')
    expect(readLocalCopy().pending).toEqual({})
    expect(window.localStorage.getItem(LEGACY_THEME_KEY)).toBeNull()
  })

  it('merges pending over prefs, null removing', () => {
    expect(
      mergedPreferences({ prefs: { theme: 'dark', clock: '24h' }, pending: { theme: 'light', clock: null }, owner: null }),
    ).toEqual({ theme: 'light' })
  })

  it("withChange adds to the owner's pending and drops another owner's", () => {
    const mine = withChange({ prefs: {}, pending: { theme: 'dark' }, owner: 'user-1' }, { clock: '12h' }, 'user-1')
    expect(mine).toEqual({ prefs: {}, pending: { theme: 'dark', clock: '12h' }, owner: 'user-1' })

    const theirs = withChange(mine, { density: 'compact' }, 'user-2')
    expect(theirs).toEqual({ prefs: {}, pending: { density: 'compact' }, owner: 'user-2' })
  })
})

describe('attributes on <html>', () => {
  afterEach(() => {
    const root = document.documentElement
    root.classList.remove('dark')
    for (const key of ['density', 'textSize', 'contrast', 'motion']) delete root.dataset[key]
  })

  it('sets the theme class and data attributes', () => {
    applyTheme('dark')
    applyDensity('compact')
    applyTextSize('large')
    applyContrast('high')
    applyMotion('always')
    const root = document.documentElement
    expect(root).toHaveClass('dark')
    expect(root).toHaveAttribute('data-density', 'compact')
    expect(root).toHaveAttribute('data-text-size', 'large')
    expect(root).toHaveAttribute('data-contrast', 'high')
    expect(root).toHaveAttribute('data-motion', 'always')

    applyTheme('light')
    expect(root).not.toHaveClass('dark')
  })
})

// The folder order rows (docs/api/preferences.md#test-vectors-folder-order).
describe('folder order (contract vectors)', () => {
  it.each([
    [['Work', 'Bills'], true],
    [[], true],
    ['Work', false],
    [['Work', 1], false],
    [['Work', 'Work'], false],
    [[''], false],
    [Array.from({ length: 501 }, (_, i) => `F${i}`), false],
    [Array.from({ length: 500 }, (_, i) => `F${i}`), true],
  ])('%j is valid: %s', (value, valid) => {
    expect(isValidFolderOrder(value)).toBe(valid)
  })

  it('reads one per account, and drops one that breaks the rule', () => {
    const prefs = parsePreferences({ [folderOrderKey('a1')]: ['Bills', 'Work'], [folderOrderKey('a2')]: 'Work' })
    expect(folderOrderOf(prefs, 'a1')).toEqual(['Bills', 'Work'])
    expect(folderOrderOf(prefs, 'a2')).toBeNull()
    expect(prefs).not.toHaveProperty(folderOrderKey('a2'))
  })
})

// The notification preference rows (docs/api/preferences.md#notifications).
describe('notification preferences (contract vectors)', () => {
  it('absent: off, no sound, system on, no banner, full detail, the Inbox', () => {
    expect(preferenceOf({}, 'notifications')).toBe(false)
    expect(preferenceOf({}, 'notifySound')).toBe(false)
    expect(preferenceOf({}, 'notifySystem')).toBe(true)
    expect(preferenceOf({}, 'notifyBanner')).toBe(false)
    expect(preferenceOf({}, 'notifyDetail')).toBe('full')
    expect(notifyFoldersOf({}, 'a1')).toEqual(['INBOX'])
  })

  it.each<[PreferenceField, unknown]>([
    ['notifications', true],
    ['notifySound', true],
    ['notifySystem', false],
    ['notifyBanner', true],
    ['notifyDetail', 'full'],
    ['notifyDetail', 'sender'],
    ['notifyDetail', 'none'],
  ])('%s %j is valid and stored', (field, value) => {
    expect(isValidPreference(field, value)).toBe(true)
    expect(patched({}, { [field]: value })).toEqual({ [field]: value })
  })

  it.each<[PreferenceField, unknown]>([
    ['notifications', 'on'],
    ['notifySound', 1],
    ['notifySystem', 'yes'],
    ['notifyBanner', null],
    ['notifyDetail', 'subject'],
  ])('%s %j is invalid and dropped when parsed', (field, value) => {
    expect(isValidPreference(field, value)).toBe(false)
    expect(parsePreferences({ [field]: value })).toEqual({})
  })

  it.each([
    [['INBOX'], true],
    [['INBOX', 'Work'], true],
    [[], true],
    ['INBOX', false],
    [['INBOX', 1], false],
    [['Work', 'Work'], false],
    [[''], false],
    [['x'.repeat(1000)], true],
    [['x'.repeat(1001)], false],
    [Array.from({ length: 100 }, (_, i) => `F${i}`), true],
    [Array.from({ length: 101 }, (_, i) => `F${i}`), false],
  ])('notifyFolders %j is valid: %s', (value, valid) => {
    expect(isValidNotifyFolders(value)).toBe(valid)
  })

  it('reads one per account; [] is none; one that breaks the rule is dropped for the Inbox', () => {
    const prefs = parsePreferences({
      [notifyFoldersKey('a1')]: ['INBOX', 'Work'],
      [notifyFoldersKey('a2')]: [],
      [notifyFoldersKey('a3')]: ['Work', 'Work'],
    })
    expect(notifyFoldersKey('a1')).toBe('notifyFolders:a1')
    expect(notifyFoldersOf(prefs, 'a1')).toEqual(['INBOX', 'Work'])
    expect(notifyFoldersOf(prefs, 'a2')).toEqual([])
    expect(notifyFoldersOf(prefs, 'a3')).toEqual(['INBOX'])
    expect(prefs).not.toHaveProperty(notifyFoldersKey('a3'))
  })
})
