/**
 * The admin app's theme and language, kept on this device only. The admin host has no preferences of
 * its own on the server, so both live in localStorage. Storage can be blocked (private windows, a
 * policy): then the choice still applies for this visit and is logged as not kept.
 */
import { useSyncExternalStore } from 'react'

export type ThemeChoice = 'system' | 'light' | 'dark'

// `/theme-init.js` (the webmail's, served here too) reads this key before the first paint when there
// is no preferences copy, which there never is on the admin host. Keep it in sync with that file.
export const THEME_KEY = 'imapio-theme' // Stored name, kept from before the rename.
export const LANGUAGE_KEY = 'imapio-admin-language' // Stored name, kept from before the rename.

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch (err) {
    console.warn(`Couldn't read ${key} from this device`, err)
    return null
  }
}

function write(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
  } catch (err) {
    console.warn(`Couldn't keep ${key} on this device`, err)
  }
}

const themeListeners = new Set<() => void>()
let theme: ThemeChoice = parseTheme(read(THEME_KEY))

function parseTheme(value: string | null): ThemeChoice {
  return value === 'light' || value === 'dark' ? value : 'system'
}

export function getTheme(): ThemeChoice {
  return theme
}

export function setTheme(next: ThemeChoice): void {
  theme = next
  write(THEME_KEY, next)
  applyTheme()
  themeListeners.forEach((listener) => listener())
}

/** The dark class on `<html>`, as `/theme-init.js` set it: the choice, or the system's. */
export function applyTheme(): void {
  const dark = theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
}

function subscribeTheme(listener: () => void): () => void {
  themeListeners.add(listener)
  return () => {
    themeListeners.delete(listener)
  }
}

export function useTheme(): ThemeChoice {
  return useSyncExternalStore(subscribeTheme, getTheme)
}

/** The language chosen on this device, or null to follow the brand and the browser. */
export function getChosenLanguage(): string | null {
  return read(LANGUAGE_KEY)
}

export function keepLanguage(code: string): void {
  write(LANGUAGE_KEY, code)
}
