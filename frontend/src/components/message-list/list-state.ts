/**
 * The message list's client state as one pure reducer (specs/011 data-model.md).
 *
 * Page loads, preview merges, live events and user actions all arrive as events and
 * are applied to the *current* state, so they can interleave in any order: no caller
 * ever writes back a list it read before an `await` (F4).
 *
 * Rows are keyed `folder:uid`. Results of a request carry the `generation` that was
 * current when the request started; `reset` moves to a new generation, and a result
 * tagged with any other generation is dropped. Keyed patches (`moved`, `liveRemoved`,
 * `flagsSet`, `liveFlags`) need no tag: a key absent from `rows` is a no-op.
 *
 * Selection only ever holds keys present in `rows` (F11), and `activeKey` (the row in
 * the Tab order) always names a present row, falling back to the first.
 */
import type { BulkTarget, MessageSummary } from '@/lib/api-types'
import type { MessageSelection } from './types'

export interface ListRow {
  folder: string
  message: MessageSummary
}

export interface PagesState {
  /** Cursor of the last loaded page: its last row's uid and date. */
  before: number | null
  beforeDate: string | null
  hasMore: boolean
  loading: boolean
  error: Error | null
}

export interface ListState {
  /** Loaded rows in display order. */
  rows: ListRow[]
  pages: PagesState
  /** Preview text by key; `null` while the key's preview is pending. Keys absent
   * here show the row's own snippet. */
  previews: Record<string, string | null>
  selection: MessageSelection
  activeKey: string | null
  generation: number
}

export type ListEvent =
  /** Folder, account, query or scope change: empty everything, start `generation`. */
  | { type: 'reset'; generation: number }
  /** A page arrived: append the rows not already present. */
  | { type: 'pageLoaded'; generation: number; rows: ListRow[]; hasMore: boolean }
  | { type: 'pageFailed'; generation: number; error: Error }
  /** Previews for `uids` of `folder`; a uid missing from `previews` gets an empty one. */
  | { type: 'previewsLoaded'; generation: number; folder: string; previews: Record<number, string>; uids: number[] }
  /** Rows to insert at their sorted position (live inserts, undo restores). Dropped
   * when tagged with a generation other than the current one. */
  | { type: 'liveNew'; rows: ListRow[]; generation?: number }
  | { type: 'liveRemoved'; keys: string[] }
  | { type: 'moved'; keys: string[] }
  /** The server replaced these rows' flags. */
  | { type: 'liveFlags'; changes: { key: string; flags: string[] }[] }
  /** A confirmed flag change made here. */
  | { type: 'flagsSet'; keys: string[]; add: string[]; remove: string[] }
  /** Check (or uncheck) targets; targets not in `rows` are ignored. */
  | { type: 'selected'; targets: BulkTarget[]; checked: boolean }
  | { type: 'selectionCleared' }
  | { type: 'activeSet'; key: string }

export function rowKey(folder: string, uid: number): string {
  return `${folder}:${uid}`
}

/** The folder part of a `rowKey`: everything before the last ':' (a UID has none). */
export function folderOfKey(key: string): string {
  return key.slice(0, key.lastIndexOf(':'))
}

export function keyOf(row: ListRow): string {
  return rowKey(row.folder, row.message.uid)
}

export function initialListState(generation = 0): ListState {
  return {
    rows: [],
    pages: { before: null, beforeDate: null, hasMore: true, loading: true, error: null },
    previews: {},
    selection: new Map(),
    activeKey: null,
    generation,
  }
}

/** The row's message with its preview state (`ListState.previews`) applied. */
export function displayMessage(previews: ListState['previews'], row: ListRow): MessageSummary {
  const key = keyOf(row)
  if (!(key in previews)) return row.message
  const preview = previews[key]
  return preview === null
    ? { ...row.message, previewPending: true }
    : { ...row.message, snippet: preview, previewPending: false }
}

/**
 * The row to open after `removed` leave `rows`, for the open row `key`: the next
 * remaining row, else the previous one, else `null`. Also `null` when `key` is not in
 * `rows`.
 */
export function nextAfterRemoval(rows: ListRow[], removed: ReadonlySet<string>, key: string): ListRow | null {
  const index = rows.findIndex((row) => keyOf(row) === key)
  if (index === -1) return null
  for (let i = index + 1; i < rows.length; i++) {
    if (!removed.has(keyOf(rows[i]))) return rows[i]
  }
  for (let i = index - 1; i >= 0; i--) {
    if (!removed.has(keyOf(rows[i]))) return rows[i]
  }
  return null
}

function time(row: ListRow): number {
  const t = Date.parse(row.message.envelope.date)
  return Number.isNaN(t) ? Number.NEGATIVE_INFINITY : t
}

/** Display order: newest date first, then highest uid. Negative when `a` comes first. */
function compareRows(a: ListRow, b: ListRow): number {
  const ta = time(a)
  const tb = time(b)
  if (ta !== tb) return ta > tb ? -1 : 1
  return b.message.uid - a.message.uid
}

