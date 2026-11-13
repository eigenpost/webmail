import { describe, expect, it } from 'vitest'
import type { MessageSummary } from '@/lib/api-types'
import {
  displayMessage,
  initialListState,
  keyOf,
  listReducer,
  liveConversationFlags,
  nextAfterRemoval,
  type ConversationInfo,
  type ListEvent,
  type ListRow,
  type ListState,
} from './list-state'

function message(uid: number, date: string, extra: Partial<MessageSummary> = {}): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      to: [{ name: '', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      subject: `Message ${uid}`,
      date,
    },
    flags: [],
    size: 100,
    snippet: '',
    hasAttachments: false,
    ...extra,
  }
}

function row(uid: number, day: number, extra: Partial<MessageSummary> = {}, folder = 'INBOX'): ListRow {
  return { folder, message: message(uid, `2026-07-${String(day).padStart(2, '0')}T10:00:00Z`, extra) }
}

function apply(state: ListState, ...events: ListEvent[]): ListState {
  return events.reduce(listReducer, state)
}

const keys = (state: ListState) => state.rows.map(keyOf)

/** A list on generation 1 holding rows 30, 20, 10 (newest first). */
function loaded(extra: Partial<MessageSummary> = {}): ListState {
  return apply(
    initialListState(),
    { type: 'reset', generation: 1 },
    { type: 'pageLoaded', generation: 1, rows: [row(30, 30, extra), row(20, 20, extra), row(10, 10, extra)], hasMore: true },
  )
}

