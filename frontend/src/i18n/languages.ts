/**
 * The shipped languages, found from the folders under `locales/`: adding a language is adding its
 * folder, with no list to edit. English is bundled. Every other language's `common` file is bundled too,
 * because the language picker needs each language's own name before any is chosen; the rest of a
 * language loads as one chunk when it's chosen (grouped in `vite.config.ts`).
 */

/** Flat dotted keys to phrases, as in the JSON files. */
export type Catalog = Readonly<Record<string, string>>

export interface Language {
  code: string
  /** The language's name in itself ("Deutsch"), from its `common.language.name`. */
  name: string
}

export const SOURCE_LANGUAGE = 'en'

const RTL_LANGUAGES = new Set(['ar'])

const englishFiles = import.meta.glob<unknown>('./locales/en/*.json', {
  eager: true,
  import: 'default',
})

const commonFiles = import.meta.glob<unknown>(['./locales/*/common.json', '!./locales/en/*.json'], {
  eager: true,
  import: 'default',
})

const lazyFiles = import.meta.glob<unknown>(
  ['./locales/*/*.json', '!./locales/en/*.json', '!./locales/*/common.json'],
  { import: 'default' },
)

function codeOf(path: string): string {
  // './locales/<code>/<area>.json'
  return path.split('/')[2]
}

/** Keeps only string phrases, so a malformed file can't put an object or number on screen. */
function toCatalog(files: unknown[]): Catalog {
  const catalog: Record<string, string> = {}
  for (const file of files) {
    if (typeof file !== 'object' || file === null) continue
    for (const [key, value] of Object.entries(file)) {
      if (typeof value === 'string') catalog[key] = value
    }
  }
  return catalog
}

export const english: Catalog = toCatalog(Object.values(englishFiles))

const commonByCode = new Map<string, Catalog>()
for (const [path, file] of Object.entries(commonFiles)) {
  commonByCode.set(codeOf(path), toCatalog([file]))
}

const loadersByCode = new Map<string, (() => Promise<unknown>)[]>()
for (const [path, load] of Object.entries(lazyFiles)) {
  const code = codeOf(path)
  const loaders = loadersByCode.get(code) ?? []
  loaders.push(load)
  loadersByCode.set(code, loaders)
}

const shippedCodes = [
  SOURCE_LANGUAGE,
  ...[...new Set([...commonByCode.keys(), ...loadersByCode.keys()])].sort(),
]

/** English first, then the others by code. */
export const languages: readonly Language[] = shippedCodes.map((code) => ({
  code,
  name:
    (code === SOURCE_LANGUAGE ? english : commonByCode.get(code))?.['common.language.name'] ?? code,
}))

export function isShipped(code: string): boolean {
  return shippedCodes.includes(code)
}

export function isRtl(code: string): boolean {
  return RTL_LANGUAGES.has(code)
}

const loaded = new Map<string, Promise<Catalog>>([[SOURCE_LANGUAGE, Promise.resolve(english)]])

/**
 * A language's whole catalog. Loaded once; a failed load is forgotten so choosing the language again
 * retries it.
 */
export function loadCatalog(code: string): Promise<Catalog> {
  const cached = loaded.get(code)
  if (cached) return cached
  if (!isShipped(code)) return Promise.reject(new Error(`i18n: language not shipped: ${code}`))
  const loading = Promise.all((loadersByCode.get(code) ?? []).map((load) => load())).then((files) =>
    toCatalog([commonByCode.get(code), ...files]),
  )
  loaded.set(code, loading)
  loading.catch(() => loaded.delete(code))
  return loading
}
