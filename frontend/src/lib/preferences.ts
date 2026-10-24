/**
 * The person's preferences (specs/020 data-model.md, contracts/preferences.md) and this
 * device's copy of them (research R2). Pure rules plus the `localStorage` copy; the
 * server sync lives in `context/preferences-provider.tsx`.
 */

export type Theme = 'light' | 'dark' | 'system'
export type Density = 'comfortable' | 'compact'
export type Clock = 'locale' | '12h' | '24h'

export interface KnownPreferences {
  theme?: Theme
  density?: Density
  clock?: Clock
  /** CSS px, 192–320. */
  sidebarWidth?: number
  /** CSS px, 288–640. */
  listWidth?: number
}

export type PreferenceField = keyof KnownPreferences

/** A document: valid known fields, plus any field this version doesn't know (kept as sent). */
export type Preferences = KnownPreferences & { [key: string]: unknown }

/** Fields to change; `null` removes one. */
export type PreferencesPatch = Record<string, unknown>

export const WIDTH_BOUNDS = {
  sidebarWidth: { min: 192, max: 320 },
  listWidth: { min: 288, max: 640 },
} as const

/** Values used when a field is absent. `listWidth` is 448 from 1440 px wide (T008). */
export const DEFAULT_PREFERENCES = {
  theme: 'system',
  density: 'comfortable',
  clock: 'locale',
  sidebarWidth: 256,
  listWidth: 384,
} as const satisfies Required<KnownPreferences>

const KNOWN_FIELDS: readonly PreferenceField[] = ['theme', 'density', 'clock', 'sidebarWidth', 'listWidth']

function isKnownField(key: string): key is PreferenceField {
  return (KNOWN_FIELDS as readonly string[]).includes(key)
}

function isWidth(value: unknown, field: 'sidebarWidth' | 'listWidth'): value is number {
  const { min, max } = WIDTH_BOUNDS[field]
  return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
}

