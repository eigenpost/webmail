/**
 * Which language to show: the person's choice, then the address's brand, then the browser, then
 * English. The backend picks the language of system mail by the same rule, so both sides must agree
 * on every case in docs/api/preferences.md#test-vectors-language-choice.
 */
import { isShipped, languages, SOURCE_LANGUAGE } from './languages'

/** A browser tag in one spelling: lower case, `-` between subtags (some systems send `_`). */
function normalize(tag: string): string {
  return tag.trim().replace(/_/g, '-').toLowerCase()
}

/** The shipped code a normalized tag names exactly, if any. */
function shippedExactly(tag: string): string | null {
  return languages.find((language) => language.code.toLowerCase() === tag)?.code ?? null
}

function shippedOrNull(code: string): string | null {
  return isShipped(code) ? code : null
}

/**
 * The shipped code a browser tag stands for. Portuguese and Chinese are shipped as one written form
 * each, so their tags map onto it; traditional Chinese (`zh-TW`, `zh-HK`, `zh-Hant`) is a different
 * script, and showing simplified text to its readers would be wrong, so it matches nothing.
 */
function matchBrowserTag(raw: string): string | null {
  const tag = normalize(raw)
  if (tag === '') return null
  const exact = shippedExactly(tag)
  if (exact !== null) return exact
  const primary = tag.split('-')[0]
  if (primary === 'pt') return shippedOrNull('pt-BR')
  if (primary === 'zh') {
    const simplified = tag === 'zh' || tag === 'zh-cn' || tag === 'zh-sg' || tag.startsWith('zh-hans-')
    return simplified ? shippedOrNull('zh-Hans') : null
  }
  return shippedExactly(primary)
}

export function choose(
  preference: string | null | undefined,
  hostLanguage: string | null | undefined,
  browserLanguages: readonly string[],
): string {
  if (preference && isShipped(preference)) return preference
  if (hostLanguage && isShipped(hostLanguage)) return hostLanguage
  for (const tag of browserLanguages) {
    const match = matchBrowserTag(tag)
    if (match !== null) return match
  }
  return SOURCE_LANGUAGE
}
