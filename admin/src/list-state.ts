/**
 * The state behind the admin app's lists: matching a search, pages of 50, and the ticked rows. Kept
 * apart from the components that show them.
 */
import { useEffect, useState } from 'react'

export const PAGE_SIZE = 50

/** Case-insensitive: does any of `texts` contain `query`? An empty query matches everything. */
export function matches(query: string, ...texts: Array<string | null | undefined>): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return texts.some((text) => text?.toLowerCase().includes(needle))
}

/**
 * Pages of 50 over `rows`, back to the first page whenever `resetKey` changes (a new search or
 * filter), and kept in range when rows go away.
 */
export function usePaged<T>(rows: readonly T[], resetKey: string): { page: T[]; pager: PagerState } {
  const [index, setIndex] = useState(0)
  const [key, setKey] = useState(resetKey)
  if (key !== resetKey) {
    setKey(resetKey)
    setIndex(0)
  }
  const pages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE))
  const current = Math.min(index, pages - 1)
  const start = current * PAGE_SIZE
  return {
    page: rows.slice(start, start + PAGE_SIZE),
    pager: { start, shown: Math.min(PAGE_SIZE, rows.length - start), total: rows.length, hasPrevious: current > 0, hasNext: current < pages - 1, previous: () => setIndex(current - 1), next: () => setIndex(current + 1) },
  }
}

export interface PagerState {
  start: number
  shown: number
  total: number
  hasPrevious: boolean
  hasNext: boolean
  previous: () => void
  next: () => void
  /** "of 100+" when more can be loaded than the total says. */
  more?: boolean
}

/**
 * The rows ticked, by id. Ids that left the list (removed, filtered out) drop out of it, so an action
 * never reaches a row nobody can see.
 */
export function useSelection(visibleIds: readonly string[]): {
  selected: ReadonlySet<string>
  toggle: (id: string, on: boolean) => void
  setAll: (ids: readonly string[], on: boolean) => void
  clear: () => void
} {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set())
  const visible = visibleIds.join('\n')
  useEffect(() => {
    const keep = new Set(visible.split('\n'))
    setSelected((previous) => {
      const next = new Set([...previous].filter((id) => keep.has(id)))
      return next.size === previous.size ? previous : next
    })
  }, [visible])
  return {
    selected,
    toggle: (id, on) =>
      setSelected((previous) => {
        const next = new Set(previous)
        if (on) next.add(id)
        else next.delete(id)
        return next
      }),
    setAll: (ids, on) =>
      setSelected((previous) => {
        const next = new Set(previous)
        for (const id of ids) {
          if (on) next.add(id)
          else next.delete(id)
        }
        return next
      }),
    clear: () => setSelected(new Set()),
  }
}

