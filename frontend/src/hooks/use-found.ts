/**
 * The row of Settings the address's `#` names ("Find a setting" opens a page at one): brought into
 * view, focused, and marked for a moment.
 */
import { useEffect, useRef, useState } from 'react'
import { useLocation } from 'react-router'
import { rowAnchor } from '@/lib/settings-index'

/** How long a row that was looked for stays marked. */
const FOUND_MS = 2000

/**
 * The row the address's `#` names: brought into view, focused, and marked for a moment. Give the
 * result to the row's element.
 */
export function useFound<E extends HTMLElement = HTMLDivElement>(anchor: string | undefined) {
  const { hash, key } = useLocation()
  const ref = useRef<E>(null)
  const [marked, setMarked] = useState(false)
  const wanted = anchor !== undefined && hash === `#${rowAnchor(anchor)}`

  useEffect(() => {
    if (!wanted) return
    ref.current?.scrollIntoView({ block: 'center' })
    ref.current?.focus({ preventScroll: true })
    setMarked(true)
    const timer = window.setTimeout(() => setMarked(false), FOUND_MS)
    return () => window.clearTimeout(timer)
    // `key`: looking for the same setting twice shows it twice.
  }, [wanted, key])

  return {
    ref,
    id: anchor === undefined ? undefined : rowAnchor(anchor),
    tabIndex: anchor === undefined ? undefined : -1,
    'data-found': (wanted && marked) || undefined,
  }
}

