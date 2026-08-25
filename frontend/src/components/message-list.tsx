/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, this component accumulates pages
 * locally so "load more" appends rather than replaces.
 *
 * Each row also carries the message-actions plan's single-message actions (mark
 * read/unread, archive, delete-as-move-to-trash) as a hover/focus-revealed icon
 * cluster (contracts/rest-api.md's `PATCH .../flags` and `POST .../move`). Archive/
 * Delete only render when the account's `specialFolders.archive`/`.trash` resolves to
 * a real folder name (hidden, not disabled, when it doesn't) — `App.tsx` supplies
 * `specialFolders` from its one shared `useFolders` call, so this component never
 * re-derives that resolution itself. When the folder being *viewed* is itself the
 * Archive folder, the Archive action becomes Unarchive (move back to `INBOX`)
 * instead — archiving an already-archived message isn't a real action.
 *
 * The header's search input (`useMessageSearch`, debounced via `useDebouncedValue`,
 * `specs/006-search-and-folder-management-frontend`) searches either the open folder
 * or every folder (a scope toggle) and renders `SearchResult[]` through the exact same
 * row markup as the normal accumulated list — each row's action handlers use the
 * *result's own* folder (which may differ from the folder currently open) rather than
 * assuming every visible row lives in `folder`, since an all-folders search result can
 * belong to any folder.
 *
 * User Story 4's "Empty trash" (FR-014) lives in this header, not `folder-list.tsx`'s
 * sidebar rail or `message-view.tsx`'s per-message toolbar: it's a whole-folder action
 * that only makes sense while *viewing* Trash, and it needs to be reachable even with
 * no message currently open (unlike "Permanently delete," which acts on one already-
 * open message and so lives in `message-view.tsx`'s menu instead). This header already
 * carries the folder's name and is the one place always visible while Trash is open.
 */
import { forwardRef, useEffect, useImperativeHandle, useRef, useState, type ReactNode } from 'react'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
  SearchIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import { ApiError, BULK_ACTION_MAX_TARGETS, bulkMessageAction, emptyTrash, moveMessage, setMessageFlags } from '@/lib/api'
import { formatCompactTimestamp } from '@/lib/format-date'
import { useMessages, type MessageWindow } from '@/hooks/use-messages'
import { useMessageSearch } from '@/hooks/use-message-search'
import type {
  BulkActionRequest,
  BulkActionResultItem,
  BulkTarget,
  Folder,
  MessageSummary,
  SearchResult,
  SearchScope,
  SpecialFolders,
} from '@/lib/api-types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { cn } from '@/lib/utils'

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
}

const PAGE_SIZE = 50

/** Distinct-per-`ApiErrorCode` copy for the mark read/unread, archive, and delete
 * actions below — matches the same pattern already used for the list's own load
 * error state (and folder-list.tsx/message-view.tsx's equivalents). */
function describeActionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      case 'reauth_required':
        return 'Please sign in again to continue.'
      case 'not_found':
        return 'Message not found — it may have already been moved.'
      default:
        return err.message || 'Something went wrong performing that action.'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong performing that action.'
}

/** Distinct-per-`ApiErrorCode` copy for a failed search request. */
function describeSearchError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      case 'reauth_required':
        return 'Please sign in again to search your messages.'
      case 'unsupported_extension':
        return 'Search is not supported by this mail server.'
      default:
        return err.message || 'Something went wrong searching your messages.'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong searching your messages.'
}

/** Keyed by `${folder}:${uid}` (data-model.md's `MessageSelection`) — carries both
 * fields, not just `uid`, because search-across-folders results (and, in principle,
 * the normal accumulated list and a search view together) can hold colliding uids
 * that only differ by which folder they actually live in. Scoped to whatever is
 * currently rendered (loaded/paginated-in), never "every message in the folder"
 * (spec.md's Edge Cases) — see `visibleTargets` below for what "select all visible"
 * actually iterates. */
type MessageSelection = Map<string, BulkTarget>

/** User Story 5's five bulk actions — each maps to one `BulkActionRequest` shape
 * (`buildBulkRequest` below). `mark_read`/`mark_unread` and `flag`/`unflag` are two
 * pairs of `set_flags` requests rather than a single context-dependent toggle (like the
 * per-row Mark read/unread button uses) because a multi-message selection can contain
 * a mix of read and unread (or flagged/unflagged) messages with no single "opposite"
 * to toggle to. */
type BulkActionKind = 'mark_read' | 'mark_unread' | 'flag' | 'unflag' | 'move' | 'delete'

