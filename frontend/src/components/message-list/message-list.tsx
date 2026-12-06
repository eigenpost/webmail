// Long on purpose: MessageList owns the folder list and the search results, their selection and every
// action on them, which all read the same state. Search, page loading, live updates, conversation and
// row actions are in the files beside it.
/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (docs/api/messages.md#list-messages: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, the loaded pages, previews,
 * selection and active row live in the list-state reducer (`list-state.ts`).
 *
 * The header shows the folder's display name and search only. Ticking one or more rows
 * (`bulkModeActive`) swaps its title row for the selection bar (`toolbar.tsx`): clear,
 * select all, the count and the bulk actions (read, flag, move, archive, delete or
 * restore). Nothing ticked means no list actions; the open message's actions live in
 * its own pane. Archive only renders when `specialFolders.archive` resolves (Delete
 * needs `.trash`); while viewing Archive it becomes Unarchive (back to `INBOX`).
 *
 * The header's search input (`useMessageSearch`) searches either the open folder
 * or every folder (a scope toggle) and renders `SearchResult[]` through the exact same
 * row markup as the normal accumulated list — each row's action handlers use the
 * *result's own* folder (which may differ from the folder currently open) rather than
 * assuming every visible row lives in `folder`, since an all-folders search result can
 * belong to any folder.
 *
 * "Empty" lives in this header while Trash or
 * Spam is open: a whole-folder action, reachable with no message open. It and the
 * select-all prompt's link open `DeleteAllDialog`, which deletes every message the
 * folder held when the person confirmed. The header also shows the folder's total
 * (its `exists`, kept current by live events through the folder list), except during a
 * search.
 */
import { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useReducer, useRef, useState, type DragEvent, type RefObject } from 'react'
import { useNavigate } from 'react-router'
import {
  BULK_ACTION_MAX_TARGETS,
  bulkMessageAction,
  isUidValidityChanged,
  isUidValidityChangedResult,
} from '@/lib/api'
import { useMessages, type MessageWindow } from '@/hooks/use-messages'
import { useConversations, type ConversationWindow } from '@/hooks/use-conversations'
import { useScheduled } from '@/hooks/use-scheduled'
import type {
  BulkActionResultItem,
  BulkTarget,
  Folder,
  MessageSummary,
  ScheduledItem,
} from '@eigenpost/api/types'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { useNotify, useUndoKey, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { usePreference } from '@/hooks/use-preference'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useMarkAllRead } from '@/hooks/use-mark-all-read'
import { useEnsureFolder, type EnsurableRole } from '@/hooks/use-ensure-folder'
import { startMessagesDrag } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { useT } from '@/i18n'
import { ConfirmDeleteDialog, ConfirmPermanentDeleteDialog, LargeBulkActionDialog } from './bulk-actions'
import { DeleteAllDialog } from '@/components/delete-all-dialog'
import {
  folderDisplayName,
  folderIgnoresReadState,
  folderListsRecipients,
  folderRole,
  holdsSpam,
  inboxFolderName,
  junkFolderName,
  rejectsFolder,
} from '@/lib/folder-role'
import { mailPath } from '@/lib/mail-route'
import { openMessageWindow } from '@/lib/read-window'
import { cancelPrefetch, prefetchFirstPage } from '@/lib/mail-cache/prefetch'
import { readFirstPage, saveFirstPage } from '@/lib/mail-cache/store'
import {
  buildBulkRequest,
  describeActionError,
  describeBulkFailures,
  cantUndo,
  describeUndo,
  displayFolderName,
  refusesMovedMail,
  isMoveKind,
  orderBySendAt,
} from './helpers'
import {
  displayMessage,
  folderOfKey,
  initialListState,
  keyOf,
  listReducer,
  nextAfterRemoval,
  rowKey,
  type ListEvent,
  type ListRow,
  type ListState,
} from './list-state'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  BellIcon,
  BellOffIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
  Undo2Icon,
} from 'lucide-react'
import { MessageListBody } from './list'
import type { FilterPanelHandle } from './filter-panel'
import {
  conversationActions,
  isConversationRow,
  type Generations,
} from './conversation-actions'
import { liveListActions } from './live-updates'
import { rowActions, type PendingDelete, type PendingPermanentDelete } from './row-actions'
import { useListSearch } from './use-list-search'
import { usePageFeed } from './use-page-feed'
import { MessageListHeader, SelectionBar, SelectionBottomBar, type SelectionActionsProps } from './toolbar'
import {
  LARGE_BULK_ACTION_THRESHOLD,
  PAGE_SIZE,
  type BulkActionKind,
  type BulkUndoItem,
  type MessageListHandle,
  type MessageListProps,
  type PendingBulkUndo,
  type PendingUndo,
  type RowAction,
  type RowMenuAction,
} from './types'

/** A bulk move kind's Undo kind, which names its bottom message. */
const BULK_UNDO_KIND: Record<'move' | 'delete' | 'spam' | 'not_spam', PendingBulkUndo['kind']> = {
  move: 'bulk_moved',
  delete: 'bulk_deleted',
  spam: 'bulk_spam',
  not_spam: 'bulk_not_spam',
}

/** The flag change a bulk set_flags kind makes. */
function flagChange(kind: BulkActionKind): { add: string[]; remove: string[] } {
  switch (kind) {
    case 'mark_read':
      return { add: ['\\Seen'], remove: [] }
    case 'mark_unread':
      return { add: [], remove: ['\\Seen'] }
    case 'flag':
      return { add: ['\\Flagged'], remove: [] }
    case 'unflag':
      return { add: [], remove: ['\\Flagged'] }
    default:
      return { add: [], remove: [] }
  }
}

