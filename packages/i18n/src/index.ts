/**
 * The active language and the `t` that reads it. One lookup, one plural rule and one placeholder pass
 * over i18next JSON v4 files: `{{name}}` placeholders and plurals as `key_<category>`, the category
 * coming from `Intl.PluralRules`.
 */
import { useSyncExternalStore } from 'react'
import type { TranslationKey } from './keys'
import { loadFontFor } from './fonts'
import { english, loadCatalog, onCatalogsChanged, SOURCE_LANGUAGE, type Catalog } from './languages'

export type { AppPhrases, TranslationKey } from './keys'
export {
  addCatalogs,
  isRtl,
  isShipped,
  languages,
  SOURCE_LANGUAGE,
  type Catalog,
  type CatalogFiles,
  type Language,
} from './languages'

export type TranslationValues = Readonly<Record<string, string | number>>
export type Translate = (key: TranslationKey, values?: TranslationValues) => string

let active = SOURCE_LANGUAGE
let activeCatalog: Catalog = english
/** Only the latest `setLanguage` may switch, whatever order the chunks arrive in. */
let latestRequest = 0

const listeners = new Set<() => void>()

export function getLanguage(): string {
  return active
}

/**
 * Loads the language's chunk and any font it needs, then switches to it, so the screen never shows a
 * half-loaded language. Rejects (and keeps the current language) when the code isn't shipped or the
 * chunk fails to load; a font that fails only falls back.
 */
export async function setLanguage(code: string): Promise<void> {
  const request = ++latestRequest
  const [catalog] = await Promise.all([loadCatalog(code), loadFontFor(code)])
  if (request !== latestRequest || code === active) return
  active = code
  activeCatalog = catalog
  listeners.forEach((listener) => listener())
}

export function subscribeLanguage(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

const pluralRules = new Map<string, Intl.PluralRules>()
const numberFormats = new Map<string, Intl.NumberFormat>()

function pluralCategory(code: string, count: number): Intl.LDMLPluralRule {
  let rules = pluralRules.get(code)
  if (!rules) {
    rules = new Intl.PluralRules(code)
    pluralRules.set(code, rules)
  }
  return rules.select(count)
}

function formatNumber(code: string, value: number): string {
  let format = numberFormats.get(code)
  if (!format) {
    format = new Intl.NumberFormat(code)
    numberFormats.set(code, format)
  }
  return format.format(value)
}

/** The phrase in one catalog, picking the plural form by that catalog's own language. */
function lookup(catalog: Catalog, code: string, key: string, count: number | undefined) {
  if (count !== undefined) {
    const form = catalog[`${key}_${pluralCategory(code, count)}`] ?? catalog[`${key}_other`]
    if (form !== undefined) return form
  }
  return catalog[key]
}

function interpolate(phrase: string, code: string, values: TranslationValues | undefined): string {
  if (!values) return phrase
  return phrase.replace(/\{\{\s*([^{}\s]+)\s*\}\}/g, (placeholder, name: string) => {
    const value = values[name]
    if (value === undefined) return placeholder
    return typeof value === 'number' ? formatNumber(code, value) : value
  })
}

function translate(code: string, catalog: Catalog, key: string, values?: TranslationValues) {
  const count = typeof values?.count === 'number' ? values.count : undefined
  const own = lookup(catalog, code, key, count)
  if (own !== undefined) return interpolate(own, code, values)
  // A phrase the language lacks falls back to English, so a half-translated language reads as
  // English in places rather than showing blanks. The English phrase needs English plural forms, but
  // its numbers stay in the active language's digits like the rest of the screen.
  const fallback = lookup(english, SOURCE_LANGUAGE, key, count)
  if (fallback !== undefined) return interpolate(fallback, code, values)
  // Only reachable if an English file was dropped from the bundle while its keys still type-check.
  console.error(`i18n: no English phrase for ${key}`)
  return ''
}

/** Translates in the active language. Outside React, or where a re-render isn't needed. */
export const t: Translate = (key, values) => translate(active, activeCatalog, key, values)

const translators = new Map<string, Translate>()

// An app's phrases arrive after this module has read the shared ones: read them again. Apps add
// theirs at start, while English is still showing.
onCatalogsChanged(() => {
  translators.clear()
  if (active === SOURCE_LANGUAGE) {
    activeCatalog = english
    return
  }
  loadCatalog(active)
    .then((catalog) => {
      activeCatalog = catalog
      listeners.forEach((listener) => listener())
    })
    .catch((err: unknown) => console.error(`i18n: couldn't reload ${active}`, err))
})

function translatorFor(code: string, catalog: Catalog): Translate {
  let translator = translators.get(code)
  if (!translator) {
    translator = (key, values) => translate(code, catalog, key, values)
    translators.set(code, translator)
  }
  return translator
}

/**
 * `t` for a component: re-renders on a language change, and its identity changes with the language,
 * so memoized values that depend on it recompute.
 */
export function useT(): Translate {
  const code = useSyncExternalStore(subscribeLanguage, getLanguage)
  return translatorFor(code, activeCatalog)
}
