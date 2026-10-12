/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, this component accumulates pages
 * locally so "load more" appends rather than replaces.
 *
 * Message actions (mark read/unread, flag/unflag, archive, move, delete-as-move-to-
 * trash) live in one compact, icon-only toolbar folded into the header's own title
 * row (`toolbar` below, rendered inline next to the folder name/Empty Trash) rather
 * than a separate stacked band — an Outlook-style unification of what used to be two
 * separate surfaces (per-row hover icons plus a bulk selection bar). Clicking a row
 * both opens it (`onSelectMessage`) and implicitly "arms" the
 * toolbar for that one message (`findOpenMessage` below) without requiring its own
 * checkbox too; checking one or more boxes switches the toolbar into bulk mode
 * (`bulkModeActive`) and every button then acts on the checked set instead. Per-row
 * checkboxes stay hidden until hover/focus/a coarse pointer, until the row's own
 * message is the open one, or until any selection is active (then every row's
 * checkbox shows, matching Outlook). Archive only renders when the account's
 * `specialFolders.archive` resolves to a real folder name (and Delete needs
 * `.trash`) — `App.tsx` supplies `specialFolders` from its one shared `useFolders`
 * call, so this component never re-derives that resolution itself. When the folder
 * being *viewed* is itself the Archive folder, the Archive button becomes Unarchive
 * (move back to `INBOX`) instead — archiving an already-archived message isn't a
 * real action.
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
  CheckIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
  PaperclipIcon,
  SearchIcon,
  Trash2Icon,
  Undo2Icon,
  XIcon,
} from 'lucide-react'
import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox'
import { ApiError, BULK_ACTION_MAX_TARGETS, bulkMessageAction, emptyTrash, moveMessage, setMessageFlags } from '@/lib/api'
import { formatCompactTimestamp } from '@/lib/format-date'
import { formatAddressName, formatInitials } from '@/lib/format-address'
import { fetchAllPreviews, mergePreviews, useMessages, type MessageWindow } from '@/hooks/use-messages'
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
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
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

const PAGE_SIZE = 50

/** Above this many targets, a bulk move/delete gets a confirmation step first
 * (critique finding: up to `BULK_ACTION_MAX_TARGETS` could fire from one icon
 * click with no confirmation at all, unlike the comparable-stakes Empty Trash
 * flow). Mark read/unread and flag/unflag stay frictionless at any size — they're
 * trivially reversible, unlike a large move/delete whose undo can be unavailable
 * when the server lacks UIDPLUS. */
const LARGE_BULK_ACTION_THRESHOLD = 20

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

/** Sent/Drafts hold copies of messages *you* authored — never a folder a person
 * would manually file an arbitrary received message into, unlike every other
 * folder (including Trash/Archive/Junk, all legitimate destinations). Filtered
 * out of the "Move to…" picker below for that reason — moving a message *out of*
 * Sent/Drafts to somewhere else is unaffected, since this only ever excludes
 * candidate destinations, never the currently-open folder's own toolbar actions.
 * Matches primarily on name (like `folder-list.tsx`'s own `iconForFolder`) rather
 * than trusting the SPECIAL-USE `\Sent`/`\Drafts` attributes alone — that file's
 * own doc comment notes real IMAP servers don't reliably expose them — checking
 * the attribute too as a secondary signal for servers that do. Name matching is
 * whole-word (split on non-alphanumeric), not a raw substring check, so a folder
 * like "Presentations" or "Consent Forms" doesn't false-positive on "sent". */
function isComposeOnlyFolder(candidate: Folder): boolean {
  const words = candidate.name.toLowerCase().split(/[^a-z0-9]+/)
  return (
    candidate.attributes.includes('\\Sent') ||
    candidate.attributes.includes('\\Drafts') ||
    words.includes('sent') ||
    words.includes('draft') ||
    words.includes('drafts')
  )
}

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
  type: 'single'
  message: MessageSummary
  index: number
  kind: 'archived' | 'unarchived' | 'deleted' | 'moved'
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
interface BulkUndoItem {
  message: MessageSummary
  /** The folder this message lived in before the bulk action — same role as
   * `PendingUndo.sourceFolder`, tracked per-item because a bulk selection (especially
   * from an all-folders search) can span multiple source folders in one request. */
  sourceFolder: string
  /** This item's UID in `PendingBulkUndo.destFolder`, from the bulk response's
   * per-target `newUid` — never null for an item that made it into this array (see
   * `applyBulkSuccess`'s `unrestorableCount` split below), mirroring `PendingUndo`'s
   * single-message contract. */
  uidInDestFolder: number
  accumulatedIndex: number | null
  searchIndex: number | null
}

/** Undo state for a bulk move/delete (User Story 5) — a plural sibling of
 * `PendingUndo` rather than a shared shape, since a bulk action can move messages that
 * span multiple source folders and multiple locally-rendered lists at once, none of
 * which the single-message case ever has to handle. */
