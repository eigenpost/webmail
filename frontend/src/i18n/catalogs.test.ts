/**
 * The phrase files themselves, so `pnpm test` fails when a language falls behind English: the same
 * rules as `pnpm i18n:check --complete`, plus the keys the code asks for.
 */
import { describe, expect, it } from 'vitest'

// The webmail's phrases and the shared ones in @eigenpost/i18n: one language's area may be split
// between the two, and is checked as one.
const files = import.meta.glob<unknown>(['./locales/*/*.json', '../../../packages/i18n/locales/*/*.json'], {
  eager: true,
  import: 'default',
})

// Every source file but the tests and the phrase files, as text, to find the keys the code uses:
// the webmail's and the shared packages'.
const sources = import.meta.glob<string>(
  ['../**/*.{ts,tsx}', '!../**/*.test.{ts,tsx}', '!../i18n/locales/**', '../../../packages/*/src/**/*.{ts,tsx}', '!../../../packages/*/src/**/*.test.{ts,tsx}'],
  {
    eager: true,
    query: '?raw',
    import: 'default',
  },
)

const SOURCE = 'en'
const PLURAL_SUFFIX = /_(zero|one|two|few|many|other)$/
const PLACEHOLDER = /\{\{\s*([^}\s,]+)[^}]*\}\}/g

/** code → area → key → phrase */
const catalogs = new Map<string, Map<string, Record<string, unknown>>>()
/** Keys both the webmail and the shared files define for one language. */
const doubled: string[] = []
for (const [path, file] of Object.entries(files)) {
  // '…/locales/<code>/<area>.json'
  const [code, name] = path.split('/').slice(-2)
  const areas = catalogs.get(code) ?? new Map<string, Record<string, unknown>>()
  const area = name.slice(0, -'.json'.length)
  const phrases = file as Record<string, unknown>
  const existing = areas.get(area) ?? {}
  doubled.push(...Object.keys(phrases).filter((key) => key in existing).map((key) => `${code}: ${key}`))
  areas.set(area, { ...existing, ...phrases })
  catalogs.set(code, areas)
}

const english = catalogs.get(SOURCE)!
const others = [...catalogs.keys()].filter((code) => code !== SOURCE).sort()

function baseOf(key: string): string {
  return key.replace(PLURAL_SUFFIX, '')
}

function categories(code: string): string[] {
  return new Intl.PluralRules(code).resolvedOptions().pluralCategories
}

/** Base key → its forms (one entry, the key itself, for a plain phrase). */
function grouped(phrases: Record<string, unknown>): Map<string, Map<string, string>> {
  const groups = new Map<string, Map<string, string>>()
  for (const [key, value] of Object.entries(phrases)) {
    const forms = groups.get(baseOf(key)) ?? new Map<string, string>()
    forms.set(key, String(value))
    groups.set(baseOf(key), forms)
  }
  return groups
}

function isPlural(forms: Map<string, string>): boolean {
  return [...forms.keys()].some((key) => PLURAL_SUFFIX.test(key))
}

function placeholders(forms: Map<string, string>): string[] {
  const names = new Set<string>()
  for (const value of forms.values()) for (const match of value.matchAll(PLACEHOLDER)) names.add(match[1])
  return [...names].sort()
}

/** What `pnpm i18n:check` reports as an error for one language. */
function shapeErrors(code: string): string[] {
  const errors: string[] = []
  const allowed = new Set(categories(code))
  const seen = new Map<string, string>()
  for (const [area, phrases] of catalogs.get(code)!) {
    for (const [key, value] of Object.entries(phrases)) {
      if (typeof value !== 'string') errors.push(`${area}: ${key} is not a string`)
      if (!key.startsWith(`${area}.`)) errors.push(`${area}: ${key} is outside its area`)
      const other = seen.get(key)
      if (other !== undefined) errors.push(`${area}: ${key} is also in ${other}`)
      seen.set(key, area)
      const category = PLURAL_SUFFIX.exec(key)?.[1]
      if (category !== undefined && !allowed.has(category)) errors.push(`${area}: ${key} is not a ${code} plural form`)
    }
    for (const [base, forms] of grouped(phrases)) {
      if (isPlural(forms) && forms.has(base)) errors.push(`${area}: ${base} is both plain and plural`)
    }
  }
  return errors
}

/** Every key the language must have: English's plain keys and, for its plurals, every form the language uses. */
function expectedKeys(code: string): string[] {
  const keys: string[] = []
  for (const phrases of english.values()) {
    for (const [base, forms] of grouped(phrases)) {
      if (isPlural(forms)) keys.push(...categories(code).map((category) => `${base}_${category}`))
      else keys.push(base)
    }
  }
  return keys.sort()
}

function allKeys(code: string): string[] {
  return [...catalogs.get(code)!.values()].flatMap((phrases) => Object.keys(phrases)).sort()
}

describe('the webmail and the shared phrases', () => {
  it('never both define a key', () => {
    expect(doubled).toEqual([])
  })
})

describe('English', () => {
  it('is well formed', () => {
    expect(shapeErrors(SOURCE)).toEqual([])
  })

  it('has every plural form English uses', () => {
    expect(allKeys(SOURCE)).toEqual(expectedKeys(SOURCE))
  })
})

describe.each(others)('%s', (code) => {
  it('has the same files as English', () => {
    expect([...catalogs.get(code)!.keys()].sort()).toEqual([...english.keys()].sort())
  })

  it('is well formed', () => {
    expect(shapeErrors(code)).toEqual([])
  })

  it('has every English phrase, in each plural form it uses, and nothing else', () => {
    expect(allKeys(code)).toEqual(expectedKeys(code))
  })

  it('keeps the placeholders of English', () => {
    const drift: string[] = []
    for (const [area, sourcePhrases] of english) {
      const groups = grouped(catalogs.get(code)!.get(area) ?? {})
      for (const [base, sourceForms] of grouped(sourcePhrases)) {
        const forms = groups.get(base)
        if (!forms) continue
        const want = placeholders(sourceForms).join(', ')
        const got = placeholders(forms).join(', ')
        if (want !== got) drift.push(`${base}: {${got}}, English {${want}}`)
      }
    }
    expect(drift).toEqual([])
  })
})

describe('keys in the code', () => {
  const code = Object.values(sources).join('\n')
  const englishBases = new Set([...english.values()].flatMap((phrases) => Object.keys(phrases).map(baseOf)))

  it('finds the source files', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(50)
  })

  it('asks only for keys English has', () => {
    const used = [...code.matchAll(/\bt\(\s*(['"`])([a-z][\w.]*)\1/g)].map((match) => match[2])
    expect(used.length).toBeGreaterThan(100)
    expect([...new Set(used)].filter((key) => !englishBases.has(key))).toEqual([])
  })

  // A phrase no code names is dead weight every translator still translates.
  it('names every English phrase somewhere', () => {
    const unused = [...englishBases].filter((key) => !new RegExp(`['"\`]${key.replace(/\./g, '\\.')}['"\`]`).test(code))
    expect(unused).toEqual([])
  })
})
