/**
 * Motion for rows that leave the list and come back. The rows themselves change at once; only
 * the picture lags behind:
 *
 * - A row that leaves while on screen stays drawn, inert, while it collapses, then goes.
 * - A row that comes back (Undo, or a refresh that returns it) opens up where it lands, with a
 *   tint that fades, if that place is on screen. So does new mail at the top while the top is
 *   in view.
 * - New mail at the top while the person has scrolled away (or is holding rows: a selection or
 *   a swipe) doesn't move anything; it raises `newMail` for the pill instead.
 *
 * Rows off screen change at once, so the list's scroll anchoring keeps the visible rows still.
 * Many rows changing together (a bulk action) change at once too, and so does everything when
 * there is no layout to measure.
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { keyOf, type ListRow } from './list-state'

export type RowMotion = 'leaving' | 'entering' | null

export interface ShownRow {
  row: ListRow
  key: string
  motion: RowMotion
}

/** More rows than this changing at once: no row motion. */
const MAX_MOVING_ROWS = 10
/** How long a leaving row is kept: a swipe's carry-off (`--motion-fast`) then the collapse
 * (`--motion-base`), with a little room. */
const LEAVE_MS = 400
/** How long a row is marked as coming back: the open-up and its tint's 600 ms fade. */
const ENTER_MS = 700

interface Leaving {
  row: ListRow
  key: string
  /** The drawn row it follows, `null` at the top. */
  after: string | null
  batch: number
}

interface Tracked {
  rows: ListRow[]
  /** The rows before the list last went empty: a reload starts from none, and what it brings back
   * is compared with these, so only what really changed moves. */
  last: ListRow[]
  source: string
  leaving: Leaving[]
  /** Rows opening up, by key, with the change that brought them. */
  entering: ReadonlyMap<string, number>
  /** Rows that left this list, by `sameMessage`, so their return is recognised. */
  gone: ReadonlySet<string>
  newMail: boolean
  batch: number
}

interface Geometry {
  top: number
  bottom: number
  rects: Map<string, DOMRect>
}

/** What tells a message that comes back apart from new mail. Undo moves it back under a new UID,
 * so its key is new; its folder, date, size, sender and subject are not. */
function sameMessage(row: ListRow): string {
  const { envelope, size } = row.message
  return [row.folder, envelope.date, size, envelope.from[0]?.email ?? '', envelope.subject].join('\u0000')
}

function fresh(rows: ListRow[], source: string): Tracked {
  return { rows, last: [], source, leaving: [], entering: new Map(), gone: new Set(), newMail: false, batch: 0 }
}

/** Where the viewport and its rows are now, before this change is drawn; `null` without layout. */
function measure(viewport: HTMLElement | null): Geometry | null {
  if (viewport === null) return null
  const box = viewport.getBoundingClientRect()
  if (box.height <= 0) return null
  const rects = new Map<string, DOMRect>()
  for (const el of viewport.querySelectorAll<HTMLElement>('[data-row-key]')) {
    const key = el.dataset.rowKey
    if (key !== undefined) rects.set(key, el.getBoundingClientRect())
  }
  // The window's bottom edge can cut the viewport.
  return { top: box.top, bottom: Math.min(box.bottom, window.innerHeight || box.bottom), rects }
}

/** The rows in the order drawn: each leaving row right after the row it followed. A leaving row
 * whose neighbour is gone too is dropped rather than drawn somewhere else. */
function ordered(rows: ListRow[], leaving: Leaving[]): ShownRow[] {
  const out: ShownRow[] = []
  if (leaving.length === 0) {
    for (const row of rows) out.push({ row, key: keyOf(row), motion: null })
    return out
  }
  const byAfter = new Map<string | null, Leaving[]>()
  for (const ghost of leaving) {
    const list = byAfter.get(ghost.after)
    if (list) list.push(ghost)
    else byAfter.set(ghost.after, [ghost])
  }
  const place = (after: string | null) => {
    for (const ghost of byAfter.get(after) ?? []) {
      out.push({ row: ghost.row, key: ghost.key, motion: 'leaving' })
      place(ghost.key)
    }
  }
  place(null)
  for (const row of rows) {
    const key = keyOf(row)
    out.push({ row, key, motion: null })
    place(key)
  }
  return out
}