interface PendingBulkUndo {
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

/** Copy for the undo banner (`role="status"` container) — the one function shared by
 * both the single-message and bulk paths, so a screen reader and a sighted user
 * always hear/see the same sentence the banner renders. */
function describeUndoBanner(undo: PendingUndo | PendingBulkUndo): string {
  if (undo.type === 'single') {
    if (undo.kind === 'archived') return 'Message archived.'
    if (undo.kind === 'unarchived') return 'Message moved to Inbox.'
    if (undo.kind === 'moved') return `Message moved to ${undo.destFolder}.`
    return 'Message moved to trash.'
  }
  const count = undo.succeededCount
  const verb = undo.kind === 'bulk_moved' ? 'moved' : 'moved to trash'
  const base = `${count} message${count === 1 ? '' : 's'} ${verb}.`
  const unrestorable = count - undo.items.length
  return unrestorable > 0 ? `${base} ${unrestorable} can't be undone.` : base
}

/** Icon-only toolbar button with a hover tooltip carrying its accessible name —
 * same `Tooltip`/`TooltipTrigger`(`render`)/`TooltipContent` composition
 * `message-view.tsx`'s own `ToolbarIconButton` uses, just with an event-carrying
 * `onClick` since these buttons need the click event for `handleMove`/
 * `handleToggleRead`/`handleToggleFlag`'s `stopPropagation`/`preventDefault`. */
function ToolbarIconButton({
  label,
  onClick,
  disabled,
  className,
  children,
}: {
  label: string
  onClick?: (event: React.MouseEvent<HTMLButtonElement>) => void
  disabled?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={onClick}
            disabled={disabled}
            aria-label={label}
            className={className}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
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
    liveReconnecting,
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
  // Roving-tabindex bookkeeping (Alex/Sam personas: no keyboard list navigation
  // existed at all) — `activeRowKey` is the one row's own open-message button that
  // sits in the normal Tab order (`tabIndex={0}`; every other row gets `-1`), so
  // tabbing into the list lands on exactly one predictable row instead of the first
  // of up to 50 rows in a row. `rowButtonRefs` lets the ArrowUp/ArrowDown/Home/End
  // handler in `renderMessageRow` move real DOM focus imperatively — deliberately
  // not done via a `useEffect` on `activeRowKey`, since that state also gets
  // reset by data changes (folder switch, a message removed) that must NOT steal
  // focus the way an arrow-key press should.
  const [activeRowKey, setActiveRowKey] = useState<string | null>(null)
  const rowButtonRefs = useRef(new Map<string, HTMLButtonElement>())
  const [actionError, setActionError] = useState<string | null>(null)
  const [undo, setUndo] = useState<PendingUndo | PendingBulkUndo | null>(null)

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
  // The last row toggled via checkbox (its `${folder}:${uid}` key) — the anchor for
  // a Shift+click range-select (`toggleSelected` below), a Finder/Gmail-standard
  // convention absent from this list until now (critique's Alex-persona finding).
  const [lastToggledKey, setLastToggledKey] = useState<string | null>(null)
  const [bulkPending, setBulkPending] = useState(false)
  const [bulkMoveDest, setBulkMoveDest] = useState('')
  const [bulkError, setBulkError] = useState<string | null>(null)
  const [bulkFailures, setBulkFailures] = useState<BulkActionResultItem[]>([])
  // A move/delete against more than `LARGE_BULK_ACTION_THRESHOLD` targets waits
  // here for confirmation instead of firing immediately — `destFolder` is only
  // meaningful for 'move' (mirrors `handleBulkAction`'s own optional param).
  const [pendingLargeBulkAction, setPendingLargeBulkAction] = useState<{
    kind: 'move' | 'delete'
    destFolder?: string
  } | null>(null)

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
    setLastToggledKey(null)
    setBulkError(null)
    setBulkFailures([])
    setPendingLargeBulkAction(null)
  }, [folder])

  const { data, error, loading, refetch } = useMessages(accountId, folder, win)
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