/** Whether `value` is valid for the known `field` (the contract's rules). */
export function isValidPreference(field: PreferenceField, value: unknown): boolean {
  switch (field) {
    case 'theme':
      return value === 'light' || value === 'dark' || value === 'system'
    case 'density':
      return value === 'comfortable' || value === 'compact'
    case 'clock':
      return value === 'locale' || value === '12h' || value === '24h'
    case 'sidebarWidth':
    case 'listWidth':
      return isWidth(value, field)
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/** Valid known fields kept, invalid known fields dropped, unknown fields carried
 * through. Anything but an object is `{}`. */
export function parsePreferences(doc: unknown): Preferences {
  const result: Preferences = {}
  if (!isRecord(doc)) return result
  for (const [key, value] of Object.entries(doc)) {
    if (isKnownField(key) && !isValidPreference(key, value)) continue
    if (value === null || value === undefined) continue
    result[key] = value
  }
  return result
}

/** `patch` applied to `prefs` (`null` removes), then parsed. */
export function applyPatch(prefs: Preferences, patch: PreferencesPatch): Preferences {
  const next: Record<string, unknown> = { ...prefs }
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete next[key]
    else next[key] = value
  }
  return parsePreferences(next)
}

/** The field's value, or its default when absent. */
export function preferenceOf<K extends PreferenceField>(
  prefs: Preferences,
  field: K,
): NonNullable<KnownPreferences[K]> | (typeof DEFAULT_PREFERENCES)[K] {
  return prefs[field] ?? DEFAULT_PREFERENCES[field]
}

// --- This device's copy ----------------------------------------------------------

/** Keep in sync with the pre-paint script in `frontend/index.html`. */
export const LOCAL_KEY = 'imapio-preferences'
/** Before 020 the theme lived alone here. Read once into the copy, then removed. */
export const LEGACY_THEME_KEY = 'imapio-theme'
/** Fired in this tab after the copy is written (other tabs get `storage`). */
export const PREFERENCES_EVENT = 'imapio:preferences-change'

/** `prefs`: the last known server document; `pending`: changes not yet saved, merged
 * over `prefs` when read; `owner`: the user id who made them, `null` when made signed
 * out (the sign-in screen, the old theme key). */
export interface LocalCopy {
  prefs: Preferences
  pending: PreferencesPatch
  owner: string | null
}

/** Pending entries kept only when valid (`null` removes, so it is valid too). */
function parsePending(value: unknown): PreferencesPatch {
  const result: PreferencesPatch = {}
  if (!isRecord(value)) return result
  for (const [key, entry] of Object.entries(value)) {
    if (entry === null || !isKnownField(key) || isValidPreference(key, entry)) result[key] = entry
  }
  return result
}

/** What the copy says now: `pending` over `prefs`. */
export function mergedPreferences(copy: LocalCopy): Preferences {
  return applyPatch(copy.prefs, copy.pending)
}

function emptyCopy(): LocalCopy {
  return { prefs: {}, pending: {}, owner: null }
}

/** `copy` with `patch` added to `pending` by `owner`. Pending fields of a different
 * owner are dropped first: they are not this person's choices. */
export function withChange(copy: LocalCopy, patch: PreferencesPatch, owner: string | null): LocalCopy {
  const pending = copy.owner === owner ? copy.pending : {}
  return { ...copy, pending: { ...pending, ...patch }, owner }
}

/**
 * Reads the copy; empty when there is none, it is unreadable, or storage is blocked
 * (private modes, disabled site data). A theme under the old key that the copy lacks
 * becomes a pending change, and the old key is removed.
 */
export function readLocalCopy(): LocalCopy {
  if (typeof window === 'undefined') return emptyCopy()
  let raw: string | null
  let legacy: string | null
  try {
    raw = window.localStorage.getItem(LOCAL_KEY)
    legacy = window.localStorage.getItem(LEGACY_THEME_KEY)
  } catch {
    return emptyCopy()
  }
  let copy = emptyCopy()
  if (raw !== null) {
    try {
      const stored: unknown = JSON.parse(raw)
      if (isRecord(stored)) {
        copy = {
          prefs: parsePreferences(stored.prefs),
          pending: parsePending(stored.pending),
          owner: typeof stored.owner === 'string' ? stored.owner : null,
        }
      }
    } catch (err) {
      console.warn('Ignoring an unreadable preferences copy', err)
    }
  }
  if (legacy !== null) {
    if (
      isValidPreference('theme', legacy) &&
      copy.owner === null &&
      !('theme' in copy.prefs) &&
      !('theme' in copy.pending)
    ) {
      copy = withChange(copy, { theme: legacy }, null)
    }
    if (writeLocalCopy(copy, false)) {
      try {
        window.localStorage.removeItem(LEGACY_THEME_KEY)
      } catch (err) {
        console.warn('Removing the old theme key failed', err)
      }
    }
  }
  return copy
}

/** Writes the copy; false when storage is blocked. `notify` fires `PREFERENCES_EVENT`. */
export function writeLocalCopy(copy: LocalCopy, notify = true): boolean {
  try {
    window.localStorage.setItem(LOCAL_KEY, JSON.stringify(copy))
  } catch {
    return false
  }
  if (notify) window.dispatchEvent(new Event(PREFERENCES_EVENT))
  return true
}

// --- Theme on <html> ---------------------------------------------------------------

export function systemPrefersDark(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches
}

export function resolveTheme(theme: Theme): 'light' | 'dark' {
  return theme === 'system' ? (systemPrefersDark() ? 'dark' : 'light') : theme
}

export function applyTheme(theme: Theme): void {
  document.documentElement.classList.toggle('dark', resolveTheme(theme) === 'dark')
}

/** Keeps a `system` theme following the OS while mounted; returns the cleanup. */
export function followSystemTheme(): () => void {
  const mql = window.matchMedia('(prefers-color-scheme: dark)')
  const handleChange = () => applyTheme('system')
  mql.addEventListener('change', handleChange)
  return () => mql.removeEventListener('change', handleChange)
}

// --- Density on <html> -------------------------------------------------------------

/** Sets `data-density` on `<html>`; the `compact:` variant in `index.css` reads it. */
export function applyDensity(density: Density): void {
  document.documentElement.dataset.density = density
}
