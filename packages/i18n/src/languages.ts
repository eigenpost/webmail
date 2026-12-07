/**
 * The shipped languages, found from the folders under `locales/`: adding a language is adding its
 * folder, with no list to edit. The phrases both apps use live in this package's `locales/`; each app
 * adds its own with `addCatalogs`, before anything is translated. English is bundled. Every other
 * language's `common` file is bundled too, because the language picker needs each language's own name
 * before any is chosen; the rest of a language loads as one chunk when it's chosen (grouped in each
 * app's `vite.config.ts`).
 */

/** Flat dotted keys to phrases, as in the JSON files. */
export type Catalog = Readonly<Record<string, string>>

export interface Language {
  code: string
  /** The language's name in itself ("Deutsch"), from its `common.language.name`. */
  name: string
}

/**
 * One set of phrase files, by path (`…/locales/<code>/<area>.json`), as `import.meta.glob` finds them:
 * English's files and every other language's `common` file loaded, the rest to load on demand.
 */
export interface CatalogFiles {
  english: Record<string, unknown>
  common: Record<string, unknown>
  lazy: Record<string, () => Promise<unknown>>
}

export const SOURCE_LANGUAGE = 'en'

const RTL_LANGUAGES = new Set(['ar'])

const shared: CatalogFiles = {
  english: import.meta.glob<unknown>('../locales/en/*.json', { eager: true, import: 'default' }),
  common: import.meta.glob<unknown>(['../locales/*/common.json', '!../locales/en/*.json'], {
    eager: true,
    import: 'default',
  }),
  lazy: import.meta.glob<unknown>(['../locales/*/*.json', '!../locales/en/*.json', '!../locales/*/common.json'], {
    import: 'default',
  }),
}

const sources: CatalogFiles[] = [shared]

function codeOf(path: string): string {
  // '…/locales/<code>/<area>.json'
  const parts = path.split('/')
  return parts[parts.length - 2]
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

export let english: Catalog = {}
/** English first, then the others by code. */
export let languages: readonly Language[] = []
let commonByCode = new Map<string, Catalog>()
let loadersByCode = new Map<string, (() => Promise<unknown>)[]>()
let shippedCodes: string[] = []
let loaded = new Map<string, Promise<Catalog>>()

function rebuild() {
  english = toCatalog(sources.flatMap((source) => Object.values(source.english)))

  const commonFiles = new Map<string, unknown[]>()
  for (const source of sources) {
    for (const [path, file] of Object.entries(source.common)) {
      const code = codeOf(path)
      commonFiles.set(code, [...(commonFiles.get(code) ?? []), file])
    }
  }
  commonByCode = new Map([...commonFiles].map(([code, files]) => [code, toCatalog(files)]))

  loadersByCode = new Map()
  for (const source of sources) {
    for (const [path, load] of Object.entries(source.lazy)) {
      const code = codeOf(path)
      loadersByCode.set(code, [...(loadersByCode.get(code) ?? []), load])
    }
  }

  shippedCodes = [SOURCE_LANGUAGE, ...[...new Set([...commonByCode.keys(), ...loadersByCode.keys()])].sort()]
  languages = shippedCodes.map((code) => ({
    code,
    name: (code === SOURCE_LANGUAGE ? english : commonByCode.get(code))?.['common.language.name'] ?? code,
  }))
  loaded = new Map([[SOURCE_LANGUAGE, Promise.resolve(english)]])
}

rebuild()

const catalogListeners = new Set<() => void>()

/** Tells the translator its catalogs changed, so it drops what it read from the old ones. */
export function onCatalogsChanged(listener: () => void): void {
  catalogListeners.add(listener)
}

/** Adds an app's own phrase files to the shared ones. Call once, before anything is translated. */
export function addCatalogs(files: CatalogFiles): void {
  sources.push(files)
  rebuild()
  catalogListeners.forEach((listener) => listener())
}

export function isShipped(code: string): boolean {
  return shippedCodes.includes(code)
}

export function isRtl(code: string): boolean {
  return RTL_LANGUAGES.has(code)
}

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
