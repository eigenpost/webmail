import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getLanguage, isRtl, languages, setLanguage, subscribeLanguage, t } from './index'

// Several shipped languages write two plural forms the same way ("{{count}} ileti" in Turkish), so
// the real phrases can't show which form was picked. Here every form of `common.messages` names its
// own category instead; a form the real file lacks stays missing.
const marked = vi.hoisted(() => {
  type Json = { default: Record<string, string> }
  const PLURAL = /^common\.messages_(zero|one|two|few|many|other)$/
  return async (importOriginal: () => Promise<Json>): Promise<Json> => {
    const phrases: Record<string, string> = {}
    for (const [key, value] of Object.entries((await importOriginal()).default)) {
      const category = PLURAL.exec(key)?.[1]
      phrases[key] = category === undefined ? value : `${category} {{count}}`
    }
    return { default: phrases }
  }
})

// Phrases a language "hasn't translated yet", to see the English fallback.
const without = vi.hoisted(() => {
  type Json = { default: Record<string, string> }
  return (dropped: RegExp) =>
    async (importOriginal: () => Promise<Json>): Promise<Json> => {
      const phrases = Object.entries((await importOriginal()).default).filter(([key]) => !dropped.test(key))
      return { default: Object.fromEntries(phrases) }
    }
})

vi.mock('../../../packages/i18n/locales/en/common.json', marked)
vi.mock('../../../packages/i18n/locales/ar/common.json', marked)
vi.mock('../../../packages/i18n/locales/de/common.json', marked)
vi.mock('../../../packages/i18n/locales/es/common.json', marked)
vi.mock('../../../packages/i18n/locales/fr/common.json', marked)
vi.mock('../../../packages/i18n/locales/it/common.json', marked)
vi.mock('../../../packages/i18n/locales/ja/common.json', marked)
vi.mock('../../../packages/i18n/locales/ko/common.json', marked)
vi.mock('../../../packages/i18n/locales/pl/common.json', marked)
vi.mock('../../../packages/i18n/locales/pt-BR/common.json', marked)
vi.mock('../../../packages/i18n/locales/ru/common.json', marked)
vi.mock('../../../packages/i18n/locales/tr/common.json', marked)
vi.mock('../../../packages/i18n/locales/zh-Hans/common.json', marked)
vi.mock('./locales/de/list.json', without(/^list\.row\.unread$/))
vi.mock('./locales/ar/list.json', without(/^list\.bulkActions\.deleteCount_/))

const SHIPPED = ['en', 'ar', 'de', 'es', 'fr', 'pt-BR', 'zh-Hans', 'ja', 'ru', 'tr', 'it', 'ko', 'pl']

function number(code: string, n: number): string {
  return new Intl.NumberFormat(code).format(n)
}

