/** The page's language from the webmail's preferences (`@eigenpost/i18n` does the choosing). */
import { chooseLanguage as chooseFor } from '@eigenpost/i18n/document-language'
import { languageOf, type Preferences } from '@/lib/preferences'

export { applyDocumentLanguage, directionOf, type Direction } from '@eigenpost/i18n/document-language'

/** The language for these preferences, the address's brand and the browser. */
export function chooseLanguage(preferences: Preferences): string {
  return chooseFor(languageOf(preferences))
}
