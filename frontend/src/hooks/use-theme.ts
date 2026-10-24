/**
 * Light/dark/system theme, read and written through the person's preferences (spec 020,
 * research R2): inside `PreferencesProvider` (the whole app, auth screens included) it is
 * `preferences.theme`, saved to the server when signed in and applied to `<html>` by the
 * provider.
 *
 * Outside the provider it falls back to this device's copy (`lib/preferences.ts`) instead
 * of throwing: `ThemeToggle` renders inside components unit-tested without the app's
 * providers (`LoginForm`, `TwoFactorChallenge`), and a theme button is no reason for those
 * to fail. The fallback writes the copy's `pending` (owner `null`) exactly as the signed-out
 * provider does, applies the theme itself, and keeps instances in sync through `PREFERENCES_EVENT`
 * (this tab) and `storage` (other tabs).
 */
import { useContext, useEffect, useState } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import {
  applyTheme,
  followSystemTheme,
  mergedPreferences,
  preferenceOf,
  PREFERENCES_EVENT,
  readLocalCopy,
  resolveTheme,
  withChange,
  writeLocalCopy,
  type Theme,
} from '@/lib/preferences'

export type { Theme }

function localTheme(): Theme {
  return preferenceOf(mergedPreferences(readLocalCopy()), 'theme')
}

/** The device-copy theme; inert (no listeners, no `<html>` writes) when `enabled` is false. */
function useLocalTheme(enabled: boolean) {
  const [theme, setThemeState] = useState<Theme>(() => (enabled ? localTheme() : 'system'))

  useEffect(() => {
    if (enabled) applyTheme(theme)
  }, [enabled, theme])

  useEffect(() => {
    if (!enabled) return
    function syncFromExternalChange() {
      setThemeState(localTheme())
    }
    window.addEventListener('storage', syncFromExternalChange)
    window.addEventListener(PREFERENCES_EVENT, syncFromExternalChange)
    return () => {
      window.removeEventListener('storage', syncFromExternalChange)
      window.removeEventListener(PREFERENCES_EVENT, syncFromExternalChange)
    }
  }, [enabled])

  useEffect(() => (enabled && theme === 'system' ? followSystemTheme() : undefined), [enabled, theme])

  function setTheme(next: Theme) {
    setThemeState(next)
    // Blocked storage: the change applies to this instance only (other instances would
    // read back `system` and undo it), so no event is fired.
    writeLocalCopy(withChange(readLocalCopy(), { theme: next }, null))
  }

  return { theme, setTheme }
}

export function useTheme() {
  const context = useContext(PreferencesContext)
  const local = useLocalTheme(context === null)

  if (context === null) {
    return { theme: local.theme, resolvedTheme: resolveTheme(local.theme), setTheme: local.setTheme }
  }
  const theme = preferenceOf(context.preferences, 'theme')
  return { theme, resolvedTheme: resolveTheme(theme), setTheme: (next: Theme) => context.setPreference('theme', next) }
}
