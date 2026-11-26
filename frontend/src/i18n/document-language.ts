/**
 * The language the page should be in, and putting it on `<html>`. `/brand.js` sets
 * `window.imapioHostLanguage` and an early `<html lang dir>` before the app loads, so a right-to-left
 * page doesn't paint left to right first; the app takes over from there.
 */
import { languageOf, type Preferences } from '@/lib/preferences'
import { choose } from './choose'
import { isRtl } from './languages'

declare global {
  interface Window {
    /** The address's brand language, or `null` when the brand doesn't set one. */
    imapioHostLanguage?: string | null
  }
}

export type Direction = 'ltr' | 'rtl'

export function directionOf(code: string): Direction {
  return isRtl(code) ? 'rtl' : 'ltr'
}

/** The language for these preferences, the address's brand and the browser. */
export function chooseLanguage(preferences: Preferences): string {
  return choose(languageOf(preferences), window.imapioHostLanguage ?? null, navigator.languages)
}

/** Screen readers, hyphenation, fonts and the reading direction all follow `<html lang dir>`. */
export function applyDocumentLanguage(code: string): void {
  const root = document.documentElement
  root.lang = code
  root.dir = directionOf(code)
}
