import { useSyncExternalStore } from 'react'
import { usePreference } from '@/hooks/use-preference'

/** What the mailbox renders at the current width (spec 015, contracts/layout.md):
 * `phone` < 768 px (sheet navigation, one pane), `tablet` 768–1023 px (icon rail, one
 * pane), `desktop` ≥ 1024 px (rail, list and reading pane side by side). Only *what*
 * renders follows this; sizing stays with Tailwind's `md`/`lg` breakpoints. */
export type LayoutMode = 'phone' | 'tablet' | 'desktop'

const TABLET_QUERY = '(min-width: 768px)'
const DESKTOP_QUERY = '(min-width: 1024px)'

function currentMode(): LayoutMode {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return 'desktop'
  if (window.matchMedia(DESKTOP_QUERY).matches) return 'desktop'
  if (window.matchMedia(TABLET_QUERY).matches) return 'tablet'
  return 'phone'
}

function subscribe(onChange: () => void): () => void {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return () => {}
  const queries = [window.matchMedia(TABLET_QUERY), window.matchMedia(DESKTOP_QUERY)]
  for (const query of queries) query.addEventListener('change', onChange)
  return () => {
    for (const query of queries) query.removeEventListener('change', onChange)
  }
}

export function useLayoutMode(): LayoutMode {
  return useSyncExternalStore(subscribe, currentMode, () => 'desktop')
}

/** One pane at a time (list, message or compose, with Back): below 1024 px, and at
 * every width when the reading pane is off (spec 020 R11). */
export function useSinglePane(): boolean {
  const layoutMode = useLayoutMode()
  const readingPane = usePreference('readingPane')
  return layoutMode !== 'desktop' || readingPane === 'off'
}