/** Keeps `selection` and `activeKey` naming present rows only. */
function normalize(state: ListState): ListState {
  const present = new Set(state.rows.map(keyOf))
  let selection = state.selection
  for (const key of selection.keys()) {
    if (!present.has(key)) {
      selection = new Map([...selection].filter(([k]) => present.has(k)))
      break
    }
  }
  let activeKey = state.activeKey
  if (activeKey === null || !present.has(activeKey)) {
    activeKey = state.rows.length > 0 ? keyOf(state.rows[0]) : null
  }
  if (selection === state.selection && activeKey === state.activeKey) return state
  return { ...state, selection, activeKey }
}

function markPending(previews: Record<string, string | null>, rows: ListRow[]): Record<string, string | null> {
  const pending = rows.filter((row) => row.message.previewPending)
  if (pending.length === 0) return previews
  const next = { ...previews }
  for (const row of pending) next[keyOf(row)] = null
  return next
}

function removeKeys(state: ListState, keys: string[]): ListState {
  const gone = new Set(keys)
  const rows = state.rows.filter((row) => !gone.has(keyOf(row)))
  if (rows.length === state.rows.length) return state
  const previews = { ...state.previews }
  for (const key of gone) delete previews[key]
  return normalize({ ...state, rows, previews })
}

function patchFlags(state: ListState, flagsFor: (key: string, flags: string[]) => string[] | null): ListState {
  let changed = false
  const rows = state.rows.map((row) => {
    const flags = flagsFor(keyOf(row), row.message.flags)
    if (flags === null) return row
    changed = true
    return { ...row, message: { ...row.message, flags } }
  })
  return changed ? { ...state, rows } : state
}

export function listReducer(state: ListState, event: ListEvent): ListState {
  switch (event.type) {
    case 'reset':
      return initialListState(event.generation)

    case 'pageLoaded': {
      if (event.generation !== state.generation) return state
      const present = new Set(state.rows.map(keyOf))
      const added: ListRow[] = []
      for (const row of event.rows) {
        const key = keyOf(row)
        if (present.has(key)) continue
        present.add(key)
        added.push(row)
      }
      const last = event.rows[event.rows.length - 1]
      return normalize({
        ...state,
        rows: added.length > 0 ? [...state.rows, ...added] : state.rows,
        previews: markPending(state.previews, added),
        pages: {
          before: last ? last.message.uid : state.pages.before,
          beforeDate: last ? last.message.envelope.date : state.pages.beforeDate,
          hasMore: event.hasMore,
          loading: false,
          error: null,
        },
      })
    }

    case 'pageFailed':
      if (event.generation !== state.generation) return state
      return { ...state, pages: { ...state.pages, loading: false, error: event.error } }

    case 'previewsLoaded': {
      if (event.generation !== state.generation) return state
      const present = new Set(state.rows.map(keyOf))
      const previews = { ...state.previews }
      let changed = false
      for (const uid of event.uids) {
        const key = rowKey(event.folder, uid)
        if (!present.has(key)) continue
        previews[key] = event.previews[uid] ?? ''
        changed = true
      }
      return changed ? { ...state, previews } : state
    }

    case 'liveNew': {
      if (event.generation !== undefined && event.generation !== state.generation) return state
      const present = new Set(state.rows.map(keyOf))
      const rows = [...state.rows]
      const added: ListRow[] = []
      for (const row of event.rows) {
        const key = keyOf(row)
        if (present.has(key)) continue
        present.add(key)
        added.push(row)
        const at = rows.findIndex((existing) => compareRows(row, existing) < 0)
        rows.splice(at === -1 ? rows.length : at, 0, row)
      }
      if (added.length === 0) return state
      return normalize({ ...state, rows, previews: markPending(state.previews, added) })
    }

    case 'liveRemoved':
    case 'moved':
      return removeKeys(state, event.keys)

    case 'liveFlags': {
      const byKey = new Map(event.changes.map((change) => [change.key, change.flags]))
      return patchFlags(state, (key) => byKey.get(key) ?? null)
    }

    case 'flagsSet': {
      const keys = new Set(event.keys)
      return patchFlags(state, (key, flags) => {
        if (!keys.has(key)) return null
        const next = flags.filter((flag) => !event.remove.includes(flag))
        for (const flag of event.add) if (!next.includes(flag)) next.push(flag)
        return next
      })
    }

    case 'selected': {
      const present = new Set(state.rows.map(keyOf))
      const selection = new Map(state.selection)
      for (const target of event.targets) {
        const key = rowKey(target.folder, target.uid)
        if (!present.has(key)) continue
        if (event.checked) selection.set(key, { folder: target.folder, uid: target.uid })
        else selection.delete(key)
      }
      return { ...state, selection }
    }

    case 'selectionCleared':
      return state.selection.size === 0 ? state : { ...state, selection: new Map() }

    case 'activeSet':
      if (event.key === state.activeKey || !state.rows.some((row) => keyOf(row) === event.key)) return state
      return { ...state, activeKey: event.key }
  }
}
