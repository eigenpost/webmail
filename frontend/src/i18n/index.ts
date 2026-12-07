/**
 * The webmail's phrases added to the shared ones (`@eigenpost/i18n`), and the shared translator
 * re-exported, so app code imports `t` and `useT` from here and every phrase is there before the
 * first is asked for. The files are found from the folders under `locales/`, as the shared ones are.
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
