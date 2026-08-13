/**
 * Returns `value`, but only updated after `delayMs` has elapsed with no further change
 * to `value` — a small `setTimeout`-based debounce (research.md §4 of
 * `specs/006-search-and-folder-management-frontend`), not a new npm dependency. Used by
 * `useMessageSearch` so the search input doesn't fire a request per keystroke (FR-021).
 */
import { useEffect, useState } from 'react'

export function useDebouncedValue<T>(value: T, delayMs: number): T {
  const [debounced, setDebounced] = useState(value)

  useEffect(() => {
    const timer = setTimeout(() => {
      setDebounced(value)
    }, delayMs)

    return () => {
      clearTimeout(timer)
    }
  }, [value, delayMs])

  return debounced
}
