/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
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
 * The header's search input (`useMessageSearch`,
 * `specs/006-search-and-folder-management-frontend`) searches either the open folder
 * or every folder (a scope toggle) and renders `SearchResult[]` through the exact same
 * row markup as the normal accumulated list — each row's action handlers use the
 * *result's own* folder (which may differ from the folder currently open) rather than
 * assuming every visible row lives in `folder`, since an all-folders search result can
 * belong to any folder.
 *
 * "Empty" (specs/023, replacing 004's Empty trash) lives in this header while Trash or
 * Spam is open: a whole-folder action, reachable with no message open. It and the
 * select-all prompt's link open `DeleteAllDialog`, which deletes every message the
 * folder held when the person confirmed. The header also shows the folder's total
 * (its `exists`, kept current by live events through the folder list), except during a
 * search.
 */
import { forwardRef, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useReducer, useRef, useState, type DragEvent, type RefObject } from 'react'
import { useLocation, useNavigate } from 'react-router'
import {
  ApiError,
  BULK_ACTION_MAX_TARGETS,
  bulkMessageAction,
  isUidValidityChanged,
  isUidValidityChangedResult,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
} from '@/lib/api'
import { fetchAllPreviews, useMessages, type MessageWindow } from '@/hooks/use-messages'
import { useConversations, type ConversationWindow } from '@/hooks/use-conversations'
import { useMessageSearch } from '@/hooks/use-message-search'
import { useScheduled } from '@/hooks/use-scheduled'
import type {
  BulkActionResultItem,
  BulkTarget,
  ConversationRow,
  Folder,
  MessageRef,
  MessageSummary,
  ScheduledItem,
  SearchFilters,
  SearchScope,
} from '@/lib/api-types'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { useNotify, useUndoKey, type NotifyInput } from '@/context/notify-context'
import { usePreference } from '@/hooks/use-preference'
import { useMarkAllRead } from '@/hooks/use-mark-all-read'
import { useEnsureFolder, type EnsurableRole } from '@/hooks/use-ensure-folder'
import { startMessagesDrag } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { useT } from '@/i18n'
import { ConfirmDeleteDialog, ConfirmPermanentDeleteDialog, LargeBulkActionDialog } from './bulk-actions'
import { DeleteAllDialog } from '@/components/delete-all-dialog'
import { folderDisplayName, folderIgnoresReadState, folderListsRecipients, folderRole, inboxFolderName, junkFolderName } from '@/lib/folder-role'
import { hasFilters, searchOf, withSearch } from '@/lib/mail-route'
import { openMessageWindow } from '@/lib/read-window'
import { cancelPrefetch, prefetchFirstPage } from '@/lib/mail-cache/prefetch'
import { dropFolderIfRenumbered, readFirstPage, saveFirstPage } from '@/lib/mail-cache/store'
import {
  buildBulkRequest,
  clearJunkKeyword,
  describeActionError,
  describeBulkFailures,
  describeMessagesMoved,
  cantUndo,
  describeMove,
  describeUndo,
  displayFolderName,
  isComposeOnlyFolder,
  isMoveKind,
  markOneSpam,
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
  type ConversationInfo,
  type ListEvent,
  type ListRow,
  type ListState,
  conversationListRow,
  knownPreviews,
  liveConversationFlags,
} from './list-state'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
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
import { MessageListHeader, SelectionBar } from './toolbar'
import {
  LARGE_BULK_ACTION_THRESHOLD,
  PAGE_SIZE,
  type BulkActionKind,
  type BulkUndoItem,
  type MessageListHandle,
  type MessageListProps,
  type MoveKind,
  type PendingBulkUndo,
  type PendingUndo,
  type RowAction,
  type RowMenuAction,
} from './types'

/** The generation of the folder list and of the search results when an action started. */
interface Generations {
  list: number
  search: number
}

/** A row of the folder list that is a conversation. */
type ConversationListRow = ListRow & { conversation: ConversationInfo }

function isConversationRow(row: ListRow | undefined): row is ConversationListRow {
  return row?.conversation !== undefined
}

/** A conversation move made from the list, kept only in its bottom message's Undo: each
 * restorable row and where each of its moved members went. */
interface ConversationUndo {
  generation: number
  sourceFolder: string
  destFolder: string
  /** A Spam: Undo also removes `$Junk` from what it moves back. */
  spam: boolean
  rows: { row: ConversationListRow; moves: { member: MessageRef; newUid: number; destUidValidity?: number }[] }[]
}

/** Undo's target no longer exists where it was moved to (removed, or the destination's
 * numbering changed), so retrying cannot succeed. */
function isUndoTargetGone(err: unknown): boolean {
  return (err instanceof ApiError && err.code === 'not_found') || isUidValidityChanged(err)
}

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
    notices,
    onSelectionSizeChanged,
    conversations = false,
    ownAddresses,
    onRowDrag,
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

  // The search lives in the URL (`?q=`, `&scope=all`, spec 020 R9): starting one pushes
  // an entry, editing or clearing it replaces the current one.
  const location = useLocation()
  const navigate = useNavigate()
  const { query: searchQuery, scope: searchScope, filters: searchFilters } = searchOf(location.search)
  function setSearch(query: string, scope: SearchScope, filters: SearchFilters | undefined) {
    const wasSearching = searchQuery !== '' || hasFilters(searchFilters)
    const replace = wasSearching || (query === '' && !hasFilters(filters))
    navigate(
      { pathname: location.pathname, search: withSearch(location.search, { query, scope, filters }) },
      { replace, state: replace ? location.state : undefined },
    )
  }

  // Spec 020 R11: which message opens after a move, when moves to Trash ask first, and
  // how long a move's Undo stays.
  const afterMove = usePreference('afterMove')
  // Spam / Not spam show only when the account has a Spam (junk-role) folder.
  const spamFolder = junkFolderName(folders)
  const inboxFolder = inboxFolderName(folders)
  const confirmDelete = usePreference('confirmDelete')
  const undoSeconds = usePreference('undoSeconds')

  // Delete all / Empty for the open folder.
  const [deleteAllOpen, setDeleteAllOpen] = useState(false)

  // User Story 5 (bulk actions). The last row toggled via checkbox (its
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
  const [pendingDelete, setPendingDelete] = useState<{
    message: MessageSummary
    messageFolder: string
    isSearchRow: boolean
    /** Trash, which may have been made a moment ago and not be in the folder list yet. */
    destFolder: string
  } | null>(null)
  // A row in Trash waiting on its permanent delete, which always asks: there's no Undo.
  const [pendingPermanentDelete, setPendingPermanentDelete] = useState<{
    message: MessageSummary
    messageFolder: string
    isSearchRow: boolean
  } | null>(null)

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
    hasActiveSearch,
    results: searchResultsData,
    skipped: searchSkipped,
    error: searchError,
    loading: searchLoading,
    refetch: refetchSearch,
  } = useMessageSearch(accountId, searchQuery, searchScope, folder, undefined, searchFilters)

  // Each new set of search results is a fresh list: rows, selection and all. Before paint, so
  // the frame after results land never shows the empty "no match" state ahead of the rows.
  useLayoutEffect(() => {
    const generation = resetSearch()
    searchDispatch({ type: 'pageLoaded', generation, rows: searchResultsData, hasMore: false })
  }, [searchResultsData, resetSearch])

  // A changed query or scope clears the selection in both lists, so a bulk
  // action never acts on messages that are no longer shown.
  function clearSelections() {
    listDispatch({ type: 'selectionCleared' })
    searchDispatch({ type: 'selectionCleared' })
    setLastToggledKey(null)
  }
  function changeSearchQuery(value: string) {
    setSearch(value, searchScope, searchFilters)
    clearSelections()
  }
  function changeSearchScope(scope: SearchScope) {
    setSearch(searchQuery, scope, searchFilters)
    clearSelections()
  }
  function changeSearchFilters(filters: SearchFilters | undefined) {
    setSearch(searchQuery, searchScope, filters)
    clearSelections()
  }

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

  // Feeds `useMessages`' pages into the list. A load-more page is appended; a first
  // page (a new folder, or a reload) starts a fresh list. A failed page keeps the
  // loaded rows and shows a retry row. Each page arrives without previews
  // (deferred, specs/010); they are fetched here, per page, and merged by key — so a
  // page's previews still land after the next page has loaded. Results tagged with an
  // older generation (the folder or list changed since) are dropped.
  //
  // A page or error is applied once, and only if it belongs to the account and folder
  // shown now (`dataFor`): on a switch, `useMessages` still holds the previous folder's
  // result until the new one lands, and that result is ignored.
  /** The previews `known` from the rows shown before, put back on a fresh page's rows
   * at once (same render), so they don't flash empty. */
  function keepKnownPreviews(generation: number, pageFolder: string, uids: number[], known: Map<string, string>) {
    const kept = uids.filter((uid) => known.has(rowKey(pageFolder, uid)))
    if (kept.length === 0) return
    const previews = Object.fromEntries(kept.map((uid) => [uid, known.get(rowKey(pageFolder, uid)) ?? '']))
    listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: kept })
  }

  const applied = useRef<{ data: MessageSummary[] | null; error: Error | null }>({ data: null, error: null })
  useEffect(() => {
    const isNewPage = data !== null && data !== applied.current.data
    const isNewError = error !== null && error !== applied.current.error
    applied.current = { data, error }
    if (!isNewPage && !isNewError) return
    if (dataFor === null || dataFor.accountId !== accountId || dataFor.folder !== folder) return

    pageBusy.current = false
    if (error !== null) {
      listDispatch({ type: 'pageFailed', generation: listGeneration.current, error })
      return
    }
    if (data === null) return
    const pageFolder = dataFor.folder
    const onCached = pageKind.current === 'first' && latest.current.list.fromCache
    // A UID's preview never changes: a reloaded first page keeps the ones already shown
    // rather than blanking every row while they are fetched again. Under another
    // UIDVALIDITY they belong to other messages.
    const known =
      pageKind.current === 'first' && latest.current.list.uidValidity === dataUidValidity
        ? knownPreviews(latest.current.list)
        : new Map<string, string>()
    const generation = pageKind.current === 'more' || onCached ? listGeneration.current : resetList(pageFolder)
    const pageUidValidity = dataUidValidity ?? undefined
    if (dataUidValidity !== null) void dropFolderIfRenumbered(dataFor.accountId, pageFolder, dataUidValidity)
    listDispatch({
      type: 'pageLoaded',
      generation,
      rows: data.map((message) => ({ folder: pageFolder, message, uidValidity: pageUidValidity })),
      hasMore: data.length >= PAGE_SIZE,
      uidValidity: pageUidValidity,
    })
    keepKnownPreviews(
      generation,
      pageFolder,
      data.filter((m) => m.previewPending).map((m) => m.uid),
      known,
    )

    const pending = data.filter((m) => m.previewPending && !known.has(rowKey(pageFolder, m.uid))).map((m) => m.uid)
    if (pending.length === 0) return
    fetchAllPreviews(dataFor.accountId, pageFolder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: pending })
      })
  }, [data, dataUidValidity, error, dataFor, accountId, folder, resetList])

  // The same for conversation pages: the page's cursor is the server's
  // opaque `nextBefore`, and previews are those of each row's latest message.
  const appliedConv = useRef<{ data: ConversationRow[] | null; error: Error | null }>({ data: null, error: null })
  useEffect(() => {
    const isNewPage = convData !== null && convData !== appliedConv.current.data
    const isNewError = convError !== null && convError !== appliedConv.current.error
    appliedConv.current = { data: convData, error: convError }
    if (!isNewPage && !isNewError) return
    if (convFor === null || convFor.accountId !== accountId || convFor.folder !== folder) return

    pageBusy.current = false
    if (convError !== null) {
      listDispatch({ type: 'pageFailed', generation: listGeneration.current, error: convError })
      return
    }
    if (convData === null) return
    const pageFolder = convFor.folder
    const onCached = pageKind.current === 'first' && latest.current.list.fromCache
    const known =
      pageKind.current === 'first' && latest.current.list.uidValidity === convUidValidity
        ? knownPreviews(latest.current.list)
        : new Map<string, string>()
    const generation = pageKind.current === 'more' || onCached ? listGeneration.current : resetList(pageFolder)
    const pageUidValidity = convUidValidity ?? undefined
    if (convUidValidity !== null) void dropFolderIfRenumbered(convFor.accountId, pageFolder, convUidValidity)
    listDispatch({
      type: 'pageLoaded',
      generation,
      rows: convData.map((row) => conversationListRow(pageFolder, row, pageUidValidity)),
      hasMore: convNextBefore !== null,
      uidValidity: pageUidValidity,
      cursor: convNextBefore ?? undefined,
    })
    keepKnownPreviews(
      generation,
      pageFolder,
      convData.filter((row) => row.latest.previewPending).map((row) => row.latest.uid),
      known,
    )

    const pending = convData
      .filter((row) => row.latest.previewPending && !known.has(rowKey(pageFolder, row.latest.uid)))
      .map((row) => row.latest.uid)
    if (pending.length === 0) return
    fetchAllPreviews(convFor.accountId, pageFolder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        listDispatch({ type: 'previewsLoaded', generation, folder: pageFolder, previews, uids: pending })
      })
  }, [convData, convUidValidity, convNextBefore, convError, convFor, accountId, folder, resetList])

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
  // (contracts/rest-api.md). Single-flight through `pageBusy`; nothing loads on past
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
    // Conversations take any live change by reloading their first page: a
    // new, removed or changed message can join, leave or change any row.
    applyLive: {
      insert: (rows, rowsUidValidity) => {
        if (folder === null) return
        if (grouped) {
          requestFirstPage()
          return
        }
        listDispatch({
          type: 'liveNew',
          rows: rows.map((message) => ({ folder, message, uidValidity: rowsUidValidity })),
        })
      },
      previews: (previews, uids) => {
        if (folder === null || grouped) return
        listDispatch({ type: 'previewsLoaded', generation: listGeneration.current, folder, previews, uids })
      },
      remove: (uids) => {
        if (folder === null) return
        if (grouped) {
          requestFirstPage()
          return
        }
        listDispatch({ type: 'liveRemoved', keys: uids.map((uid) => rowKey(folder, uid)) })
      },
      flags: (changes) => {
        if (folder === null) return
        if (grouped) {
          // Opening unread mail marks it read, and the server echoes that back: a change
          // the rows already show is applied (or ignored) here, and only one they can't
          // settle reloads the page.
          const updates = liveConversationFlags(list.rows, folder, changes)
          if (updates === null) requestFirstPage()
          else for (const update of updates) listDispatch({ type: 'conversationFlags', ...update })
          return
        }
        listDispatch({
          type: 'liveFlags',
          changes: changes.map((c) => ({ key: rowKey(folder, c.uid), flags: c.flags })),
        })
      },
      // The reloaded first page starts a fresh list when it lands (the data effect).
      reload: requestFirstPage,
    },
  }))

  /** Messages in `messageFolder` (Sent, Drafts) have no meaningful read state. */
  function ignoresReadState(messageFolder: string): boolean {
    return folderIgnoresReadState(messageFolder, folders)
  }

  function dispatchTo(isSearchRow: boolean): (event: ListEvent) => void {
    return isSearchRow ? searchDispatch : listDispatch
  }

  /** Toggles read/unread for `message`, which lives in `messageFolder` — the
   * currently-open `folder` prop for a normal row, or the result's own `folder` field
   * for a search-result row (`isSearchRow`), since those can differ. */
  async function handleToggleRead(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    // `React.SyntheticEvent`, not `React.MouseEvent`: any caller's event (a button's
    // click, a key) needs `stopPropagation`/`preventDefault`; the U shortcut and swipes
    // pass none.
    event?: React.SyntheticEvent,
  ) {
    if (ignoresReadState(messageFolder)) return
    event?.stopPropagation()
    event?.preventDefault()
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(conversationRow.conversation.unread ? 'mark_read' : 'mark_unread', [conversationRow])
    }
    const isUnread = !message.flags.includes('\\Seen')
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    try {
      if (isUnread) {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Seen'], [], uidValidity)
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Seen'], uidValidity)
      }
      dispatchTo(isSearchRow)({
        type: 'flagsSet',
        keys: [rowKey(messageFolder, message.uid)],
        add: isUnread ? ['\\Seen'] : [],
        remove: isUnread ? [] : ['\\Seen'],
      })
      // `isUnread` is the *pre*-toggle state, so the row is now the opposite — tell
      // `App.tsx` which way this went so it can keep its explicit-unread protection
      // set in sync with this row toggle too, not just `message-view.tsx`'s button.
      onReadStateChanged?.(messageFolder, message.uid, isUnread)
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Moves `message` (living in `messageFolder`) to `destFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead` above. `event` is
   * optional: not every caller has a DOM event to stop. */
  async function handleMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    // Same reasoning as `handleToggleRead` above; the E # shortcuts and Delete key
    // pass none.
    event?: React.SyntheticEvent,
  ) {
    event?.stopPropagation()
    event?.preventDefault()
    const isSpam = kind === 'spam' || kind === 'not_spam'
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(isSpam ? kind : 'move', [conversationRow], { destFolder, moveKind: kind })
    }
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    const undoable = undoKey?.startUndoable()
    try {
      // Spam and Not spam go through the bulk route's own actions.
      const moved = isSpam
        ? await markOneSpam(accountId, messageFolder, message.uid, uidValidity, kind === 'spam')
        : await moveMessage(accountId, messageFolder, message.uid, destFolder, uidValidity)
      const key = rowKey(messageFolder, message.uid)
      // Read after the await: the rows and the open message as they are now. The next
      // row comes from the list the action started in, and opens in its own folder.
      const now = latest.current
      const next = removeEverywhere(isSearchRow ? now.search : now.list, key)
      if (key === now.selectedKey) {
        onMessageRemoved?.(next)
      }
      reportMoved(
        {
          type: 'single',
          message,
          kind,
          sourceFolder: messageFolder,
          destFolder,
          uidInDestFolder: moved.newUid,
          destUidValidity: moved.uidValidity,
          fromSearch: isSearchRow,
        },
        startedAt,
        undoable?.undoRequested ?? false,
      )
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    } finally {
      undoable?.done()
    }
  }

  /** A single row's move: a move to Trash asks first with confirm delete "always"
   * (spec 020 R11); everything else goes straight to `handleMove`. */
  function requestMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ): Promise<void> {
    if (kind === 'deleted' && confirmDelete === 'always') {
      event?.stopPropagation()
      event?.preventDefault()
      setPendingDelete({ message, messageFolder, isSearchRow, destFolder })
      return Promise.resolve()
    }
    return handleMove(message, messageFolder, destFolder, kind, isSearchRow, event)
  }

  function handleConfirmDelete() {
    const pending = pendingDelete
    setPendingDelete(null)
    if (!pending) return
    void handleMove(pending.message, pending.messageFolder, pending.destFolder, 'deleted', pending.isSearchRow)
  }

  async function handleConfirmPermanentDelete() {
    const pending = pendingPermanentDelete
    setPendingPermanentDelete(null)
    if (!pending) return
    const { message, messageFolder, isSearchRow } = pending
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    try {
      await permanentlyDeleteMessage(accountId, message.uid, uidValidity)
      const key = rowKey(messageFolder, message.uid)
      // Read after the await: the rows and the open message as they are now.
      const now = latest.current
      const next = removeEverywhere(isSearchRow ? now.search : now.list, key)
      if (key === now.selectedKey) {
        onMessageRemoved?.(next)
      }
      report({ tone: 'neutral', text: t('list.notices.deleted'), startedAt })
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Flags or unflags `message` (a row swipe, spec 020 R11); no Undo, like the
   * read toggle. */
  async function handleToggleFlag(message: MessageSummary, messageFolder: string, isSearchRow: boolean) {
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(conversationRow.conversation.flagged ? 'unflag' : 'flag', [conversationRow])
    }
    const isFlagged = message.flags.includes('\\Flagged')
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    const add = isFlagged ? [] : ['\\Flagged']
    const remove = isFlagged ? ['\\Flagged'] : []
    try {
      await setMessageFlags(accountId, messageFolder, message.uid, add, remove, uidValidity)
      dispatchTo(isSearchRow)({ type: 'flagsSet', keys: [rowKey(messageFolder, message.uid)], add, remove })
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Moves `undo`'s message back. Runs from its message's Undo (or a failed Undo's
   * Retry), so it can only run while that message shows. */
  async function handleUndo(undo: PendingUndo): Promise<void> {
    // uidInDestFolder is required: without a UID the server actually confirmed for
    // this message in destFolder, there is no reliable target to move back — moving
    // undo.message.uid would address whatever message now holds that UID number.
    if (undo.uidInDestFolder === null) return
    const gens = currentGenerations()
    const generation = undo.fromSearch ? gens.search : gens.list
    const startedAt = Date.now()
    try {
      const restored = await moveMessage(
        accountId,
        undo.destFolder,
        undo.uidInDestFolder,
        undo.sourceFolder,
        undo.destUidValidity,
      )
      // The restored message gets yet another new UID back in `sourceFolder` (moving
      // it back is still a move) — reflect that rather than resurrecting the stale
      // pre-move UID, which would desync this row from what's really in the mailbox.
      const restoredMessage = restored.newUid !== null ? { ...undo.message, uid: restored.newUid } : undo.message
      if (undo.kind === 'spam' && restored.newUid !== null) {
        clearJunkKeyword(accountId, [
          { folder: undo.sourceFolder, uid: restored.newUid, uidValidity: restored.uidValidity },
        ])
      }
      // The list reloaded meanwhile: its page may predate the move, so load it again.
      if (generation !== (undo.fromSearch ? searchGeneration.current : listGeneration.current)) {
        if (undo.fromSearch) reloadSearch()
        else reloadList()
        onFoldersChanged?.()
        return
      }
      dispatchTo(undo.fromSearch)({
        type: 'liveNew',
        generation,
        rows: [{ folder: undo.sourceFolder, message: restoredMessage, uidValidity: restored.uidValidity }],
      })
      onFoldersChanged?.()
    } catch (err) {
      // Retry only while the message can still be at `uidInDestFolder`.
      const retry = isUndoTargetGone(err) ? undefined : () => handleUndo(undo)
      handleActionError(err, gens, undo.fromSearch, undo.destFolder, startedAt, retry)
    }
  }

  /** Undo for a bulk move/delete (User Story 5) — moves every restorable item back to
   * its own `sourceFolder` in parallel, then puts each restored message back into the
   * list(s) it was removed from, at its sorted position. Restores as many items as it
   * can rather than all-or-nothing: one failed move shouldn't strand every other
   * message that undid successfully back in the wrong folder. */
  async function handleUndoBulk(bulkUndo: PendingBulkUndo): Promise<void> {
    const generations = currentGenerations()
    const startedAt = Date.now()
    const outcomes = await Promise.allSettled(
      bulkUndo.items.map((item) =>
        moveMessage(accountId, bulkUndo.destFolder, item.uidInDestFolder, item.sourceFolder, item.destUidValidity),
      ),
    )
    const failure = (i: number): unknown => {
      const outcome = outcomes[i]
      return outcome.status === 'rejected' ? outcome.reason : null
    }
    const stale = bulkUndo.items.filter((_, i) => isUidValidityChanged(failure(i)))
    if (stale.some((item) => item.inSearch)) searchDispatch({ type: 'uidValidityChanged', generation: generations.search })
    if (stale.some((item) => item.inList)) listDispatch({ type: 'uidValidityChanged', generation: generations.list })
    // Items that failed for another reason (e.g. the server was unreachable) can be
    // undone again; those whose destination message is gone cannot.
    const retry = bulkUndo.items.filter((_, i) => outcomes[i].status === 'rejected' && !isUndoTargetGone(failure(i)))

    const restoredToList: ListRow[] = []
    const restoredToSearch: ListRow[] = []
    const unmarked: BulkTarget[] = []
    let failedCount = 0

    outcomes.forEach((outcome, i) => {
      const item = bulkUndo.items[i]
      if (outcome.status === 'rejected') {
        failedCount += 1
        return
      }
      // Same reasoning as the single-message path: the restored message gets yet
      // another new UID back in `sourceFolder`.
      const restoredMessage = outcome.value.newUid !== null ? { ...item.message, uid: outcome.value.newUid } : item.message
      if (outcome.value.newUid !== null) {
        unmarked.push({ folder: item.sourceFolder, uid: outcome.value.newUid, uidValidity: outcome.value.uidValidity })
      }
      const row = { folder: item.sourceFolder, message: restoredMessage, uidValidity: outcome.value.uidValidity }
      if (item.inList) restoredToList.push(row)
      if (item.inSearch) restoredToSearch.push(row)
    })

    if (bulkUndo.kind === 'bulk_spam') clearJunkKeyword(accountId, unmarked)

    // A list that reloaded meanwhile would drop these rows as stale, and its page may
    // predate the moves: load it again instead.
    if (restoredToList.length > 0) {
      if (generations.list === listGeneration.current) {
        listDispatch({ type: 'liveNew', generation: generations.list, rows: restoredToList })
      } else {
        reloadList()
      }
    }
    if (restoredToSearch.length > 0) {
      if (generations.search === searchGeneration.current) {
        searchDispatch({ type: 'liveNew', generation: generations.search, rows: restoredToSearch })
      } else {
        reloadSearch()
      }
    }

    if (failedCount > 0) {
      const again: PendingBulkUndo = { ...bulkUndo, items: retry, succeededCount: retry.length }
      report({
        tone: 'danger',
        text: t('list.notices.notRestored', { count: failedCount }),
        startedAt,
        action: retry.length === 0 ? undefined : { label: t('list.notices.retry'), onAction: () => handleUndoBulk(again) },
      })
    }
    onFoldersChanged?.()
  }

  /** The conversation row `rowFolder:uid` names in the folder list, if it is one. */
  function conversationRowOf(rowFolder: string, uid: number, isSearchRow: boolean): ConversationListRow | null {
    if (isSearchRow) return null
    const key = rowKey(rowFolder, uid)
    const row = list.rows.find((candidate) => keyOf(candidate) === key)
    return isConversationRow(row) ? row : null
  }

  /** The members an action on `row` touches (specs/022 contracts/conversations.md
   * "Actions"): a move or delete takes the members in the folder read, leaving the
   * person's copies in Sent; read state and flags take every member. */
  function conversationTargets(row: ConversationListRow, kind: BulkActionKind): MessageRef[] {
    const moves = isMoveKind(kind)
    return row.conversation.members.filter((member) => !moves || member.folder === row.folder)
  }

  /** Runs `kind` on the members of `rows` through the bulk route, then updates the list:
   * rows whose members all moved leave it (with one Undo for them), flag changes mark
   * the rows. `moveKind` names a single row's move for its bottom message. */
  async function runConversationAction(
    kind: BulkActionKind,
    rows: ConversationListRow[],
    options: { destFolder?: string; moveKind?: MoveKind; fromSelection?: boolean } = {},
  ): Promise<void> {
    const moves = isMoveKind(kind)
    const targets: BulkTarget[] = rows.flatMap((row) => conversationTargets(row, kind))
    if (targets.length === 0) return
    const startedAt = Date.now()
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      report({ tone: 'danger', text: t('list.notices.maxMessages', { count: BULK_ACTION_MAX_TARGETS }), startedAt })
      return
    }
    setBulkPending(true)
    const gens = currentGenerations()
    const undoable = moves ? undoKey?.startUndoable() : undefined
    // Delete has no destination of its own (the server resolves Trash); Undo needs it.
    const destFolder = kind === 'delete' ? (options.destFolder ?? specialFolders?.trash ?? undefined) : options.destFolder
    try {
      const { results } = await bulkMessageAction(accountId, buildBulkRequest(kind, targets, options.destFolder))
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      const staleTargets = failed.filter(isUidValidityChangedResult)
      if (staleTargets.length > 0) {
        reloadStale(
          gens,
          false,
          staleTargets.map((r) => r.folder),
        )
      }
      const done = new Map(succeeded.map((r) => [rowKey(r.folder, r.uid), r] as const))
      let undo: ConversationUndo | null = null
      if (moves) {
        const movedRows = rows.filter((row) =>
          conversationTargets(row, kind).every((member) => done.has(rowKey(member.folder, member.uid))),
        )
        // Read after the await: the rows and the open message as they are now.
        const now = latest.current
        const movedKeys = new Set(movedRows.map(keyOf))
        const openKey = now.selectedKey
        const openRow =
          openKey === null
            ? undefined
            : movedRows.find(
                (row) =>
                  keyOf(row) === openKey ||
                  row.conversation.members.some((member) => rowKey(member.folder, member.uid) === openKey),
              )
        const next = openRow ? nextAfterRemoval(now.list.rows, movedKeys, keyOf(openRow), afterMove) : null
        if (movedKeys.size > 0) listDispatch({ type: 'moved', keys: [...movedKeys] })
        // A conversation only partly moved keeps a row for what is left: load it again.
        if (movedRows.length < rows.length && succeeded.length > 0) reloadList()
        if (openRow) onMessageRemoved?.(next ? { ...next, message: displayMessage(now.list.previews, next) } : null)
        if (destFolder !== undefined && folder !== null) {
          const restorable = movedRows.flatMap((row) => {
            const rowMoves = conversationTargets(row, kind).map((member) => {
              const result = done.get(rowKey(member.folder, member.uid))
              const newUid = result?.newUid ?? null
              return newUid === null ? null : { member, newUid, destUidValidity: result?.uidValidity }
            })
            return rowMoves.every((move) => move !== null) ? [{ row, moves: rowMoves.filter((m) => m !== null) }] : []
          })
          if (restorable.length > 0) {
            undo = { generation: gens.list, sourceFolder: folder, destFolder, spam: kind === 'spam', rows: restorable }
          }
        }
      } else if (succeeded.length > 0) {
        const change =
          kind === 'mark_read'
            ? { unread: false }
            : kind === 'mark_unread'
              ? { unread: true }
              : { flagged: kind === 'flag' }
        listDispatch({ type: 'conversationFlags', keys: [...done.keys()], ...change })
        if (kind === 'mark_read' || kind === 'mark_unread') {
          succeeded.forEach((r) => onReadStateChanged?.(r.folder, r.uid, kind === 'mark_read'))
        }
      }
      const undoNow = undoable?.undoRequested ?? false
      const action = undo === null ? undefined : conversationUndoAction(undo)
      if (failed.length > 0) {
        report({ tone: 'danger', text: describeBulkFailures(kind, failed.length), startedAt, action, runNow: undoNow })
      } else if (moves && succeeded.length > 0) {
        report({
          tone: 'neutral',
          text:
            options.moveKind !== undefined && rows.length === 1
              ? describeMove(options.moveKind, destFolder ?? '')
              : kind === 'spam' || kind === 'not_spam'
                ? describeMove(kind, destFolder ?? '')
                : describeMessagesMoved(kind === 'move' ? 'bulk_moved' : 'bulk_deleted', succeeded.length, 0),
          startedAt,
          action,
          duration: undoSeconds * 1000,
          runNow: undoNow,
        })
      }
      if (options.fromSelection && failed.length === 0) clearSelections()
      if (succeeded.length > 0) onFoldersChanged?.()
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) {
        reloadStale(
          gens,
          false,
          targets.map((t) => t.folder),
        )
      }
    } finally {
      undoable?.done()
      setBulkPending(false)
    }
  }

  function conversationUndoAction(undo: ConversationUndo): NotifyInput['action'] {
    return { label: t('notices.undo'), onAction: () => handleConversationUndo(undo) }
  }

  /** Moves exactly what a conversation move moved back to the folder it was read in,
   * and puts the rows back with their members' new UIDs; a list that reloaded meanwhile,
   * or a row not wholly restored, loads its first page again. */
  async function handleConversationUndo(undo: ConversationUndo): Promise<void> {
    const startedAt = Date.now()
    const targets: BulkTarget[] = undo.rows.flatMap(({ moves }) =>
      moves.map((move) => ({ folder: undo.destFolder, uid: move.newUid, uidValidity: move.destUidValidity })),
    )
    try {
      const { results } = await bulkMessageAction(
        accountId,
        buildBulkRequest('move', targets, undo.sourceFolder),
      )
      const back = new Map(results.filter((r) => r.error === null).map((r) => [r.uid, r] as const))
      const failedCount = results.length - back.size
      const restored: ListRow[] = []
      let incomplete = false
      if (undo.spam) {
        clearJunkKeyword(
          accountId,
          [...back.values()].flatMap((r) =>
            r.newUid == null ? [] : [{ folder: undo.sourceFolder, uid: r.newUid, uidValidity: r.uidValidity }],
          ),
        )
      }
      for (const { row, moves } of undo.rows) {
        const refs = new Map<string, MessageRef>()
        for (const move of moves) {
          const result = back.get(move.newUid)
          if (result?.newUid == null) break
          refs.set(rowKey(move.member.folder, move.member.uid), {
            folder: undo.sourceFolder,
            uid: result.newUid,
            uidValidity: result.uidValidity ?? move.member.uidValidity,
          })
        }
        if (refs.size < moves.length) {
          incomplete = true
          continue
        }
        const latestRef = refs.get(keyOf(row))
        restored.push({
          ...row,
          message: { ...row.message, uid: latestRef?.uid ?? row.message.uid },
          uidValidity: latestRef?.uidValidity ?? row.uidValidity,
          conversation: {
            ...row.conversation,
            members: row.conversation.members.map((member) => refs.get(rowKey(member.folder, member.uid)) ?? member),
          },
        })
      }
      if (!incomplete && undo.generation === listGeneration.current) {
        listDispatch({ type: 'liveNew', generation: undo.generation, rows: restored })
      } else {
        reloadList()
      }
      if (failedCount > 0) report({ tone: 'danger', text: t('list.notices.notRestored', { count: failedCount }), startedAt })
      onFoldersChanged?.()
    } catch (err) {
      const retry = isUndoTargetGone(err) ? undefined : () => handleConversationUndo(undo)
      handleActionError(err, currentGenerations(), false, undo.destFolder, startedAt, retry)
    }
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
  // (not errored) — never every message the folder holds (spec.md's Edge Cases).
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
    if (spamFolder === null) return null
    if (rowFolder === spamFolder) return { destFolder: 'INBOX', kind: 'not_spam' }
    return { destFolder: spamFolder, kind: 'spam' }
  }

  /** In Spam without an Inbox, Not spam has nowhere to go: it shows, disabled, with why,
   * and nothing may fall back to reporting it as spam into the folder it is already in. */
  function notSpamNoInbox(rowFolder: string): boolean {
    return spamFolder !== null && rowFolder === spamFolder && inboxFolder === null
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
   * `bulkMessageAction`. On a fully-successful response the selection clears
   * (FR-017); on any per-target failure it's left alone so the person can see exactly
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
    if (drag === null || isComposeOnlyFolder(target) || target.attributes.includes('\\Noselect')) return false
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
  const isViewingSpam = folder !== null && spamFolder === folder
  // The open folder as the folder list has it: its total (`exists`, kept current by live
  // events) and the snapshot Delete all takes.
  const openFolder = folder === null ? undefined : folders?.find((candidate) => candidate.name === folder)
  const folderTotal = openFolder?.exists

  const moveDestinations = (folders ?? []).filter(
    (candidate) => candidate.name !== folder && !isComposeOnlyFolder(candidate),
  )

  const bulkModeActive = selection.size > 0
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

  const selectionBar = bulkModeActive && (
    <SelectionBar
      specialFolders={specialFolders}
      folders={folders}
      selectionSize={selection.size}
      allVisibleSelected={allVisibleSelected}
      someVisibleSelected={someVisibleSelected}
      onToggleSelectAllVisible={handleToggleSelectAllVisible}
      bulkPending={bulkPending}
      showReadToggle={readTargets.length > 0}
      toolbarIsUnread={toolbarIsUnread}
      toolbarIsFlagged={toolbarIsFlagged}
      isViewingArchive={isViewingArchive}
      isViewingTrash={isViewingTrash}
      spam={spamForSelection}
      moveDestinations={moveDestinations}
      handleBulkAction={handleBulkAction}
      requestBulkAction={requestBulkAction}
      onArchive={archiveSelection}
      onDeleteForever={requestPermanentBulkDelete}
    />
  )

  return (
    <div ref={rootRef} tabIndex={-1} className="flex h-full flex-col outline-none">
      {/* No folder yet (folders loading or failed): the bar keeps its place, and the phone
          still needs the menu. */}
      {folder === null && (
        <div className="flex shrink-0 flex-col">
          <div className="flex h-pane-bar shrink-0 items-center border-b px-3">{menuButton}</div>
          {notices}
        </div>
      )}
      {folder !== null && (
        <MessageListHeader
          folder={folder}
          folderLabel={displayFolderName(folder, folders)}
          liveReconnecting={liveReconnecting}
          menuButton={menuButton}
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
          total={hasActiveSearch ? undefined : folderTotal}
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
        onMove={requestMove}
      />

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