describe('listReducer', () => {
  describe('pageLoaded', () => {
    it('appends rows not already present and sets the cursor from the page', () => {
      const state = apply(loaded(), {
        type: 'pageLoaded',
        generation: 1,
        rows: [row(10, 10), row(5, 5)],
        hasMore: false,
      })
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10', 'INBOX:5'])
      expect(state.pages).toEqual({
        before: 5,
        beforeDate: '2026-07-05T10:00:00Z',
        hasMore: false,
        loading: false,
        error: null,
      })
    })

    it('marks the previews of new rows pending', () => {
      const state = loaded({ previewPending: true })
      expect(state.previews).toEqual({ 'INBOX:30': null, 'INBOX:20': null, 'INBOX:10': null })
      expect(displayMessage(state.previews, state.rows[0]).previewPending).toBe(true)
    })

    it('a stale-generation page is ignored', () => {
      const before = loaded()
      const after = apply(before, { type: 'reset', generation: 2 }, {
        type: 'pageLoaded',
        generation: 1,
        rows: [row(5, 5)],
        hasMore: true,
      })
      expect(after.rows).toEqual([])
      expect(after.generation).toBe(2)
    })

    it('sets the first row active', () => {
      expect(loaded().activeKey).toBe('INBOX:30')
    })
  })

  describe('pageFailed', () => {
    it('keeps the rows and records the error', () => {
      const error = new Error('boom')
      const state = apply(loaded(), { type: 'pageFailed', generation: 1, error })
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10'])
      expect(state.pages.error).toBe(error)
      expect(state.pages.loading).toBe(false)
    })

    it('ignores a failure from an older generation', () => {
      const state = apply(loaded(), { type: 'pageFailed', generation: 0, error: new Error('old') })
      expect(state.pages.error).toBeNull()
    })
  })

  describe('previewsLoaded', () => {
    it('merges by key and gives a missing uid an empty preview', () => {
      const state = apply(loaded({ previewPending: true }), {
        type: 'previewsLoaded',
        generation: 1,
        folder: 'INBOX',
        previews: { 30: 'hello' },
        uids: [30, 20],
      })
      expect(displayMessage(state.previews, state.rows[0])).toMatchObject({ snippet: 'hello', previewPending: false })
      expect(displayMessage(state.previews, state.rows[1])).toMatchObject({ snippet: '', previewPending: false })
      expect(displayMessage(state.previews, state.rows[2]).previewPending).toBe(true)
    })

    it('ignores keys no longer in rows', () => {
      const state = apply(
        loaded({ previewPending: true }),
        { type: 'moved', keys: ['INBOX:30'] },
        { type: 'previewsLoaded', generation: 1, folder: 'INBOX', previews: { 30: 'gone' }, uids: [30] },
      )
      expect('INBOX:30' in state.previews).toBe(false)
    })

    it('drops previews from an older generation', () => {
      const state = apply(loaded({ previewPending: true }), {
        type: 'previewsLoaded',
        generation: 0,
        folder: 'INBOX',
        previews: { 30: 'stale' },
        uids: [30],
      })
      expect(state.previews['INBOX:30']).toBeNull()
    })
  })

  describe('liveNew', () => {
    it('inserts at the sorted position and skips duplicates', () => {
      const state = apply(loaded(), {
        type: 'liveNew',
        rows: [row(40, 31), row(15, 15), row(20, 20)],
      })
      expect(keys(state)).toEqual(['INBOX:40', 'INBOX:30', 'INBOX:20', 'INBOX:15', 'INBOX:10'])
    })

    it('orders equal dates by uid, highest first', () => {
      const state = apply(loaded(), { type: 'liveNew', rows: [row(25, 20)] })
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:25', 'INBOX:20', 'INBOX:10'])
    })

    it('marks inserted rows with pending previews', () => {
      const state = apply(loaded(), { type: 'liveNew', rows: [row(40, 31, { previewPending: true })] })
      expect(state.previews['INBOX:40']).toBeNull()
    })

    it('drops an insert tagged with an older generation', () => {
      const state = apply(loaded(), { type: 'liveNew', generation: 0, rows: [row(40, 31)] })
      expect(keys(state)).not.toContain('INBOX:40')
    })
  })

  describe('liveRemoved and moved', () => {
    it.each(['liveRemoved', 'moved'] as const)('%s removes the keys from rows, selection and previews', (type) => {
      const state = apply(
        loaded({ previewPending: true }),
        { type: 'selected', targets: [{ folder: 'INBOX', uid: 20 }, { folder: 'INBOX', uid: 10 }], checked: true },
        { type, keys: ['INBOX:20'] },
      )
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:10'])
      expect([...state.selection.keys()]).toEqual(['INBOX:10'])
      expect('INBOX:20' in state.previews).toBe(false)
    })

    it('ignores a key of another folder with the same uid', () => {
      const state = apply(loaded(), { type: 'moved', keys: ['Archive:20'] })
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10'])
    })

    it('moves the active row to the first row when the active row goes', () => {
      const state = apply(loaded(), { type: 'activeSet', key: 'INBOX:20' }, { type: 'moved', keys: ['INBOX:20'] })
      expect(state.activeKey).toBe('INBOX:30')
      expect(apply(state, { type: 'moved', keys: ['INBOX:30', 'INBOX:10'] }).activeKey).toBeNull()
    })
  })

  describe('flags', () => {
    it('liveFlags replaces flags in place', () => {
      const state = apply(loaded(), { type: 'liveFlags', changes: [{ key: 'INBOX:20', flags: ['\\Seen', '\\Flagged'] }] })
      expect(state.rows[1].message.flags).toEqual(['\\Seen', '\\Flagged'])
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10'])
    })

    it('flagsSet adds and removes flags without duplicates', () => {
      const state = apply(
        loaded({ flags: ['\\Seen'] }),
        { type: 'flagsSet', keys: ['INBOX:30', 'INBOX:20'], add: ['\\Flagged', '\\Seen'], remove: [] },
        { type: 'flagsSet', keys: ['INBOX:20'], add: [], remove: ['\\Seen'] },
      )
      expect(state.rows[0].message.flags).toEqual(['\\Seen', '\\Flagged'])
      expect(state.rows[1].message.flags).toEqual(['\\Flagged'])
      expect(state.rows[2].message.flags).toEqual(['\\Seen'])
    })

    it('a flag change on an absent key is a no-op', () => {
      const before = loaded()
      expect(apply(before, { type: 'flagsSet', keys: ['INBOX:99'], add: ['\\Seen'], remove: [] })).toBe(before)
    })
  })

  describe('selection', () => {
    it('never holds a key absent from rows', () => {
      const state = apply(loaded(), {
        type: 'selected',
        targets: [{ folder: 'INBOX', uid: 30 }, { folder: 'INBOX', uid: 99 }],
        checked: true,
      })
      expect([...state.selection.keys()]).toEqual(['INBOX:30'])
    })

    it('unchecks targets', () => {
      const state = apply(
        loaded(),
        { type: 'selected', targets: [{ folder: 'INBOX', uid: 30 }, { folder: 'INBOX', uid: 20 }], checked: true },
        { type: 'selected', targets: [{ folder: 'INBOX', uid: 30 }], checked: false },
      )
      expect([...state.selection.keys()]).toEqual(['INBOX:20'])
    })

    it('selection pruned on remove and cleared on reset', () => {
      const selected = apply(loaded(), {
        type: 'selected',
        targets: [{ folder: 'INBOX', uid: 30 }, { folder: 'INBOX', uid: 20 }],
        checked: true,
      })
      expect([...apply(selected, { type: 'liveRemoved', keys: ['INBOX:30'] }).selection.keys()]).toEqual(['INBOX:20'])
      expect(apply(selected, { type: 'reset', generation: 2 }).selection.size).toBe(0)
      expect(apply(selected, { type: 'selectionCleared' }).selection.size).toBe(0)
    })

    it('activeSet ignores a key absent from rows', () => {
      expect(apply(loaded(), { type: 'activeSet', key: 'INBOX:99' }).activeKey).toBe('INBOX:30')
      expect(apply(loaded(), { type: 'activeSet', key: 'INBOX:10' }).activeKey).toBe('INBOX:10')
    })
  })

  describe('reset', () => {
    it('empties everything and moves to the given generation', () => {
      const state = apply(loaded({ previewPending: true }), { type: 'reset', generation: 7 })
      expect(state).toEqual(initialListState(7))
    })

    it('records the folder the rows will belong to, keeping it when omitted', () => {
      const archive = apply(loaded(), { type: 'reset', generation: 2, folder: 'Archive' })
      expect(archive.folder).toBe('Archive')
      expect(apply(archive, { type: 'reset', generation: 3 }).folder).toBe('Archive')
      expect(apply(archive, { type: 'uidValidityChanged', generation: 2 }).folder).toBe('Archive')
    })
  })

  describe('interleaving (F4)', () => {
    // Each action dispatches against the state current when its request resolves.
    it('two quick moves both stay gone', () => {
      const start = loaded()
      // Move A and move B are both in flight; A resolves first, then B.
      const state = apply(start, { type: 'moved', keys: ['INBOX:30'] }, { type: 'moved', keys: ['INBOX:20'] })
      expect(keys(state)).toEqual(['INBOX:10'])
    })

    it('a live insert during a move survives', () => {
      const state = apply(
        loaded(),
        { type: 'liveNew', rows: [row(40, 31)] },
        { type: 'moved', keys: ['INBOX:20'] },
      )
      expect(keys(state)).toEqual(['INBOX:40', 'INBOX:30', 'INBOX:10'])
    })

    it('previews merged during a move are kept', () => {
      const state = apply(
        loaded({ previewPending: true }),
        { type: 'previewsLoaded', generation: 1, folder: 'INBOX', previews: { 30: 'a', 10: 'c' }, uids: [30, 10] },
        { type: 'moved', keys: ['INBOX:20'] },
      )
      expect(state.rows.map((r) => displayMessage(state.previews, r))).toMatchObject([
        { uid: 30, snippet: 'a', previewPending: false },
        { uid: 10, snippet: 'c', previewPending: false },
      ])
    })

    it('a page appended during a move keeps both', () => {
      const state = apply(
        loaded(),
        { type: 'pageLoaded', generation: 1, rows: [row(5, 5)], hasMore: false },
        { type: 'moved', keys: ['INBOX:30'] },
      )
      expect(keys(state)).toEqual(['INBOX:20', 'INBOX:10', 'INBOX:5'])
    })
  })
})

