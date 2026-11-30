/**
 * Text rules that follow the active language: the order of names in a list, and the lowercasing used
 * to match what someone types (Turkish lowercases I to ı and İ to i, which a plain toLowerCase gets
 * wrong). Mail addresses are ASCII and keep the plain toLowerCase.
 */
import { getLanguage } from './index'

const collators = new Map<string, Intl.Collator>()

function collator(language: string): Intl.Collator {
  let found = collators.get(language)
  if (!found) {
    // Base sensitivity: "émile" and "Emile" sort together; numeric: "Folder 2" before "Folder 10".
    found = new Intl.Collator(language, { sensitivity: 'base', numeric: true })
    collators.set(language, found)
  }
  return found
}

/** Compares two names the way the active language orders them. */
export function compareText(a: string, b: string): number {
  return collator(getLanguage()).compare(a, b)
}

/** `text` lowercased by the active language's rules, for matching what someone typed. */
export function lowerText(text: string): string {
  return text.toLocaleLowerCase(getLanguage())
}