beforeEach(async () => {
  await setLanguage('en')
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('setLanguage', () => {
  it('switches only once the language has loaded', async () => {
    const switching = setLanguage('fr')
    expect(getLanguage()).toBe('en')
    expect(t('settings.appearance.language.label')).toBe('Language')

    await switching
    expect(getLanguage()).toBe('fr')
    expect(t('settings.appearance.language.label')).toBe('Langue')
  })

  it('tells listeners once per switch', async () => {
    const listener = vi.fn()
    const unsubscribe = subscribeLanguage(listener)
    await setLanguage('es')
    await setLanguage('es')
    unsubscribe()
    await setLanguage('en')

    expect(listener).toHaveBeenCalledTimes(1)
  })

  it('rejects an unknown code and keeps the current language', async () => {
    await setLanguage('de')
    await expect(setLanguage('xx')).rejects.toThrow('xx')
    expect(getLanguage()).toBe('de')
    expect(t('settings.appearance.language.label')).toBe('Sprache')
  })

  // Japanese isn't loaded yet in this file (this block runs first), so it arrives after English,
  // which is bundled.
  it('lets only the latest call switch, whichever loads last', async () => {
    await setLanguage('de')
    const slow = setLanguage('ja')
    const fast = setLanguage('en')
    await Promise.all([slow, fast])
    expect(getLanguage()).toBe('en')
    expect(t('settings.appearance.language.label')).toBe('Language')
  })

  it('lets only the latest of two loading languages switch', async () => {
    await Promise.all([setLanguage('ko'), setLanguage('pl')])
    expect(getLanguage()).toBe('pl')
  })

  it('loads Arabic even when its font can’t load', async () => {
    // jsdom has no font loading; the runtime logs that and switches with the fallback fonts.
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    await setLanguage('ar')
    expect(getLanguage()).toBe('ar')
    expect(error).toHaveBeenCalledWith(expect.stringContaining('ar font'), expect.anything())
  })
})

describe('plural forms', () => {
  // The backend picks the same categories for system mail; these are its vectors
  // (docs/api/preferences.md#test-vectors-plural-forms).
  const VECTORS: [codes: string[], n: number, category: string][] = [
    [['en', 'de', 'es', 'it'], 1, 'one'],
    [['en', 'de', 'es', 'it'], 0, 'other'],
    [['en', 'de', 'es', 'it'], 2, 'other'],
    [['en', 'de', 'es', 'it'], 5, 'other'],
    [['fr', 'pt-BR'], 0, 'one'],
    [['fr', 'pt-BR'], 1, 'one'],
    [['fr', 'pt-BR'], 2, 'other'],
    [['fr', 'es', 'it', 'pt-BR'], 1_000_000, 'many'],
    [['ar'], 0, 'zero'],
    [['ar'], 1, 'one'],
    [['ar'], 2, 'two'],
    [['ar'], 3, 'few'],
    [['ar'], 10, 'few'],
    [['ar'], 11, 'many'],
    [['ar'], 99, 'many'],
    [['ar'], 100, 'other'],
    [['ar'], 102, 'other'],
    [['ru'], 1, 'one'],
    [['ru'], 21, 'one'],
    [['ru'], 2, 'few'],
    [['ru'], 4, 'few'],
    [['ru'], 22, 'few'],
    [['ru'], 5, 'many'],
    [['ru'], 11, 'many'],
    [['ru'], 12, 'many'],
    [['pl'], 1, 'one'],
    [['pl'], 2, 'few'],
    [['pl'], 4, 'few'],
    [['pl'], 22, 'few'],
    [['pl'], 5, 'many'],
    [['pl'], 12, 'many'],
    [['pl'], 21, 'many'],
    [['tr'], 1, 'one'],
    [['tr'], 2, 'other'],
    [['zh-Hans', 'ja', 'ko'], 0, 'other'],
    [['zh-Hans', 'ja', 'ko'], 1, 'other'],
    [['zh-Hans', 'ja', 'ko'], 2, 'other'],
  ]
  const cases = VECTORS.flatMap(([codes, n, category]) => codes.map((code) => [code, n, category] as const))

  it('covers every shipped language', () => {
    expect(new Set(cases.map(([code]) => code))).toEqual(new Set(SHIPPED))
  })

  it.each(cases)('%s: %i is %s', async (code, n, category) => {
    await setLanguage(code)
    expect(t('common.messages', { count: n })).toBe(`${category} ${number(code, n)}`)
  })
})

describe('placeholders', () => {
  it('fills each placeholder', () => {
    expect(t('compose.reply.attribution', { date: 'Monday', name: 'Alice' })).toBe('On Monday, Alice wrote:')
  })

  it('leaves a placeholder without a value as written', () => {
    expect(t('compose.reply.attribution', { name: 'Alice' })).toBe('On {{date}}, Alice wrote:')
    expect(t('compose.reply.attribution')).toBe('On {{date}}, {{name}} wrote:')
  })

  it('formats numbers in the active language', async () => {
    expect(t('compose.size.bytes', { size: 1234567 })).toBe('1,234,567 B')
    await setLanguage('de')
    expect(t('compose.size.bytes', { size: 1234567 })).toContain('1.234.567')
  })

  it('puts a string in as given', async () => {
    await setLanguage('de')
    expect(t('compose.size.bytes', { size: '1234567' })).toContain('1234567')
  })
})

describe('English fallback', () => {
  it('shows English for a phrase the language lacks, and the language for the rest', async () => {
    await setLanguage('de')
    expect(t('list.row.unread')).toBe('Unread')
    expect(t('settings.appearance.language.label')).toBe('Sprache')
  })

  // The English phrase needs English plural forms (Arabic's "few" isn't one), while its number stays
  // in the active language's digits like the rest of the screen.
  it('picks the English plural form, with the active language’s digits', async () => {
    await setLanguage('ar')
    expect(t('list.bulkActions.deleteCount', { count: 3 })).toBe(`Delete ${number('ar', 3)} messages?`)
    expect(t('list.bulkActions.deleteCount', { count: 1 })).toBe(`Delete ${number('ar', 1)} message?`)
    expect(t('list.bulkActions.deleteCount', { count: 0 })).toBe(`Delete ${number('ar', 0)} messages?`)
  })
})

describe('languages', () => {
  it('lists English first, then every other shipped language', () => {
    expect(languages[0]).toEqual({ code: 'en', name: 'English' })
    expect(new Set(languages.map((language) => language.code))).toEqual(new Set(SHIPPED))
  })

  it.each([
    ['ar', 'العربية'],
    ['de', 'Deutsch'],
    ['es', 'Español'],
    ['fr', 'Français'],
    ['it', 'Italiano'],
    ['ja', '日本語'],
    ['ko', '한국어'],
    ['pl', 'Polski'],
    ['pt-BR', 'Português (Brasil)'],
    ['ru', 'Русский'],
    ['tr', 'Türkçe'],
    ['zh-Hans', '简体中文'],
  ])('names %s in itself', (code, name) => {
    expect(languages.find((language) => language.code === code)?.name).toBe(name)
  })
})

describe('isRtl', () => {
  it('is true for Arabic only', () => {
    expect(SHIPPED.filter(isRtl)).toEqual(['ar'])
    expect(isRtl('xx')).toBe(false)
  })
})
