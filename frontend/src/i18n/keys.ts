/**
 * The phrase keys `t` accepts: the keys of the English files, which are the source every other
 * language follows. TypeScript can't glob, so each English file is listed here; a file left off this
 * list still translates at runtime but its keys don't type-check.
 */
import type auth from './locales/en/auth.json'
import type common from './locales/en/common.json'
import type compose from './locales/en/compose.json'
import type list from './locales/en/list.json'
import type notices from './locales/en/notices.json'
import type reading from './locales/en/reading.json'
import type settings from './locales/en/settings.json'
import type shell from './locales/en/shell.json'

type English = typeof auth &
  typeof common &
  typeof compose &
  typeof list &
  typeof notices &
  typeof reading &
  typeof settings &
  typeof shell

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
