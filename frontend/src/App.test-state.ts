/** The App test files' mutable stand-ins: what the fake list and reading pane read and record,
 * and the signed-in user's saved preferences. No app imports, so the `vi.mock` factories can load
 * it while the app's own modules are still loading. */
import { vi, type Mock } from 'vitest'
import type { MessageListHandle } from '@/components/message-list'
import type { MessageViewHandle } from '@/components/message-view'
import type { MessageSummary, SearchResult } from '@eigenpost/api/types'

// The signed-in user's saved preferences; a test sets them with `savePreferences`.
export const prefs = {
  saved: {} as Record<string, unknown>,
  autoReply: { available: false } as Record<string, unknown>,
}

export function makeViewHandle(): { [K in keyof MessageViewHandle]: Mock<MessageViewHandle[K]> } {
  return {
    reply: vi.fn(),
    replyAll: vi.fn(),
    forward: vi.fn(),
    archive: vi.fn(),
    delete: vi.fn(),
    markUnread: vi.fn(),
    spam: vi.fn(),
    toggleMute: vi.fn(),
    nextMessage: vi.fn(),
    previousMessage: vi.fn(),
    toggleMessage: vi.fn(),
  }
}

export function deferred() {
  let resolve: () => void = () => {}
  const promise = new Promise<void>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

export function makeMessage(uid: number): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: 'Bob', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject: `message ${uid}`,
      date: '2026-01-01T00:00:00Z',
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: '',
    hasAttachments: false,
  }
}

export const messages = [makeMessage(1), makeMessage(2), makeMessage(3)]

function freshFakes() {
  return {
    fetchBody: vi.fn((accountId: string, _folder: string, uid: number) => Promise.resolve(`Body ${accountId} ${uid}`)),
    // Rows the fake list shows as search results instead of the folder's; null for none.
    searchResults: null as SearchResult[] | null,
    // The accountId of every MessageList render, in order.
    listAccountIds: [] as string[],
    // Calls of the fake list's `uidValidityChanged` (a reload).
    listReloads: 0,
    // The folder passed with each `uidValidityChanged` call (undefined: the open folder's).
    staleFolders: [] as (string | undefined)[],
    // Calls of the fake list's `restoreMessage` (the pane's Undo).
    restoredRows: [] as Parameters<MessageListHandle['restoreMessage']>[],
    // Calls of the fake list's `reloadIfFailed`.
    failedListReloads: 0,
    // Folders the fake list shows as not loaded yet, until "Rows arrive".
    slowFolders: new Map<string, 'loading' | 'stale'>(),
    // The fake list's `focusSearch`, `rowAction` and its Undo's action; the pane's handle.
    listFocusSearch: vi.fn(),
    listRowAction: vi.fn<MessageListHandle['rowAction']>(() => false),
    listUndo: vi.fn(),
    viewHandle: makeViewHandle(),
    // The reading pane's Delete resolves when the test calls `fakes.pendingMove.resolve()`.
    pendingMove: deferred(),
  }
}

/** What the fakes read and record; `resetFakes` starts every test from fresh ones. */
export const fakes = freshFakes()

export function resetFakes() {
  Object.assign(fakes, freshFakes())
}