function buildBulkRequest(kind: BulkActionKind, targets: BulkTarget[], destFolder?: string): BulkActionRequest {
  switch (kind) {
    case 'mark_read':
      return { action: 'set_flags', targets, add: ['\\Seen'], remove: [] }
    case 'mark_unread':
      return { action: 'set_flags', targets, add: [], remove: ['\\Seen'] }
    case 'flag':
      return { action: 'set_flags', targets, add: ['\\Flagged'], remove: [] }
    case 'unflag':
      return { action: 'set_flags', targets, add: [], remove: ['\\Flagged'] }
    case 'move':
      return { action: 'move', targets, destFolder: destFolder ?? '' }
    case 'delete':
      return { action: 'delete', targets }
  }
}

interface PendingUndo {
  message: MessageSummary
  index: number
  kind: 'archived' | 'unarchived' | 'deleted'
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

export const MessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    accountId,
    folder,
    selectedUid,
    onSelectMessage,
    specialFolders,
    folders,
    onMessageRemoved,
    onFoldersChanged,
    onMessagesChanged,
    onReadStateChanged,
  },
  ref,
) {
  const [win, setWin] = useState<MessageWindow>({ limit: PAGE_SIZE })
  const [accumulated, setAccumulated] = useState<MessageSummary[]>([])
  // A page shorter than PAGE_SIZE means the folder has no more messages before it —
  // the API returns a flat list with no total/hasMore field, so this is the only
  // signal available. Reset to true on every folder change (a fresh folder always
  // starts assuming there's at least one page to load).
  const [hasMore, setHasMore] = useState(true)
  const isLoadMoreRef = useRef(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [undo, setUndo] = useState<PendingUndo | null>(null)

  const [searchQuery, setSearchQuery] = useState('')
  const [searchScope, setSearchScope] = useState<SearchScope>('folder')
  const [searchResultsList, setSearchResultsList] = useState<SearchResult[]>([])

  const [emptyTrashOpen, setEmptyTrashOpen] = useState(false)
  const [emptyTrashPending, setEmptyTrashPending] = useState(false)
  const [emptyTrashError, setEmptyTrashError] = useState<string | null>(null)

  // User Story 5 (bulk actions) — see `MessageSelection`'s own doc comment for the
  // keying rule. `bulkMoveDest` is the Move `Select`'s own controlled value, reset
  // after every bulk attempt so a repeat Move always starts from the placeholder
  // rather than silently reusing the last destination. `bulkError` covers both the
  // client-side batch-cap guard (FR-019) and any thrown request failure; `bulkFailures`
  // holds the last request's per-target failures (FR-018) — populated independently of
  // `bulkError` since a bulk request can resolve `200 OK` with individual failures
  // rather than throwing at all.
  const [selection, setSelection] = useState<MessageSelection>(new Map())
  const [bulkPending, setBulkPending] = useState(false)
  const [bulkMoveDest, setBulkMoveDest] = useState('')
  const [bulkError, setBulkError] = useState<string | null>(null)
  const [bulkFailures, setBulkFailures] = useState<BulkActionResultItem[]>([])

  // Reset accumulated pages, the fetch window, and any active search whenever the
  // folder changes — none of this view-scoped state should survive a folder switch.
  useEffect(() => {
    isLoadMoreRef.current = false
    setWin({ limit: PAGE_SIZE })
    setAccumulated([])
    setHasMore(true)
    setActionError(null)
    setUndo(null)
    setSearchQuery('')
    setSearchScope('folder')
    setEmptyTrashOpen(false)
    setEmptyTrashPending(false)
    setEmptyTrashError(null)
    // Selection is scoped to messages currently rendered — a fresh folder invalidates
    // every previously-selected row (data-model.md's "cleared on folder navigation").
    setSelection(new Map())
    setBulkError(null)
    setBulkFailures([])
  }, [folder])

  const { data, error, loading } = useMessages(accountId, folder, win)
  const {
    hasActiveSearch,
    results: searchResultsData,
    error: searchError,
    loading: searchLoading,
  } = useMessageSearch(accountId, searchQuery, searchScope, folder)

  // Mirrors the hook's latest results into locally-owned state so row actions
  // (mark read/unread, archive, delete) can update it optimistically the same way
  // `accumulated` is updated for the normal folder view — the hook itself only ever
  // reflects the *last fetched* response.
  useEffect(() => {
    setSearchResultsList(searchResultsData)
  }, [searchResultsData])

  // Mirrors `accumulated` out to `App.tsx` (via a `setState` prop, referentially
  // stable — safe to omit from the deps below) purely so `message-view.tsx`'s
  // Previous/Next header buttons can step through the same ordering this list
  // renders, without `App.tsx` reaching into this component imperatively for it.
  useEffect(() => {
    onMessagesChanged?.(accumulated)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accumulated])

  useEffect(() => {
    if (data === null) return
    if (isLoadMoreRef.current) {
      setAccumulated((prev) => [...prev, ...data])
    } else {
      setAccumulated(data)
    }
    setHasMore(data.length >= PAGE_SIZE)
    isLoadMoreRef.current = false
  }, [data])

  function handleLoadMore() {
    if (accumulated.length === 0) return
    const oldestUid = Math.min(...accumulated.map((m) => m.uid))
    isLoadMoreRef.current = true
    setWin({ limit: PAGE_SIZE, before: oldestUid })
  }

  /** Shared by the row actions below and the imperative handle: removes `uid` from
   * `accumulated`, returning the next sensible message to select (the following row,
   * falling back to the preceding one, or `null` once the list is empty). Reads/writes
   * `accumulated` synchronously (rather than via a functional `setState` updater) so
   * the returned "next" value is always accurate to the caller immediately, without
   * depending on when React happens to flush the update. */
  function removeFromList(uid: number): MessageSummary | null {
    const index = accumulated.findIndex((m) => m.uid === uid)
    if (index === -1) return null
    const remaining = [...accumulated.slice(0, index), ...accumulated.slice(index + 1)]
    setAccumulated(remaining)
    return remaining[index] ?? remaining[index - 1] ?? null
  }

  function markReadInList(uid: number) {
    setAccumulated((prev) =>
      prev.map((m) => (m.uid === uid && !m.flags.includes('\\Seen') ? { ...m, flags: [...m.flags, '\\Seen'] } : m)),
    )
  }

  function markUnreadInList(uid: number) {
    setAccumulated((prev) =>
      prev.map((m) => (m.uid === uid ? { ...m, flags: m.flags.filter((f) => f !== '\\Seen') } : m)),
    )
  }

  // No deps array: `removeFromList`/`markReadInList`/`markUnreadInList` close over
  // `accumulated` and are redefined every render anyway (plain functions, not
  // `useCallback`), so memoizing the handle itself would just mean tracking that same
  // dependency by hand here too.
  useImperativeHandle(ref, () => ({
    removeMessage: removeFromList,
    markRead: markReadInList,
    markUnread: markUnreadInList,
  }))

  /** Toggles read/unread for `message`, which lives in `messageFolder` — the
   * currently-open `folder` prop for a normal row, or the result's own `folder` field
   * for a search-result row (`isSearchRow`), since those can differ. */
  async function handleToggleRead(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.MouseEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    const isUnread = !message.flags.includes('\\Seen')
    try {
      if (isUnread) {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Seen'], [])
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Seen'])
      }
      setActionError(null)
      if (isSearchRow) {
        setSearchResultsList((prev) =>
          prev.map((r) =>
            r.folder === messageFolder && r.message.uid === message.uid
              ? {
                  ...r,
                  message: {
                    ...r.message,
                    flags: isUnread
                      ? [...r.message.flags, '\\Seen']
                      : r.message.flags.filter((f) => f !== '\\Seen'),
                  },
                }
              : r,
          ),
        )
      } else {
        setAccumulated((prev) =>
          prev.map((m) =>
            m.uid === message.uid
              ? {
                  ...m,
                  flags: isUnread ? [...m.flags, '\\Seen'] : m.flags.filter((f) => f !== '\\Seen'),
                }
              : m,
          ),
        )
      }
      // `isUnread` is the *pre*-toggle state, so the row is now the opposite — tell
      // `App.tsx` which way this went so it can keep its explicit-unread protection
      // set in sync with this row toggle too, not just `message-view.tsx`'s button.
      onReadStateChanged?.(message.uid, isUnread)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Moves `message` (living in `messageFolder`) to `destFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead` above. */
  async function handleMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: 'archived' | 'unarchived' | 'deleted',
    isSearchRow: boolean,
    event: React.MouseEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    const index = isSearchRow
      ? searchResultsList.findIndex((r) => r.folder === messageFolder && r.message.uid === message.uid)
      : accumulated.findIndex((m) => m.uid === message.uid)
    try {
      const { newUid } = await moveMessage(accountId, messageFolder, message.uid, destFolder)
      setActionError(null)
      if (isSearchRow) {
        setSearchResultsList((prev) =>
          prev.filter((r) => !(r.folder === messageFolder && r.message.uid === message.uid)),
        )
      } else {
        const next = removeFromList(message.uid)
        if (message.uid === selectedUid) {
          onMessageRemoved?.(next)
        }
      }
      setUndo({ message, index, kind, sourceFolder: messageFolder, destFolder, uidInDestFolder: newUid, fromSearch: isSearchRow })
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  async function handleUndo() {
    // uidInDestFolder is required, not just undo itself: without a UID the server
    // actually confirmed for this message in destFolder, there is no reliable target
    // to move back — moving undo.message.uid would address whatever message now
    // happens to hold that UID number in destFolder, which is not necessarily (or
    // even likely) the same message.
    if (!undo || undo.uidInDestFolder === null) return
    try {
      const { newUid } = await moveMessage(accountId, undo.destFolder, undo.uidInDestFolder, undo.sourceFolder)
      setActionError(null)
      // The restored message gets yet another new UID back in `sourceFolder` (moving
      // it back is still a move) — reflect that rather than resurrecting the stale
      // pre-move UID, which would desync this row from what's really in the mailbox.
      const restoredMessage = newUid !== null ? { ...undo.message, uid: newUid } : undo.message
      if (undo.fromSearch) {
        setSearchResultsList((prev) => [...prev, { folder: undo.sourceFolder, message: restoredMessage }])
      } else {
        setAccumulated((prev) => {
          const restored = [...prev]
          restored.splice(Math.min(undo.index, restored.length), 0, restoredMessage)
          return restored
        })
      }
      setUndo(null)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Empties Trash entirely (FR-014) — distinct from every other action here, which
   * only ever removes/relocates one message. On success the accumulated list is
   * cleared locally (the folder really is now empty) rather than waiting on a
   * refetch, matching this component's existing "update local state immediately on a
   * confirmed server success" pattern for every other action. */
  async function handleEmptyTrashConfirm() {
    if (folder === null) return
    setEmptyTrashPending(true)
    setEmptyTrashError(null)
    try {
      await emptyTrash(accountId)
      setEmptyTrashOpen(false)
      setAccumulated([])
      setHasMore(false)
      if (selectedUid !== null) {
        onMessageRemoved?.(null)
      }
      onFoldersChanged?.()
    } catch (err) {
      setEmptyTrashError(describeActionError(err))
    } finally {
      setEmptyTrashPending(false)
    }
  }

  function handleEmptyTrashOpenChange(nextOpen: boolean) {
    setEmptyTrashOpen(nextOpen)
    if (!nextOpen) {
      setEmptyTrashError(null)
    }
  }

  function toggleSelected(rowFolder: string, uid: number) {
    const key = `${rowFolder}:${uid}`
    setSelection((prev) => {
      const next = new Map(prev)
      if (next.has(key)) {
        next.delete(key)
      } else {
        next.set(key, { folder: rowFolder, uid })
      }
      return next
    })
  }

  function handleClearSelection() {
    setSelection(new Map())
    setBulkError(null)
    setBulkFailures([])
  }

  /** Applies a bulk request's *successful* per-target results to whichever of
   * `accumulated`/`searchResultsList` currently holds each affected message —
   * mirrors `handleToggleRead`/`handleMove`'s "update local state immediately on a
   * confirmed server success" pattern, just across every succeeded target at once
   * instead of one message. Failed targets are left completely untouched in both
   * lists (their rows keep whatever state they already had) — only `bulkFailures`
   * reflects them, per FR-018. */
  function applyBulkSuccess(kind: BulkActionKind, succeeded: BulkActionResultItem[], currentFolder: string) {
    if (succeeded.length === 0) return
    const successKeys = new Set(succeeded.map((r) => `${r.folder}:${r.uid}`))

    if (kind === 'move' || kind === 'delete') {
      let selectedWasRemoved = false
      let nextSelection: MessageSummary | null = null
      const remaining = accumulated.filter((m, index) => {
        const match = successKeys.has(`${currentFolder}:${m.uid}`)
        if (match && m.uid === selectedUid) {
          selectedWasRemoved = true
          nextSelection = accumulated[index + 1] ?? accumulated[index - 1] ?? null
        }
        return !match
      })
      setAccumulated(remaining)
      setSearchResultsList((prev) => prev.filter((r) => !successKeys.has(`${r.folder}:${r.message.uid}`)))
      if (selectedWasRemoved) {
        onMessageRemoved?.(nextSelection)
      }
      return
    }

    // The four `set_flags`-derived kinds: apply the same add/remove pair every
    // successful target got, to every row (in either list) that target names.
    const addFlag = kind === 'mark_read' ? '\\Seen' : kind === 'flag' ? '\\Flagged' : null
    const removeFlag = kind === 'mark_unread' ? '\\Seen' : kind === 'unflag' ? '\\Flagged' : null
    const applyFlags = (flags: string[]) => {
      let next = flags
      if (removeFlag) next = next.filter((f) => f !== removeFlag)
      if (addFlag && !next.includes(addFlag)) next = [...next, addFlag]
      return next
    }
    setAccumulated((prev) =>
      prev.map((m) => (successKeys.has(`${currentFolder}:${m.uid}`) ? { ...m, flags: applyFlags(m.flags) } : m)),
    )
    setSearchResultsList((prev) =>
      prev.map((r) =>
        successKeys.has(`${r.folder}:${r.message.uid}`)
          ? { ...r, message: { ...r.message, flags: applyFlags(r.message.flags) } }
          : r,
      ),
    )
    if (kind === 'mark_read' || kind === 'mark_unread') {
      // Same reasoning as `handleToggleRead`'s own call: keeps `App.tsx`'s
      // explicit-unread protection set in sync with every row this bulk action
      // actually changed in the currently-open folder (a search result belonging to a
      // different folder doesn't affect this folder's own unread bookkeeping).
      succeeded.forEach((r) => {
        if (r.folder === currentFolder) onReadStateChanged?.(r.uid, kind === 'mark_read')
      })
    }
  }

  /** Runs one bulk action against the whole current selection (FR-017). Enforces the
   * client-side batch-cap guard (FR-019, research.md §5) BEFORE ever calling
   * `bulkMessageAction` — the server's own `400 batch_too_large` stays as a
   * defense-in-depth fallback the `catch` below still handles cleanly, but the normal
   * path never reaches it. On a fully-successful response the selection clears
   * (FR-017); on any per-target failure it's left alone so the person can see exactly
   * what failed and retry without having to re-select everything (FR-018). */
  async function handleBulkAction(kind: BulkActionKind, destFolder?: string) {
    if (folder === null) return
    const targets = Array.from(selection.values())
    if (targets.length === 0) return
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      setBulkError(
        `You can act on up to ${BULK_ACTION_MAX_TARGETS} messages at once — ${targets.length} are currently selected. Narrow your selection and try again.`,
      )
      return
    }
    setBulkError(null)
    setBulkFailures([])
    setBulkPending(true)
    try {
      const request = buildBulkRequest(kind, targets, destFolder)
      const { results } = await bulkMessageAction(accountId, request)
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      applyBulkSuccess(kind, succeeded, folder)
      setBulkFailures(failed)
      if (failed.length === 0) {
        setSelection(new Map())
      }
      if (succeeded.length > 0) {
        onFoldersChanged?.()
      }
    } catch (err) {
      setBulkError(describeActionError(err))
    } finally {
      setBulkPending(false)
      setBulkMoveDest('')
    }
  }

  /** Shared row markup for both the normal accumulated folder list and rendered
   * `SearchResult`s — `rowFolder` is the folder this particular message actually
   * lives in (always `folder` for a normal row, but the result's own folder for a
   * search row, which can differ from `folder`), so every action handler below acts
   * on the right mailbox regardless of which list produced the row. `folderLabel`,
   * when provided, renders a small badge naming the source folder (only meaningful
   * for an all-folders search). */
  function renderMessageRow(
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    folderLabel: string | undefined,
  ) {
    const isSelected = message.uid === selectedUid
    const isUnread = !message.flags.includes('\\Seen')
    const from = message.envelope.from[0] ?? '(unknown sender)'
    const dateLabel = formatCompactTimestamp(message.envelope.date)
    const subjectLabel = message.envelope.subject || '(no subject)'
    const isChecked = selection.has(`${rowFolder}:${message.uid}`)
    return (
      <li key={isSearchRow ? `${rowFolder}:${message.uid}` : message.uid} className="group relative flex items-center gap-1 pl-2">
        <Checkbox
          checked={isChecked}
          onCheckedChange={() => toggleSelected(rowFolder, message.uid)}
          aria-label={`Select message from ${from}: ${subjectLabel}`}
          className="shrink-0"
        />
        <button
          type="button"
          onClick={() => onSelectMessage(message)}
          aria-current={isSelected ? 'true' : undefined}
          className={cn(
            'flex min-w-0 flex-1 flex-col items-start gap-0.5 rounded-lg px-2 py-1.5 text-left text-sm transition-colors hover:bg-muted',
            isSelected && 'bg-muted',
          )}
        >
          <span className="flex w-full items-center gap-1.5">
            {isUnread && (
              <span
                aria-label="unread"
                className="inline-block size-2 shrink-0 rounded-full bg-primary"
              />
            )}
            <span className={cn('min-w-0 flex-1 truncate', isUnread && 'font-semibold')}>
              {message.envelope.subject || '(no subject)'}
            </span>
            {folderLabel && (
              <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground transition-opacity group-hover:opacity-0 group-focus-within:opacity-0">
                {folderLabel}
              </span>
            )}
            <span className="shrink-0 text-xs tabular-nums text-muted-foreground transition-opacity group-hover:opacity-0 group-focus-within:opacity-0">
              {dateLabel}
            </span>
          </span>
          <span className="w-full min-w-0 truncate text-xs text-muted-foreground">{from}</span>
        </button>
        <div className="absolute top-1.5 right-1.5 flex items-center gap-1 rounded-md border border-border/50 bg-popover p-1 text-popover-foreground shadow-sm ring-1 ring-foreground/10 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
          <button
            type="button"
            aria-label={isUnread ? 'Mark as read' : 'Mark as unread'}
            onClick={(event) => void handleToggleRead(message, rowFolder, isSearchRow, event)}
            className="rounded p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
          >
            {isUnread ? <MailOpenIcon className="size-3.5" /> : <MailIcon className="size-3.5" />}
          </button>
          {specialFolders?.archive && rowFolder === specialFolders.archive ? (
            <button
              type="button"
              aria-label="Unarchive"
              onClick={(event) => void handleMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow, event)}
              className="rounded p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              <ArchiveRestoreIcon className="size-3.5" />
            </button>
          ) : (
            specialFolders?.archive && (
              <button
                type="button"
                aria-label="Archive"
                onClick={(event) =>
                  void handleMove(message, rowFolder, specialFolders.archive as string, 'archived', isSearchRow, event)
                }
                className="rounded p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
              >
                <ArchiveIcon className="size-3.5" />
              </button>
            )
          )}
          {specialFolders?.trash && (
            <button
              type="button"
              aria-label="Delete"
              onClick={(event) =>
                void handleMove(message, rowFolder, specialFolders.trash as string, 'deleted', isSearchRow, event)
              }
              className="rounded p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              <Trash2Icon className="size-3.5" />
            </button>
          )}
        </div>
      </li>
    )
  }

  // The rail is icon-only now (folder-list.tsx) — this header is the only place the
  // selected folder's actual name is visible outside a tooltip.
  const trimmedSearchQuery = searchQuery.trim()
  const isViewingTrash = folder !== null && specialFolders?.trash === folder

  // "Select all visible" (FR-016) means exactly what's currently rendered — the
  // accumulated folder list, or the search results list when a search is actually
  // showing (not just debouncing/loading) — never every message the folder actually
  // holds (spec.md's Edge Cases). `hasActiveSearch` alone isn't enough here: while a
  // search errored or hasn't resolved its first page yet, `searchResultsList` may
  // still hold a prior query's stale rows that the `body` switch above no longer
  // renders as the "search" branch's success case, so mirror that same distinction.
  const isShowingSearchResults = hasActiveSearch && !searchError
  const visibleTargets: BulkTarget[] =
    folder === null
      ? []
      : isShowingSearchResults
        ? searchResultsList.map((r) => ({ folder: r.folder, uid: r.message.uid }))
        : accumulated.map((m) => ({ folder, uid: m.uid }))
  const visibleKeys = visibleTargets.map((t) => `${t.folder}:${t.uid}`)
  const selectedVisibleCount = visibleKeys.filter((key) => selection.has(key)).length
  const allVisibleSelected = visibleKeys.length > 0 && selectedVisibleCount === visibleKeys.length
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected

  function handleToggleSelectAllVisible() {
    setSelection((prev) => {
      const next = new Map(prev)
      if (allVisibleSelected) {
        visibleTargets.forEach((t) => next.delete(`${t.folder}:${t.uid}`))
      } else {
        visibleTargets.forEach((t) => next.set(`${t.folder}:${t.uid}`, t))
      }
      return next
    })
  }

  /** Best-effort label for a bulk-failure item (FR-018's "identify which specific
   * messages failed" — a bare `folder:uid` pair means nothing to a person). Looks the
   * message up in whichever local list still has it; a message removed from view by
   * some other means before this render falls back to the raw address. */
  function findMessageLabel(targetFolder: string, uid: number): string {
    const fromAccumulated = targetFolder === folder ? accumulated.find((m) => m.uid === uid) : undefined
    if (fromAccumulated) return fromAccumulated.envelope.subject || '(no subject)'
    const fromSearch = searchResultsList.find((r) => r.folder === targetFolder && r.message.uid === uid)
    if (fromSearch) return fromSearch.message.envelope.subject || '(no subject)'
    return `${targetFolder} #${uid}`
  }

  const moveDestinations = (folders ?? []).filter((candidate) => candidate.name !== folder)

  const selectionBar = folder !== null && visibleTargets.length > 0 && (
    <div className="flex flex-wrap items-center gap-2 border-b bg-muted/40 px-3 py-1.5 text-xs">
      <Checkbox
        checked={allVisibleSelected}
        indeterminate={someVisibleSelected}
        onCheckedChange={handleToggleSelectAllVisible}
        aria-label={allVisibleSelected ? 'Deselect all visible messages' : 'Select all visible messages'}
      />
      {selection.size === 0 ? (
        <span className="text-muted-foreground">Select messages</span>
      ) : (
        <>
          <span className="font-medium">
            {selection.size} selected{bulkPending && ' — applying…'}
          </span>
          <div className="flex flex-wrap items-center gap-1">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={bulkPending}
              onClick={() => void handleBulkAction('mark_read')}
            >
              <MailOpenIcon />
              Mark read
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={bulkPending}
              onClick={() => void handleBulkAction('mark_unread')}
            >
              <MailIcon />
              Mark unread
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={bulkPending}
              onClick={() => void handleBulkAction('flag')}
            >
              <FlagIcon />
              Flag
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={bulkPending}
              onClick={() => void handleBulkAction('unflag')}
            >
              <FlagOffIcon />
              Unflag
            </Button>
            {moveDestinations.length > 0 && (
              <Select
                value={bulkMoveDest}
                onValueChange={(value) => {
                  if (!value) return
                  setBulkMoveDest(value)
                  void handleBulkAction('move', value)
                }}
                disabled={bulkPending}
              >
                <SelectTrigger size="sm" aria-label="Move to folder" className="h-6 text-xs">
                  <FolderInputIcon className="size-3.5" />
                  <SelectValue placeholder="Move to…" />
                </SelectTrigger>
                <SelectContent>
                  {moveDestinations.map((candidate) => (
                    <SelectItem key={candidate.name} value={candidate.name}>
                      {candidate.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            {specialFolders?.trash && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="text-muted-foreground hover:text-destructive"
                disabled={bulkPending}
                onClick={() => void handleBulkAction('delete')}
              >
                <Trash2Icon />
                Delete selected
              </Button>
            )}
          </div>
          <Button type="button" variant="ghost" size="xs" className="ml-auto" onClick={handleClearSelection}>
            Clear
          </Button>
        </>
      )}
    </div>
  )

  const header = folder !== null && (
    <div className="flex flex-col gap-2 border-b p-3">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-sm font-semibold">{folder}</h2>
        {isViewingTrash && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className="text-muted-foreground hover:text-destructive"
            onClick={() => setEmptyTrashOpen(true)}
          >
            <Trash2Icon />
            Empty trash
          </Button>
        )}
      </div>
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          type="search"
          placeholder="Search mail"
          value={searchQuery}
          onChange={(event) => setSearchQuery(event.target.value)}
          className="pr-7 pl-8"
          aria-label="Search mail"
        />
        {searchQuery !== '' && (
          <button
            type="button"
            aria-label="Clear search"
            onClick={() => setSearchQuery('')}
            className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
          >
            <XIcon className="size-4" />
          </button>
        )}
      </div>
      {trimmedSearchQuery !== '' && (
        <div className="flex items-center gap-2">
          <Switch
            id="search-scope-toggle"
            size="sm"
            checked={searchScope === 'all_folders'}
            onCheckedChange={(checked) => setSearchScope(checked ? 'all_folders' : 'folder')}
          />
          <Label htmlFor="search-scope-toggle" className="text-xs font-normal text-muted-foreground">
            Search all folders
          </Label>
        </div>
      )}
    </div>
  )

  let body: ReactNode
  if (folder === null) {
    body = <div className="p-3 text-sm text-muted-foreground">Select a folder</div>
  } else if (hasActiveSearch) {
    if (searchError) {
      body = (
        <div className="p-3 text-sm text-destructive" role="alert">
          {describeSearchError(searchError)}
        </div>
      )
    } else if (searchLoading && searchResultsList.length === 0) {
      body = (
        <div className="flex flex-col gap-1 p-2" role="status">
          <span className="sr-only">Searching…</span>
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="flex flex-col gap-1.5 rounded-lg px-2.5 py-1.5">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-3 w-1/2" />
              <Skeleton className="h-3 w-1/3" />
            </div>
          ))}
        </div>
      )
    } else if (searchResultsList.length === 0) {
      body = (
        <div className="p-3 text-sm text-muted-foreground">No messages match &quot;{trimmedSearchQuery}&quot;</div>
      )
    } else {
      body = (
        <div className="flex flex-col">
          <ul className="flex flex-col" aria-label="Search results">
            {searchResultsList.map((result) =>
              renderMessageRow(
                result.message,
                result.folder,
                true,
                searchScope === 'all_folders' ? result.folder : undefined,
              ),
            )}
          </ul>
        </div>
      )
    }
  } else if (error) {
    const code = error instanceof ApiError ? error.code : undefined
    let message = 'Something went wrong loading messages.'
    if (code === 'imap_unavailable') {
      message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
    } else if (code === 'reauth_required') {
      message = 'Please sign in again to view your messages.'
    } else if (code === 'not_found') {
      message = 'Folder not found.'
    }
    body = (
      <div className="p-3 text-sm text-destructive" role="alert">
        {message}
      </div>
    )
  } else if (loading && accumulated.length === 0) {
    body = (
      <div className="flex flex-col gap-1 p-2" role="status">
        <span className="sr-only">Loading messages…</span>
        {Array.from({ length: 8 }).map((_, i) => (
          <div key={i} className="flex flex-col gap-1.5 rounded-lg px-2.5 py-1.5">
            <Skeleton className="h-4 w-3/4" />
            <Skeleton className="h-3 w-1/2" />
            <Skeleton className="h-3 w-1/3" />
          </div>
        ))}
      </div>
    )
  } else if (accumulated.length === 0) {
    body = <div className="p-3 text-sm text-muted-foreground">No messages in this folder</div>
  } else {
    body = (
      <div className="flex flex-col">
        <ul className="flex flex-col" aria-label="Messages">
          {accumulated.map((message) => renderMessageRow(message, folder, false, undefined))}
        </ul>
        {hasMore && (
          <div className="p-2">
            <Button type="button" variant="outline" size="sm" onClick={handleLoadMore} disabled={loading}>
              {loading ? 'Loading…' : 'Load more'}
            </Button>
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="flex h-full flex-col">
      {header}
      {actionError && (
        <div role="alert" className="p-2 text-xs text-destructive">
          {actionError}
        </div>
      )}
      {undo && (
        <div className="flex items-center justify-between gap-2 border-b bg-muted/50 p-2 text-xs">
          <span>
            {undo.kind === 'archived'
              ? 'Message archived.'
              : undo.kind === 'unarchived'
                ? 'Message moved to Inbox.'
                : 'Message moved to trash.'}
          </span>
          {/* No reliable UID to move back with (server lacks UIDPLUS) — omit Undo
              rather than offer a button that can't work correctly. */}
          {undo.uidInDestFolder !== null && (
            <Button type="button" variant="outline" size="xs" onClick={() => void handleUndo()}>
              Undo
            </Button>
          )}
        </div>
      )}
      {bulkError && (
        <div role="alert" className="p-2 text-xs text-destructive">
          {bulkError}
        </div>
      )}
      {bulkFailures.length > 0 && (
        <div role="alert" className="flex flex-col gap-1 border-b bg-destructive/10 p-2 text-xs text-destructive">
          <div className="flex items-center justify-between gap-2">
            <span className="font-medium">
              {bulkFailures.length} of {selection.size} selected messages couldn&apos;t be updated:
            </span>
            <button
              type="button"
              onClick={() => setBulkFailures([])}
              className="shrink-0 text-destructive/80 hover:text-destructive"
            >
              Dismiss
            </button>
          </div>
          <ul className="flex flex-col gap-0.5">
            {bulkFailures.map((failure) => (
              <li key={`${failure.folder}:${failure.uid}`} className="truncate">
                {findMessageLabel(failure.folder, failure.uid)} — {failure.error}
              </li>
            ))}
          </ul>
        </div>
      )}
      {selectionBar}
      <div className="min-h-0 flex-1 overflow-y-auto">{body}</div>

      <AlertDialog open={emptyTrashOpen} onOpenChange={handleEmptyTrashOpenChange}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Empty trash?</AlertDialogTitle>
            <AlertDialogDescription>
              Every message in Trash is permanently deleted. This cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {emptyTrashError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {emptyTrashError}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={emptyTrashPending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={emptyTrashPending}
              onClick={() => void handleEmptyTrashConfirm()}
            >
              {emptyTrashPending ? 'Emptying…' : 'Empty trash'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
})
