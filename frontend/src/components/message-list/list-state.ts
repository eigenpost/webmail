/**
 * The message list's client state as one pure reducer.
 *
 * Page loads, preview merges, live events and user actions all arrive as events and
 * are applied to the *current* state, so they can interleave in any order: no caller
 * ever writes back a list it read before an `await`.
 *
 * Rows are keyed `folder:uid`. Results of a request carry the `generation` that was
 * current when the request started; `reset` moves to a new generation, and a result
 * tagged with any other generation is dropped. Keyed patches (`moved`, `liveRemoved`,
 * `flagsSet`, `liveFlags`) need no tag: a key absent from `rows` is a no-op.
 *
 * Selection only ever holds keys present in `rows`, and `activeKey` (the row in
 * the Tab order) always names a present row, falling back to the first.
 *
 * `uidValidity` is the folder's UIDVALIDITY from the first page. A later
 * page or a row inserted under a different value, or an action answered with
 * `uid_validity_changed`, empties the list and sets `stale`: the UIDs it held no
 * longer name the same messages, and the owner reloads the list (a new generation).
 *
 * `cachedPage` paints what the local cache held until the first server page
 * replaces it on the same generation, so selection and the active row carry over for the
 * rows still there. Until then nothing loads on (`hasMore` is false): the server page's
 * own cursor comes first. A different UIDVALIDITY in that page drops the cached rows and
 * whatever was selected among them.
 */
import type { BulkTarget, ConversationRow, MessageRef, MessageSummary } from '@eigenpost/api/types'
import type { AfterMove } from '@/lib/preferences'
import type { MessageSelection } from './types'
import { MUTED, hasKeyword, withoutKeywords } from '@/lib/keywords'

export interface ListRow {
  folder: string
  message: MessageSummary
  /** `folder`'s UIDVALIDITY when this row was fetched; sent with every action on it. */
  uidValidity?: number
  /** Set on a conversation row: `message` is its latest member in `folder`, so
   * the row's key is that member's. Absent on a message row. */
  conversation?: ConversationInfo
}

/** A conversation row's own fields. */
export interface ConversationInfo {
  count: number
  participants: { name: string; address: string }[]
  unread: boolean
  flagged: boolean
  /** A member carries `$Muted`: new mail in it arrives read and unannounced. */
  muted: boolean
  hasAttachments: boolean
  /** Oldest first, Sent included. */
  members: MessageRef[]
}

export interface PagesState {
  /** Cursor of the last loaded page: its last row's uid and date. */
  before: number | null
  beforeDate: string | null
  hasMore: boolean
  loading: boolean
  error: Error | null
  /** The opaque cursor of a conversation page (the server's `nextBefore`); absent otherwise. */
  cursor?: string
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
  /** The folder's UIDVALIDITY from the first page; `null` before it (and for search
   * results, which span folders). */
  uidValidity: number | null
  /** The folder's numbering changed under this list: reload it. */
  stale: boolean
  /** The folder the rows belong to, set by `reset`; `null` for search results. Until
   * the owner resets on a folder change, the rows are the previous folder's. */
  folder: string | null
  /** `rows` are the local cache's, waiting for the server's first page. */
  fromCache: boolean
}

export type ListEvent =
  /** Folder, account, query or scope change: empty everything, start `generation`.
   * `folder` is the one the new rows will belong to; omitted, it stays the same. */
  | { type: 'reset'; generation: number; folder?: string | null }
  /** A page arrived: append the rows not already present. `uidValidity` is the folder's,
   * from the response. */
  | { type: 'pageLoaded'; generation: number; rows: ListRow[]; hasMore: boolean; uidValidity?: number; cursor?: string }
  | { type: 'pageFailed'; generation: number; error: Error }
  /** The local cache's first page, shown unless the server has answered. */
  | { type: 'cachedPage'; generation: number; rows: ListRow[]; uidValidity: number }
  /** Previews for `uids` of `folder`; a uid missing from `previews` gets an empty one. */
  | { type: 'previewsLoaded'; generation: number; folder: string; previews: Record<number, string>; uids: number[] }
  /** Rows to insert at their sorted position (live inserts, undo restores). Dropped
   * when tagged with a generation other than the current one. A row whose
   * `uidValidity` differs from the list's makes the list stale. */
  | { type: 'liveNew'; rows: ListRow[]; generation?: number }
  /** An action started on `generation` was refused with `uid_validity_changed`. */
  | { type: 'uidValidityChanged'; generation: number }
  | { type: 'liveRemoved'; keys: string[] }
  | { type: 'moved'; keys: string[] }
  /** The server replaced these rows' flags. */
  | { type: 'liveFlags'; changes: { key: string; flags: string[] }[] }
  /** A confirmed flag change made here. */
  | { type: 'flagsSet'; keys: string[]; add: string[]; remove: string[] }
  /** A confirmed change to conversations: every row with a member among `keys` takes
   * these states (and its latest message the matching flags). */
  | { type: 'conversationFlags'; keys: string[]; unread?: boolean; flagged?: boolean; muted?: boolean }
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

