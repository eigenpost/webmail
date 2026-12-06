/**
 * The webmail's own English files, added to the phrase keys `t` accepts (the shared ones are in
 * `@eigenpost/i18n`). TypeScript can't glob, so each English file is listed here; a file left off this
 * list still translates at runtime but its keys don't type-check.
 */
import type calendar from './locales/en/calendar.json'
import type compose from './locales/en/compose.json'
import type list from './locales/en/list.json'
import type notices from './locales/en/notices.json'
import type reading from './locales/en/reading.json'
import type settings from './locales/en/settings.json'
import type shell from './locales/en/shell.json'

type WebmailEnglish = typeof calendar &
  typeof compose &
  typeof list &
  typeof notices &
  typeof reading &
  typeof settings &
  typeof shell

declare module '@eigenpost/i18n/keys' {
  interface AppPhrases extends WebmailEnglish {}
}
