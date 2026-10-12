/** Shared types and constants for the `message-list/` modules. */
import type { BulkTarget, Folder, MessageSummary, SpecialFolders } from '@/lib/api-types'

export interface MessageListProps {
  accountId: string
  folder: string | null
  selectedUid: number | null
  onSelectMessage: (message: MessageSummary) => void
  specialFolders?: SpecialFolders | null
  /** The full account-wide folder list (User Story 5's bulk "Move" destination picker,
   * research.md §8's same "pass the already-fetched list down, don't re-fetch" pattern
   * `copy-to-folder-dialog.tsx` uses) — `null`/`undefined`/empty is treated as "no
   * destinations available yet," which hides the bulk Move control entirely rather
   * than rendering a broken/empty picker. */
  folders?: Folder[] | null
  /** Called only when the message that was just archived/deleted was the one
   * currently selected — `nextMessage` is the sensible replacement selection (the
   * next-oldest remaining message, or `null` if the folder is now empty), so
   * `App.tsx` never strands the person on a dead "message not found" pane. */
  onMessageRemoved?: (nextMessage: MessageSummary | null) => void
  /** Called after any successful mark-read/unread, archive, delete, or undo — these
   * all can change a folder's unseen count or message membership, which `App.tsx`'s
   * shared `useFolders` call (and so the sidebar rail's unseen badges) has no other
   * way to learn about, since none of that lives in this component's own state. */
  onFoldersChanged?: () => void
  /** Fired whenever this component's own accumulated page list changes (fresh folder,
   * page loaded, load-more, row action) — lets `App.tsx` mirror the current ordering
   * without reaching into this component imperatively, purely so `message-view.tsx`'s
   * Previous/Next header buttons can step through it. */
  onMessagesChanged?: (messages: MessageSummary[]) => void
  /** Fired after this component's own row-level read/unread toggle succeeds, with the
   * message's new read state — `App.tsx` uses this (alongside `message-view.tsx`'s
   * "Mark unread" button) to keep its explicit-unread protection set in sync, so
   * auto-mark-read never overrides an unread state the person set on purpose,
   * regardless of which of the two mark-unread entry points they used. */
  onReadStateChanged?: (uid: number, read: boolean) => void
  /** Live updates have been disconnected for a while: say the list may be stale. */
  liveReconnecting?: boolean
}

/** Imperative escape hatch so `App.tsx` can keep this component's own accumulated
 * list in sync when a message is archived/deleted from `message-view.tsx`'s header
 * actions instead of from a row here — those two call sites both perform the
 * `moveMessage` call themselves, but only this component owns the paginated list
 * that needs to visually drop the moved message. */
export interface MessageListHandle {
  /** Removes `uid` from the accumulated list (if present) and returns the sensible
   * next selection (or `null` if the list is now empty) — mirrors the same logic
   * used for this component's own row-level archive/delete actions. */
  removeMessage: (uid: number) => MessageSummary | null
  /** Optimistically flags `uid` as read in the accumulated list (if present and not
   * already read) — `App.tsx` calls this after opening a message from
   * `message-view.tsx`'s Previous/Next (which bypasses this component's own row
   * click handler entirely), so the row's unread dot/bold clears without waiting on
   * a full refetch. */
  markRead: (uid: number) => void
  /** Mirrors `markRead` for the opposite direction — `App.tsx` calls this after
   * `message-view.tsx`'s "Mark unread" toolbar button succeeds, since that action
   * has no other way to reach this component's own accumulated list either. */
  markUnread: (uid: number) => void
  /** Applies live changes from `useLiveFolder` (specs/010) to the accumulated list,
   * keeping the scroll position (the browser's scroll anchoring holds the visible rows
   * in place when rows are inserted above them) and the selection. */
  applyLive: LiveListActions
}

/** The list mutations a live update can make. */
export interface LiveListActions {
  /** Puts new messages at the top, skipping any already listed. */
  insert: (rows: MessageSummary[]) => void
  /** Fills in previews of rows inserted with `previewPending`. */
  previews: (previews: Record<number, string>, uids: number[]) => void
  /** Drops rows (and their selection). */
  remove: (uids: number[]) => void
  /** Replaces rows' flags. */
  flags: (changes: { uid: number; flags: string[] }[]) => void
  /** Reloads the folder from its first page. */
  reload: () => void
}

export const PAGE_SIZE = 50