// specs/012 data-model "List state": the folder's UIDVALIDITY from the first page.
describe('uidValidity', () => {
  const at = (uidValidity: number, ...rows: ListRow[]): ListRow[] => rows.map((r) => ({ ...r, uidValidity }))

  function loadedAt(uidValidity: number): ListState {
    return apply(
      initialListState(),
      { type: 'reset', generation: 1 },
      { type: 'pageLoaded', generation: 1, rows: at(uidValidity, row(30, 30), row(20, 20)), hasMore: true, uidValidity },
    )
  }

  it('is stored from the first page, and reset clears it', () => {
    const state = loadedAt(7)
    expect(state.uidValidity).toBe(7)
    expect(state.stale).toBe(false)
    expect(apply(state, { type: 'reset', generation: 2 }).uidValidity).toBeNull()
  })

  it('a later page with the same value appends', () => {
    const state = apply(loadedAt(7), {
      type: 'pageLoaded',
      generation: 1,
      rows: at(7, row(10, 10)),
      hasMore: false,
      uidValidity: 7,
    })
    expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10'])
    expect(state.stale).toBe(false)
  })

  it('a later page with a different value empties the list and marks it stale', () => {
    const state = apply(loadedAt(7), {
      type: 'pageLoaded',
      generation: 1,
      rows: at(8, row(10, 10)),
      hasMore: false,
      uidValidity: 8,
    })
    expect(state.rows).toEqual([])
    expect(state.stale).toBe(true)
    expect(state.selection.size).toBe(0)
  })

  it('live rows fetched under a different value mark the list stale', () => {
    const state = apply(loadedAt(7), { type: 'liveNew', rows: at(8, row(40, 40)) })
    expect(state.rows).toEqual([])
    expect(state.stale).toBe(true)
  })

  it('uid_validity_changed marks the list stale once per generation', () => {
    const stale = apply(loadedAt(7), { type: 'uidValidityChanged', generation: 1 })
    expect(stale.stale).toBe(true)
    expect(stale.rows).toEqual([])
    // A reload moves to generation 2; a second failure from the same action is ignored.
    const reloaded = apply(stale, { type: 'reset', generation: 2 }, { type: 'uidValidityChanged', generation: 1 })
    expect(reloaded.stale).toBe(false)
  })

  it('a checked row puts its uidValidity in the selection', () => {
    const state = apply(loadedAt(7), {
      type: 'selected',
      targets: [{ folder: 'INBOX', uid: 30 }],
      checked: true,
    })
    expect([...state.selection.values()]).toEqual([{ folder: 'INBOX', uid: 30, uidValidity: 7 }])
  })
})

