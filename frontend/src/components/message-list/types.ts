/** Shared types and constants for the `message-list/` modules. */
import type { ReactNode } from 'react'
import type { BulkTarget, Folder, MessageSummary, SpecialFolders } from '@eigenpost/api/types'
import type { ListRow } from './list-state'

export interface MessageListProps {
  accountId: string
  folder: string | null
  /** The open message's row key (`rowKey(folder, uid)`), or `null`. */
  selectedKey: string | null
  /** The row opened: its `folder` is the one the message lives in (a search result's
   * own, else the open folder), with that folder's `uidValidity`. */
  onSelectMessage: (row: ListRow) => void
  /** Reply, Reply all or Forward from a row's menu: the row has just been opened, and
   * compose starts once its message has loaded. */
  onComposeFrom?: (row: ListRow, mode: ComposeMode) => void
  /** The row a held J/K has reached: drawn as the open row and kept in
   * view until it opens. */
  highlightKey?: string | null
  specialFolders?: SpecialFolders | null
  /** The full account-wide folder list for the Move to pickers, passed down rather than
   * fetched again — `null`/`undefined`/empty is treated as "no
   * destinations available yet," which hides the bulk Move control entirely rather
   * than rendering a broken/empty picker. */
  folders?: Folder[] | null
  /** Called only when the message that was just archived/deleted was the one
   * currently selected — `nextMessage` is the sensible replacement selection (the
   * next-oldest remaining message, or `null` if the folder is now empty), so
   * `App.tsx` never strands the person on a dead "message not found" pane. */
  onMessageRemoved?: (next: ListRow | null) => void
  /** Called after any successful mark-read/unread, archive, delete, or undo — these
   * all can change a folder's unseen count or message membership, which `App.tsx`'s
   * shared `useFolders` call (and so the sidebar rail's unseen badges) has no other
   * way to learn about, since none of that lives in this component's own state. */
  onFoldersChanged?: () => void
  /** Fired whenever the rows shown change (the folder's loaded pages, or the search
   * results while a search is shown), each with the folder it lives in — so
   * `message-view.tsx`'s Previous/Next can step through the same order and open each
   * neighbour in its own folder. `showingSearch` says the rows are search results. */
  onMessagesChanged?: (rows: ListRow[], showingSearch: boolean, loading: boolean) => void
  /** Fired after this component's own row-level read/unread toggle succeeds, with the
   * message's new read state — `App.tsx` uses this (alongside `message-view.tsx`'s
   * "Mark unread" button) to keep its explicit-unread protection set in sync, so
   * auto-mark-read never overrides an unread state the person set on purpose,
   * regardless of which of the two mark-unread entry points they used. */
  onReadStateChanged?: (folder: string, uid: number, read: boolean) => void
  /** Live updates have been disconnected for a while: say the list may be stale. */
  liveReconnecting?: boolean
  /** Shown first in the header (the phone's menu button). */
  menuButton?: ReactNode
  /** At the end of the list's bar, whatever it shows: the right sheet's button. */
  endButton?: ReactNode
  /** Banners about this folder or account, shown under the list's bar. */
  notices?: ReactNode
  /** The number of ticked rows in the list shown, whenever it changes: the reading
   * pane drops the actions the selection bar owns. */
  onSelectionSizeChanged?: (size: number) => void
  /** List the folder as conversations: the setting is on and the folder is
   * not Drafts, Trash or Spam. Search results stay per message. */
  conversations?: boolean
  /** Every connected mailbox's address, lower-cased: shown as `me` among a
   * conversation's participants. */
  ownAddresses?: string[]
  /** A single row's drag began (its row) or ended (`null`), so the reading area can offer
   * to open it beside what is there. A drag of the ticked rows reports nothing. */
  onRowDrag?: (row: ListRow | null) => void
  /** Opens another folder: Refused from Spam, and Spam back from Refused. Without it the two are
   * plain links. */
  onSelectFolder?: (folder: string) => void
}

/** Imperative escape hatch so `App.tsx` can keep this component's own accumulated
 * list in sync when a message is archived/deleted from `message-view.tsx`'s header
 * actions instead of from a row here — those two call sites both perform the
 * `moveMessage` call themselves, but only this component owns the paginated list
 * that needs to visually drop the moved message. */