/** Above this many targets, a bulk move/delete gets a confirmation step first
 * (critique finding: up to `BULK_ACTION_MAX_TARGETS` could fire from one icon
 * click with no confirmation at all, unlike the comparable-stakes Empty Trash
 * flow). Mark read/unread and flag/unflag stay frictionless at any size — they're
 * trivially reversible, unlike a large move/delete whose undo can be unavailable
 * when the server lacks UIDPLUS. */
export const LARGE_BULK_ACTION_THRESHOLD = 20

/** Keyed by `${folder}:${uid}` (data-model.md's `MessageSelection`) — carries both
 * fields, not just `uid`, because search-across-folders results (and, in principle,
 * the normal accumulated list and a search view together) can hold colliding uids
 * that only differ by which folder they actually live in. Scoped to whatever is
 * currently rendered (loaded/paginated-in), never "every message in the folder"
 * (spec.md's Edge Cases) — see `visibleTargets` in `message-list.tsx` for what
 * "select all visible" actually iterates. */
export type MessageSelection = Map<string, BulkTarget>

/** User Story 5's five bulk actions — each maps to one `BulkActionRequest` shape
 * (`buildBulkRequest` in `helpers.ts`). `mark_read`/`mark_unread` and `flag`/`unflag`
 * are two pairs of `set_flags` requests rather than a single context-dependent toggle
 * (like the per-row Mark read/unread button uses) because a multi-message selection
 * can contain a mix of read and unread (or flagged/unflagged) messages with no single
 * "opposite" to toggle to. */
export type BulkActionKind = 'mark_read' | 'mark_unread' | 'flag' | 'unflag' | 'move' | 'delete'

/** The kind of a single-message move, which drives the undo banner's wording. */
export type MoveKind = 'archived' | 'unarchived' | 'deleted' | 'moved'

export interface PendingUndo {
  type: 'single'
  message: MessageSummary
  index: number
  kind: MoveKind
  /** The folder the message was moved *from* — needed so Undo can move it back.
   * Distinct from the `folder` prop when the action originated from a search result
   * whose message lived in a different folder than the one currently open. */
  sourceFolder: string
  destFolder: string
  /** The message's UID in `destFolder`, from `moveMessage`'s result — IMAP UIDs are
   * unique only within one mailbox, so `message.uid` (its UID back in the *original*
   * folder) no longer identifies anything reliable in `destFolder`. `null` when the
   * server didn't report a new UID (no UIDPLUS support) — Undo is unavailable in that
   * case (see `handleUndo`), since there's no reliable way to address the message. */
  uidInDestFolder: number | null
  /** True when this action originated from a rendered `SearchResult` row rather than
   * the normal accumulated folder list — Undo then restores into the search results
   * list instead of the accumulated one. */
  fromSearch: boolean
}

/** One successfully-restorable target of a bulk move/delete — captured at the moment
 * `applyBulkSuccess` removes it from whichever local list(s) rendered it, so Undo can
 * splice it back into the same position(s) rather than just appending it. Either index
 * (but never neither) is non-null: a bulk target removed from both `accumulated` and
 * `searchResultsList` (visible in both at once) carries both, and gets restored to
 * both. */
export interface BulkUndoItem {
  message: MessageSummary
  /** The folder this message lived in before the bulk action — same role as
   * `PendingUndo.sourceFolder`, tracked per-item because a bulk selection (especially
   * from an all-folders search) can span multiple source folders in one request. */
  sourceFolder: string
  /** This item's UID in `PendingBulkUndo.destFolder`, from the bulk response's
   * per-target `newUid` — never null for an item that made it into this array (see
   * `applyBulkSuccess`'s `unrestorableCount` split), mirroring `PendingUndo`'s
   * single-message contract. */
  uidInDestFolder: number
  accumulatedIndex: number | null
  searchIndex: number | null
}

/** Undo state for a bulk move/delete (User Story 5) — a plural sibling of
 * `PendingUndo` rather than a shared shape, since a bulk action can move messages that
 * span multiple source folders and multiple locally-rendered lists at once, none of
 * which the single-message case ever has to handle. */
export interface PendingBulkUndo {
  type: 'bulk'
  kind: 'bulk_moved' | 'bulk_deleted'
  destFolder: string
  /** Total number of targets the bulk request itself reported as successful — may
   * exceed `items.length` when some succeeded targets can't be restored (no UIDPLUS,
   * per `BulkUndoItem.uidInDestFolder`'s doc comment), so the banner can say "N moved,
   * M can't be undone" instead of silently undercounting what actually happened. */
  succeededCount: number
  items: BulkUndoItem[]
}

/** The single message the toolbar acts on when nothing is checked. */
export interface OpenMessage {
  message: MessageSummary
  rowFolder: string
  isSearchRow: boolean
}
