/** The admin app's own English files, added to the phrase keys `t` accepts. */
import type admin from './locales/en/admin.json'

type AdminEnglish = typeof admin

declare module '@eigenpost/i18n/keys' {
  interface AppPhrases extends AdminEnglish {}
}
