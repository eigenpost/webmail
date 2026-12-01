/**
 * The last part of the top bar's trail when only the page knows it (a brand's name): the page names
 * it while it shows, and the name goes when the page does.
 */
import { useEffect, useSyncExternalStore } from 'react'

let tail: string | null = null
const listeners = new Set<() => void>()

function set(next: string | null) {
  tail = next
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function useTrailTail(): string | null {
  return useSyncExternalStore(subscribe, () => tail)
}

/** Names the page in the trail while it shows. */
export function useTrailName(name: string | null) {
  useEffect(() => {
    set(name)
    return () => set(null)
  }, [name])
}
