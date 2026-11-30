import { useSyncExternalStore } from 'react'

/** A coarse pointer (a finger) is the main input. The same query as the CSS `pointer-coarse:`
 * variant, so the components and the styles always agree on which menus a device gets. A
 * touch laptop used with a mouse reports fine and keeps the desktop menus. */
const TOUCH_QUERY = '(pointer: coarse)'

function isTouch(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia(TOUCH_QUERY).matches
}

function subscribe(onChange: () => void): () => void {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return () => {}
  const query = window.matchMedia(TOUCH_QUERY)
  query.addEventListener('change', onChange)
  return () => query.removeEventListener('change', onChange)
}

export function useTouch(): boolean {
  return useSyncExternalStore(subscribe, isTouch, () => false)
}
