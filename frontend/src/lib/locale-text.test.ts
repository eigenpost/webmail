/** Name order and typed-text matching follow the active language. */
import { beforeEach, describe, expect, it, vi } from 'vitest'

const language = vi.hoisted(() => ({ code: 'en' }))
vi.mock('@/i18n', () => ({ getLanguage: () => language.code }))

import { compareText, lowerText } from '@/lib/locale-text'

beforeEach(() => {
  language.code = 'en'
})

describe('lowerText', () => {
  it('lowercases Turkish dotted and dotless I under tr', () => {
    language.code = 'tr'
    expect(lowerText('İSTANBUL')).toBe('istanbul')
    expect(lowerText('ISPARTA')).toBe('ısparta')
  })

  it('keeps the usual I to i elsewhere', () => {
    expect(lowerText('ISPARTA')).toBe('isparta')
  })
})

describe('compareText', () => {
  it('orders numbers by value, not digit by digit', () => {
    expect(['Folder 10', 'Folder 2', 'Folder 1'].sort(compareText)).toEqual(['Folder 1', 'Folder 2', 'Folder 10'])
  })

  it('ignores case and accents', () => {
    expect(compareText('émile', 'Emile')).toBe(0)
    expect(compareText('alice', 'ALICE')).toBe(0)
  })

  it('still tells different letters apart', () => {
    expect(compareText('alice', 'bob')).toBeLessThan(0)
    expect(compareText('bob', 'alice')).toBeGreaterThan(0)
  })

  it('follows the active language’s order', () => {
    // Swedish puts ä after z; English sorts it with a.
    expect(compareText('ä', 'z')).toBeLessThan(0)
    language.code = 'sv'
    expect(compareText('ä', 'z')).toBeGreaterThan(0)
  })
})
