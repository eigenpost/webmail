/**
 * The phrase keys `t` accepts: the keys of the English files, which are the source every other
 * language follows. The shared files are listed here; each app adds its own English files to
 * `AppPhrases` (`declare module '@eigenpost/i18n'`). TypeScript can't glob, so each file is listed by
 * hand; a file left off a list still translates at runtime but its keys don't type-check.
 */
import type auth from '../locales/en/auth.json'
import type common from '../locales/en/common.json'
import type notices from '../locales/en/notices.json'
import type shell from '../locales/en/shell.json'

/** An app's own English phrases, merged in by the app; empty in the package itself. */
export interface AppPhrases {}

type English = typeof auth & typeof common & typeof notices & typeof shell & AppPhrases

// One suffix at a time: a pattern ending in literal text is matched from the end, so a key with
// underscores of its own (`a_b_one`) still loses only its plural suffix.
type StripPlural<K extends string> = K extends `${infer Base}_zero`
  ? Base
  : K extends `${infer Base}_one`
    ? Base
    : K extends `${infer Base}_two`
      ? Base
      : K extends `${infer Base}_few`
        ? Base
        : K extends `${infer Base}_many`
          ? Base
          : K extends `${infer Base}_other`
            ? Base
            : K

/** A plural phrase is asked for by its base key (`common.messages`), with a `count`. */
export type TranslationKey = StripPlural<Extract<keyof English, string>>
