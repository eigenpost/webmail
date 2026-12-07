/**
 * The admin app's phrases added to the shared ones (`@eigenpost/i18n`), and the shared translator
 * re-exported, so app code imports `t` and `useT` from here and every phrase is there before the
 * first is asked for. Only languages with admin phrases have a folder; the rest fall back to English.
 */
import { addCatalogs } from '@eigenpost/i18n'

addCatalogs({
  english: import.meta.glob<unknown>('./locales/en/*.json', { eager: true, import: 'default' }),
  common: import.meta.glob<unknown>(['./locales/*/common.json', '!./locales/en/*.json'], {
    eager: true,
    import: 'default',
  }),
  lazy: import.meta.glob<unknown>(['./locales/*/*.json', '!./locales/en/*.json', '!./locales/*/common.json'], {
    import: 'default',
  }),
})

export * from '@eigenpost/i18n'