export interface MessageListHandle {
  /** Removes `folder:uid` from the folder list and the search results (where
   * present) and returns the row to open next in the list shown (or `null`) — the
   * same logic as this component's own row-level archive/delete actions. */
  removeMessage: (folder: string, uid: number) => ListRow | null
  /** Marks `folder:uid` read in both lists, so the row's unread dot clears without a
   * refetch after `App.tsx` auto-marks an opened message read. */
  markRead: (folder: string, uid: number) => void
  /** Mirrors `markRead` after `message-view.tsx`'s "Mark unread" succeeds. */
  markUnread: (folder: string, uid: number) => void
  /** Mirrors the reading pane's Flag/Unflag after it succeeds: adds and removes
   * `folder:uid`'s flags in both lists. */
  setFlags: (folder: string, uid: number, add: string[], remove: string[]) => void
  /** Mark all as read on `folder`, open or not: the sidebar's folder menu uses it, so the
   * rows shown follow. */
  markAllRead: (folder: Folder) => void
  /** A message drag is over `folder` in the sidebar: whether a drop there would act. */
  canDropOn: (folder: Folder) => boolean
  /** The drag dropped on `folder`: runs that folder's own action on what was dragged. */
  dropOn: (folder: string) => void
  /** An action outside the list (the reading pane) was refused with
   * `uid_validity_changed`: reload the folder's list (once per call), or with
   * `folder`, only if the list shows that folder; and the search results if shown. */
  uidValidityChanged: (folder?: string) => void
  /** The reading pane's Undo moved `folder:uid` back after `removeMessage` dropped it;
   * it is now `newUid` (the old one when `null`) in `folder`. Puts the row back where
   * it was removed from, while the list shows that folder (or the same search).
   * `opened` is the message as the pane opened it, for a row a live removal dropped
   * before `removeMessage` could keep it. */
  restoreMessage: (
    folder: string,
    uid: number,
    newUid: number | null,
    uidValidity?: number,
    opened?: MessageSummary,
  ) => void
  /** Reloads the folder from its first page if that page failed and no rows are
   * shown (the mail server came back); otherwise does nothing. */
  reloadIfFailed: () => void
  /** Focuses the search field (the `/` shortcut); nothing while no folder
   * is shown. */
  focusSearch: () => void
  /** Opens the filters (Shift + F); nothing while no folder is shown or offline. */
  openFilters: () => void
  /** After what had focus went away: Search mail, or on touch the list itself, so the on-screen
   * keyboard stays down. */
  focusAfterRemoval: () => void
  /** Focuses the open row, else the last focused one, else the first; false when the
   * list shows no rows. */
  focusList: () => boolean
  /** The E # U X shortcuts on `target`'s row, else the row that has
   * focus, through the row's own handlers (confirm delete and Undo apply). False when
   * there is no such row shown. */
  rowAction: (action: RowAction, target?: { folder: string; uid: number }) => boolean
  /** M with conversations ticked: Mute or Unmute them, as the selection bar does. False when no
   * conversation is ticked. */
  muteSelection: () => boolean
  /** The reading pane moved the conversation with these member keys away: drops its row
   * (kept for nothing; its Undo reloads the list) and returns the row to open next. */
  removeConversation: (memberKeys: string[]) => ListRow | null
  /** The reading pane changed the read or flag state of the conversation with these
   * member keys: its row follows. */
  conversationChanged: (memberKeys: string[], state: { unread?: boolean; flagged?: boolean }) => void
  /** Applies live changes from `useLiveFolder` to the accumulated list,
   * keeping the scroll position (the browser's scroll anchoring holds the visible rows
   * in place when rows are inserted above them) and the selection. */
  applyLive: LiveListActions
}

