import { describe, expect, it } from 'vitest'
import {
  ACCOUNT_PAGE_LABEL,
  ACCOUNT_PAGE_WORDS,
  ACCOUNT_PAGES,
  ACCOUNT_ROWS,
  accountPath,
  isAccountPage,
  isSettingsPage,
  MOVED_PAGES,
  MOVED_TO_ACCOUNT,
  PAGE_LABEL,
  rowAnchor,
  SETTINGS,
  SETTINGS_PAGES,
  settingPath,
  type SettingId,
} from '@/lib/settings-index'
import { t, type TranslationKey } from '@/i18n'

describe('settingPath', () => {
  it('opens a row at its anchor on its page', () => {
    expect(settingPath('theme')).toBe('/settings/general#setting-theme')
    expect(settingPath('password')).toBe('/settings/security#setting-password')
    expect(rowAnchor('theme')).toBe('setting-theme')
  })

  it('opens a whole-page entry (a button at the top) at the page, without a hash', () => {
    for (const [id, entry] of Object.entries(SETTINGS) as Array<[SettingId, (typeof SETTINGS)[SettingId]]>) {
      if (!('wholePage' in entry)) continue
      expect(settingPath(id)).toBe(`/settings/${entry.page}`)
    }
    expect(settingPath('contactsImport')).toBe('/settings/contacts')
  })
})

describe('accountPath', () => {
  it("leads to the account's page, or one of its own", () => {
    expect(accountPath('acct-1')).toBe('/settings/accounts/acct-1')
    expect(accountPath('acct-1', 'auto-reply')).toBe('/settings/accounts/acct-1/auto-reply')
  })

  it('keeps an id that is not a plain word inside its part of the address', () => {
    expect(accountPath('a/b c')).toBe('/settings/accounts/a%2Fb%20c')
  })
})

describe('the pages', () => {
  it('knows its own pages and nothing else', () => {
    for (const page of SETTINGS_PAGES) expect(isSettingsPage(page)).toBe(true)
    for (const page of ACCOUNT_PAGES) expect(isAccountPage(page)).toBe(true)
    expect(isSettingsPage('appearance')).toBe(false)
    expect(isSettingsPage(undefined)).toBe(false)
    expect(isAccountPage('general')).toBe(false)
  })

  it('has a setting on every page of its own', () => {
    const pages = new Set(Object.values(SETTINGS).map((entry) => entry.page))
    expect([...pages].sort()).toEqual([...SETTINGS_PAGES].sort())
  })
})

describe('the addresses Settings had before', () => {
  it('forward a page that went whole to where it went', () => {
    expect(MOVED_PAGES.appearance).toBe('/settings/general')
    expect(MOVED_PAGES.actions).toBe('/settings/reading')
    expect(MOVED_PAGES.signatures).toBe('/settings/writing#setting-signatures')
    expect(MOVED_PAGES['trusted-senders']).toBe('/settings/reading#setting-trustedSenders')
  })

  it("forward a page every account had to the account's own", () => {
    expect(MOVED_TO_ACCOUNT).toEqual({ accounts: null, 'auto-reply': 'auto-reply', filters: 'filters', junk: 'junk', folders: 'folders' })
  })

  it('never forward to an address that is itself forwarded', () => {
    for (const to of Object.values(MOVED_PAGES)) {
      const page = to?.replace(/^\/settings\//, '').replace(/#.*$/, '')
      expect(isSettingsPage(page)).toBe(true)
    }
  })
})

describe('the names', () => {
  // A name missing from the catalog would show, and be searched, as its key.
  it('has every name and other word in English', () => {
    const keys: TranslationKey[] = [
      ...Object.values(PAGE_LABEL),
      ...Object.values(ACCOUNT_PAGE_LABEL),
      ...Object.values(ACCOUNT_ROWS),
      ...Object.values(ACCOUNT_PAGE_WORDS).filter((key) => key !== undefined),
      ...Object.values(SETTINGS).flatMap((entry) => [entry.label, ...('words' in entry ? entry.words : [])]),
    ]
    for (const key of keys) expect(t(key, { brand: 'Eigenpost' }), key).not.toBe(key)
  })
})