export function initialListState(generation = 0, folder: string | null = null): ListState {
  return {
    rows: [],
    pages: { before: null, beforeDate: null, hasMore: true, loading: true, error: null },
    previews: {},
    selection: new Map(),
    activeKey: null,
    generation,
    uidValidity: null,
    stale: false,
    folder,
    fromCache: false,
  }
}

/** True when `uidValidity` is known and is not the list's. */
function changesUidValidity(state: ListState, uidValidity: number | undefined): boolean {
  return uidValidity !== undefined && state.uidValidity !== null && uidValidity !== state.uidValidity
}

/** The list emptied and marked for a reload, on the same generation. */
function staleList(state: ListState): ListState {
  return { ...initialListState(state.generation, state.folder), stale: true }
}

/** A conversation page's row: its latest member in `folder` leads it (and keys it). */
export function conversationListRow(folder: string, row: ConversationRow, uidValidity: number | undefined): ListRow {
  return {
    folder,
    message: row.latest,
    uidValidity,
    conversation: {
      count: row.count,
      participants: row.participants,
      unread: row.unread,
      flagged: row.flagged,
      muted: row.muted === true,
      hasAttachments: row.hasAttachments,
      members: row.members,
    },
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
 * remaining row, else the previous one, else `null`; with `direction` "previous" (the
 * "after archive/delete" preference) the previous one first. Also `null`
 * when `key` is not in `rows`.
 */
export function nextAfterRemoval(
  rows: ListRow[],
  removed: ReadonlySet<string>,
  key: string,
  direction: AfterMove = 'next',
): ListRow | null {
  const index = rows.findIndex((row) => keyOf(row) === key)
  if (index === -1) return null
  const after = () => {
    for (let i = index + 1; i < rows.length; i++) {
      if (!removed.has(keyOf(rows[i]))) return rows[i]
    }
    return null
  }
  const before = () => {
    for (let i = index - 1; i >= 0; i--) {
      if (!removed.has(keyOf(rows[i]))) return rows[i]
    }
    return null
  }
  return direction === 'previous' ? (before() ?? after()) : (after() ?? before())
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

/** A live flag change to members of the conversations shown, as `conversationFlags`
 * events the list can apply itself: a member unread makes its conversation unread, one
 * flagged or muted flags or mutes it, and a one-message conversation simply takes its member's
 * state. `null` when only the server knows the answer: a member read, unflagged or unmuted in a
 * conversation of several that still shows otherwise, where the others decide.
 * Changes that agree with what a row shows (the echo of the person's own action) ask for
 * nothing, so they never reload the list. */
export function liveConversationFlags(
  rows: ListRow[],
  folder: string,
  changes: { uid: number; flags: string[] }[],
): { keys: string[]; unread?: boolean; flagged?: boolean; muted?: boolean }[] | null {
  const updates: { keys: string[]; unread?: boolean; flagged?: boolean; muted?: boolean }[] = []
  for (const change of changes) {
    const key = rowKey(folder, change.uid)
    const conversation = rows.find((row) =>
      row.conversation?.members.some((member) => rowKey(member.folder, member.uid) === key),
    )?.conversation
    // Not shown: its row reads the server's state when it is.
    if (!conversation) continue
    const single = conversation.members.length === 1
    const unread = !change.flags.includes('\\Seen')
    const flagged = change.flags.includes('\\Flagged')
    if (unread !== conversation.unread) {
      if (!unread && !single) return null
      updates.push({ keys: [key], unread })
    }
    if (flagged !== conversation.flagged) {
      if (!flagged && !single) return null
      updates.push({ keys: [key], flagged })
    }
    const muted = hasKeyword(change.flags, MUTED)
    if (muted !== conversation.muted) {
      if (!muted && !single) return null
      updates.push({ keys: [key], muted })
    }
  }
  return updates
}

/** The previews already known for the rows shown, by key: they never change for a UID, so
 * a server page's pending rows keep them instead of flashing back to pending. */
export function knownPreviews(state: ListState): Map<string, string> {
  const known = new Map<string, string>()
  for (const row of state.rows) {
    const { previewPending, snippet } = displayMessage(state.previews, row)
    if (!previewPending && snippet !== '') known.set(keyOf(row), snippet)
  }
  return known
}

/** The first server page over cached rows: its rows replace them all. */
function replaceCachedPage(state: ListState, event: Extract<ListEvent, { type: 'pageLoaded' }>): ListState {
  if (changesUidValidity(state, event.uidValidity)) {
    return listReducer(initialListState(state.generation, state.folder), event)
  }
  const known = knownPreviews(state)
  const rows = [...new Map(event.rows.map((row) => [keyOf(row), row])).values()]
  const previews: ListState['previews'] = {}
  for (const row of rows) {
    const key = keyOf(row)
    const preview = known.get(key)
    if (row.message.previewPending) previews[key] = preview ?? null
  }
  const last = event.rows[event.rows.length - 1]
  return normalize({
    ...state,
    rows,
    previews,
    fromCache: false,
    uidValidity: event.uidValidity ?? state.uidValidity,
    pages: {
      before: last ? last.message.uid : null,
      beforeDate: last ? last.message.envelope.date : null,
      hasMore: event.hasMore,
      loading: false,
      error: null,
      ...(event.cursor !== undefined ? { cursor: event.cursor } : {}),
    },
  })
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

function withFlag(flags: string[], flag: string): string[] {
  return flags.includes(flag) ? flags : [...flags, flag]
}

export function listReducer(state: ListState, event: ListEvent): ListState {
  switch (event.type) {
    case 'reset':
      return initialListState(event.generation, event.folder === undefined ? state.folder : event.folder)

    case 'pageLoaded': {
      if (event.generation !== state.generation) return state
      if (state.fromCache) return replaceCachedPage(state, event)
      if (changesUidValidity(state, event.uidValidity)) return staleList(state)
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
        uidValidity: state.uidValidity ?? event.uidValidity ?? null,
        pages: {
          before: last ? last.message.uid : state.pages.before,
          beforeDate: last ? last.message.envelope.date : state.pages.beforeDate,
          hasMore: event.hasMore,
          loading: false,
          error: null,
          ...(event.cursor !== undefined ? { cursor: event.cursor } : {}),
        },
      })
    }

    case 'pageFailed':
      if (event.generation !== state.generation) return state
      return { ...state, pages: { ...state.pages, loading: false, error: event.error } }

    case 'cachedPage':
      if (event.generation !== state.generation || state.rows.length > 0) return state
      // Answered already: a page (even an empty one) outranks the cache; a failure doesn't.
      if (!state.pages.loading && state.pages.error === null) return state
      return normalize({
        ...state,
        rows: event.rows,
        previews: markPending({}, event.rows),
        uidValidity: event.uidValidity,
        fromCache: true,
        pages: { ...state.pages, hasMore: false },
      })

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
      if (event.rows.some((row) => changesUidValidity(state, row.uidValidity))) return staleList(state)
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

    case 'uidValidityChanged':
      if (event.generation !== state.generation || state.stale) return state
      return staleList(state)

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

    case 'conversationFlags': {
      const keys = new Set(event.keys)
      let changed = false
      const rows = state.rows.map((row) => {
        const conversation = row.conversation
        if (!conversation || !conversation.members.some((member) => keys.has(rowKey(member.folder, member.uid)))) {
          return row
        }
        changed = true
        let flags = row.message.flags
        if (event.unread !== undefined) {
          flags = event.unread ? flags.filter((flag) => flag !== '\\Seen') : withFlag(flags, '\\Seen')
        }
        if (event.flagged !== undefined) {
          flags = event.flagged ? withFlag(flags, '\\Flagged') : flags.filter((flag) => flag !== '\\Flagged')
        }
        if (event.muted !== undefined) {
          flags = event.muted ? (hasKeyword(flags, MUTED) ? flags : [...flags, MUTED]) : withoutKeywords(flags, [MUTED])
        }
        return {
          ...row,
          message: { ...row.message, flags },
          conversation: {
            ...conversation,
            unread: event.unread ?? conversation.unread,
            flagged: event.flagged ?? conversation.flagged,
            muted: event.muted ?? conversation.muted,
          },
        }
      })
      return changed ? { ...state, rows } : state
    }

    case 'selected': {
      const present = new Map(state.rows.map((row) => [keyOf(row), row]))
      const selection = new Map(state.selection)
      for (const target of event.targets) {
        const key = rowKey(target.folder, target.uid)
        const row = present.get(key)
        if (!row) continue
        if (event.checked) selection.set(key, { folder: target.folder, uid: target.uid, uidValidity: row.uidValidity })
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