export const MessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    accountId,
    folder,
    selectedKey,
    highlightKey = null,
    onSelectMessage,
    onComposeFrom,
    specialFolders,
    folders,
    onMessageRemoved,
    onFoldersChanged,
    onMessagesChanged,
    onReadStateChanged,
    liveReconnecting,
    menuButton,
    endButton,
    notices,
    onSelectionSizeChanged,
    conversations = false,
    ownAddresses,
    onRowDrag,
    onSelectFolder,
  },
  ref,
) {
  const [win, setWin] = useState<MessageWindow>({ limit: PAGE_SIZE })
  // The folder lists conversations: their pages come from `useConversations`
  // with their own cursor, and actions on a row act on its members.
  const grouped = conversations && folder !== null
  const [convWin, setConvWin] = useState<ConversationWindow>({ limit: PAGE_SIZE })
  // The list's root, to tell which of its rows has focus (the E # U X shortcuts).
  const rootRef = useRef<HTMLDivElement>(null)
  // What the window in `win` asks for: the first page (a fresh list) or the next one
  // (appended). Kept after a failure, so Retry repeats the same kind of request.
  const pageKind = useRef<'first' | 'more'>('first')
  // A page request is out: the single-flight guard. Set synchronously (unlike
  // `useMessages`' `loading`, which flips a render later), so back-to-back sentinel
  // callbacks can't both start a request.
  const pageBusy = useRef(true)

  // Two lists, one reducer each (list-state.ts): the folder's loaded pages, and the
  // search results. Each holds its own rows, previews, selection and active row; the
  // one shown is the one the toolbar and keyboard act on. Every update is an event
  // applied to the current state, so handlers that resume after an `await` never
  // write back a list they read before it.
  const [listState, listDispatch] = useReducer(listReducer, 0, initialListState)
  const [search, searchDispatch] = useReducer(listReducer, 0, initialListState)
  // Between a folder change and the reset effect below, `listState` still holds the
  // previous folder's rows: until then the folder shows (and acts on) a fresh list.
  const freshList = useMemo(() => initialListState(listState.generation, folder), [listState.generation, folder])
  const list = listState.folder === folder ? listState : freshList
  // The generation each list is on: `reset` moves to the next one, and a request's
  // result is tagged with the generation current when it started.
  const listGeneration = useRef(0)
  const searchGeneration = useRef(0)
  // Stable (refs and dispatch only), so effects can list them as dependencies.
  const resetList = useCallback((listFolder?: string | null): number => {
    listGeneration.current += 1
    listDispatch({ type: 'reset', generation: listGeneration.current, folder: listFolder })
    return listGeneration.current
  }, [])
  const resetSearch = useCallback((): number => {
    searchGeneration.current += 1
    searchDispatch({ type: 'reset', generation: searchGeneration.current })
    return searchGeneration.current
  }, [])
  // The last committed state, for handlers that resume after an `await` and need to
  // read (never write back) the rows as they are now — e.g. to pick the next message.
  const latest = useRef<{ list: ListState; search: ListState; selectedKey: string | null; showingSearch: boolean }>({
    list,
    search,
    selectedKey,
    showingSearch: false,
  })

  // Results go to the bottom message. An Undo lives only in its message's
  // action, so a replaced, dismissed or timed-out message takes its Undo with it.
  // `closeNotice` closes this list's last message, if it still shows.
  const t = useT()
  const offlineReason = useOfflineReason()
  const notify = useNotify()
  // Z pressed while a move is in flight undoes it once its reply arrives.
  const undoKey = useUndoKey()
  const lastNotice = useRef<(() => void) | null>(null)
  // Rows the reading pane moved away (`removeMessage`), kept for its Undo
  // (`restoreMessage`): the row, and whether (and in which search) it was a result.
  const paneRemoved = useRef(new Map<string, { row: ListRow; inSearch: boolean; searchGeneration: number }>())
  const report = useCallback(
    (input: NotifyInput) => {
      lastNotice.current = notify(input)
    },
    [notify],
  )
  const closeNotice = useCallback(() => {
    lastNotice.current?.()
    lastNotice.current = null
  }, [])

  const navigate = useNavigate()

  // Which message opens after a move, when moves to Trash ask first, and
  // how long a move's Undo stays.
  const afterMove = usePreference('afterMove')
  // Spam / Not spam show only when the account has a Spam (junk-role) folder.
  const spamFolder = junkFolderName(folders)
  const inboxFolder = inboxFolderName(folders)
  const confirmDelete = usePreference('confirmDelete')
  const undoSeconds = usePreference('undoSeconds')

  // Delete all / Empty for the open folder.
  const [deleteAllOpen, setDeleteAllOpen] = useState(false)

  // Bulk actions. The last row toggled via checkbox (its
  // `${folder}:${uid}` key) is the anchor for a Shift+click range-select.
  const [lastToggledKey, setLastToggledKey] = useState<string | null>(null)
  const [bulkPending, setBulkPending] = useState(false)
  // A move/delete against more than `LARGE_BULK_ACTION_THRESHOLD` targets waits
  // here for confirmation instead of firing immediately — `destFolder` is only
  // meaningful for 'move' (mirrors `handleBulkAction`'s own optional param).
  const [pendingLargeBulkAction, setPendingLargeBulkAction] = useState<{
    kind: 'move' | 'delete'
    destFolder?: string
  } | null>(null)
  // A single row's move to Trash waiting on "Delete message?" (confirm delete "always").
  const [pendingDelete, setPendingDelete] = useState<PendingDelete | null>(null)
  // A row in Trash waiting on its permanent delete, which always asks: there's no Undo.
  const [pendingPermanentDelete, setPendingPermanentDelete] = useState<PendingPermanentDelete | null>(null)

  // Reset both lists, the fetch window and the search results whenever the account
  // or folder changes — none of this view-scoped state survives a switch, nor
  // does the list's bottom message (and its Undo). The query itself is in the URL; a
  // folder's link carries none.
  useEffect(() => {
    pageKind.current = 'first'
    pageBusy.current = true
    setWin({ limit: PAGE_SIZE })
    setConvWin({ limit: PAGE_SIZE })
    resetList(folder)
    resetSearch()
    setDeleteAllOpen(false)
    setLastToggledKey(null)
    setPendingLargeBulkAction(null)
    setPendingDelete(null)
    return closeNotice
  }, [accountId, folder, conversations, resetList, resetSearch, closeNotice])

  // The cached first page paints until the server's replaces it, on the
  // generation the effect above just started; a server page that got here first has
  // moved on from it, and this one is dropped.
  useEffect(() => {
    if (folder === null) return
    const generation = listGeneration.current
    let cancelled = false
    void readFirstPage(accountId, folder, conversations ? 'conversations' : 'messages').then((cached) => {
      if (cancelled || cached === null) return
      listDispatch({ type: 'cachedPage', generation, rows: cached.rows, uidValidity: cached.uidValidity })
    })
    return () => {
      cancelled = true
    }
  }, [accountId, folder, conversations])

  const { data, uidValidity: dataUidValidity, error, dataFor, loading, refetch } = useMessages(
    accountId,
    grouped ? null : folder,
    win,
  )
  const {
    data: convData,
    uidValidity: convUidValidity,
    nextBefore: convNextBefore,
    error: convError,
    dataFor: convFor,
    loading: convLoading,
    refetch: refetchConversations,
  } = useConversations(accountId, grouped ? folder : null, convWin)
  const {
    searchQuery,
    searchScope,
    searchFilters,
    hasActiveSearch,
    searchSkipped,
    searchError,
    searchLoading,
    refetchSearch,
    clearSelections,
    changeSearchQuery,
    changeSearchScope,
    changeSearchFilters,
  } = useListSearch({ accountId, folder, resetSearch, listDispatch, searchDispatch, setLastToggledKey })

  const listShown: ListRow[] = useMemo(
    () => list.rows.map((row) => ({ ...row, message: displayMessage(list.previews, row) })),
    [list.rows, list.previews],
  )

  // In Scheduled, each row's send time comes from the account's schedule, read again whenever the
  // list reloads or its messages change; rows go earliest send first.
  const scheduledOpen =
    folder !== null &&
    folderRole(folder, folders?.find((candidate) => candidate.name === folder)?.attributes ?? []) === 'scheduled'
  const listUids = useMemo(() => list.rows.map((row) => row.message.uid).join(','), [list.rows])
  const { data: schedule } = useScheduled(accountId, scheduledOpen, `${list.generation}:${listUids}`)
  const scheduleOf = useMemo(() => {
    if (!scheduledOpen || schedule === null || schedule.folder === null) return undefined
    const items = new Map(schedule.items.map((item) => [item.uid, item]))
    const scheduledFolder = schedule.folder
    const folderUidValidity = list.uidValidity
    return (rowFolder: string, uid: number): ScheduledItem | undefined => {
      if (rowFolder !== scheduledFolder) return undefined
      const item = items.get(uid)
      // A schedule read before the folder was renumbered names other messages.
      if (item === undefined || (folderUidValidity !== null && item.uidValidity !== folderUidValidity)) return undefined
      return item
    }
  }, [scheduledOpen, schedule, list.uidValidity])
  const listOrdered = useMemo(
    () => (scheduleOf ? orderBySendAt(listShown, scheduleOf) : listShown),
    [listShown, scheduleOf],
  )
  const listRowsOrdered = useMemo(
    () => (scheduleOf ? orderBySendAt(list.rows, scheduleOf) : list.rows),
    [list.rows, scheduleOf],
  )
  const searchResultsList: ListRow[] = useMemo(
    () => search.rows.map((row) => ({ ...row, message: displayMessage(search.previews, row) })),
    [search.rows, search.previews],
  )

  // The list the toolbar, keyboard and Previous/Next act on: the search results while
  // a search is shown (not errored), else the folder's loaded rows.
  const isShowingSearchResults = hasActiveSearch && !searchError
  const orderShown = isShowingSearchResults ? searchResultsList : listOrdered
  useEffect(() => {
    latest.current = { list, search, selectedKey, showingSearch: isShowingSearchResults }
  })

  // Mirrors the order shown out to `App.tsx`, each row with its folder, so
  // `message-view.tsx`'s Previous/Next step through it and open each neighbour in its
  // own folder.
  // `loading`: the shown list's first rows haven't arrived (a folder just opened).
  const orderLoading = isShowingSearchResults
    ? searchLoading && search.rows.length === 0
    : folder !== null &&
      (list.folder !== folder || (list.rows.length === 0 && list.pages.loading && list.pages.error === null))
  useEffect(() => {
    onMessagesChanged?.(orderShown, isShowingSearchResults, orderLoading)
  }, [orderShown, isShowingSearchResults, orderLoading, onMessagesChanged])

  // What the folder's first page shows now (flags and previews included) is what the next
  // visit paints. Only once the server has answered, and with its previews in.
  const listUidValidity = list.uidValidity
  const listSettled =
    list.folder === folder && !list.fromCache && !list.stale && !list.pages.loading && list.pages.error === null
  useEffect(() => {
    if (folder === null || !listSettled || listUidValidity === null) return
    const firstPage = listShown.slice(0, PAGE_SIZE)
    if (firstPage.some((row) => row.message.previewPending)) return
    void saveFirstPage(accountId, folder, conversations ? 'conversations' : 'messages', listUidValidity, firstPage)
  }, [accountId, folder, conversations, listSettled, listUidValidity, listShown])

  // The server's first page is in: the newest messages get fetched ahead, not
  // in Drafts, whose messages get replaced. Once per first page, whatever pages follow it. It
  // waits for the folder list, since Drafts can't be told before that.
  const canFetchAhead =
    folders != null &&
    folder !== null &&
    folderRole(folder, folders.find((candidate) => candidate.name === folder)?.attributes ?? []) !== 'drafts'
  const fetchedAheadFor = useRef<number | null>(null)
  useEffect(() => cancelPrefetch, [accountId, folder])
  useEffect(() => {
    if (folder === null || !listSettled || !canFetchAhead || fetchedAheadFor.current === list.generation) return
    fetchedAheadFor.current = list.generation
    prefetchFirstPage(
      accountId,
      folder,
      latest.current.list.rows.flatMap(({ folder: rowFolder, message, uidValidity }) =>
        uidValidity === undefined ? [] : [{ accountId, folder: rowFolder, uid: message.uid, uidValidity }],
      ),
    )
  }, [accountId, folder, listSettled, canFetchAhead, list.generation])

  // Feeds the pages `useMessages` and `useConversations` load into the list.
  usePageFeed({
    accountId,
    folder,
    messages: { data, uidValidity: dataUidValidity, error, dataFor },
    conversations: { data: convData, uidValidity: convUidValidity, error: convError, dataFor: convFor },
    convNextBefore,
    resetList,
    listDispatch,
    pageBusy,
    pageKind,
    listGeneration,
    latest,
  })

  /** Asks for the folder's first page again (messages or conversations); it starts a
   * fresh list when it lands. */
  const requestFirstPage = useCallback(() => {
    pageKind.current = 'first'
    pageBusy.current = true
    if (grouped) {
      setConvWin({ limit: PAGE_SIZE })
      refetchConversations()
    } else {
      setWin({ limit: PAGE_SIZE })
      refetch()
    }
  }, [grouped, refetch, refetchConversations])

  // Reloads the folder from its first page on a new generation. The reloaded page
  // starts a fresh list when it lands (the data effect above).
  const reloadList = useCallback(() => {
    resetList()
    requestFirstPage()
  }, [resetList, requestFirstPage])

  // The folder's numbering changed under the list (a page, live row or action reported
  // a different UIDVALIDITY): its UIDs no longer name the same messages.
  useEffect(() => {
    if (list.stale) reloadList()
  }, [list.stale, reloadList])

  // Runs the search again on a new generation.
  const reloadSearch = useCallback(() => {
    resetSearch()
    refetchSearch()
  }, [resetSearch, refetchSearch])

  // The same for the search results.
  useEffect(() => {
    if (search.stale) reloadSearch()
  }, [search.stale, reloadSearch])

  // Removals (actions, the pane, live events) emptied the loaded rows while older mail
  // remains: load-more needs a last row for its cursor, so start again from the first
  // page. Not during a load (initial, reload or load-more: `loading`/`pageBusy`) nor
  // after a failure; a really empty folder reloads as one page with `hasMore` false,
  // so this cannot repeat. Keyed on `list.pages` too, so a page that lands without
  // adding rows is checked again. Search results load as one page (`hasMore` false).
  const loadedRowsGone =
    folder !== null &&
    list.rows.length === 0 &&
    list.pages.hasMore &&
    !list.pages.loading &&
    list.pages.error === null &&
    !list.stale
  useEffect(() => {
    if (!loadedRowsGone || pageBusy.current) return
    reloadList()
  }, [loadedRowsGone, list.pages, reloadList])

  /** The generation each list is on when an action starts. */
  function currentGenerations(): Generations {
    return { list: listGeneration.current, search: searchGeneration.current }
  }

  /** An action started on `gens` was refused with `uid_validity_changed` for rows of
   * `rowFolders`: reload the search results when it acted on them, and the folder list
   * when it acted on it or on rows of the open folder. Once per action: a list ignores
   * later reports for a generation it has left. */
  function reloadStale(gens: Generations, fromSearch: boolean, rowFolders: string[]) {
    if (fromSearch) searchDispatch({ type: 'uidValidityChanged', generation: gens.search })
    if (!fromSearch || rowFolders.some((rowFolder) => rowFolder === folder)) {
      listDispatch({ type: 'uidValidityChanged', generation: gens.list })
    }
  }

  /** Shows an action's error, reloading what `uid_validity_changed` made stale.
   * `startedAt` is when the action began. */
  function handleActionError(
    err: unknown,
    gens: Generations,
    fromSearch: boolean,
    rowFolder: string,
    startedAt: number,
    retry?: () => void,
  ) {
    report({
      tone: 'danger',
      text: describeActionError(err),
      startedAt,
      action: retry && { label: t('list.notices.retry'), onAction: retry },
    })
    if (isUidValidityChanged(err)) reloadStale(gens, fromSearch, [rowFolder])
  }

  /** Reports a move; its Undo works while the message shows. No Undo without a
   * destination UID (the server lacks UIDPLUS). `undoNow`: Z was pressed while the
   * move was in flight. */
  function reportMoved(undo: PendingUndo | PendingBulkUndo, startedAt: number, undoNow: boolean) {
    const action = undoAction(undo)
    // Moved, but the server didn't say where: nothing to move back. A count of messages
    // moved already says how many can't be undone.
    const counted = undo.type === 'bulk' && (undo.kind === 'bulk_moved' || undo.kind === 'bulk_deleted')
    report({
      tone: 'neutral',
      text: action || counted ? describeUndo(undo) : cantUndo(describeUndo(undo)),
      startedAt,
      action,
      duration: undoSeconds * 1000,
      runNow: undoNow,
    })
  }

  /** The message stays, its Undo busy, until the move back settles. */
  function undoAction(undo: PendingUndo | PendingBulkUndo): NotifyInput['action'] {
    if (undo.type === 'single') {
      return undo.uidInDestFolder === null ? undefined : { label: t('notices.undo'), onAction: () => handleUndo(undo) }
    }
    return undo.items.length === 0 ? undefined : { label: t('notices.undo'), onAction: () => handleUndoBulk(undo) }
  }

  /** The UIDVALIDITY to send with an action on `rowFolder:uid`: the row's own, else (a
   * folder row) the folder's. */
  function uidValidityOf(rowFolder: string, uid: number, isSearchRow: boolean): number | undefined {
    const state = isSearchRow ? search : list
    const key = rowKey(rowFolder, uid)
    const row = state.rows.find((candidate) => keyOf(candidate) === key)
    if (row?.uidValidity !== undefined) return row.uidValidity
    return !isSearchRow && rowFolder === folder ? (list.uidValidity ?? undefined) : undefined
  }

  /** A row was clicked: report it with its folder's UIDVALIDITY. */
  function selectMessage(message: MessageSummary, rowFolder: string) {
    const uidValidity = uidValidityOf(rowFolder, message.uid, isShowingSearchResults)
    onSelectMessage({ folder: rowFolder, message, uidValidity })
  }

  // Cursors off the last loaded page (`list.pages`): ListMessages sorts by envelope
  // date rather than uid, so `before`/`beforeDate` travel together
  // (docs/api/messages.md#list-messages). Single-flight through `pageBusy`; nothing loads on past
  // a failed page until Retry.
  function handleLoadMore() {
    if (pageBusy.current || list.pages.error || list.rows.length === 0 || list.pages.before === null) return
    if (grouped) {
      const cursor = list.pages.cursor
      if (cursor === undefined) return
      pageBusy.current = true
      pageKind.current = 'more'
      setConvWin({ limit: PAGE_SIZE, before: cursor })
      return
    }
    pageBusy.current = true
    pageKind.current = 'more'
    setWin({ limit: PAGE_SIZE, before: list.pages.before, beforeDate: list.pages.beforeDate ?? undefined })
  }

  /** Repeats the failed page request (same window, same kind). */
  function handleRetry() {
    if (pageBusy.current) return
    pageBusy.current = true
    if (grouped) refetchConversations()
    else refetch()
  }

  /** Removes `key` from both lists and returns the row to open next in `from` (the
   * following row, else the preceding one, else `null`) — the current state of the
   * list shown, which the caller passes in. */
  function removeEverywhere(from: ListState, key: string): ListRow | null {
    const next = nextAfterRemoval(from.rows, new Set([key]), key, afterMove)
    listDispatch({ type: 'moved', keys: [key] })
    searchDispatch({ type: 'moved', keys: [key] })
    return next ? { ...next, message: displayMessage(from.previews, next) } : null
  }

  function setFlagsEverywhere(key: string, add: string[], remove: string[]) {
    listDispatch({ type: 'flagsSet', keys: [key], add, remove })
    searchDispatch({ type: 'flagsSet', keys: [key], add, remove })
  }

  /** The rows shown from `changedFolder` follow a whole-folder read change; `uids`
   * limits it to those ranges (an Undo). Conversation rows reload their first page. */
  function followFolderRead(changedFolder: string, read: boolean, uids?: [number, number][]) {
    const touched = (uid: number) => uids === undefined || uids.some(([first, last]) => uid >= first && uid <= last)
    const add = read ? ['\\Seen'] : []
    const remove = read ? [] : ['\\Seen']
    if (grouped && changedFolder === folder) requestFirstPage()
    else {
      const keys = list.rows.filter((row) => row.folder === changedFolder && touched(row.message.uid)).map(keyOf)
      if (keys.length > 0) listDispatch({ type: 'flagsSet', keys, add, remove })
    }
    const searchKeys = search.rows.filter((row) => row.folder === changedFolder && touched(row.message.uid)).map(keyOf)
    if (searchKeys.length > 0) searchDispatch({ type: 'flagsSet', keys: searchKeys, add, remove })
    onFoldersChanged?.()
  }
  const markAllReadIn = useMarkAllRead({ accountId, onChanged: followFolderRead })
  const ensureFolder = useEnsureFolder(accountId, onFoldersChanged)

  const searchInputRef = useRef<HTMLInputElement>(null)
  const filterPanelRef = useRef<FilterPanelHandle>(null)
  /** Where focus goes when what held it is gone; a focused input opens a phone's keyboard. */
  function afterRemovalRef(): RefObject<HTMLElement | null> {
    return window.matchMedia('(pointer: coarse)').matches ? rootRef : searchInputRef
  }

  // No deps array: the handle reads this render's lists and `folder`.
  useImperativeHandle(ref, () => ({
    removeMessage: (rowFolder, uid) => {
      const key = rowKey(rowFolder, uid)
      const row = list.rows.find((r) => keyOf(r) === key) ?? search.rows.find((r) => keyOf(r) === key)
      if (row) {
        paneRemoved.current.set(key, {
          row,
          inSearch: search.rows.some((r) => keyOf(r) === key),
          searchGeneration: searchGeneration.current,
        })
      }
      return removeEverywhere(isShowingSearchResults ? search : list, key)
    },
    restoreMessage: (rowFolder, uid, newUid, rowUidValidity, opened) => {
      const key = rowKey(rowFolder, uid)
      const removed = paneRemoved.current.get(key)
      paneRemoved.current.delete(key)
      const original = removed?.row.message ?? opened
      if (!original) return
      // The restored message has a new UID in `rowFolder` (moving back is a move).
      const message = newUid !== null ? { ...original, uid: newUid } : original
      const rows: ListRow[] = [{ folder: rowFolder, message, uidValidity: rowUidValidity }]
      if (rowFolder === folder) listDispatch({ type: 'liveNew', generation: listGeneration.current, rows })
      if (removed?.inSearch) searchDispatch({ type: 'liveNew', generation: removed.searchGeneration, rows })
    },
    removeConversation: (memberKeys) => {
      const keys = new Set(memberKeys)
      const row = list.rows.find((candidate) =>
        candidate.conversation?.members.some((member) => keys.has(rowKey(member.folder, member.uid))),
      )
      return row ? removeEverywhere(list, keyOf(row)) : null
    },
    conversationChanged: (memberKeys, state) => listDispatch({ type: 'conversationFlags', keys: memberKeys, ...state }),
    markRead: (rowFolder, uid) => setFlagsEverywhere(rowKey(rowFolder, uid), ['\\Seen'], []),
    markUnread: (rowFolder, uid) => setFlagsEverywhere(rowKey(rowFolder, uid), [], ['\\Seen']),
    setFlags: (rowFolder, uid, add, remove) => setFlagsEverywhere(rowKey(rowFolder, uid), add, remove),
    markAllRead: (target) => void markAllReadIn(target),
    canDropOn,
    dropOn,
    uidValidityChanged: (changedFolder) => {
      const gens = currentGenerations()
      if (changedFolder === undefined || changedFolder === folder) {
        listDispatch({ type: 'uidValidityChanged', generation: gens.list })
      }
      if (isShowingSearchResults) searchDispatch({ type: 'uidValidityChanged', generation: gens.search })
    },
    reloadIfFailed: () => {
      if (folder === null || pageBusy.current || list.pages.error === null) return
      // Cached rows are still waiting for the server's first page: they stay until it lands.
      if (list.fromCache) requestFirstPage()
      else if (list.rows.length === 0) reloadList()
    },
    focusSearch: () => searchInputRef.current?.focus(),
    openFilters: () => filterPanelRef.current?.open(),
    focusAfterRemoval: () => afterRemovalRef().current?.focus(),
    focusList,
    rowAction: (action, target) => {
      const key = target ? rowKey(target.folder, target.uid) : focusedRowKey()
      const row = key === null ? undefined : visibleRows.find((candidate) => keyOf(candidate) === key)
      if (!row) return false
      runRowAction(row.message, row.folder, isShowingSearchResults, action)
      return true
    },
    muteSelection: () => {
      if (muteForSelection === null) return false
      muteForSelection.run()
      return true
    },
    applyLive: liveListActions({
      folder,
      grouped,
      listRows: list.rows,
      listDispatch,
      listGeneration,
      requestFirstPage,
    }),
  }))

  /** Messages in `messageFolder` (Sent, Drafts) have no meaningful read state. */
  function ignoresReadState(messageFolder: string): boolean {
    return folderIgnoresReadState(messageFolder, folders)
  }

  function dispatchTo(isSearchRow: boolean): (event: ListEvent) => void {
    return isSearchRow ? searchDispatch : listDispatch
  }

  const { conversationRowOf, runConversationAction, runConversationMute } = conversationActions({
    accountId,
    folder,
    specialFolders,
    list,
    latest,
    listDispatch,
    listGeneration,
    afterMove,
    undoSeconds,
    undoKey,
    t,
    report,
    setBulkPending,
    clearSelections,
    currentGenerations,
    reloadStale,
    reloadList,
    handleActionError,
    onMessageRemoved,
    onFoldersChanged,
    onReadStateChanged,
  })

  const {
    handleToggleRead,
    requestMove,
    handleConfirmDelete,
    handleConfirmPermanentDelete,
    handleToggleFlag,
    handleUndo,
    handleUndoBulk,
  } = rowActions({
    accountId,
    latest,
    listDispatch,
    searchDispatch,
    listGeneration,
    searchGeneration,
    confirmDelete,
    undoKey,
    t,
    report,
    pendingDelete,
    setPendingDelete,
    pendingPermanentDelete,
    setPendingPermanentDelete,
    currentGenerations,
    dispatchTo,
    handleActionError,
    ignoresReadState,
    reloadList,
    reloadSearch,
    removeEverywhere,
    reportMoved,
    uidValidityOf,
    conversationRowOf,
    runConversationAction,
    onMessageRemoved,
    onFoldersChanged,
    onReadStateChanged,
  })

  // Mute is a keyword on the messages: a folder that can't keep keywords can't hold it.
  const muteUnavailableReason =
    folders?.find((candidate) => candidate.name === folder)?.keywords === false
      ? t('notices.unavailable.noKeywords')
      : undefined

  /** Mute or Unmute from a conversation row's menu. */
  function handleToggleMute(message: MessageSummary, rowFolder: string) {
    if (muteUnavailableReason !== undefined) return
    const row = conversationRowOf(rowFolder, message.uid, false)
    if (row) void runConversationMute([row], !row.conversation.muted)
  }

  /** Delete all finished in the open folder: the list reloads from its first
   * page, and an open message of that folder closes. */
  function handleDeletedAll() {
    if (folder === null) return
    clearSelections()
    reloadList()
    const openKey = latest.current.selectedKey
    if (openKey !== null && folderOfKey(openKey) === folder) {
      onMessageRemoved?.(null)
    }
    onFoldersChanged?.()
  }

  // "Select all visible" means exactly what's currently rendered — the
  // folder's loaded rows, or the search results when a search is actually showing
  // (not errored) — never every message the folder holds.
  const shown = isShowingSearchResults ? search : list
  const shownDispatch = dispatchTo(isShowingSearchResults)
  const selection = shown.selection
  const selectionSize = selection.size
  useEffect(() => onSelectionSizeChanged?.(selectionSize), [selectionSize, onSelectionSizeChanged])
  const activeRowKey = shown.activeKey
  const visibleRows = folder === null ? [] : isShowingSearchResults ? search.rows : listRowsOrdered
  const visibleTargets: BulkTarget[] = visibleRows.map((row) => ({ folder: row.folder, uid: row.message.uid }))
  const visibleKeys = visibleRows.map(keyOf)
  const selectedVisibleCount = visibleKeys.filter((key) => selection.has(key)).length
  const allVisibleSelected = visibleKeys.length > 0 && selectedVisibleCount === visibleKeys.length
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected

  function setActiveRowKey(key: string) {
    shownDispatch({ type: 'activeSet', key })
  }

  /** `shiftKey` extends the selection from `lastToggledKey` (the anchor) through
   * `rowFolder:uid` across every row in between, in the order shown. Falls back to a
   * plain single toggle when there's no anchor yet, or the anchor is no longer shown
   * — a range against a stale anchor would be meaningless. */
  function toggleSelected(rowFolder: string, uid: number, shiftKey: boolean) {
    const key = rowKey(rowFolder, uid)
    const anchorIndex = lastToggledKey ? visibleKeys.indexOf(lastToggledKey) : -1
    const targetIndex = visibleKeys.indexOf(key)
    if (shiftKey && anchorIndex !== -1 && targetIndex !== -1) {
      const [start, end] = anchorIndex <= targetIndex ? [anchorIndex, targetIndex] : [targetIndex, anchorIndex]
      shownDispatch({ type: 'selected', targets: visibleTargets.slice(start, end + 1), checked: true })
    } else {
      shownDispatch({ type: 'selected', targets: [{ folder: rowFolder, uid }], checked: !selection.has(key) })
    }
    setLastToggledKey(key)
  }

  /** Focuses the open row, else the row that last had focus, else the first one;
   * false when no row is shown. */
  function focusList(): boolean {
    const keys = new Set(visibleKeys)
    const key = [selectedKey, activeRowKey, visibleKeys[0]].find((candidate) => candidate != null && keys.has(candidate))
    if (key == null) return false
    const button = rootRef.current?.querySelector<HTMLElement>(`[data-row-key="${CSS.escape(key)}"] [data-row-open]`)
    if (!button) return false
    button.focus()
    return true
  }

  /** Escape in the search field: clears the query, else leaves the field for the list. */
  function handleSearchEscape() {
    if (searchQuery !== '') {
      changeSearchQuery('')
      return
    }
    if (!focusList()) searchInputRef.current?.blur()
  }

  /** The row whose open button has focus in this list, if any. */
  function focusedRowKey(): string | null {
    const active = document.activeElement
    if (!(active instanceof HTMLElement) || !rootRef.current?.contains(active)) return null
    return active.closest<HTMLElement>('[data-row-key]')?.dataset.rowKey ?? null
  }

  /** A row's E # U X (or Delete key) action, through the same handlers as its buttons
   * and swipes. Archive in Archive moves back to Inbox, and Delete in Trash deletes
   * for good, after asking. */
  function runRowAction(message: MessageSummary, rowFolder: string, isSearchRow: boolean, action: RowAction) {
    const archive = specialFolders?.archive
    const trash = specialFolders?.trash
    switch (action) {
      case 'archive':
        if (!specialFolders) return
        if (rowFolder === archive) {
          void requestMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow)
          return
        }
        if (archive) {
          void requestMove(message, rowFolder, archive, 'archived', isSearchRow)
          return
        }
        void folderFor('archive', null).then((dest) => {
          if (dest) void requestMove(message, rowFolder, dest, 'archived', isSearchRow)
        })
        return
      case 'delete':
        if (!specialFolders) return
        if (rowFolder === trash) {
          setPendingPermanentDelete({ message, messageFolder: rowFolder, isSearchRow })
          return
        }
        if (trash) {
          void requestMove(message, rowFolder, trash, 'deleted', isSearchRow)
          return
        }
        void folderFor('trash', null).then((dest) => {
          if (dest) void requestMove(message, rowFolder, dest, 'deleted', isSearchRow)
        })
        return
      case 'toggleRead':
        void handleToggleRead(message, rowFolder, isSearchRow)
        return
      case 'toggleSelect':
        toggleSelected(rowFolder, message.uid, false)
        return
      case 'restore':
        void requestMove(message, rowFolder, 'INBOX', 'moved', isSearchRow)
        return
      case 'reply':
      case 'replyAll':
      case 'forward': {
        // Open it as a click would, then compose once it has loaded.
        const uidValidity = uidValidityOf(rowFolder, message.uid, isSearchRow)
        const row = { folder: rowFolder, message, uidValidity }
        onSelectMessage(row)
        onComposeFrom?.(row, action)
        return
      }
      case 'openWindow':
        openMessageWindow(
          { accountId, folder: rowFolder, uid: message.uid, uidValidity: uidValidityOf(rowFolder, message.uid, isSearchRow) },
          (path) => void navigate(path),
        )
        return
      case 'toggleMute':
        if (!isSearchRow) handleToggleMute(message, rowFolder)
        return
      case 'spam': {
        const spam = spamMove(rowFolder)
        if (spam) void requestMove(message, rowFolder, spam.destFolder, spam.kind, isSearchRow)
        else if (canMakeSpamFolder) {
          void folderFor('junk', null).then((dest) => {
            if (dest) void requestMove(message, rowFolder, dest, 'spam', isSearchRow)
          })
        }
        return
      }
    }
  }

  /** No Spam folder yet: Report spam makes one. */
  const canMakeSpamFolder = folders != null && spamFolder === null

  /** The folder for `role`, made first when the account has none (Archive, Delete and
   * Report spam work on any account); `null` once the reason it couldn't be is shown. */
  async function folderFor(role: EnsurableRole, known: string | null | undefined): Promise<string | null> {
    const startedAt = Date.now()
    try {
      return await ensureFolder(role, known)
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      return null
    }
  }

  /** Where Spam / Not spam takes a message of `rowFolder`: Not spam to Inbox
   * in Spam, else Spam; `null` without a Spam folder (or, in Spam, without an Inbox). */
  function spamMove(rowFolder: string): { destFolder: string; kind: 'spam' | 'not_spam' } | null {
    if (notSpamNoInbox(rowFolder)) return null
    if (holdsSpam(rowFolder, spamFolder, specialFolders)) return { destFolder: 'INBOX', kind: 'not_spam' }
    if (spamFolder === null) return null
    return { destFolder: spamFolder, kind: 'spam' }
  }

  /** In Spam without an Inbox, Not spam has nowhere to go: it shows, disabled, with why,
   * and nothing may fall back to reporting it as spam into the folder it is already in. */
  function notSpamNoInbox(rowFolder: string): boolean {
    return holdsSpam(rowFolder, spamFolder, specialFolders) && inboxFolder === null
  }

  /** Shift + ↑/↓: ticks every row from the anchor (the last toggled
   * row, else `fromKey`, the row the move started on) through `toKey`, like
   * Shift-click. The anchor stays put, so further moves extend from it. */
  function selectRange(fromKey: string, toKey: string) {
    const anchor = lastToggledKey !== null && visibleKeys.includes(lastToggledKey) ? lastToggledKey : fromKey
    const anchorIndex = visibleKeys.indexOf(anchor)
    const targetIndex = visibleKeys.indexOf(toKey)
    if (anchorIndex === -1 || targetIndex === -1) return
    const [start, end] = anchorIndex <= targetIndex ? [anchorIndex, targetIndex] : [targetIndex, anchorIndex]
    shownDispatch({ type: 'selected', targets: visibleTargets.slice(start, end + 1), checked: true })
    setLastToggledKey(anchor)
  }

  // The select-all box is the only way out of a selection: with every visible row
  // ticked, a click clears the whole selection (both lists and the shift-click anchor).
  function handleToggleSelectAllVisible() {
    if (allVisibleSelected) {
      clearSelections()
      return
    }
    shownDispatch({ type: 'selected', targets: visibleTargets, checked: true })
  }

  /** Applies a bulk request's *successful* per-target results to whichever list(s)
   * hold each affected message, reading the lists as they are now (after the request)
   * through `latest`. Failed targets are left untouched. */
  function applyBulkSuccess(
    kind: BulkActionKind,
    succeeded: BulkActionResultItem[],
    /** Where the bulk request moved/deleted these messages *to* — the picked Move
     * destination, or the resolved Trash folder for a bulk delete. `undefined` skips
     * undo rather than offering it against an unknown folder. */
    undoDestFolder: string | undefined,
  ): PendingBulkUndo | null {
    if (succeeded.length === 0) return null
    const successKeys = new Set(succeeded.map((r) => rowKey(r.folder, r.uid)))

    if (kind === 'permanent_delete') {
      // Gone for good: the rows go, and there is nothing to undo.
      const now = latest.current
      const from = now.showingSearch ? now.search : now.list
      const openKey = now.selectedKey
      const openWasRemoved = openKey !== null && successKeys.has(openKey)
      const next = openWasRemoved ? nextAfterRemoval(from.rows, successKeys, openKey, afterMove) : null
      listDispatch({ type: 'moved', keys: [...successKeys] })
      searchDispatch({ type: 'moved', keys: [...successKeys] })
      if (openWasRemoved) onMessageRemoved?.(next ? { ...next, message: displayMessage(from.previews, next) } : null)
      return null
    }

    if (isMoveKind(kind)) {
      const now = latest.current
      const messagesIn = (state: ListState) =>
        new Map(
          state.rows
            .filter((row) => successKeys.has(keyOf(row)))
            .map((row) => [keyOf(row), displayMessage(state.previews, row)] as const),
        )
      const inList = messagesIn(now.list)
      const inSearch = messagesIn(now.search)
      const openKey = now.selectedKey
      const openWasRemoved = openKey !== null && successKeys.has(openKey)
      const from = now.showingSearch ? now.search : now.list
      const next = openWasRemoved ? nextAfterRemoval(from.rows, successKeys, openKey, afterMove) : null

      const keys = [...successKeys]
      listDispatch({ type: 'moved', keys })
      searchDispatch({ type: 'moved', keys })

      if (openWasRemoved) {
        onMessageRemoved?.(next ? { ...next, message: displayMessage(from.previews, next) } : null)
      }

      if (!undoDestFolder) return null
      // Only targets both (a) shown locally (so there's a message to restore) and (b)
      // confirmed with a destination UID (no UIDPLUS means no reliable address to move
      // back) make it into `items`; `succeededCount` still reflects everything the
      // request succeeded at, so the message can distinguish "moved" from "undoable."
      const items: BulkUndoItem[] = []
      succeeded.forEach((r) => {
        const key = rowKey(r.folder, r.uid)
        const message = inList.get(key) ?? inSearch.get(key)
        const uidInDestFolder = r.newUid ?? null
        if (!message || uidInDestFolder === null) return
        items.push({
          message,
          sourceFolder: r.folder,
          uidInDestFolder,
          destUidValidity: r.uidValidity,
          inList: inList.has(key),
          inSearch: inSearch.has(key),
        })
      })
      return {
        type: 'bulk',
        kind: BULK_UNDO_KIND[kind],
        destFolder: undoDestFolder,
        succeededCount: succeeded.length,
        items,
      }
    }

    // The four `set_flags`-derived kinds: apply the same add/remove pair every
    // successful target got, in both lists.
    const keys = [...successKeys]
    listDispatch({ type: 'flagsSet', keys, ...flagChange(kind) })
    searchDispatch({ type: 'flagsSet', keys, ...flagChange(kind) })
    if (kind === 'mark_read' || kind === 'mark_unread') {
      // Keeps `App.tsx`'s explicit-unread protection set in sync with every row this
      // bulk action changed, in whichever folder it lives.
      succeeded.forEach((r) => onReadStateChanged?.(r.folder, r.uid, kind === 'mark_read'))
    }
    // The set_flags-derived kinds have no Undo, same as the row-level toggles.
    return null
  }

  /** Runs one bulk action against the whole current selection. Enforces the
   * client-side batch-cap guard BEFORE ever calling
   * `bulkMessageAction`. On a fully-successful response the selection clears;
   * on any per-target failure it's left alone so the person can see exactly
   * what failed and retry. */
  async function handleBulkAction(kind: BulkActionKind, destFolder?: string) {
    if (folder === null) return
    if ((kind === 'spam' || kind === 'not_spam') && notSpamNoInbox(folder)) return
    // Delete and Report spam with no Trash or Spam folder yet make it first, so the server
    // finds it and Undo knows where the messages went.
    if (kind === 'delete' && !specialFolders?.trash) {
      const trash = await folderFor('trash', null)
      if (!trash) return
      destFolder = trash
    }
    if (kind === 'spam' && !destFolder) {
      const junk = await folderFor('junk', null)
      if (!junk) return
      destFolder = junk
    }
    if (grouped && !isShowingSearchResults) {
      const rows = list.rows.filter((row) => selection.has(keyOf(row))).filter(isConversationRow)
      return runConversationAction(kind, rows, { destFolder, fromSelection: true })
    }
    // Read state means nothing in Sent and Drafts: a mixed selection marks only the rest.
    const targets = Array.from(selection.values()).filter(
      (t) => (kind !== 'mark_read' && kind !== 'mark_unread') || !ignoresReadState(t.folder),
    )
    if (targets.length === 0) return
    const startedAt = Date.now()
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      report({ tone: 'danger', text: t('list.notices.maxMessages', { count: BULK_ACTION_MAX_TARGETS }), startedAt })
      return
    }
    setBulkPending(true)
    const gens = currentGenerations()
    const fromSearch = isShowingSearchResults
    const undoable = isMoveKind(kind) ? undoKey?.startUndoable() : undefined
    try {
      const request = buildBulkRequest(kind, targets, destFolder)
      const { results } = await bulkMessageAction(accountId, request)
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      // A target refused for a changed folder numbering: reload once.
      const staleTargets = failed.filter(isUidValidityChangedResult)
      if (staleTargets.length > 0) {
        reloadStale(
          gens,
          fromSearch,
          staleTargets.map((r) => r.folder),
        )
      }
      // Delete has no explicit destFolder of its own (the server resolves Trash),
      // but Undo still needs to know where these messages actually ended up.
      const undoDestFolder = kind === 'delete' ? (destFolder ?? specialFolders?.trash ?? undefined) : destFolder
      const bulkUndo = applyBulkSuccess(kind, succeeded, undoDestFolder)
      // One message: the failures (with the Undo for what did move), else the move.
      const undoNow = undoable?.undoRequested ?? false
      if (failed.length > 0) {
        report({
          tone: 'danger',
          text: describeBulkFailures(kind, failed.length),
          startedAt,
          action: bulkUndo ? undoAction(bulkUndo) : undefined,
          runNow: undoNow,
        })
      } else if (bulkUndo) {
        reportMoved(bulkUndo, startedAt, undoNow)
      } else if (kind === 'permanent_delete') {
        report({ tone: 'neutral', text: t('list.notices.deleted'), startedAt })
      }
      if (failed.length === 0) {
        clearSelections()
      }
      if (succeeded.length > 0) {
        onFoldersChanged?.()
      }
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) {
        reloadStale(
          gens,
          fromSearch,
          targets.map((t) => t.folder),
        )
      }
    } finally {
      undoable?.done()
      setBulkPending(false)
    }
  }

  /** Gate in front of `handleBulkAction` for its two potentially costly kinds
   * ('move' — including Archive — and 'delete'): above `LARGE_BULK_ACTION_THRESHOLD`
   * targets, this asks first via `pendingLargeBulkAction`. */
  function requestBulkAction(kind: 'move' | 'delete', destFolder?: string) {
    // Confirm delete: "several" is the size rule, "always" asks for every
    // delete, "never" asks for none. Moves keep the size rule.
    const confirm =
      kind === 'delete' && confirmDelete !== 'several'
        ? confirmDelete === 'always'
        : selection.size > LARGE_BULK_ACTION_THRESHOLD
    if (confirm) {
      setPendingLargeBulkAction({ kind, destFolder })
      return
    }
    void handleBulkAction(kind, destFolder)
  }

  /** What a drag carries toward the sidebar: the ticked rows when it began on one of
   * them, else that one row. */
  const dragging = useRef<
    { kind: 'row'; message: MessageSummary; rowFolder: string; isSearchRow: boolean } | { kind: 'selection' } | null
  >(null)
  // Ends the watch for an abandoned drag. A screenshot or app switch can swallow
  // `dragend`, which would leave the next folder hover believing a drag is live.
  const stopDragWatch = useRef<(() => void) | null>(null)
  function endRowDrag() {
    stopDragWatch.current?.()
    stopDragWatch.current = null
    dragging.current = null
    onRowDrag?.(null)
  }
  function handleRowDragStart(event: DragEvent, message: MessageSummary, rowFolder: string, isSearchRow: boolean, key: string) {
    const ticked = selection.has(key)
    dragging.current = ticked ? { kind: 'selection' } : { kind: 'row', message, rowFolder, isSearchRow }
    startMessagesDrag(event, ticked ? selection.size : 1)
    stopDragWatch.current = whileDragging(() => {
      stopDragWatch.current = null
      dragging.current = null
      onRowDrag?.(null)
    }, { native: true })
    if (ticked) return
    // The row as listed, with its folder's UIDVALIDITY and its conversation, so a tile
    // opened from it acts on exactly this message.
    const listed = listShown.find((row) => keyOf(row) === key) ?? searchResultsList.find((row) => keyOf(row) === key)
    onRowDrag?.(listed ?? { folder: rowFolder, message })
  }

  /** Whether `target` takes the drag: not where it came from, and a folder mail can be
   * filed in (Move to's own list). */
  function canDropOn(target: Folder): boolean {
    const drag = dragging.current
    if (drag === null || refusesMovedMail(target) || target.attributes.includes('\\Noselect')) return false
    return target.name !== (drag.kind === 'row' ? drag.rowFolder : folder)
  }

  /** A drop does what the folder's own button does: Trash deletes, Spam reports spam,
   * Archive archives, anywhere else is Move; each with its question and Undo. */
  function dropOn(target: string) {
    const drag = dragging.current
    endRowDrag()
    if (drag === null) return
    const trash = specialFolders?.trash
    const archive = specialFolders?.archive
    if (drag.kind === 'row') {
      const { message, rowFolder, isSearchRow } = drag
      if (target === trash) runRowAction(message, rowFolder, isSearchRow, 'delete')
      else if (target === spamFolder) runRowAction(message, rowFolder, isSearchRow, 'spam')
      else if (target === archive) runRowAction(message, rowFolder, isSearchRow, 'archive')
      else void requestMove(message, rowFolder, target, 'moved', isSearchRow)
      return
    }
    if (target === trash) requestBulkAction('delete')
    else if (target === spamFolder) void handleBulkAction('spam', target)
    else requestBulkAction('move', target)
  }

  /** Delete forever… for the ticked rows in Trash: always asks, as there is no Undo. */
  const [permanentBulkPending, setPermanentBulkPending] = useState(false)
  function requestPermanentBulkDelete() {
    setPermanentBulkPending(true)
  }

  async function handleConfirmLargeBulkAction() {
    if (!pendingLargeBulkAction) return
    const { kind, destFolder } = pendingLargeBulkAction
    setPendingLargeBulkAction(null)
    await handleBulkAction(kind, destFolder)
  }

  // The rail is icon-only now (folder-list.tsx) — this header is the only place the
  // selected folder's actual name is visible outside a tooltip.
  const trimmedSearchQuery = searchQuery.trim()
  const isViewingTrash = folder !== null && specialFolders?.trash === folder
  const isViewingArchive = folder !== null && specialFolders?.archive === folder
  const isViewingSpam = folder !== null && holdsSpam(folder, spamFolder, specialFolders)
  // The open folder as the folder list has it: its total (`exists`, kept current by live
  // events) and the snapshot Delete all takes.
  const openFolder = folder === null ? undefined : folders?.find((candidate) => candidate.name === folder)
  const folderTotal = openFolder?.exists
  // The header's number means what the folder list's does beside the same folder: unread mail in
  // Inbox and the person's own folders, how many drafts in Drafts, none elsewhere or when off.
  const unreadCounts = usePreference('unreadCounts')
  const headerCount = ((): { value: number; label: string } | undefined => {
    if (openFolder === undefined || !unreadCounts || hasActiveSearch) return undefined
    const role = folderRole(openFolder.name, openFolder.attributes)
    const label = displayFolderName(openFolder.name, folders)
    if (role === 'drafts') {
      const drafts = openFolder.exists
      return drafts > 0 ? { value: drafts, label: t('shell.folderList.drafts', { folder: label, count: drafts }) } : undefined
    }
    if (role !== 'inbox' && role !== null) return undefined
    const unread = openFolder.unseen
    return unread > 0 ? { value: unread, label: t('shell.folderList.unread', { folder: label, count: unread }) } : undefined
  })()

  // Rejects is shown as Refused inside Spam: a row at the top of Spam opens it (its total, since
  // nothing there is ever counted as unread), and its title leads back to Spam.
  const rejects = rejectsFolder(folders, specialFolders)
  const folderLink = (name: string) => ({
    href: mailPath(name),
    onOpen: () => {
      if (onSelectFolder) onSelectFolder(name)
      else void navigate(mailPath(name))
    },
  })
  const refusedRow =
    folder !== null && folder === spamFolder && rejects !== null && rejects.exists > 0 && !hasActiveSearch
      ? { label: folderDisplayName(rejects.name, 'rejects'), count: rejects.exists, ...folderLink(rejects.name) }
      : undefined
  const parentFolder =
    folder !== null && rejects !== null && folder === rejects.name && spamFolder !== null
      ? { label: displayFolderName(spamFolder, folders), ...folderLink(spamFolder) }
      : undefined

  const moveDestinations = (folders ?? []).filter(
    (candidate) => candidate.name !== folder && !refusesMovedMail(candidate),
  )

  const bulkModeActive = selection.size > 0
  const touch = useTouch()
  // Sent and Drafts have no read/unread toggle (`folderIgnoresReadState`).
  const readTargets = Array.from(selection.values()).filter((t) => !ignoresReadState(t.folder))

  /** Looks up a checked target's actual row so the merged read/unread and
   * flag/unflag toggle buttons can inspect real flags for a bulk selection. */
  function findSelectedRow(target: BulkTarget): ListRow | undefined {
    const key = rowKey(target.folder, target.uid)
    return listShown.find((r) => keyOf(r) === key) ?? searchResultsList.find((r) => keyOf(r) === key)
  }

  /** Merges "Mark read"/"Mark unread" (and "Flag"/"Unflag") into one toggle button
   * each, mirroring Gmail: a mixed selection toggles toward "mark read". A conversation
   * row is unread or flagged when any member is. */
  const toolbarIsUnread = readTargets.some((t) => {
    const row = findSelectedRow(t)
    if (!row) return false
    return row.conversation ? row.conversation.unread : !row.message.flags.includes('\\Seen')
  })
  // Mute takes conversations: on ticked conversation rows, Unmute when every one is muted.
  const selectedConversations =
    grouped && !isShowingSearchResults ? list.rows.filter((row) => selection.has(keyOf(row))).filter(isConversationRow) : []
  const toolbarIsMuted = selectedConversations.length > 0 && selectedConversations.every((row) => row.conversation.muted)
  const muteForSelection =
    selectedConversations.length === 0
      ? null
      : {
          muted: toolbarIsMuted,
          run: () => {
            if (muteUnavailableReason === undefined) {
              void runConversationMute(selectedConversations, !toolbarIsMuted, { fromSelection: true })
            }
          },
          unavailableReason: muteUnavailableReason,
        }
  const toolbarIsFlagged = !Array.from(selection.values()).some((t) => {
    const row = findSelectedRow(t)
    if (!row) return false
    return row.conversation ? !row.conversation.flagged : !row.message.flags.includes('\\Flagged')
  })

  // A right-click on a ticked row: the selection bar's actions, as one menu.
  // Report spam with no Spam folder yet: the bulk action makes it first.
  const spamForSelection: { destFolder: string; kind: 'spam' | 'not_spam'; unavailableReason?: string } | null =
    folder === null
      ? null
      : notSpamNoInbox(folder)
        ? { destFolder: '', kind: 'not_spam', unavailableReason: t('notices.unavailable.noInbox') }
        : (spamMove(folder) ?? (canMakeSpamFolder ? { destFolder: '', kind: 'spam' } : null))

  /** Archive (Unarchive in Archive) for the ticked rows, making Archive first if needed. */
  function archiveSelection() {
    if (isViewingArchive) {
      requestBulkAction('move', 'INBOX')
      return
    }
    if (specialFolders?.archive) {
      requestBulkAction('move', specialFolders.archive)
      return
    }
    void folderFor('archive', null).then((dest) => {
      if (dest) requestBulkAction('move', dest)
    })
  }

  const selectionMenu: RowMenuAction[] = needingServer([
    ...(readTargets.length > 0
      ? [
          {
            id: 'read' as const,
            group: 1,
            label: toolbarIsUnread ? t('list.actions.markRead') : t('list.actions.markUnread'),
            icon: toolbarIsUnread ? <MailOpenIcon /> : <MailIcon />,
            run: () => void handleBulkAction(toolbarIsUnread ? 'mark_read' : 'mark_unread'),
          },
        ]
      : []),
    {
      id: 'flag',
      group: 1,
      label: toolbarIsFlagged ? t('list.actions.unflag') : t('list.actions.flag'),
      icon: toolbarIsFlagged ? <FlagOffIcon /> : <FlagIcon />,
      run: () => void handleBulkAction(toolbarIsFlagged ? 'unflag' : 'flag'),
    },
    ...(muteForSelection
      ? [
          {
            id: 'mute' as const,
            group: 1,
            label: muteForSelection.muted ? t('list.actions.unmute') : t('list.actions.mute'),
            icon: muteForSelection.muted ? <BellIcon /> : <BellOffIcon />,
            run: muteForSelection.run,
            unavailableReason: muteForSelection.unavailableReason,
          },
        ]
      : []),
    ...(moveDestinations.length > 0
      ? [
          {
            id: 'move' as const,
            group: 2,
            label: t('list.actions.moveTo'),
            icon: <FolderInputIcon />,
            run: () => undefined,
            submenu: moveDestinations.map((candidate) => ({
              id: candidate.name,
              label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
              run: () => requestBulkAction('move', candidate.name),
            })),
          },
        ]
      : []),
    ...(isViewingTrash
      ? [{ id: 'restore' as const, group: 2, label: t('list.actions.restore'), icon: <Undo2Icon className="rtl:-scale-x-100" />, run: () => requestBulkAction('move', 'INBOX') }]
      : specialFolders
        ? [
            {
              id: 'archive' as const,
              group: 2,
              label: isViewingArchive ? t('list.actions.unarchive') : t('list.actions.archive'),
              icon: isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
              run: archiveSelection,
            },
          ]
        : []),
    ...(spamForSelection
      ? [
          {
            id: 'spam' as const,
            group: 2,
            label: spamForSelection.kind === 'spam' ? t('list.actions.reportSpam') : t('list.actions.notSpam'),
            icon: spamForSelection.kind === 'spam' ? <ShieldAlertIcon /> : <ShieldCheckIcon />,
            run: () => void handleBulkAction(spamForSelection.kind, spamForSelection.destFolder),
            unavailableReason: spamForSelection.unavailableReason,
          },
        ]
      : []),
    ...(isViewingTrash
      ? [
          {
            id: 'delete' as const,
            group: 3,
            label: t('list.actions.deleteForever'),
            icon: <Trash2Icon />,
            run: requestPermanentBulkDelete,
            destructive: true,
          },
        ]
      : specialFolders
        ? [{ id: 'delete' as const, group: 3, label: t('common.delete'), icon: <Trash2Icon />, run: () => requestBulkAction('delete') }]
        : []),
  ], offlineReason)

  const selectionActions: SelectionActionsProps = {
    specialFolders,
    folders,
    selectionSize: selection.size,
    bulkPending,
    showReadToggle: readTargets.length > 0,
    toolbarIsUnread,
    toolbarIsFlagged,
    isViewingArchive,
    isViewingTrash,
    spam: spamForSelection,
    mute: muteForSelection,
    moveDestinations,
    handleBulkAction,
    requestBulkAction,
    onArchive: archiveSelection,
    onDeleteForever: requestPermanentBulkDelete,
  }
  const selectionBar = bulkModeActive && (
    <SelectionBar
      {...selectionActions}
      allVisibleSelected={allVisibleSelected}
      someVisibleSelected={someVisibleSelected}
      onToggleSelectAllVisible={handleToggleSelectAllVisible}
      onClear={clearSelections}
    />
  )

  return (
    <div ref={rootRef} tabIndex={-1} className="flex h-full flex-col outline-none">
      {/* No folder yet (folders loading or failed): the bar keeps its place, and the phone
          still needs the menu. */}
      {folder === null && (
        <div className="flex shrink-0 flex-col">
          <div className="flex h-pane-bar shrink-0 items-center border-b px-3">
            {menuButton}
            <div className="ms-auto">{endButton}</div>
          </div>
          {notices}
        </div>
      )}
      {folder !== null && (
        <MessageListHeader
          folder={folder}
          folderLabel={displayFolderName(folder, folders)}
          parent={parentFolder}
          liveReconnecting={liveReconnecting}
          menuButton={menuButton}
          endButton={endButton}
          selectionBar={selectionBar}
          onEmpty={isViewingTrash || isViewingSpam ? () => setDeleteAllOpen(true) : undefined}
          emptyDisabled={folderTotal === 0}
          // Only with unread mail to clear; Trash and Spam keep Empty there, and the folder
          // menu still has it.
          onMarkAllRead={
            openFolder &&
            openFolder.unseen > 0 &&
            !hasActiveSearch &&
            !isViewingTrash &&
            !isViewingSpam &&
            !folderIgnoresReadState(openFolder.name, folders)
              ? () => void markAllReadIn(openFolder)
              : undefined
          }
          count={headerCount}
          searchQuery={searchQuery}
          setSearchQuery={changeSearchQuery}
          searchInputRef={searchInputRef}
          filterPanelRef={filterPanelRef}
          onSearchEscape={handleSearchEscape}
          trimmedSearchQuery={trimmedSearchQuery}
          searchScope={searchScope}
          setSearchScope={changeSearchScope}
          searchFilters={searchFilters}
          setSearchFilters={changeSearchFilters}
          notices={notices}
        />
      )}
      <MessageListBody
        folder={folder}
        selectedKey={selectedKey}
        highlightKey={highlightKey}
        specialFolders={specialFolders}
        onSelectMessage={selectMessage}
        listRows={listOrdered}
        refused={refusedRow}
        folderLabelOf={(name) => displayFolderName(name, folders)}
        ownAddresses={ownAddresses}
        hasMore={list.pages.hasMore}
        loading={(grouped ? convLoading : loading) || list.pages.loading}
        error={list.pages.error}
        fromCache={list.fromCache}
        onLoadMore={handleLoadMore}
        onRetry={handleRetry}
        hasActiveSearch={hasActiveSearch}
        searchError={searchError}
        searchLoading={searchLoading}
        searchResultsList={searchResultsList}
        searchScope={searchScope}
        trimmedSearchQuery={trimmedSearchQuery}
        searchSkipped={searchSkipped}
        selection={selection}
        activeRowKey={activeRowKey}
        visibleKeys={visibleKeys}
        setActiveRowKey={setActiveRowKey}
        toggleSelected={toggleSelected}
        selectRange={selectRange}
        ignoresReadState={ignoresReadState}
        listsRecipients={(rowFolder) => folderListsRecipients(rowFolder, folders)}
        onRowAction={runRowAction}
        selectionMenu={selectionMenu}
        moveDestinations={moveDestinations.map((candidate) => ({
          value: candidate.name,
          label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
        }))}
        spamKind={(rowFolder) => {
          if (notSpamNoInbox(rowFolder)) return 'not_spam_no_inbox'
          const spam = spamMove(rowFolder)
          if (spam === null) return canMakeSpamFolder ? 'spam' : null
          return spam.kind
        }}
        onRowDragStart={handleRowDragStart}
        onRowDragEnd={endRowDrag}
        scheduleOf={scheduleOf}
        onToggleRead={handleToggleRead}
        onToggleFlag={handleToggleFlag}
        onToggleMute={handleToggleMute}
        muteUnavailableReason={muteUnavailableReason}
        onMove={requestMove}
      />
      {/* On touch the bulk actions sit along the bottom, where the thumb is. */}
      {touch && bulkModeActive && <SelectionBottomBar {...selectionActions} />}

      <DeleteAllDialog
        open={deleteAllOpen}
        onOpenChange={setDeleteAllOpen}
        accountId={accountId}
        folder={openFolder ?? null}
        specialFolders={specialFolders}
        onDeleted={handleDeletedAll}
        onFoldersChanged={onFoldersChanged}
        focusAfterDeleted={afterRemovalRef()}
      />

      <ConfirmDeleteDialog
        open={pendingDelete !== null}
        onCancel={() => setPendingDelete(null)}
        onConfirm={handleConfirmDelete}
      />

      <ConfirmPermanentDeleteDialog
        open={pendingPermanentDelete !== null}
        onCancel={() => setPendingPermanentDelete(null)}
        onConfirm={() => void handleConfirmPermanentDelete()}
      />
      <ConfirmPermanentDeleteDialog
        open={permanentBulkPending}
        count={selection.size}
        onCancel={() => setPermanentBulkPending(false)}
        onConfirm={() => {
          setPermanentBulkPending(false)
          void handleBulkAction('permanent_delete')
        }}
      />

      <LargeBulkActionDialog
        pendingAction={pendingLargeBulkAction}
        selectionSize={selection.size}
        folders={folders}
        bulkPending={bulkPending}
        loadedOnly={
          !isShowingSearchResults && allVisibleSelected && selection.size === visibleKeys.length && list.pages.hasMore
        }
        folder={folder}
        onCancel={() => setPendingLargeBulkAction(null)}
        onConfirm={() => void handleConfirmLargeBulkAction()}
        onDeleteAll={
          openFolder === undefined
            ? undefined
            : () => {
                setPendingLargeBulkAction(null)
                setDeleteAllOpen(true)
              }
        }
      />
    </div>
  )
})
