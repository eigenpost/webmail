/**
 * Self-contained (provider-free) light/dark/system theme hook. Deliberately not wired
 * through React context like `use-session.ts` — `ThemeToggle` renders inside
 * components that are unit-tested in isolation (`LoginForm`, `TwoFactorChallenge`)
 * without any app-level provider tree, and a `useTheme must be used within...` throw
 * there would break those tests for an unrelated feature. Every instance reads/writes
 * the same `localStorage` key and the same `<html>` class, and a custom event keeps
 * multiple mounted instances (unlikely in practice, but cheap to support) in sync
 * within the same tab; the native `storage` event covers cross-tab sync.
 */
import { useEffect, useState } from 'react'

export type Theme = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'imapio-theme'
const THEME_EVENT = 'imapio:theme-change'

function isTheme(value: string | null): value is Theme {
  return value === 'light' || value === 'dark' || value === 'system'
}

/** The stored theme, or `system` when there is none or storage is blocked (private
 * modes, disabled site data). */
function getStoredTheme(): Theme {
  if (typeof window === 'undefined') return 'system'
  let stored: string | null
  try {
    stored = window.localStorage.getItem(STORAGE_KEY)
  } catch {
    return 'system'
  }
  return isTheme(stored) ? stored : 'system'
}

/** Stores the theme; returns false when storage is blocked. */
function storeTheme(theme: Theme): boolean {
  try {
    window.localStorage.setItem(STORAGE_KEY, theme)
  } catch {
    return false
  }
  return true
}

function systemPrefersDark(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches
}

function resolveTheme(theme: Theme): 'light' | 'dark' {
  return theme === 'system' ? (systemPrefersDark() ? 'dark' : 'light') : theme
}

function applyTheme(theme: Theme) {
  document.documentElement.classList.toggle('dark', resolveTheme(theme) === 'dark')
}

export function useTheme() {
  const [theme, setThemeState] = useState<Theme>(getStoredTheme)

  useEffect(() => {
    applyTheme(theme)
  }, [theme])

  useEffect(() => {
    function syncFromExternalChange() {
      setThemeState(getStoredTheme())
    }
    window.addEventListener('storage', syncFromExternalChange)
    window.addEventListener(THEME_EVENT, syncFromExternalChange)
    return () => {
      window.removeEventListener('storage', syncFromExternalChange)
      window.removeEventListener(THEME_EVENT, syncFromExternalChange)
    }
  }, [])

  useEffect(() => {
    if (theme !== 'system') return
    const mql = window.matchMedia('(prefers-color-scheme: dark)')
    const handleChange = () => applyTheme('system')
    mql.addEventListener('change', handleChange)
    return () => mql.removeEventListener('change', handleChange)
  }, [theme])

  function setTheme(next: Theme) {
    setThemeState(next)
    // Other instances sync by reading storage; when it is blocked the change applies to
    // this instance only (syncing would read back `system` and undo it).
    if (storeTheme(next)) {
      window.dispatchEvent(new Event(THEME_EVENT))
    }
  }

  return { theme, resolvedTheme: resolveTheme(theme), setTheme }
}