  // Each loaded page arrives without previews (deferred, specs/010); they are
  // fetched here, per page, and merged into the accumulated rows by uid — so a
  // page's previews still land after the user has scrolled on and the next page
  // loaded. Only a folder switch (`previewGeneration`) discards them.
  const previewGeneration = useRef(0)
  useEffect(() => {
    previewGeneration.current++
  }, [folder])
  useEffect(() => {
    if (data === null) return
    if (isLoadMoreRef.current) {
      setAccumulated((prev) => [...prev, ...data])
    } else {
      setAccumulated(data)
    }
    setHasMore(data.length >= PAGE_SIZE)
    isLoadMoreRef.current = false

    const pending = data.filter((m) => m.previewPending).map((m) => m.uid)
    if (pending.length === 0 || folder === null) return
    const generation = previewGeneration.current
    fetchAllPreviews(accountId, folder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        if (previewGeneration.current !== generation) return
        setAccumulated((prev) => mergePreviews(prev, previews, pending))
      })
    // accountId/folder are read for this page only; a change of either refetches.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data])

  // Cursors off the *last loaded* message (`accumulated`'s own list order),
  // not e.g. its lowest uid across every page loaded so far: ListMessages sorts
  // by envelope date rather than uid, so a uid-only cursor silently skips or
  // duplicates messages once a moved/copied/restored message (fresh uid, old
  // date — restoring from Trash does exactly this) is in the folder. Both
  // `before`/`beforeDate` must travel together (contracts/rest-api.md).
  // `isLoadMoreRef` doubles as the in-flight guard here: set synchronously
  // (unlike `loading`, which only flips after `useMessages`' own effect runs a
  // render later) so two IntersectionObserver callbacks firing back-to-back —
  // easy to trigger by re-observing on every render below — can't both slip
  // through and fire duplicate fetches.
  function handleLoadMore() {
    if (accumulated.length === 0 || isLoadMoreRef.current) return
    const last = accumulated[accumulated.length - 1]
    isLoadMoreRef.current = true
    setWin({ limit: PAGE_SIZE, before: last.uid, beforeDate: last.envelope.date })
  }

  // Infinite scroll: fetches the next page once the sentinel div below the list
  // (rendered whenever `hasMore`) comes within `rootMargin` of the *scrollable
  // pane's* own edge, replacing a manual "Load more" button. `root` is explicitly
  // this pane (`scrollContainerRef`, the `overflow-y-auto` div below), not the
  // default `null`/browser-viewport root: this list scrolls inside its own pane
  // rather than the whole page scrolling, and rootMargin only ever expands
  // whichever element is set as root — against the default viewport root it
  // would've expanded the *browser window's* bounds, which does nothing useful
  // when the pane itself already sits well inside that window, silently turning
  // "load 600px early" into "load only once the sentinel is already on-screen."
  // Deliberately has no dependency array — it re-observes on every render rather
  // than e.g. depending on `[hasMore]`, because the sentinel is a plain
  // (non-callback) ref: a folder switch unmounts/remounts it (via the
  // loading-skeleton branch in between) while `hasMore` itself stays `true`
  // throughout, so a `[hasMore]`-gated effect would keep observing the old,
  // now-detached DOM node and silently stop triggering loads. Re-running every
  // render costs little (`observer.observe` on an unchanged node is a no-op) and
  // `handleLoadMore`'s own ref guard (above) keeps the extra reruns from causing
  // duplicate fetches.
  const scrollContainerRef = useRef<HTMLDivElement | null>(null)
  const loadMoreSentinelRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    const sentinel = loadMoreSentinelRef.current
    if (!sentinel) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          handleLoadMore()
        }
      },
      { root: scrollContainerRef.current, rootMargin: '600px' },
    )
    observer.observe(sentinel)
    return () => observer.disconnect()
  })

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
    applyLive: {
      insert: (rows) =>
        setAccumulated((prev) => {
          const known = new Set(prev.map((m) => m.uid))
          const added = rows.filter((r) => !known.has(r.uid))
          return added.length > 0 ? [...added, ...prev] : prev
        }),
      previews: (previews, uids) => setAccumulated((prev) => mergePreviews(prev, previews, uids)),
      remove: (uids) => {
        const gone = new Set(uids)
        setAccumulated((prev) => prev.filter((m) => !gone.has(m.uid)))
        setSelection((prev) => {
          const next = new Map(prev)
          for (const [key, target] of prev) {
            if (target.folder === folder && gone.has(target.uid)) next.delete(key)
          }
          return next.size === prev.size ? prev : next
        })
      },
      flags: (changes) => {
        const byUid = new Map(changes.map((c) => [c.uid, c.flags]))
        setAccumulated((prev) => prev.map((m) => (byUid.has(m.uid) ? { ...m, flags: byUid.get(m.uid)! } : m)))
      },
      reload: () => {
        isLoadMoreRef.current = false
        setHasMore(true)
        setWin({ limit: PAGE_SIZE })
        refetch()
      },
    },
  }))

  /** Toggles read/unread for `message`, which lives in `messageFolder` — the
   * currently-open `folder` prop for a normal row, or the result's own `folder` field
   * for a search-result row (`isSearchRow`), since those can differ. */
  async function handleToggleRead(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    // `React.SyntheticEvent`, not `React.MouseEvent`: this fires from both a row
    // action button's onClick and the row's own onKeyDown (the "u" shortcut) — both
    // need `stopPropagation`/`preventDefault`, which every synthetic event carries.
    event: React.SyntheticEvent,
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

  /** Toggles the `\Flagged` flag for `message` in `messageFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead`, added for the
   * unified toolbar's Flag/Unflag buttons acting on the single open message (no
   * single-row flag toggle existed before; only the bulk toolbar had flag/unflag). */
  async function handleToggleFlag(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.SyntheticEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    const isFlagged = message.flags.includes('\\Flagged')
    try {
      if (isFlagged) {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Flagged'])
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Flagged'], [])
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
                    flags: isFlagged
                      ? r.message.flags.filter((f) => f !== '\\Flagged')
                      : [...r.message.flags, '\\Flagged'],
                  },
                }
              : r,
          ),
        )
      } else {
        setAccumulated((prev) =>
          prev.map((m) =>
            m.uid === message.uid
              ? { ...m, flags: isFlagged ? m.flags.filter((f) => f !== '\\Flagged') : [...m.flags, '\\Flagged'] }
              : m,
          ),
        )
      }
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Moves `message` (living in `messageFolder`) to `destFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead` above. `event` is
   * optional because the unified toolbar's Move-to-folder `Select` (single-message
   * mode) has no DOM event to forward — nothing there needs stopPropagation. */
  async function handleMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: 'archived' | 'unarchived' | 'deleted' | 'moved',
    isSearchRow: boolean,
    // Same reasoning as `handleToggleRead` above — the "e" and "#"/Delete row
    // shortcuts call this from a `KeyboardEvent`, not just a button's `onClick`.
    event?: React.SyntheticEvent,
  ) {
    event?.stopPropagation()
    event?.preventDefault()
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
      setUndo({
        type: 'single',
        message,
        index,
        kind,
        sourceFolder: messageFolder,
        destFolder,
        uidInDestFolder: newUid,
        fromSearch: isSearchRow,
      })
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  async function handleUndo() {
    if (!undo) return
    if (undo.type === 'bulk') {
      await handleUndoBulk(undo)
      return
    }
    // uidInDestFolder is required, not just undo itself: without a UID the server
    // actually confirmed for this message in destFolder, there is no reliable target
    // to move back — moving undo.message.uid would address whatever message now
    // happens to hold that UID number in destFolder, which is not necessarily (or
    // even likely) the same message.
    if (undo.uidInDestFolder === null) return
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

  /** Undo for a bulk move/delete (User Story 5) — moves every restorable item
   * (`PendingBulkUndo.items`, i.e. every succeeded target the server gave a
   * destination UID for) back to its own `sourceFolder` in parallel, then splices
   * each restored message back into whichever local list(s) it was removed from at
   * whichever index it was removed from — matching the single-message `handleUndo`'s
   * "restore to the same spot" behavior, just across an arbitrary number of messages
   * and (for an all-folders search) an arbitrary number of source folders at once.
   * Restores as many items as it can rather than all-or-nothing: one failed move
   * shouldn't strand every other message that undid successfully back in the wrong
   * folder. */
  async function handleUndoBulk(bulkUndo: PendingBulkUndo) {
    const outcomes = await Promise.allSettled(
      bulkUndo.items.map((item) =>
        moveMessage(accountId, bulkUndo.destFolder, item.uidInDestFolder, item.sourceFolder),
      ),
    )

    const restoredAccumulated: { index: number; message: MessageSummary }[] = []
    const restoredSearch: { index: number; result: SearchResult }[] = []
    const failedSubjects: string[] = []

    outcomes.forEach((outcome, i) => {
      const item = bulkUndo.items[i]
      if (outcome.status === 'rejected') {
        failedSubjects.push(item.message.envelope.subject || '(no subject)')
        return
      }
      // Same reasoning as the single-message path: the restored message gets yet
      // another new UID back in `sourceFolder`, so reflect that rather than
      // resurrecting the stale pre-bulk-action UID.
      const restoredMessage = outcome.value.newUid !== null ? { ...item.message, uid: outcome.value.newUid } : item.message
      if (item.accumulatedIndex !== null) {
        restoredAccumulated.push({ index: item.accumulatedIndex, message: restoredMessage })
      }
      if (item.searchIndex !== null) {
        restoredSearch.push({ index: item.searchIndex, result: { folder: item.sourceFolder, message: restoredMessage } })
      }
    })

    if (restoredAccumulated.length > 0) {
      setAccumulated((prev) => {
        const restored = [...prev]
        // Ascending index order so an earlier splice doesn't shift where a later
        // one needs to land.
        ;[...restoredAccumulated]
          .sort((a, b) => a.index - b.index)
          .forEach(({ index, message }) => restored.splice(Math.min(index, restored.length), 0, message))
        return restored
      })
    }
    if (restoredSearch.length > 0) {
      setSearchResultsList((prev) => {
        const restored = [...prev]
        ;[...restoredSearch]
          .sort((a, b) => a.index - b.index)
          .forEach(({ index, result }) => restored.splice(Math.min(index, restored.length), 0, result))
        return restored
      })
    }

    setUndo(null)
    if (failedSubjects.length === 0) {
      setActionError(null)
    } else {
      setActionError(
        `Restored ${bulkUndo.items.length - failedSubjects.length} of ${bulkUndo.items.length} messages — couldn't restore: ${failedSubjects.join(', ')}.`,
      )
    }
    onFoldersChanged?.()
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

  /** `shiftKey` extends the selection from `lastToggledKey` (the anchor) through
   * `rowFolder:uid` across every row in between, in current render order —
   * `visibleKeys`/`visibleTargets` below give that order, the same "what's actually
   * rendered" scope `handleToggleSelectAllVisible` already uses (never "every message
   * in the folder," per spec.md's Edge Cases). Falls back to a plain single toggle
   * when there's no anchor yet, or the anchor scrolled out of the current render
   * (folder/search switched) — a range against a stale anchor would be meaningless. */
  function toggleSelected(rowFolder: string, uid: number, shiftKey: boolean) {
    const key = `${rowFolder}:${uid}`
    const anchorIndex = lastToggledKey ? visibleKeys.indexOf(lastToggledKey) : -1
    const targetIndex = visibleKeys.indexOf(key)
    if (shiftKey && anchorIndex !== -1 && targetIndex !== -1) {
      const [start, end] = anchorIndex <= targetIndex ? [anchorIndex, targetIndex] : [targetIndex, anchorIndex]
      setSelection((prev) => {
        const next = new Map(prev)
        for (let i = start; i <= end; i++) {
          next.set(visibleKeys[i], visibleTargets[i])
        }
        return next
      })
    } else {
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
    setLastToggledKey(key)
  }

  /** Applies a bulk request's *successful* per-target results to whichever of
   * `accumulated`/`searchResultsList` currently holds each affected message —
   * mirrors `handleToggleRead`/`handleMove`'s "update local state immediately on a
   * confirmed server success" pattern, just across every succeeded target at once
   * instead of one message. Failed targets are left completely untouched in both
   * lists (their rows keep whatever state they already had) — only `bulkFailures`
   * reflects them, per FR-018. */
  function applyBulkSuccess(
    kind: BulkActionKind,
    succeeded: BulkActionResultItem[],
    currentFolder: string,
    /** Where the bulk request moved/deleted these messages *to* — the picked Move
     * destination, or the resolved Trash folder for a bulk delete (`specialFolders`,
     * the same source `handleMove`'s single-row delete already uses). `undefined`
     * only in practice-unreachable cases (the Move/Delete controls that call
     * `handleBulkAction` are themselves hidden without a resolved destination) —
     * undo is simply skipped rather than offered against an unknown folder. */
    undoDestFolder: string | undefined,
  ): PendingBulkUndo | null {
    if (succeeded.length === 0) return null
    const successKeys = new Set(succeeded.map((r) => `${r.folder}:${r.uid}`))

    if (kind === 'move' || kind === 'delete') {
      let selectedWasRemoved = false
      let nextSelection: MessageSummary | null = null
      // Captured before the list is filtered down — Undo needs both the removed
      // message's own data (to restore it) and its original position (to restore it
      // to the same spot), neither of which survives the filter below.
      const removedFromAccumulated = new Map<string, { message: MessageSummary; index: number }>()
      const remaining = accumulated.filter((m, index) => {
        const key = `${currentFolder}:${m.uid}`
        const match = successKeys.has(key)
        if (match) {
          removedFromAccumulated.set(key, { message: m, index })
          if (m.uid === selectedUid) {
            selectedWasRemoved = true
            nextSelection = accumulated[index + 1] ?? accumulated[index - 1] ?? null
          }
        }
        return !match
      })
      setAccumulated(remaining)

      const removedFromSearch = new Map<string, { message: MessageSummary; index: number }>()
      const remainingSearch = searchResultsList.filter((r, index) => {
        const key = `${r.folder}:${r.message.uid}`
        const match = successKeys.has(key)
        if (match) removedFromSearch.set(key, { message: r.message, index })
        return !match
      })
      setSearchResultsList(remainingSearch)

      if (selectedWasRemoved) {
        onMessageRemoved?.(nextSelection)
      }

      if (!undoDestFolder) return null
      // Only targets both (a) actually rendered locally (so there's a message and a
      // position to restore) and (b) confirmed with a destination UID (no UIDPLUS
      // means no reliable address to move back, same rule as the single-message
      // path) make it into `items`; `succeededCount` still reflects everything the
      // bulk request itself succeeded at, so the banner can distinguish "moved" from
      // "moved and undoable."
      const items: BulkUndoItem[] = []
      succeeded.forEach((r) => {
        const key = `${r.folder}:${r.uid}`
        const message = removedFromAccumulated.get(key)?.message ?? removedFromSearch.get(key)?.message
        const uidInDestFolder = r.newUid ?? null
        if (!message || uidInDestFolder === null) return
        items.push({
          message,
          sourceFolder: r.folder,
          uidInDestFolder,
          accumulatedIndex: removedFromAccumulated.get(key)?.index ?? null,
          searchIndex: removedFromSearch.get(key)?.index ?? null,
        })
      })
      return {
        type: 'bulk',
        kind: kind === 'move' ? 'bulk_moved' : 'bulk_deleted',
        destFolder: undoDestFolder,
        succeededCount: succeeded.length,
        items,
      }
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
    // The four set_flags-derived kinds have no Undo — same as `handleToggleRead`'s
    // own row-level mark-read/unread toggle, which is a plain unconfirmed action too.
    return null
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
      // Delete has no explicit destFolder of its own (the server resolves Trash),
      // but Undo still needs to know where these messages actually ended up —
      // `specialFolders.trash` is the same resolved-Trash source the single-row
      // delete path already trusts for this.
      const undoDestFolder = kind === 'delete' ? (specialFolders?.trash ?? undefined) : destFolder
      const bulkUndo = applyBulkSuccess(kind, succeeded, folder, undoDestFolder)
      if (bulkUndo) {
        setUndo(bulkUndo)
      }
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

  /** Gate in front of `handleBulkAction` for its two potentially costly kinds
   * ('move' — including Archive, which is just a move — and 'delete'): above
   * `LARGE_BULK_ACTION_THRESHOLD` targets, this asks first via `pendingLargeBulkAction`
   * instead of firing immediately. Below the threshold, or for the frictionless
   * flag/read kinds (which never call this at all), behavior is unchanged. */
  function requestBulkAction(kind: 'move' | 'delete', destFolder?: string) {
    if (selection.size > LARGE_BULK_ACTION_THRESHOLD) {
      setPendingLargeBulkAction({ kind, destFolder })
      return
    }
    void handleBulkAction(kind, destFolder)
  }

  async function handleConfirmLargeBulkAction() {
    if (!pendingLargeBulkAction) return
    const { kind, destFolder } = pendingLargeBulkAction
    setPendingLargeBulkAction(null)
    await handleBulkAction(kind, destFolder)
  }

  /** Arrow-key roving navigation plus a small set of Gmail-style single-letter
   * shortcuts, both scoped to whichever row's own open-message button actually has
   * focus (`renderMessageRow`'s `onKeyDown` below) — never a document-level
   * listener, which is what makes the shortcuts safe: they can only ever fire when
   * a row itself is focused, never while typing in the search input or anywhere
   * else. `key` is the row's own `${folder}:${uid}` identity, its position in
   * `visibleKeys` giving the roving-nav order. A modifier key (Ctrl/Alt/Meta) held
   * down always falls through untouched, so this never shadows a browser or OS
   * shortcut that happens to share a letter. */
  function handleRowKeyDown(
    event: React.KeyboardEvent<HTMLButtonElement>,
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    key: string,
  ) {
    if (event.altKey || event.ctrlKey || event.metaKey) return

    if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End') {
      event.preventDefault()
      const index = visibleKeys.indexOf(key)
      const nextIndex =
        event.key === 'ArrowDown'
          ? Math.min(index + 1, visibleKeys.length - 1)
          : event.key === 'ArrowUp'
            ? Math.max(index - 1, 0)
            : event.key === 'Home'
              ? 0
              : visibleKeys.length - 1
      const nextKey = visibleKeys[nextIndex]
      if (nextKey) {
        setActiveRowKey(nextKey)
        rowButtonRefs.current.get(nextKey)?.focus()
      }
      return
    }

    // "x" mirrors Gmail's own row-select mnemonic.
    if (event.key.toLowerCase() === 'x') {
      event.preventDefault()
      toggleSelected(rowFolder, message.uid, event.shiftKey)
      return
    }

    if (event.key.toLowerCase() === 'u') {
      event.preventDefault()
      void handleToggleRead(message, rowFolder, isSearchRow, event)
      return
    }

    if (specialFolders?.archive && event.key.toLowerCase() === 'e') {
      event.preventDefault()
      if (rowFolder === specialFolders.archive) {
        void handleMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow, event)
      } else {
        void handleMove(message, rowFolder, specialFolders.archive as string, 'archived', isSearchRow, event)
      }
      return
    }

    // "#" mirrors Gmail's own delete mnemonic; "Delete" is the more discoverable
    // alternative for anyone who doesn't already know it. Moving an already-
    // trashed message to Trash again is meaningless, so from inside Trash itself
    // this restores to Inbox instead — same swap the toolbar's Delete/Restore
    // button makes.
    if (specialFolders?.trash && (event.key === '#' || event.key === 'Delete')) {
      event.preventDefault()
      if (rowFolder === specialFolders.trash) {
        void handleMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow, event)
        return
      }
      void handleMove(message, rowFolder, specialFolders.trash as string, 'deleted', isSearchRow, event)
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
    const from = message.envelope.from[0] ? formatAddressName(message.envelope.from[0]) : '(unknown sender)'
    const dateLabel = formatCompactTimestamp(message.envelope.date)
    const subjectLabel = message.envelope.subject || '(no subject)'
    const rowKey = `${rowFolder}:${message.uid}`
    const isChecked = selection.has(rowKey)
    // Distinct from the transient hover-revealed square: this row is the one the
    // toolbar will act on with nothing checked (`findOpenMessage`), so it gets its
    // own persistent ring rather than looking identical to "just hovering,
    // unchecked" — critique finding: reflexively hitting Delete while believing
    // nothing is "selected" could otherwise delete the open message unintentionally.
    // Moot once bulk mode has its own selection, since the toolbar then acts on the
    // checked set instead.
    const armedViaOpen = isSelected && selection.size === 0 && !isChecked
    return (
      <li key={isSearchRow ? rowKey : message.uid} className="group">
        {/* The card: checkbox, avatar, and text all live inside this one highlighted
            container, so hover/selected background covers the whole row rather than
            stopping short of the checkbox — previously the checkbox sat outside the
            card's own hover background as a visually disconnected sibling. */}
        <div
          className={cn(
            'flex items-start gap-2 px-2 py-2 transition-colors',
            isSelected ? 'bg-muted' : 'hover:bg-muted',
          )}
        >
          {/* The avatar doubles as the row's select control (Superhuman/Gmail's own
              "hover the avatar to select" pattern) instead of a separate small
              checkbox competing for the same slot: it's the avatar's own circle
              with initials by default, morphing into a smaller, letter-free square
              — the universal "this is a checkbox now" shape — on hover/focus/touch,
              so the shape change itself is the affordance rather than a second
              overlaid glyph. A checked row keeps the square and shows a solid
              checkmark in the initials' place. `isSelected` (this row is the open
              message) and `selection.size > 0` (bulk mode already active) both keep
              it squared off without needing to hover first, same reveal rule the
              old standalone checkbox used. */}
          <CheckboxPrimitive.Root
            checked={isChecked}
            onCheckedChange={(_checked, eventDetails) =>
              toggleSelected(
                rowFolder,
                message.uid,
                'shiftKey' in eventDetails.event && eventDetails.event.shiftKey === true,
              )
            }
            aria-label={`Select message from ${from}: ${subjectLabel}`}
            // Skipped by sequential Tab navigation on purpose — every row would
            // otherwise add its own checkbox as a second Tab stop, undermining the
            // one-stop-per-row roving tabindex on the button below. Still fully
            // operable: a click/tap works regardless of tabIndex, and the "x"
            // keyboard shortcut (`handleRowKeyDown`) toggles the focused row's own
            // selection without ever needing to reach the checkbox directly.
            tabIndex={-1}
            // `size-8` never changes — shrinking is a `group-hover`/`group-focus-
            // within`-only transform, deliberately NOT triggered by `any-pointer-
            // coarse` (touch) or by the persistent checked/bulk/armed states, so a
            // touch device's real tap target never drops below the resting size.
            className={cn(
              'relative flex size-8 shrink-0 items-center justify-center text-sm font-medium outline-none transition-all after:absolute after:inset-0 after:border after:mix-blend-darken focus-visible:ring-3 focus-visible:ring-ring/50 dark:after:mix-blend-lighten',
              isChecked || selection.size > 0 || isSelected
                ? 'rounded-lg after:rounded-lg'
                : 'rounded-full after:rounded-full group-hover:rounded-lg group-hover:after:rounded-lg group-focus-within:rounded-lg group-focus-within:after:rounded-lg any-pointer-coarse:rounded-lg any-pointer-coarse:after:rounded-lg',
              'group-hover:scale-[0.875] group-focus-within:scale-[0.875]',
              isChecked
                ? 'bg-primary text-primary-foreground after:border-border'
                : armedViaOpen
                  ? 'bg-muted text-muted-foreground ring-2 ring-primary/50 after:border-primary'
                  : 'bg-muted text-muted-foreground after:border-border',
            )}
          >
            {isChecked ? (
              <CheckIcon className="size-3.5" />
            ) : (
              <span
                className={cn(
                  'transition-opacity',
                  selection.size > 0 || isSelected
                    ? 'opacity-0'
                    : 'group-hover:opacity-0 group-focus-within:opacity-0 any-pointer-coarse:opacity-0',
                )}
              >
                {formatInitials(from)}
              </span>
            )}
          </CheckboxPrimitive.Root>
          <button
            type="button"
            ref={(el) => {
              if (el) rowButtonRefs.current.set(rowKey, el)
              else rowButtonRefs.current.delete(rowKey)
            }}
            // Roving tabindex (Alex/Sam personas: no keyboard list navigation existed
            // at all) — exactly one row is a normal Tab stop at a time; ArrowUp/Down/
            // Home/End move both `activeRowKey` and real focus together, see
            // `handleRowKeyDown`.
            tabIndex={rowKey === activeRowKey ? 0 : -1}
            onFocus={() => setActiveRowKey(rowKey)}
            onKeyDown={(event) => handleRowKeyDown(event, message, rowFolder, isSearchRow, rowKey)}
            onClick={() => onSelectMessage(message)}
            aria-current={isSelected ? 'true' : undefined}
            className="flex min-w-0 flex-1 items-start gap-2 text-left text-sm"
          >
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              {/* Sender above subject (not below it) — matches every mail client's
                  own convention for "who is this from" being the first thing read. */}
              <span className="flex w-full items-center gap-1.5">
                {isUnread && (
                  <span
                    aria-label="unread"
                    className="inline-block size-2 shrink-0 rounded-full bg-primary"
                  />
                )}
                <span className={cn('min-w-0 flex-1 truncate', isUnread && 'font-semibold')}>{from}</span>
                {folderLabel && (
                  <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">
                    {folderLabel}
                  </span>
                )}
                {message.hasAttachments && (
                  <PaperclipIcon
                    className="size-3.5 shrink-0 text-muted-foreground"
                    aria-label="Has attachments"
                  />
                )}
                <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{dateLabel}</span>
              </span>
              <span className={cn('w-full min-w-0 truncate', isUnread ? 'font-medium text-foreground' : 'text-muted-foreground')}>
                {subjectLabel}
              </span>
              {message.previewPending ? (
                // The preview is on its way (deferred previews, specs/010): hold its
                // line so the row does not grow when it arrives.
                <span aria-hidden="true" data-testid="preview-pending" className="my-0.5 h-3 w-2/3 rounded-sm bg-muted" />
              ) : (
                message.snippet && (
                  <span className="w-full min-w-0 truncate text-xs text-muted-foreground">{message.snippet}</span>
                )
              )}
            </span>
          </button>
        </div>
      </li>
    )
  }

  // The rail is icon-only now (folder-list.tsx) — this header is the only place the
  // selected folder's actual name is visible outside a tooltip.
  const trimmedSearchQuery = searchQuery.trim()
  const isViewingTrash = folder !== null && specialFolders?.trash === folder
  const isViewingArchive = folder !== null && specialFolders?.archive === folder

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

  // Keeps the roving-tabindex target valid as the rendered rows change (folder
  // switch, search results landing, a row removed by its own action) — bookkeeping
  // only, never moves real focus (see `rowButtonRefs`'s doc comment above), so a
  // background list refresh can never yank focus away from wherever the person
  // actually is.
  useEffect(() => {
    if (visibleKeys.length === 0) {
      setActiveRowKey(null)
    } else if (activeRowKey === null || !visibleKeys.includes(activeRowKey)) {
      setActiveRowKey(visibleKeys[0])
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visibleKeys.join(' ')])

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

  const moveDestinations = (folders ?? []).filter(
    (candidate) => candidate.name !== folder && !isComposeOnlyFolder(candidate),
  )

  /** The single message the fixed toolbar acts on when nothing is checked —
   * Outlook-style: clicking a row both opens it (`onSelectMessage`) and implicitly
   * "arms" the toolbar for that one message, without also requiring its checkbox.
   * Returns `null` once any checkbox is checked (bulk mode takes over below) or
   * nothing is currently open. Looked up from whichever list is currently rendered,
   * same folder-scoping rule `findMessageLabel` above already uses. */
  function findOpenMessage(): { message: MessageSummary; rowFolder: string; isSearchRow: boolean } | null {
    if (selection.size > 0 || selectedUid === null) return null
    if (isShowingSearchResults) {
      const found = searchResultsList.find((r) => r.message.uid === selectedUid)
      return found ? { message: found.message, rowFolder: found.folder, isSearchRow: true } : null
    }
    if (folder === null) return null
    const found = accumulated.find((m) => m.uid === selectedUid)
    return found ? { message: found, rowFolder: folder, isSearchRow: false } : null
  }

  const openMessage = findOpenMessage()
  const bulkModeActive = selection.size > 0
  const openMessageIsUnread = openMessage ? !openMessage.message.flags.includes('\\Seen') : false
  const openMessageIsFlagged = openMessage ? openMessage.message.flags.includes('\\Flagged') : false
  // Drives the toolbar's grayed-out-vs-lit-up state (Outlook-style): nothing checked
  // and nothing open means every button is disabled, not just hidden.
  const toolbarActiveCount = bulkModeActive ? selection.size : openMessage ? 1 : 0

  /** Looks up a checked target's actual message (same folder-scoping rule
   * `findMessageLabel` above uses) so the merged read/unread and flag/unflag
   * toggle buttons below can inspect real flags for a bulk selection — a message
   * removed from view by some other means before this render is simply skipped. */
  function findSelectedMessage(target: BulkTarget): MessageSummary | undefined {
    const fromAccumulated = target.folder === folder ? accumulated.find((m) => m.uid === target.uid) : undefined
    if (fromAccumulated) return fromAccumulated
    return searchResultsList.find((r) => r.folder === target.folder && r.message.uid === target.uid)?.message
  }

  /** Merges "Mark read"/"Mark unread" (and "Flag"/"Unflag") into one toggle button
   * each, mirroring Gmail's own bulk-toolbar convention: a mixed selection (some
   * read, some unread) toggles toward "mark read" — the same "any unread/unflagged
   * still counts as not-yet-done" rule a single message's own state already implies.
   * Single-message mode just reads the open message's own flags directly. */
  const toolbarIsUnread = bulkModeActive
    ? Array.from(selection.values()).some((t) => {
        const m = findSelectedMessage(t)
        return m ? !m.flags.includes('\\Seen') : false
      })
    : openMessageIsUnread
  const toolbarIsFlagged = bulkModeActive
    ? !Array.from(selection.values()).some((t) => {
        const m = findSelectedMessage(t)
        return m ? !m.flags.includes('\\Flagged') : false
      })
    : openMessageIsFlagged

  // A compact, icon-only toolbar (Outlook-style) that lives in the header's own
  // title row rather than a separate stacked band — folder name + select-all +
  // selection count on the left, action icons + Empty Trash on the right, all one
  // row. Only rendered once there's at least one visible message to act on; every
  // button within it grays out (rather than the row disappearing) when nothing is
  // checked and nothing is open, via `toolbarActiveCount`/`findOpenMessage` above.
  const toolbar = visibleTargets.length > 0 && (
    <>
      <Checkbox
        checked={allVisibleSelected}
        indeterminate={someVisibleSelected}
        onCheckedChange={handleToggleSelectAllVisible}
        aria-label={allVisibleSelected ? 'Deselect all visible messages' : 'Select all visible messages'}
        className="shrink-0"
      />
      <div className="flex shrink-0 items-center gap-1">
        {/* Merged read/unread and flag/unflag into one toggle button each — the
            direction (and its icon/label) follows `toolbarIsUnread`/`toolbarIsFlagged`
            above rather than four separate always-rendered buttons, only two of
            which were ever actually actionable at once. */}
        <ToolbarIconButton
          label={toolbarIsUnread ? 'Mark read' : 'Mark unread'}
          disabled={toolbarActiveCount === 0 || bulkPending}
          onClick={(event) =>
            bulkModeActive
              ? void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread')
              : openMessage &&
                void handleToggleRead(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event)
          }
        >
          {toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />}
        </ToolbarIconButton>
        <ToolbarIconButton
          label={toolbarIsFlagged ? 'Unflag' : 'Flag'}
          disabled={toolbarActiveCount === 0 || bulkPending}
          onClick={(event) =>
            bulkModeActive
              ? void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag')
              : openMessage &&
                void handleToggleFlag(openMessage.message, openMessage.rowFolder, openMessage.isSearchRow, event)
          }
        >
          {toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />}
        </ToolbarIconButton>
        {specialFolders?.archive && (
          <ToolbarIconButton
            label={isViewingArchive ? 'Unarchive' : 'Archive'}
            disabled={toolbarActiveCount === 0 || bulkPending}
            onClick={(event) => {
              const destFolder = isViewingArchive ? 'INBOX' : (specialFolders.archive as string)
              if (bulkModeActive) {
                requestBulkAction('move', destFolder)
              } else if (openMessage) {
                void handleMove(
                  openMessage.message,
                  openMessage.rowFolder,
                  destFolder,
                  isViewingArchive ? 'unarchived' : 'archived',
                  openMessage.isSearchRow,
                  event,
                )
              }
            }}
          >
            {isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
          </ToolbarIconButton>
        )}
        {moveDestinations.length > 0 && (
          <Select
            value={bulkMoveDest}
            onValueChange={(value) => {
              if (!value) return
              setBulkMoveDest(value)
              if (bulkModeActive) {
                requestBulkAction('move', value)
              } else if (openMessage) {
                void handleMove(openMessage.message, openMessage.rowFolder, value, 'moved', openMessage.isSearchRow)
                setBulkMoveDest('')
              }
            }}
            disabled={toolbarActiveCount === 0 || bulkPending}
          >
            <SelectTrigger size="sm" aria-label="Move to folder" title="Move to folder" className="h-7 gap-0.5 px-1.5">
              <FolderInputIcon className="size-4" />
              <SelectValue placeholder="Move to…" className="sr-only" />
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
        {/* While viewing Trash itself, "Delete" (move to Trash) is meaningless —
            the message is already there. Restore (move back to Inbox) takes its
            place instead; Archive above still offers a second, distinct way out
            of Trash for anyone who'd rather file it than restore it to Inbox. */}
        {isViewingTrash ? (
          <ToolbarIconButton
            label="Restore"
            disabled={toolbarActiveCount === 0 || bulkPending}
            onClick={(event) => {
              if (bulkModeActive) {
                requestBulkAction('move', 'INBOX')
              } else if (openMessage) {
                void handleMove(
                  openMessage.message,
                  openMessage.rowFolder,
                  'INBOX',
                  'unarchived',
                  openMessage.isSearchRow,
                  event,
                )
              }
            }}
          >
            <Undo2Icon />
          </ToolbarIconButton>
        ) : (
          specialFolders?.trash && (
            <ToolbarIconButton
              label="Delete"
              className="text-muted-foreground hover:text-destructive"
              disabled={toolbarActiveCount === 0 || bulkPending}
              onClick={(event) => {
                if (bulkModeActive) {
                  requestBulkAction('delete')
                } else if (openMessage) {
                  void handleMove(
                    openMessage.message,
                    openMessage.rowFolder,
                    specialFolders.trash as string,
                    'deleted',
                    openMessage.isSearchRow,
                    event,
                  )
                }
              }}
            >
              <Trash2Icon />
            </ToolbarIconButton>
          )
        )}
      </div>
    </>
  )

  const header = folder !== null && (
    <div className="flex flex-col gap-2 border-b p-3">
      <div className="flex items-center justify-between gap-2">
        {/* The folder name and the selection count share one slot rather than sitting
            side by side — at this pane's real width there isn't room for both plus a
            full icon toolbar without the two texts colliding (this replaced an
            earlier version that showed them together and overlapped). Selecting
            messages is itself a contextual mode, same as Outlook/Gmail swapping the
            list header for a selection bar, so replacing the title reads as "this
            header is now about your selection" rather than a lost label. */}
        {bulkModeActive ? (
          // `role="status"`/`aria-live="polite"` (same pattern the undo banner
          // already uses below) — otherwise a screen-reader user checking boxes
          // gets no announcement that the count changed short of re-navigating to
          // the header by hand.
          <span role="status" aria-live="polite" className="min-w-0 flex-1 truncate text-sm font-semibold">
            {selection.size} selected{bulkPending && ' — applying…'}
          </span>
        ) : (
          <h2 className="flex min-w-0 flex-1 items-baseline gap-2 truncate text-sm font-semibold">
            <span className="truncate">{folder}</span>
            {liveReconnecting && (
              // Live updates are down: the list may be out of date (FR-018).
              <span role="status" className="shrink-0 text-xs font-normal text-muted-foreground">
                Reconnecting…
              </span>
            )}
          </h2>
        )}
        <div className="flex shrink-0 items-center gap-1">
          {toolbar}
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
          <div ref={loadMoreSentinelRef} className="p-3 text-center text-sm text-muted-foreground" role="status">
            {loading && 'Loading more messages…'}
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
      {/* role="status" (not "alert"): this is a success confirmation, not an error —
          but it's still the only feedback a successful archive/delete/bulk-move gives,
          so a screen-reader user needs it announced too, the same way `actionError`
          and `bulkFailures` below already are via role="alert". */}
      {undo && (
        <div role="status" className="flex items-center justify-between gap-2 border-b bg-muted/50 p-2 text-xs">
          <span>{describeUndoBanner(undo)}</span>
          {/* No reliable UID to move back with (server lacks UIDPLUS) — omit Undo
              rather than offer a button that can't work correctly. */}
          {(undo.type === 'single' ? undo.uidInDestFolder !== null : undo.items.length > 0) && (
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
      <div ref={scrollContainerRef} className="min-h-0 flex-1 overflow-y-auto">{body}</div>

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

      {/* Gate in front of `handleBulkAction`'s 'move'/'delete' kinds above
          `LARGE_BULK_ACTION_THRESHOLD` targets (`requestBulkAction`) — Empty Trash
          already gets a confirmation for a comparable-or-lesser blast radius; a
          large bulk move/delete previously fired from one icon click with none. */}
      <AlertDialog
        open={pendingLargeBulkAction !== null}
        onOpenChange={(open) => {
          if (!open) setPendingLargeBulkAction(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {pendingLargeBulkAction?.kind === 'delete'
                ? `Delete ${selection.size} messages?`
                : `Move ${selection.size} messages to ${pendingLargeBulkAction?.destFolder}?`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingLargeBulkAction?.kind === 'delete'
                ? "They'll be moved to Trash. Undo is available right after, but not always (it depends on server support)."
                : 'Undo is available right after, but not always (it depends on server support).'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={bulkPending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant={pendingLargeBulkAction?.kind === 'delete' ? 'destructive' : 'default'}
              disabled={bulkPending}
              onClick={() => void handleConfirmLargeBulkAction()}
            >
              {bulkPending ? 'Applying…' : pendingLargeBulkAction?.kind === 'delete' ? 'Delete' : 'Move'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
})