describe('nextAfterRemoval', () => {
  const rows = [row(30, 30), row(20, 20), row(10, 10)]

  it('picks the next remaining row, else the previous one', () => {
    expect(nextAfterRemoval(rows, new Set(['INBOX:20']), 'INBOX:20')?.message.uid).toBe(10)
    expect(nextAfterRemoval(rows, new Set(['INBOX:20', 'INBOX:10']), 'INBOX:20')?.message.uid).toBe(30)
    expect(nextAfterRemoval(rows, new Set(['INBOX:30', 'INBOX:20', 'INBOX:10']), 'INBOX:20')).toBeNull()
  })

  it('returns null for a key not in rows', () => {
    expect(nextAfterRemoval(rows, new Set(['INBOX:99']), 'INBOX:99')).toBeNull()
  })
})

describe('conversation rows (specs/022)', () => {
  const ref = (folder: string, uid: number) => ({ folder, uid, uidValidity: 7 })

  /** A conversation row led by its latest member `folder:uid`, with `members` oldest first. */
  function conversationRow(
    uid: number,
    day: number,
    members: { folder: string; uid: number; uidValidity: number }[],
    extra: Partial<ConversationInfo> = {},
    flags: string[] = [],
  ): ListRow {
    return {
      ...row(uid, day, { flags }),
      uidValidity: 7,
      conversation: {
        count: members.length,
        participants: [{ name: 'Bob', address: 'bob@example.com' }],
        unread: false,
        flagged: false,
        hasAttachments: false,
        members,
        ...extra,
      },
    }
  }

  /** Two conversations and a message row: INBOX:30 (with Sent:4), INBOX:20 (with INBOX:12), INBOX:10. */
  function conversations(): ListState {
    return apply(initialListState(), { type: 'reset', generation: 1, folder: 'INBOX' }, {
      type: 'pageLoaded',
      generation: 1,
      rows: [
        conversationRow(30, 30, [ref('INBOX', 25), ref('Sent', 4), ref('INBOX', 30)], { unread: true }),
        conversationRow(20, 20, [ref('INBOX', 12), ref('INBOX', 20)], {}, ['\\Seen']),
        row(10, 10),
      ],
      hasMore: true,
      uidValidity: 7,
      cursor: 'opaque-cursor',
    })
  }

  it('keys a row by its latest member and keeps the page cursor', () => {
    const state = conversations()
    expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20', 'INBOX:10'])
    expect(state.pages.cursor).toBe('opaque-cursor')
    expect(state.rows[0].conversation?.members.map((m) => `${m.folder}:${m.uid}`)).toEqual(['INBOX:25', 'Sent:4', 'INBOX:30'])
  })

  it('a page without a cursor keeps none', () => {
    expect(loaded().pages.cursor).toBeUndefined()
  })

  it('selecting a conversation row selects it by its key', () => {
    const state = apply(conversations(), { type: 'selected', targets: [{ folder: 'INBOX', uid: 30, uidValidity: 7 }], checked: true })
    expect([...state.selection.keys()]).toEqual(['INBOX:30'])
  })

  describe('conversationFlags', () => {
    it('marks every row with a member among the keys, and its latest message', () => {
      const state = apply(conversations(), { type: 'conversationFlags', keys: ['Sent:4'], unread: false, flagged: true })
      expect(state.rows[0].conversation).toMatchObject({ unread: false, flagged: true })
      expect(state.rows[0].message.flags.sort()).toEqual(['\\Flagged', '\\Seen'])
      expect(state.rows[1].conversation).toMatchObject({ unread: false, flagged: false })
    })

    it('marks unread and unflags, without duplicating flags', () => {
      const state = apply(
        conversations(),
        { type: 'conversationFlags', keys: ['INBOX:12'], flagged: true },
        { type: 'conversationFlags', keys: ['INBOX:12'], flagged: true },
        { type: 'conversationFlags', keys: ['INBOX:20'], unread: true },
      )
      expect(state.rows[1].conversation).toMatchObject({ unread: true, flagged: true })
      expect(state.rows[1].message.flags).toEqual(['\\Flagged'])
      expect(apply(state, { type: 'conversationFlags', keys: ['INBOX:20'], flagged: false }).rows[1].message.flags).toEqual([])
    })

    it('leaves a state it does not name as it was', () => {
      const state = apply(conversations(), { type: 'conversationFlags', keys: ['INBOX:30'], flagged: true })
      expect(state.rows[0].conversation).toMatchObject({ unread: true, flagged: true })
      expect(state.rows[0].message.flags).toEqual(['\\Flagged'])
    })

    it('ignores message rows and keys of no conversation', () => {
      const before = conversations()
      expect(apply(before, { type: 'conversationFlags', keys: ['INBOX:10', 'Archive:30'], unread: true })).toBe(before)
    })
  })

  // A live flag change, often the echo of the person's own read: applied here when the
  // rows can settle it, so the list doesn't reload (and its previews don't flash).
  describe('liveConversationFlags', () => {
    const single = () =>
      apply(initialListState(), { type: 'reset', generation: 1, folder: 'INBOX' }, {
        type: 'pageLoaded',
        generation: 1,
        rows: [conversationRow(40, 30, [ref('INBOX', 40)], { unread: true })],
        hasMore: false,
        uidValidity: 7,
      })

    it('asks for nothing when the change agrees with the row: the echo of a read', () => {
      expect(liveConversationFlags(conversations().rows, 'INBOX', [{ uid: 12, flags: ['\\Seen'] }])).toEqual([])
    })

    it('a member unread or flagged marks its conversation so', () => {
      expect(liveConversationFlags(conversations().rows, 'INBOX', [{ uid: 12, flags: ['\\Flagged'] }])).toEqual([
        { keys: ['INBOX:12'], unread: true },
        { keys: ['INBOX:12'], flagged: true },
      ])
    })

    it('a one-message conversation takes its member’s state', () => {
      expect(liveConversationFlags(single().rows, 'INBOX', [{ uid: 40, flags: ['\\Seen'] }])).toEqual([
        { keys: ['INBOX:40'], unread: false },
      ])
    })

    it('a member read in an unread conversation of several: only the server knows', () => {
      expect(liveConversationFlags(conversations().rows, 'INBOX', [{ uid: 25, flags: ['\\Seen'] }])).toBeNull()
    })

    it('ignores members of no conversation shown', () => {
      expect(liveConversationFlags(conversations().rows, 'INBOX', [{ uid: 99, flags: [] }])).toEqual([])
    })
  })

  describe('removal and Undo', () => {
    it('a moved conversation leaves by its row key, taking its selection and preview', () => {
      const state = apply(
        conversations(),
        { type: 'selected', targets: [{ folder: 'INBOX', uid: 30 }, { folder: 'INBOX', uid: 20 }], checked: true },
        { type: 'activeSet', key: 'INBOX:30' },
        { type: 'moved', keys: ['INBOX:30'] },
      )
      expect(keys(state)).toEqual(['INBOX:20', 'INBOX:10'])
      expect([...state.selection.keys()]).toEqual(['INBOX:20'])
      expect(state.activeKey).toBe('INBOX:20')
    })

    it('the next row to open after a conversation moves is the next conversation', () => {
      const state = conversations()
      expect(nextAfterRemoval(state.rows, new Set(['INBOX:30']), 'INBOX:30')).toBe(state.rows[1])
      expect(nextAfterRemoval(state.rows, new Set(['INBOX:10']), 'INBOX:10', 'previous')).toBe(state.rows[1])
    })

    it("Undo puts a restored conversation back in date order, under its members' new UIDs", () => {
      const moved = apply(conversations(), { type: 'moved', keys: ['INBOX:20'] })
      const restored = conversationRow(91, 20, [ref('INBOX', 90), ref('INBOX', 91)], {}, ['\\Seen'])
      const state = apply(moved, { type: 'liveNew', generation: 1, rows: [restored] })
      expect(keys(state)).toEqual(['INBOX:30', 'INBOX:91', 'INBOX:10'])
      expect(state.rows[1].conversation?.members.map((m) => m.uid)).toEqual([90, 91])
    })

    it('an Undo from an older generation is dropped', () => {
      const moved = apply(conversations(), { type: 'moved', keys: ['INBOX:20'] }, { type: 'reset', generation: 2 })
      const restored = conversationRow(91, 20, [ref('INBOX', 90), ref('INBOX', 91)])
      expect(apply(moved, { type: 'liveNew', generation: 1, rows: [restored] }).rows).toEqual([])
    })
  })
})

