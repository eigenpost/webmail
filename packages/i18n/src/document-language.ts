/**
 * The language the page should be in, and putting it on `<html>`. `/brand.js` sets
 * `window.eigenpostHostLanguage` and an early `<html lang dir>` before the app loads, so a right-to-left
 * page doesn't paint left to right first; the app takes over from there.
 */
import { choose } from './choose'
import { isRtl } from './languages'

declare global {
  interface Window {
    /** The address's brand language, or `null` when the brand doesn't set one. */
    eigenpostHostLanguage?: string | null
  }
}

export type Direction = 'ltr' | 'rtl'

export function directionOf(code: string): Direction {
  return isRtl(code) ? 'rtl' : 'ltr'
}

/** The language for the person's own choice (`null` for none), the address's brand and the browser. */
export function chooseLanguage(chosen: string | null): string {
  return choose(chosen, window.eigenpostHostLanguage ?? null, navigator.languages)
}

/** Screen readers, hyphenation, fonts and the reading direction all follow `<html lang dir>`. */
export function applyDocumentLanguage(code: string): void {
  const root = document.documentElement
  root.lang = code
  root.dir = directionOf(code)
}