function advance(
  prev: Tracked,
  rows: ListRow[],
  source: string,
  viewport: HTMLElement | null,
  held: boolean,
): Tracked {
  if (source !== prev.source) return fresh(rows, source)
  if (rows.length === 0) {
    const last = prev.rows.length > 0 ? prev.rows : prev.last
    return { ...prev, rows, last, leaving: [], entering: new Map() }
  }
  const base = prev.rows.length > 0 ? prev.rows : prev.last
  const now = new Set(rows.map(keyOf))
  const before = new Set(base.map(keyOf))
  const removed = new Set(base.map(keyOf).filter((key) => !now.has(key)))
  const added = rows.filter((row) => !before.has(keyOf(row)))
  if (removed.size === 0 && added.length === 0) return { ...prev, rows }

  const batch = prev.batch + 1
  const geometry = removed.size + added.length <= MAX_MOVING_ROWS ? measure(viewport) : null
  const onScreen = (rect: DOMRect | undefined) =>
    geometry !== null && rect !== undefined && rect.bottom > geometry.top && rect.top < geometry.bottom

  // Leaving rows that came back are drawn as rows again.
  const leaving = prev.leaving.filter((ghost) => !now.has(ghost.key))
  if (geometry !== null && removed.size > 0) {
    const drawn = ordered(base, prev.leaving).map((shown) => shown.key)
    const stays = new Set(leaving.map((ghost) => ghost.key))
    drawn.forEach((key, index) => {
      if (!removed.has(key) || !onScreen(geometry.rects.get(key))) return
      let after: string | null = null
      for (let i = index - 1; i >= 0; i--) {
        if (now.has(drawn[i]) || stays.has(drawn[i])) {
          after = drawn[i]
          break
        }
      }
      const row = base.find((candidate) => keyOf(candidate) === key)
      if (row === undefined) return
      leaving.push({ row, key, after, batch })
      stays.add(key)
    })
  }

  const gone = new Set(prev.gone)
  for (const row of base) if (removed.has(keyOf(row))) gone.add(sameMessage(row))
  const entering = new Map([...prev.entering].filter(([key]) => now.has(key)))
  let newMail = prev.newMail
  const atTop = (viewport === null || viewport.scrollTop < 1) && !held
  const firstKept = rows.findIndex((row) => before.has(keyOf(row)))
  rows.forEach((row, index) => {
    const key = keyOf(row)
    if (before.has(key)) return
    const returning = prev.gone.has(sameMessage(row))
    const newAtTop = !returning && firstKept !== -1 && index < firstKept
    if (newAtTop && !atTop) newMail = true
    if (geometry === null) return
    if (returning ? landsOnScreen(rows, index, before, geometry) : newAtTop && atTop) entering.set(key, batch)
  })

  return { rows, last: [], source, leaving, entering, gone, newMail, batch }
}

/** Whether a row inserted at `index` lands where the person can see it: at the top of the row
 * that now follows it, else under the one before it. */
function landsOnScreen(rows: ListRow[], index: number, before: Set<string>, geometry: Geometry): boolean {
  let y: number | undefined
  for (let i = index + 1; i < rows.length && y === undefined; i++) {
    const key = keyOf(rows[i])
    if (before.has(key)) y = geometry.rects.get(key)?.top
  }
  for (let i = index - 1; i >= 0 && y === undefined; i--) {
    const key = keyOf(rows[i])
    if (before.has(key)) y = geometry.rects.get(key)?.bottom
  }
  if (y === undefined) return true
  return y >= geometry.top && y < geometry.bottom
}

/**
 * The rows to draw, each with its motion, and whether new mail arrived out of view.
 * `held` says whether the person is holding the list still (a selection, a swipe).
 */
export function useRowMotion({
  rows,
  source,
  viewport,
  held,
}: {
  rows: ListRow[]
  /** What the rows are a list of (folder, search); a new source starts without motion. */
  source: string
  viewport: HTMLElement | null
  held: () => boolean
}): { shown: ShownRow[]; newMail: boolean; dismissNewMail: () => void } {
  const [tracked, setTracked] = useState(() => fresh(rows, source))
  let current = tracked
  if (tracked.rows !== rows || tracked.source !== source) {
    // Measured during render on purpose: the rows that are leaving are still in the page.
    current = advance(tracked, rows, source, viewport, held())
    setTracked(current)
  }

  // Each change's leaving rows are dropped, and its returning rows settle, once their motion
  // is over. Timers are only cleared when the list goes.
  const timers = useRef(new Set<number>())
  useEffect(() => {
    const pending = timers.current
    return () => {
      for (const id of pending) window.clearTimeout(id)
    }
  }, [])
  const later = useCallback((ms: number, update: (state: Tracked) => Tracked) => {
    const id = window.setTimeout(() => {
      timers.current.delete(id)
      setTracked(update)
    }, ms)
    timers.current.add(id)
  }, [])
  const leaveBatch = current.leaving.reduce((latest, ghost) => Math.max(latest, ghost.batch), 0)
  useEffect(() => {
    if (leaveBatch === 0) return
    later(LEAVE_MS, (state) => ({ ...state, leaving: state.leaving.filter((ghost) => ghost.batch > leaveBatch) }))
  }, [leaveBatch, later])
  const enterBatch = Math.max(0, ...current.entering.values())
  useEffect(() => {
    if (enterBatch === 0) return
    later(ENTER_MS, (state) => ({
      ...state,
      entering: new Map([...state.entering].filter(([, batch]) => batch > enterBatch)),
    }))
  }, [enterBatch, later])

  const dismissNewMail = useCallback(() => setTracked((state) => (state.newMail ? { ...state, newMail: false } : state)), [])

  const shown = ordered(current.rows, current.leaving).map((row) =>
    row.motion === null && current.entering.has(row.key) ? { ...row, motion: 'entering' as const } : row,
  )
  return { shown, newMail: current.newMail, dismissNewMail }
}

/** Less motion is asked for: by the device, or by Settings (`data-motion` on `<html>`). */
export function prefersLessMotion(): boolean {
  if (document.documentElement.dataset.motion === 'always') return true
  return window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches === true
}
