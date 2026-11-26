/** Which account a tab shows: the tab's own, else the device's last-used, else the primary. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getLastAccount, getTabAccount, rememberAccount, resolveAccount } from '@/lib/tab-account'

const A = 'account-a'
const B = 'account-b'
const C = 'account-c'
const GONE = 'account-removed'

beforeEach(() => {
  sessionStorage.clear()
  localStorage.clear()
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('resolveAccount', () => {
  it('is the primary with nothing saved', () => {
    expect(resolveAccount([A, B], A)).toBe(A)
    expect(resolveAccount([], null)).toBeNull()
  })

  it('prefers the tab’s account over the last-used one', () => {
    rememberAccount(C)
    sessionStorage.setItem('imapio-tab-account', B)
    expect(resolveAccount([A, B, C], A)).toBe(B)
  })

  it('falls back to the last-used account when the tab has none', () => {
    localStorage.setItem('imapio-last-account', C)
    expect(resolveAccount([A, B, C], A)).toBe(C)
  })

  it('skips saved ids that are no longer the person’s', () => {
    sessionStorage.setItem('imapio-tab-account', GONE)
    localStorage.setItem('imapio-last-account', B)
    expect(resolveAccount([A, B], A)).toBe(B)
    localStorage.setItem('imapio-last-account', GONE)
    expect(resolveAccount([A, B], A)).toBe(A)
  })

  it('reads an empty saved value as nothing saved', () => {
    sessionStorage.setItem('imapio-tab-account', '')
    localStorage.setItem('imapio-last-account', '')
    expect(getTabAccount()).toBeNull()
    expect(getLastAccount()).toBeNull()
    expect(resolveAccount(['', A], A)).toBe(A)
  })

  // Private mode or blocked site data must open the primary account, not break the app.
  it('treats storage that throws on read as empty, with a warning', () => {
    sessionStorage.setItem('imapio-tab-account', B)
    localStorage.setItem('imapio-last-account', B)
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    expect(resolveAccount([A, B], A)).toBe(A)
    expect(warn).toHaveBeenCalledTimes(2)
  })

  it('treats storage that throws when touched as empty, with a warning', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    localStorage.setItem('imapio-last-account', B)
    expect(resolveAccount([A, B], A)).toBe(B)
    expect(warn).toHaveBeenCalledTimes(1)
  })
})

describe('rememberAccount', () => {
  it('saves the account for this tab and as the device’s last used', () => {
    rememberAccount(B)
    expect(getTabAccount()).toBe(B)
    expect(getLastAccount()).toBe(B)
    expect(resolveAccount([A, B], A)).toBe(B)
  })

  it('logs instead of throwing when storage refuses the write', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    expect(() => rememberAccount(B)).not.toThrow()
    expect(warn).toHaveBeenCalledTimes(2)
  })
})
