import { describe, expect, it } from 'vitest'
import { choose } from './choose'

describe('choose', () => {
  // The backend picks system mail's language by the same table, so these rows must stay as written
  // in docs/api/preferences.md#test-vectors-language-choice on both sides.
  it.each<[number, string | null, string | null, string[], string]>([
    [1, 'de', 'ar', ['fr'], 'de'],
    [2, null, 'ar', ['de-DE'], 'ar'],
    [3, null, null, ['de-AT', 'en'], 'de'],
    [4, null, null, ['pt-PT'], 'pt-BR'],
    [5, null, null, ['zh-TW', 'ja'], 'ja'],
    [6, null, null, ['zh-CN'], 'zh-Hans'],
    [7, null, null, ['nl', 'sv'], 'en'],
    [8, 'xx', null, ['es-MX'], 'es'],
    [9, null, 'xx', [], 'en'],
    [10, null, null, ['AR-eg'], 'ar'],
  ])('contract row %i', (_row, preference, host, browser, want) => {
    expect(choose(preference, host, browser)).toBe(want)
  })

  it.each([
    ['pt', 'pt-BR'],
    ['pt-PT', 'pt-BR'],
    ['pt-BR', 'pt-BR'],
    ['zh', 'zh-Hans'],
    ['zh-CN', 'zh-Hans'],
    ['zh-SG', 'zh-Hans'],
    ['zh-Hans', 'zh-Hans'],
    ['zh-Hans-CN', 'zh-Hans'],
    ['zh-Hans-SG', 'zh-Hans'],
  ])('reads the alias %s as %s', (tag, want) => {
    expect(choose(null, null, [tag])).toBe(want)
  })

  // Traditional Chinese is another script: simplified text would be wrong for its readers, so these
  // fall through to the next browser language, here none, so English.
  it.each(['zh-TW', 'zh-HK', 'zh-Hant', 'zh-Hant-TW', 'zh-MO'])('matches nothing for %s', (tag) => {
    expect(choose(null, null, [tag])).toBe('en')
  })

  it('moves past a traditional Chinese tag to the next match', () => {
    expect(choose(null, null, ['zh-Hant', 'ko-KR'])).toBe('ko')
  })

  it.each([
    ['an unshipped preference', 'nl', null, ['fr'], 'fr'],
    ['an unshipped host', null, 'sv', ['it-IT'], 'it'],
    ['both unshipped', 'nl', 'sv', [], 'en'],
    ['an empty preference', '', 'ru', [], 'ru'],
    ['no browser languages', null, null, [], 'en'],
    ['an empty browser tag', null, null, ['', 'tr'], 'tr'],
  ])('skips %s', (_case, preference, host, browser, want) => {
    expect(choose(preference, host, browser)).toBe(want)
  })

  it.each([
    ['DE', 'de'],
    ['de_AT', 'de'],
    ['PT_br', 'pt-BR'],
    ['zh_CN', 'zh-Hans'],
    ['ZH-HANS', 'zh-Hans'],
    ['zh_hans_cn', 'zh-Hans'],
    ['zh_TW', 'en'],
    [' pl-PL ', 'pl'],
  ])('reads the browser tag %j regardless of case and separator', (tag, want) => {
    expect(choose(null, null, [tag])).toBe(want)
  })

  it('prefers the first browser language that matches', () => {
    expect(choose(null, null, ['nl', 'fr-CA', 'de'])).toBe('fr')
  })

  it('takes English from the browser like any other language', () => {
    expect(choose(null, null, ['en-GB', 'de'])).toBe('en')
  })
})