/** The list mutations a live update can make. */
export interface LiveListActions {
  /** Puts new messages at their sorted place, skipping any already listed.
   * `uidValidity` is the folder's from the fetch that returned them. */
  insert: (rows: MessageSummary[], uidValidity?: number) => void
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
 * — see `visibleTargets` in `message-list.tsx` for what
 * "select all visible" actually iterates. */
export type MessageSelection = Map<string, BulkTarget>

/** The five bulk actions — each maps to one `BulkActionRequest` shape
 * (`buildBulkRequest` in `helpers.ts`). `mark_read`/`mark_unread` and `flag`/`unflag`
 * are two pairs of `set_flags` requests rather than a single context-dependent toggle
 * (like the per-row Mark read/unread button uses) because a multi-message selection
 * can contain a mix of read and unread (or flagged/unflagged) messages with no single
 * "opposite" to toggle to. */
export type BulkActionKind =
  | 'mark_read'
  | 'mark_unread'
  | 'flag'
  | 'unflag'
  | 'move'
  | 'delete'
  | 'permanent_delete'
  | 'spam'
  | 'not_spam'

/** What a row's shortcut does: E archives (or unarchives in Archive), # deletes (for
 * good in Trash, after asking), U toggles read, X ticks, ! marks as spam (Not spam in Spam),
 * M mutes or unmutes a conversation. */
export type RowAction =
  | 'archive'
  | 'delete'
  | 'toggleRead'
  | 'toggleSelect'
  | 'spam'
  | 'toggleMute'
  | 'restore'
  | 'openWindow'
  | ComposeMode

/** Reply, Reply all or Forward started from a row: the message opens, then compose. */
export type ComposeMode = 'reply' | 'replyAll' | 'forward'

/** One thing a row's right-click menu or hover buttons can do. */
export interface RowMenuAction {
  id: 'openWindow' | 'reply' | 'replyAll' | 'forward' | 'read' | 'flag' | 'mute' | 'move' | 'archive' | 'restore' | 'spam' | 'filterLike' | 'select' | 'delete'
  label: string
  /** Items with the same group sit together; a separator falls between groups. */
  group: number
  /** Move to: a folder to pick instead of `run`. */
  submenu?: { id: string; label: string; run: () => void }[]
  /** The same icon as the action's toolbar button; the hover buttons show it alone. */
  icon: ReactNode
  run: () => void
  destructive?: boolean
  /** Shown disabled with this reason, for an action the account can't do here. */
  unavailableReason?: string
}

/** The kind of a single-message move, which drives the bottom message's wording.
 * `spam` and `not_spam` go through the bulk route's actions of that name. */
export type MoveKind = 'archived' | 'unarchived' | 'deleted' | 'moved' | 'spam' | 'not_spam'

export interface PendingUndo {
  type: 'single'
  message: MessageSummary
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
  /** `destFolder`'s UIDVALIDITY from the move response, sent with Undo. */
  destUidValidity?: number
  /** True when this action originated from a rendered `SearchResult` row rather than
   * the normal accumulated folder list — Undo then restores into the search results
   * list instead of the accumulated one. */
  fromSearch: boolean
}

/** One successfully-restorable target of a bulk move/delete — captured at the moment
 * `applyBulkSuccess` removes it from whichever local list(s) held it, so Undo puts it
 * back into the same list(s), at its sorted position. At least one of `inList` and
 * `inSearch` is true. */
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
  /** The destination's UIDVALIDITY from the bulk response, sent with Undo. */
  destUidValidity?: number
  /** Removed from the folder's list. */
  inList: boolean
  /** Removed from the search results. */
  inSearch: boolean
}

/** Undo state for a bulk move/delete — a plural sibling of
 * `PendingUndo` rather than a shared shape, since a bulk action can move messages that
 * span multiple source folders and multiple locally-rendered lists at once, none of
 * which the single-message case ever has to handle. */
export interface PendingBulkUndo {
  type: 'bulk'
  kind: 'bulk_moved' | 'bulk_deleted' | 'bulk_spam' | 'bulk_not_spam'
  destFolder: string
  /** Total number of targets the bulk request itself reported as successful — may
   * exceed `items.length` when some succeeded targets can't be restored (no UIDPLUS,
   * per `BulkUndoItem.uidInDestFolder`'s doc comment), so the message can say "N moved,
   * M can't be undone" instead of silently undercounting what actually happened. */
  succeededCount: number
  items: BulkUndoItem[]
}