describe('cached first page (specs/024)', () => {
  const started = () => apply(initialListState(), { type: 'reset', generation: 1 })
  const cached = (): ListEvent => ({
    type: 'cachedPage',
    generation: 1,
    rows: [row(30, 30), row(20, 20)],
    uidValidity: 7,
  })
  const server = (rows: ListRow[], uidValidity = 7): ListEvent => ({
    type: 'pageLoaded',
    generation: 1,
    rows,
    hasMore: true,
    uidValidity,
  })

  it('paints until the server answers, with no further pages asked for', () => {
    const state = apply(started(), cached())
    expect(keys(state)).toEqual(['INBOX:30', 'INBOX:20'])
    expect(state.fromCache).toBe(true)
    expect(state.pages.hasMore).toBe(false)
  })

  it('never replaces what the server said, even an empty page', () => {
    expect(apply(started(), server([]), cached()).rows).toEqual([])
  })

  it('still paints after a failed first page', () => {
    const failed = apply(started(), { type: 'pageFailed', generation: 1, error: new Error('down') }, cached())
    expect(keys(failed)).toEqual(['INBOX:30', 'INBOX:20'])
  })

  it('is dropped when it belongs to an older generation', () => {
    const state = apply(started(), { type: 'reset', generation: 2 }, cached())
    expect(state.rows).toEqual([])
  })

  it('the server page replaces it in place, keeping selection and the active row', () => {
    const state = apply(
      started(),
      cached(),
      { type: 'selected', targets: [{ folder: 'INBOX', uid: 20 }], checked: true },
      { type: 'activeSet', key: 'INBOX:30' },
      server([row(40, 31), row(30, 30), row(20, 20), row(10, 10)]),
    )
    expect(keys(state)).toEqual(['INBOX:40', 'INBOX:30', 'INBOX:20', 'INBOX:10'])
    expect(state.fromCache).toBe(false)
    expect(state.pages.hasMore).toBe(true)
    expect([...state.selection.keys()]).toEqual(['INBOX:20'])
    expect(state.activeKey).toBe('INBOX:30')
  })

  it("drops a selected row the server's page no longer has", () => {
    const state = apply(
      started(),
      cached(),
      { type: 'selected', targets: [{ folder: 'INBOX', uid: 20 }], checked: true },
      server([row(30, 30)]),
    )
    expect([...state.selection.keys()]).toEqual([])
  })

  it('starts over under another UIDVALIDITY, since those UIDs named other messages', () => {
    const state = apply(
      started(),
      cached(),
      { type: 'selected', targets: [{ folder: 'INBOX', uid: 20 }], checked: true },
      server([row(20, 20)], 8),
    )
    expect(state.uidValidity).toBe(8)
    expect([...state.selection.keys()]).toEqual([])
  })

  it('keeps the previews it showed while new ones load', () => {
    const state = apply(
      started(),
      { type: 'cachedPage', generation: 1, rows: [row(30, 30, { snippet: 'Kept' })], uidValidity: 7 },
      server([row(30, 30, { snippet: '', previewPending: true })]),
    )
    expect(displayMessage(state.previews, state.rows[0])).toMatchObject({ snippet: 'Kept', previewPending: false })
  })
})
