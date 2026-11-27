import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { PenSquareIcon } from 'lucide-react'
import { useDirection } from '@base-ui/react/direction-provider'
import { useLocation, useNavigate } from 'react-router'
import { AutoReplyNotice } from '@/components/auto-reply-notice'
import { FilterLikeThisProvider } from '@/components/filter-like-this-provider'
import { NotificationOffer } from '@/components/notification-offer'
import { AppSidebar } from '@/components/app-sidebar'
import { ComposeView, type ComposeHandle, type ComposeInitialValues } from '@/components/compose-view'
import { BAR_HEIGHT, BAR_WIDTH, ComposeWindow } from '@/components/compose/compose-window'
import { useElementSize } from '@/hooks/use-element-size'
import { useTileMotion } from '@/hooks/use-tile-motion'
import {
  dropTile,
  layout,
  leaves,
  MAX_TILES,
  removeTile,
  MIN_TILE,
  reconcile,
  renameTile,
  setRatio,
  zoneAt,
  type DropZone,
  type Rect,
  type TileNode,
} from '@/lib/tiling'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import type { ComposeMode, RowAction } from '@/components/message-list/types'
import { keyOf, nextAfterRemoval, rowKey, type ListRow } from '@/components/message-list/list-state'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
import { ConversationView } from '@/components/conversation-view'
import { NoticeSlot } from '@/components/notice-host'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { Unavailable } from '@/components/unavailable'
import { ResizeHandle, type ResizeHandleProps } from '@/components/ui/resize-handle'
import { SidebarInset, SidebarProvider, SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { useConnection, useMailConnection, useOfflineReason } from '@/context/connection-context'
import { DEFAULT_NOTICE_MS, useNotify, useUndoKey } from '@/context/notify-context'
import { MailConnectionProvider } from '@/context/connection-provider'
import { usePreferences } from '@/context/preferences-context'
import { usePreference } from '@/hooks/use-preference'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { refreshAccounts } from '@/hooks/use-accounts'
import { AccountPasswordCard } from '@/components/account-password-card'
import { useFolders } from '@/hooks/use-folders'
import { useGlobalShortcuts } from '@/hooks/use-global-shortcuts'
import { RAIL_WIDTH } from '@/hooks/use-icon-rail'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSession } from '@/hooks/use-session'
import { useSignatures } from '@/hooks/use-signatures'
import { useWarmFolders } from '@/hooks/use-warm-folders'
import {
  ApiError,
  deleteDraft,
  isUidValidityChanged,
  listMessagesByUid,
  setConnectionReporter,
  setMessageFlags,
} from '@/lib/api'
import { folderGroupsConversations, folderIgnoresReadState, folderRole } from '@/lib/folder-role'
import { loadFailureCode } from '@/lib/load-failure'
import { loadDraft } from '@/lib/draft-loader'
import { loadCancelledDraft } from '@/lib/scheduled-draft'
import { sidebarOpenFromCookie } from '@/lib/sidebar-state'
import { sameOpener } from '@/lib/compose-opener'
import { cn } from '@/lib/utils'
import { carries, MESSAGES_DRAG_TYPE } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { accountAddress } from '@/lib/account-address'
import { storeLastFolder } from '@/lib/last-folder'
import { storeLastMailUrl } from '@/lib/last-mail-url'
import { registerMailOpener, type MailOpener, type MailTarget } from '@/lib/mail-opener'
import { mailPath, searchOf, withSearch, type MailRoute, type MailSearch } from '@/lib/mail-route'
import { rememberAccount } from '@/lib/tab-account'
import { takeReopenDrafts, useSaveBeforeUpdate } from '@/lib/update-drafts'
import { rememberedUidValidity, rememberUidValidity } from '@/lib/opened-uidvalidity'
import {
  openDraftComposeWindow,
  openMessageWindow,
  openNewComposeWindow,
  openPendingComposeWindow,
} from '@/lib/read-window'
import { readCachedRow } from '@/lib/mail-cache/store'
import { DEFAULT_PREFERENCES, preferenceOf, WIDTH_BOUNDS, type AfterMove } from '@/lib/preferences'
import type { AccountListItem } from '@/lib/api-types'
import { setInboxUnread } from '@/lib/tab-badge'
import { t, useT } from '@/i18n'

/** The message pane's floor next to the list (spec 020 contracts/ui.md). */
const MESSAGE_PANE_MIN = 384
/** From this width the list's default is `WIDE_LIST_DEFAULT` instead of 384 px. */
const WIDE_LIST_FROM = 1440
const WIDE_LIST_DEFAULT = 448
/** Mark as read "after 3 seconds". */
/** J/K held: the highlighted row opens once the key has repeated no more for this long. */
const HOLD_SETTLE_MS = 150

/** `px` within `min`–`max`; `min` wins when the range is empty. */
function clampWidth(px: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, px))
}

/** The element's content width in px, kept current by a ResizeObserver; 0 until
 * measured (and where ResizeObserver is missing). */
function useElementWidth<T extends HTMLElement>() {
  const [element, setElement] = useState<T | null>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    if (!element || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1]
      if (entry) setWidth(entry.contentRect.width)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [element])
  return [setElement, width] as const
}

/** A live width during a drag or key sequence, tied to the saved value it started from:
 * once that changes (the commit, "Reset layout", another device) it no longer applies. */
interface WidthOverride {
  px: number
  base: number | undefined
}

/** The folder sidebar's handle: only while the sidebar is expanded, never below 768 px. */
function SidebarResizeHandle(props: Omit<ResizeHandleProps, 'aria-label'>) {
  const { state } = useSidebar()
  const layoutMode = useLayoutMode()
  const t = useT()
  if (state !== 'expanded' || layoutMode === 'phone') return null
  return <ResizeHandle aria-label={t('shell.mailbox.resizeFolders')} {...props} />
}

/**
 * The mailbox at `/mail/:folder[/:uid]`. The address names the folder, the open message and the
 * search; the account is the tab's, held by the session. The entry above it settles both first: an old
 * address is rewritten and the tab given an account before this renders.
 *
 * `MailboxView` is keyed by the account: switching account remounts it, so folder,
 * open message, selection, search, Undo, list state and the live stream all start
 * clean and the old account's requests are dropped.
 * The account's `mailDown` is keyed the same way and clears when it unmounts.
 */
export function Mailbox({
  accounts,
  accountId,
  route,
}: {
  /** The person's accounts, loaded once by the mail screen's entry, which refetches them too. */
  accounts: AccountListItem[]
  /** The tab's account, one of `accounts`. */
  accountId: string
  /** The address, already in its current form. */
  route: MailRoute
}) {
  const location = useLocation()
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null

  // Back to Mail returns here.
  useEffect(() => {
    if (userId !== null) storeLastMailUrl(userId, location.pathname + location.search)
  }, [userId, location.pathname, location.search])

  return (
    <MailConnectionProvider key={accountId}>
      <FilterLikeThisProvider accountId={accountId}>
        <MailboxView accountId={accountId} route={route} accounts={accounts} />
      </FilterLikeThisProvider>
    </MailConnectionProvider>
  )
}

function MailboxView({
  accountId,
  route,
  accounts,
}: {
  accountId: string
  route: MailRoute
  accounts: AccountListItem[] | null
}) {
  const t = useT()
  const { mailDown, setMailDown } = useMailConnection()
  const { setActiveAccountId } = useSession()

  // Request outcomes for this account mark its mail server down or up (013); other
  // accounts' reports are ignored.
  useEffect(() => {
    setConnectionReporter((report) => {
      if (report.accountId !== accountId) return
      if (report.kind === 'refused') setListRefused(true)
      else setMailDown(report.kind === 'unavailable')
    })
    return () => setConnectionReporter(null)
  }, [accountId, setMailDown])

  // The URL is the source of truth for the folder, the open message and the search
  // (spec 020 R9); the state below follows it. A message URL names the message's own
  // folder: opening an all-folders search result from another folder keeps the list on
  // the folder it was searched from.
  // Keyed by the address text, as the parsed filters are a new object on every render.
  const filtersKey = withSearch('', { query: '', scope: 'folder', filters: route.filters })
  const search = useMemo<MailSearch>(
    () => ({ query: route.query, scope: route.scope, filters: searchOf(filtersKey).filters }),
    [route.query, route.scope, filtersKey],
  )
  const urlFolder = route.folder
  const urlUid = route.uid
  const searching = route.query.trim() !== '' || filtersKey !== ''
  const keepsListFolder = urlUid !== null && searching && route.scope === 'all_folders'
  const [selectedFolder, setSelectedFolder] = useState(urlFolder)
  if (selectedFolder !== urlFolder && !keepsListFolder) setSelectedFolder(urlFolder)
  // The start folder "last" opens this on the next visit, on this device.
  useEffect(() => {
    storeLastFolder(accountId, selectedFolder)
  }, [accountId, selectedFolder])
  // The open message, the folder it lives in (not always the open folder: a search
  // result can come from any folder, 012 US1, F1) and that folder's UIDVALIDITY, which
  // the reading pane's actions send.
  const [selectedMessage, setSelectedMessage] = useState<ListRow | null>(null)
  const selectedKey = selectedMessage ? keyOf(selectedMessage) : null
  // The message the URL names couldn't be opened: what the pane says instead.
  const [missingMessage, setMissingMessage] = useState<string | null>(null)
  // A mail request of this account answered that the server refused its stored password.
  // Cleared once a new password is taken.
  const [listRefused, setListRefused] = useState(false)
  // Open composes: windows on desktop (at most MAX_COMPOSE), the one
  // in front filling the content area below 1024 px. Each keeps its place in this
  // array while open, so its editor never remounts; `z` orders the windows.
  const [sessions, setSessions] = useState<ComposeSession[]>([])
  const nextComposeId = useRef(1)
  const composeHandles = useRef(new Map<number, ComposeHandle>())
  // Reported by each ComposeView: its draft has changes not yet saved to Drafts.
  const [dirtyCompose, setDirtyCompose] = useState<ReadonlySet<number>>(() => new Set())
  const [composeSummaries, setComposeSummaries] = useState<Record<number, ComposeSummary>>({})
  // Messages dropped beside the open one, each with its own view. Kept here, not in the
  // address: the address names one message, the one last used.
  const [messageTiles, setMessageTiles] = useState<MessageTile[]>([])
  const nextTileNumber = useRef(1)
  // The React key of the open message's view. Focusing a tile swaps keys with it, so
  // both views stay mounted where they are and nothing reloads or loses focus.
  const [addressSlot, setAddressSlot] = useState('s0')
  // A single list row being dragged, and the tile and zone it is over in the reading area.
  const [rowDrag, setRowDrag] = useState<ListRow | null>(null)
  const [rowTarget, setRowTarget] = useState<{ owner: TileOwner; zone: DropZone } | null>(null)
  const tilesRef = useRef<MessageTile[]>([])
  // The tile now holding the message that was open before the last swap.
  const previousAddressTile = useRef<TileOwner | null>(null)
  const protectedRef = useRef<ReadonlySet<string>>(new Set())
  const frontCompose = sessions.reduce<ComposeSession | null>((front, s) => (front === null || s.z > front.z ? s : front), null)
  const composing = sessions.length > 0
  const composeDirty = frontCompose !== null && dirtyCompose.has(frontCompose.id)
  const notify = useNotify()
  // Mirrors the order `MessageList` shows (its folder rows or search results, each
  // with its folder, via `onMessagesChanged`) so `message-view.tsx`'s Previous/Next
  // step through it.
  const [messageOrder, setMessageOrder] = useState<ListRow[]>([])
  // Whether `messageOrder` holds search results (019 R19: their count is the total).
  const [orderIsSearch, setOrderIsSearch] = useState(false)
  // The shown list's first rows haven't arrived yet (a folder just opened).
  const [orderLoading, setOrderLoading] = useState(false)
  const handleMessagesChanged = useCallback((rows: ListRow[], showingSearch: boolean, loading = false) => {
    setMessageOrder(rows)
    setOrderIsSearch(showingSearch)
    setOrderLoading(loading)
  }, [])
  // Row keys (`folder:uid`) explicitly marked unread by the person, tracked
  // independently of any message's own `flags` (a snapshot that can go stale).
  // Auto-mark-read checks this set instead of trusting flags, so an explicit "mark
  // unread" is never overridden by read-on-open. Reset on folder change; a stale entry
  // is inert since a UID is never reused within a folder (UIDVALIDITY).
  const [protectedUnreadKeys, setProtectedUnreadKeys] = useState<Set<string>>(new Set())
  // Mark as read "after 3 seconds": the pending timer, and this render's
  // `markOpenRead` for it to call, so it sees the open message and protections as they
  // are when it fires.
  const markReadTimer = useRef<number | null>(null)
  const markOpenReadRef = useRef<((folder: string, uid: number) => Promise<void>) | null>(null)
  useEffect(() => {
    markOpenReadRef.current = markOpenRead
  })
  // Another message (or none) opened, or the mailbox closed: the pending mark is dropped.
  useEffect(() => {
    const timer = markReadTimer
    return () => {
      if (timer.current === null) return
      window.clearTimeout(timer.current)
      timer.current = null
    }
  }, [selectedKey])
  const messageListRef = useRef<MessageListHandle>(null)
  const messageViewRef = useRef<MessageViewHandle>(null)
  // Rows are ticked in the list: the reading pane keeps only navigation and the reply
  // group. The selection itself stays in the list's reducer.
  const [listSelecting, setListSelecting] = useState(false)
  const handleSelectionSizeChanged = useCallback((size: number) => setListSelecting(size > 0), [])
  // The open message was deleted or moved elsewhere (a live update): the reading
  // pane says so instead of showing it (specs/010 US5).
  const [openMessageGone, setOpenMessageGone] = useState(false)
  // Shown above the list after the open folder was deleted or renamed elsewhere.
  const [folderNotice, setFolderNotice] = useState<string | null>(null)
  // The latest selection and list order, for reading-pane actions that finish after
  // later renders.
  const selectedRef = useRef<ListRow | null>(null)
  const orderRef = useRef<ListRow[]>([])
  useEffect(() => {
    selectedRef.current = selectedMessage
    orderRef.current = messageOrder
  }, [selectedMessage, messageOrder])
  useEffect(() => {
    tilesRef.current = messageTiles
    protectedRef.current = protectedUnreadKeys
  }, [messageTiles, protectedUnreadKeys])
  // J/K pressed while a folder was still loading (`stepMessage`).
  const pendingStep = useRef<{ folder: string; direction: 1 | -1 } | null>(null)
  // The list order when each in-flight reading-pane move started, by row key.
  const moveStartOrders = useRef(new Map<string, ListRow[]>())
  // The open message as each reading-pane move started, by row key, for its Undo.
  const movedRows = useRef(new Map<string, ListRow>())

  // Read when a lookup fails: offline, a message the cache can't paint isn't kept here.
  const offlineReason = useOfflineReason()
  const offlineRef = useRef(offlineReason !== undefined)
  useEffect(() => {
    offlineRef.current = offlineReason !== undefined
  }, [offlineReason])

  // The message the URL names. One opened here (a row, Previous/Next) is already the
  // open one; any other (Back, Forward, a reload, a link) is looked up in the rows
  // shown, else fetched by UID. No such message, or one under another UIDVALIDITY than
  // this tab remembers for it (the folder was rebuilt), shows "Message not found" in the
  // pane, over the folder. A message this tab never opened is taken as it is.
  useEffect(() => {
    setOpenMessageGone(false)
    setMissingMessage(null)
    if (urlUid === null) {
      setSelectedMessage(null)
      return
    }
    const key = rowKey(urlFolder, urlUid)
    const remembered = rememberedUidValidity(accountId, urlFolder, urlUid)
    const sameFolderState = (row: ListRow) => remembered === null || row.uidValidity === remembered
    const open = selectedRef.current
    if (open !== null && keyOf(open) === key && sameFolderState(open)) return
    setSelectedMessage(null)
    selectedRef.current = null
    const listed = orderRef.current.find((row) => keyOf(row) === key && sameFolderState(row))
    if (listed) {
      rememberUidValidity(accountId, urlFolder, urlUid, listed.uidValidity)
      setSelectedMessage(listed)
      selectedRef.current = listed
      return
    }
    let cancelled = false
    let answered = false
    let painted = false
    // A reload opens the message from its cached row, without waiting for the reply below
    // when this tab knows its UIDVALIDITY; the reply still decides whether it exists.
    const cachedRow = remembered === null ? Promise.resolve(null) : readCachedRow(accountId, urlFolder, urlUid, remembered)
    void cachedRow.then((cached) => {
      if (cancelled || answered || cached === null) return
      painted = true
      setMissingMessage(null)
      setSelectedMessage(cached)
      selectedRef.current = cached
    })
    listMessagesByUid(accountId, urlFolder, [urlUid])
      .then(({ messages, uidValidity }) => {
        if (cancelled) return
        answered = true
        const message = messages.find((m) => m.uid === urlUid)
        if ((remembered !== null && uidValidity !== remembered) || !message) {
          setSelectedMessage(null)
          selectedRef.current = null
          setMissingMessage(messageNotFound())
          return
        }
        const row: ListRow = { folder: urlFolder, message, uidValidity }
        rememberUidValidity(accountId, urlFolder, urlUid, uidValidity)
        setSelectedMessage(row)
        selectedRef.current = row
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the message in the URL failed', err)
        // Not `answered`: offline the lookup fails before the cache is read, and the cached
        // row should still paint over the error.
        if (isReauthRequired(err)) setListRefused(true)
        else if (!painted) setMissingMessage(openErrorText(err, offlineRef.current))
      })
    return () => {
      cancelled = true
    }
  }, [accountId, urlFolder, urlUid])

  // Below 1024 px, or with the reading pane off, one pane fills the
  // content area: the list, the open message or compose. The open message is its URL, so Back and the
  // browser's back pop it; opening compose pushes `{ pane: 'compose' }` on the same URL,
  // so Back closes compose, once an edited draft is saved.
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()

  // Pane widths: the saved preference, or the live value while a handle
  // is moved. What shows is clamped so the message pane keeps MESSAGE_PANE_MIN; the
  // clamped value is never saved, only a handle's commit writes the preference.
  const { preferences, setPreference } = usePreferences()
  const [appRef, appWidth] = useElementWidth<HTMLDivElement>()
  const [mailRef, mailWidth] = useElementWidth<HTMLDivElement>()
  const [sidebarOverride, setSidebarOverride] = useState<WidthOverride | null>(null)
  const [listOverride, setListOverride] = useState<WidthOverride | null>(null)
  const viewportWidth = appWidth > 0 ? appWidth : window.innerWidth
  const sidebarBounds = WIDTH_BOUNDS.sidebarWidth
  const listBounds = WIDTH_BOUNDS.listWidth
  const sidebarDefault = DEFAULT_PREFERENCES.sidebarWidth
  const listDefault = viewportWidth >= WIDE_LIST_FROM ? WIDE_LIST_DEFAULT : DEFAULT_PREFERENCES.listWidth
  const sidebarWanted =
    sidebarOverride && sidebarOverride.base === preferences.sidebarWidth
      ? sidebarOverride.px
      : preferenceOf(preferences, 'sidebarWidth')
  const listWanted =
    listOverride && listOverride.base === preferences.listWidth
      ? listOverride.px
      : (preferences.listWidth ?? listDefault)
  // The sidebar leaves room for the message pane, and from 1024 px for the narrowest list.
  const sidebarMax =
    appWidth > 0
      ? clampWidth(appWidth - MESSAGE_PANE_MIN - (singlePane ? 0 : listBounds.min), sidebarBounds.min, sidebarBounds.max)
      : sidebarBounds.max
  const sidebarWidth = clampWidth(sidebarWanted, sidebarBounds.min, sidebarMax)
  // The list gets what the mail area (measured, so after the sidebar or its rail) has
  // beyond the message pane's floor.
  const listMax =
    mailWidth > 0 ? clampWidth(mailWidth - MESSAGE_PANE_MIN, listBounds.min, listBounds.max) : listBounds.max
  const listWidth = clampWidth(listWanted, listBounds.min, listMax)

  const location = useLocation()
  const navigate = useNavigate()
  // For handlers that run after later renders (a move's response), and for the entry
  // pushed or popped before the location catches up.
  const historyRef = useRef({
    singlePane,
    entry: entryOf(location.state),
    path: location.pathname + location.search,
    hasMessage: urlUid !== null,
    folder: selectedFolder,
    search,
    composing,
    composeDirty,
  })
  useEffect(() => {
    historyRef.current = {
      singlePane,
      entry: entryOf(location.state),
      path: location.pathname + location.search,
      hasMessage: urlUid !== null,
      folder: selectedFolder,
      search,
      composing,
      composeDirty,
    }
  }, [singlePane, location.state, location.pathname, location.search, urlUid, selectedFolder, search, composing, composeDirty])

  /** Goes to `to`: a new entry, or in place of this one with `replace`. A compose entry
   * is always replaced, so it never stays behind compose. The same URL is replaced. */
  function go(to: string, replace: boolean, state: HistoryEntry | null = null) {
    const current = historyRef.current
    const inPlace = replace || current.entry?.pane === 'compose' || to === current.path
    current.entry = state
    current.path = to
    navigate(to, { replace: inPlace, state })
  }

  /** The list's URL: the open folder with the search. */
  function listPath(): string {
    const current = historyRef.current
    return mailPath(current.folder, null, current.search)
  }

  /** Below 1024 px, gives compose its history entry on the current URL. */
  function pushComposeEntry() {
    const current = historyRef.current
    if (!current.singlePane || current.entry?.pane === 'compose') return
    const entry: HistoryEntry = current.entry?.listBelow ? { pane: 'compose', listBelow: true } : { pane: 'compose' }
    current.entry = entry
    navigate(current.path, { state: entry })
  }

  /** Pops the compose entry, if any. */
  function popComposeEntry() {
    const current = historyRef.current
    if (current.entry?.pane !== 'compose') return
    current.entry = null
    navigate(-1)
  }

  /** Mark as unread means "later": the message closes and its row, now unread, takes
   * focus once the list shows. */
  const focusListAfterClose = useRef(false)
  function backToListUnread() {
    focusListAfterClose.current = true
    // The list may be reloading its rows; past this, focus is left where the person put it.
    window.setTimeout(() => {
      focusListAfterClose.current = false
    }, 3000)
    closeMessagePane()
  }
  useEffect(() => {
    if (!focusListAfterClose.current || hasOpenMessage) return
    if (messageListRef.current?.focusList()) focusListAfterClose.current = false
  })

  /** Back from the open message: pops its entry when the list is below it (below
   * 1024 px), else shows the list in its place. */
  function closeMessagePane() {
    const current = historyRef.current
    if (current.singlePane && current.entry?.pane !== 'compose' && current.entry?.listBelow) {
      current.entry = null
      navigate(-1)
      return
    }
    go(listPath(), true)
  }

  // The current entry changed (Back, the browser's back or Forward, our own pushes).
  // Leaving a compose entry closes compose; with unsaved changes the entry is put back
  // until they are in Drafts, so a failed save keeps compose open. A compose entry found without compose (a
  // reload, a remount after an account switch, Forward) is replaced.
  const closeComposeAndPopRef = useRef<(() => void) | null>(null)
  const saveDraftThenRef = useRef<((action: () => void) => void) | null>(null)
  useEffect(() => {
    closeComposeAndPopRef.current = closeComposeAndPop
    saveDraftThenRef.current = guardDraft
  })
  const previousCompose = useRef<boolean | undefined>(undefined)
  useEffect(() => {
    const entry = entryOf(location.state)
    const now = entry?.pane === 'compose'
    const was = previousCompose.current
    previousCompose.current = now
    if (was === now) return
    if (was && historyRef.current.composing) {
      if (historyRef.current.composeDirty) {
        // Put the entry back while the draft saves; it closes once saved.
        const restored: HistoryEntry = entry?.listBelow ? { pane: 'compose', listBelow: true } : { pane: 'compose' }
        historyRef.current.entry = restored
        navigate(historyRef.current.path, { state: restored })
        saveDraftThenRef.current?.(() => closeComposeAndPopRef.current?.())
        return
      }
      closeCompose()
    }
    if (now && !historyRef.current.composing) {
      const below: HistoryEntry | null = entry?.listBelow ? { listBelow: true } : null
      historyRef.current.entry = below
      navigate(historyRef.current.path, { replace: true, state: below })
    }
  }, [location.state, navigate])

  // One pane shows one message: the tiles beside it close.
  if (singlePane && messageTiles.length > 0) setMessageTiles([])

  // Crossing below 1024 px with compose open shows the one in front on its own, with
  // its entry; the others are saved and close (they are in Drafts).
  const wasSinglePane = useRef(singlePane)
  useEffect(() => {
    const crossedDown = singlePane && !wasSinglePane.current
    wasSinglePane.current = singlePane
    if (!crossedDown) return
    for (const session of sessions) {
      if (session.id === frontCompose?.id) continue
      const handle = composeHandles.current.get(session.id)
      const saving = handle && dirtyCompose.has(session.id) ? handle.flush() : Promise.resolve(true)
      void saving.then((saved) => {
        if (saved) closeSession(session.id)
        else notify({ tone: 'danger', text: draftNotSaved() })
      })
    }
    if (historyRef.current.composing) pushComposeEntry()
  })

  function protectUnread(key: string) {
    setProtectedUnreadKeys((prev) => new Set(prev).add(key))
  }

  function unprotectUnread(key: string) {
    setProtectedUnreadKeys((prev) => {
      if (!prev.has(key)) return prev
      const next = new Set(prev)
      next.delete(key)
      return next
    })
  }

  // The one live `useFolders` call this account's whole mailbox shell shares: the
  // rail's folders/unseen-counts (`FolderList`, via `AppSidebar`), `specialFolders`
  // (list-row and reading-pane actions), and `refetchFolders` (called after any
  // action that can change a folder's unseen count or membership — mark read/unread,
  // archive, delete — so the rail's badge actually reflects what just happened,
  // instead of a completely separate fetch that never learns about it).
  const {
    data: folders,
    specialFolders,
    loading: foldersLoading,
    error: foldersError,
    refetch: refetchFolders,
    setFolderCounts,
    subscriptionKnown,
  } = useFolders(accountId)

  // The account's password changed at the mail server: one card where its mail would be.
  // Known from the account list (`needs_update`) or from a request that answered
  // `reauth_required`. Once a new password is taken, the account list and folder error
  // seen at that moment are stale until their refetch answers, so they don't count.
  const shownAccount = accounts?.find((account) => account.id === accountId)
  const [passwordTaken, setPasswordTaken] = useState<{
    accounts: AccountListItem[] | null
    foldersError: Error | null
  } | null>(null)
  const needsPassword =
    shownAccount !== undefined &&
    ((shownAccount.credentialStatus === 'needs_update' && accounts !== passwordTaken?.accounts) ||
      (isReauthRequired(foldersError) && foldersError !== passwordTaken?.foldersError) ||
      listRefused)

  function handlePasswordTaken() {
    setPasswordTaken({ accounts, foldersError })
    setListRefused(false)
    setMissingMessage(null)
    refreshAccounts()
    refetchFolders()
  }

  // Conversations: the list groups replies when the setting is on and the
  // folder is not Drafts, Trash or Spam; the pane then opens a message with its
  // conversation. Search lists messages, but a result opens its conversation too (spec
  // edge case), judged by the result's own folder.
  const conversationsOn = usePreference('conversations')
  useWarmFolders(accountId, folders, conversationsOn)
  const listGroups =conversationsOn && folderGroupsConversations(selectedFolder, folders)
  const conversationPane =
    !searching
      ? listGroups
      : conversationsOn && folderGroupsConversations(selectedMessage?.folder ?? selectedFolder, folders)
  // Bumped on live changes to the open folder: the open conversation fetches its members again.
  const [conversationRefresh, setConversationRefresh] = useState(0)
  const refreshConversation = () => {
    if (conversationPane) setConversationRefresh((n) => n + 1)
  }

  const inboxFolder = folders?.find((f) => f.name.toLowerCase() === 'inbox')
  // The tab's count when notifications are off; with them on, the notifier counts every account.
  const inboxUnseen = inboxFolder?.unseen ?? 0
  useEffect(() => {
    setInboxUnread(inboxUnseen)
  }, [inboxUnseen])
  useEffect(() => () => setInboxUnread(0), [])

  // A draft opened from Drafts opens compose instead of the reading pane.
  // Its UID changes with every save, so the URL goes back to the folder.
  /** Whether `row` is a draft in the Drafts folder, which opens in compose. */
  function isDraftRow(row: ListRow): boolean {
    return (
      row.message.flags.includes('\\Draft') &&
      folderRole(row.folder, folders?.find((f) => f.name === row.folder)?.attributes ?? []) === 'drafts'
    )
  }
  // A draft's URL (a link, Back) still lands here; a click goes to compose directly.
  const draftRow = selectedMessage !== null && isDraftRow(selectedMessage) ? selectedMessage : null
  const openDraftRef = useRef<((row: ListRow) => void) | null>(null)
  useEffect(() => {
    openDraftRef.current = openDraft
  })
  useEffect(() => {
    if (draftRow !== null) openDraftRef.current?.(draftRow)
  }, [draftRow])

  /** Opens `row`'s draft in compose, unless compose already has it open. */
  function openDraft(row: ListRow) {
    go(listPath(), true)
    // Its UID changes with each save, so an older one on the row still counts.
    for (const [id, handle] of composeHandles.current) {
      if (handle.draftUids().includes(row.message.uid)) {
        focusCompose(id)
        return
      }
    }
    guardDraft(() => {
      loadDraft(accountId, row.folder, row.message.uid, row.uidValidity)
        .then((values) => openCompose(values))
        .catch((err: unknown) => {
          console.warn('Opening the draft failed', err)
          notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
        })
    })
  }


  // The mail server came back (013), or the connection did: folder counts are stale, and a
  // first page that failed during the outage shows no rows, or the local cache's.
  // Folders still missing are already being retried by `useFolders` (its success is what
  // cleared `mailDown`), so they aren't fetched twice. A list with the server's rows is left
  // to the live stream's own reload.
  const { offline, imapioDown } = useConnection()
  const cutOff = offline || imapioDown
  const wasDown = useRef(mailDown || cutOff)
  const hadFolders = useRef(folders !== null)
  useEffect(() => {
    const down = mailDown || cutOff
    const recovered = wasDown.current && !down
    wasDown.current = down
    if (mailDown) hadFolders.current = folders !== null
    if (!recovered) return
    if (hadFolders.current) refetchFolders()
    messageListRef.current?.reloadIfFailed()
  }, [mailDown, cutOff, folders, refetchFolders])

  // Live updates for the open folder (specs/010 US4–US6): applied to the list in
  // place, so new mail appears without a refresh and the scroll position and the
  // open message stay put. Events name messages of `selectedFolder` only, so they touch
  // the open message only when it lives there (a search result may not).
  const openIsInFolder = selectedMessage !== null && selectedMessage.folder === selectedFolder
  // A new-mail notification's click opens its message here, by this screen's rules.
  // Clicks come long after the render that registered: always the latest function.
  const openFromOutsideRef = useRef<MailOpener>(() => {})
  useEffect(() => {
    openFromOutsideRef.current = openFromOutside
  })
  useEffect(() => registerMailOpener((target) => openFromOutsideRef.current(target)), [])

  // No live stream while the password is refused; it starts again once one is taken.
  const live = useLiveFolder(accountId, needsPassword ? null : selectedFolder, {
    onInsert: (rows, uidValidity) => {
      messageListRef.current?.applyLive.insert(rows, uidValidity)
      refreshConversation()
    },
    onPreviews: (previews, uids) => messageListRef.current?.applyLive.previews(previews, uids),
    onRemoved: (uids) => {
      messageListRef.current?.applyLive.remove(uids)
      if (openIsInFolder && uids.includes(selectedMessage.message.uid)) setOpenMessageGone(true)
      else refreshConversation()
      // A tile on a message removed elsewhere says so, as the reading pane does.
      setMessageTiles((prev) =>
        prev.some((tile) => !tile.gone && tile.row.folder === selectedFolder && uids.includes(tile.row.message.uid))
          ? prev.map((tile) =>
              tile.row.folder === selectedFolder && uids.includes(tile.row.message.uid) ? { ...tile, gone: true } : tile,
            )
          : prev,
      )
    },
    onFlags: (changes) => {
      messageListRef.current?.applyLive.flags(changes)
      refreshConversation()
    },
    onReload: () => {
      messageListRef.current?.applyLive.reload()
      refreshConversation()
    },
    // The header's total follows the folder's count after each change.
    // INBOX's comes with the `inbox` event that follows.
    onExists: (exists) => {
      if (selectedFolder.toUpperCase() !== 'INBOX') setFolderCounts(selectedFolder, { exists })
    },
    onInbox: ({ messages, unseen }) => {
      setFolderCounts('INBOX', { exists: messages, unseen })
    },
    onServer: (reachable) => setMailDown(!reachable),
    onFolderGone: () => {
      folderRemoved(selectedFolder)
      setFolderNotice(t('shell.mailbox.folderNotFound', { folder: selectedFolder }))
      // Back to the inbox, in place of the folder that is gone.
      go(mailPath(inboxFolder?.name ?? 'INBOX'), true)
      refetchFolders()
    },
  })

  /** Opens what a notification points at. In this account: the folder, or its message
   * through its URL (the message opens if the folder still has `uidValidity`, else the pane
   * says it wasn't found), once the draft is saved. In another: switches the tab to it the
   * way the account menu does, every open draft saved first. */
  function openFromOutside({ accountId: target, folder, uid, uidValidity }: MailTarget) {
    if (uid !== undefined) rememberUidValidity(target, folder, uid, uidValidity)
    if (target !== accountId) {
      requestAccountSwitch(target, mailPath(folder, uid ?? null))
      return
    }
    if (uid === undefined) {
      guardDraft(() => selectFolder(folder))
      return
    }
    guardDraft(() => {
      setFolderNotice(null)
      leavePaneCompose()
      go(mailPath(folder, uid), false, { listBelow: !historyRef.current.hasMessage })
    })
  }

  /** Runs `action` (which closes compose below 1024 px) now, or there once the open
   * draft's unsaved changes are in Drafts. If saving fails, compose stays
   * open. Desktop compose windows stay open, so nothing waits there. */
  function guardDraft(action: () => void) {
    const compose = frontCompose === null ? undefined : composeHandles.current.get(frontCompose.id)
    if (!singlePane || !composing || !composeDirty || compose === undefined) {
      action()
      return
    }
    void compose.flush().then((saved) => {
      if (saved) action()
      else notify({ tone: 'danger', text: draftNotSaved() })
    })
  }

  /** Saves every open compose's unsaved changes; resolves true once all are in Drafts. */
  async function flushAllCompose(): Promise<boolean> {
    const pending = sessions
      .filter((session) => dirtyCompose.has(session.id))
      .map((session) => composeHandles.current.get(session.id)?.flush() ?? Promise.resolve(true))
    return (await Promise.all(pending)).every(Boolean)
  }

  // An update reload saves the composes open here, and they come back as tiles afterwards. A draft
  // From moved to another account stays in that account's Drafts.
  useSaveBeforeUpdate(async () => {
    if (!(await flushAllCompose())) return { saved: false }
    const reopen = sessions.flatMap((session) => {
      const handle = composeHandles.current.get(session.id)
      const uid = handle?.draftUid()
      return uid !== undefined && (handle?.draftAccount() ?? accountId) === accountId ? [uid] : []
    })
    return { saved: true, reopen }
  })
  const draftsFolderName = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')?.name
  const openComposeRef = useRef(openCompose)
  useEffect(() => {
    openComposeRef.current = openCompose
  })
  const reopenedAfterUpdate = useRef(false)
  useEffect(() => {
    if (reopenedAfterUpdate.current || draftsFolderName === undefined) return
    reopenedAfterUpdate.current = true
    const uids = takeReopenDrafts()
    // One compose shows at a time on one pane; the others wait in Drafts.
    void (async () => {
      for (const uid of singlePane ? uids.slice(0, 1) : uids) {
        try {
          openComposeRef.current(await loadDraft(accountId, draftsFolderName, uid, undefined))
        } catch (err) {
          console.warn('Reopening the draft after the update failed', err)
          notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
        }
      }
    })()
  }, [draftsFolderName, accountId, singlePane, notify, t])

  /** The account switcher's request: saves every open draft first, then switches the tab
   * to the other account and opens its inbox, or `path` in it (the switch remounts this
   * view, closing its composes). */
  function requestAccountSwitch(id: string, path = mailPath('INBOX')) {
    if (id === accountId) return
    const switchTo = () => {
      closeCompose()
      rememberAccount(id)
      setActiveAccountId(id)
      go(path, false)
    }
    if (!sessions.some((session) => dirtyCompose.has(session.id))) {
      switchTo()
      return
    }
    void flushAllCompose().then((saved) => {
      if (saved) switchTo()
      else notify({ tone: 'danger', text: draftNotSaved() })
    })
  }

  /** Below 1024 px compose fills the pane, so going elsewhere closes it; desktop
   * windows stay open. */
  function leavePaneCompose() {
    if (!singlePane) return
    const uid = frontCompose === null ? undefined : composeHandles.current.get(frontCompose.id)?.draftUid()
    closeCompose()
    noteDraftKept(uid)
  }

  function handleSelectFolder(folderName: string) {
    guardDraft(() => selectFolder(folderName))
  }

  function selectFolder(folderName: string) {
    setFolderNotice(null)
    setProtectedUnreadKeys(new Set())
    leavePaneCompose()
    pendingStep.current = null
    go(mailPath(folderName), false)
  }

  /** Opens `row`, whose message lives in `row.folder` (a search result's own folder,
   * else the open one). Previous/Next pass `replace`: they move within the list. */
  function handleSelectMessage(row: ListRow, replace = false) {
    // A draft opens straight in compose, never in the reading pane first.
    if (isDraftRow(row)) {
      openDraft(row)
      return
    }
    // A row already open in a tile makes that tile the one in use, rather than opening twice.
    const tile = singlePane ? undefined : messageTiles.find((candidate) => keyOf(candidate.row) === keyOf(row))
    if (tile !== undefined && !tile.gone) {
      activateTile(tile.id)
      return
    }
    if (tile !== undefined) closeTile(tile.id)
    // Re-selecting the open message is not navigation: compose stays as it is.
    if (selectedKey === keyOf(row)) {
      showMessage(row, true)
      return
    }
    guardDraft(() => {
      showMessage(row, replace)
      leavePaneCompose()
    })
  }

  /** Shows `row` in the pane and puts it in the URL: a new entry, or with `replace` in
   * place of this one (moving within the list, the next message after a move). */
  function showMessage(row: ListRow, replace: boolean) {
    const current = historyRef.current
    setOpenMessageGone(false)
    setMissingMessage(null)
    setSelectedMessage(row)
    selectedRef.current = row
    rememberUidValidity(accountId, row.folder, row.message.uid, row.uidValidity)
    const to = mailPath(row.folder, row.message.uid, current.search)
    // The list is below a message opened from it; a message replaced keeps what was below.
    const listBelow = replace ? Boolean(current.entry?.listBelow) : !current.hasMessage
    go(to, replace, listBelow ? { listBelow: true } : null)
  }

  /** `MessageView` found the body of `folder:uid`: mark it read if it is still the open
   * message. Done here, after the body request succeeded, rather than on open, so a
   * message that no longer exists (404) sends no flag request (012 edge case).
   *
   * The backend fetches bodies with IMAP's Peek, so reading never sets \Seen on its
   * own. The "mark as read" preference picks when: now (`open`), after
   * the body has shown for `markReadSeconds` (`delay`, cancelled when another message opens) or
   * never (`manual`). A re-selected open message is not refetched, so this runs once
   * per opening. */
  // Reply, Reply all or Forward chosen on a row: the row opens, and the reading view starts
  // compose once that message has loaded, never on another message.
  const [pendingCompose, setPendingCompose] = useState<{ key: string; mode: ComposeMode } | null>(null)
  function handleComposeFrom(row: ListRow, mode: ComposeMode) {
    setPendingCompose({ key: keyOf(row), mode })
  }
  useEffect(() => {
    setPendingCompose((pending) => (pending !== null && pending.key !== selectedKey ? null : pending))
  }, [selectedKey])
  const composeOnLoad = pendingCompose !== null && pendingCompose.key === selectedKey ? pendingCompose.mode : undefined

  function handleBodyLoaded(folder: string, uid: number) {
    const markRead = preferenceOf(preferences, 'markRead')
    if (markRead === 'manual') return
    if (markRead === 'open') {
      void markOpenRead(folder, uid)
      return
    }
    clearMarkReadTimer()
    markReadTimer.current = window.setTimeout(() => {
      markReadTimer.current = null
      void markOpenReadRef.current?.(folder, uid)
    }, preferenceOf(preferences, 'markReadSeconds') * 1000)
  }

  function clearMarkReadTimer() {
    if (markReadTimer.current === null) return
    window.clearTimeout(markReadTimer.current)
    markReadTimer.current = null
  }

  /** Marks `folder:uid` read if it is still the open message. Best-effort: if the flag
   * sync fails the message still reads fine. `protectedUnreadKeys` wins over `flags` on
   * purpose: flags are a snapshot that can lag behind an explicit "mark unread", this
   * set cannot. */
  async function markOpenRead(folder: string, uid: number) {
    const open = selectedMessage
    if (open === null || keyOf(open) !== rowKey(folder, uid)) return
    if (
      // Sent and Drafts: read state means nothing there.
      folderIgnoresReadState(folder, folders) ||
      open.message.flags.includes('\\Seen') ||
      protectedUnreadKeys.has(rowKey(folder, uid))
    )
      return
    try {
      await setMessageFlags(accountId, folder, uid, ['\\Seen'], [], open.uidValidity)
      messageListRef.current?.markRead(folder, uid)
      refetchFolders()
    } catch (err) {
      // Best-effort (see above): the message is open either way, so log, don't show.
      console.warn('Mark-as-read on open failed', err)
      // The folder's numbering changed: the list's UIDs are stale.
      if (isUidValidityChanged(err)) messageListRef.current?.uidValidityChanged()
    }
  }

  /** The body of `folder:uid` is gone (404), e.g. a search result whose folder was
   * deleted: say so in the pane if it is still the open message. */
  function handleBodyNotFound(folder: string, uid: number) {
    if (selectedRef.current === null || keyOf(selectedRef.current) !== rowKey(folder, uid)) return
    setOpenMessageGone(true)
  }

  /** Closes every compose (an account switch, Back over compose below 1024 px). */
  function closeCompose() {
    setSessions([])
    composeHandles.current.clear()
    setDirtyCompose(new Set())
    setComposeSummaries({})
  }

  /** Closes compose `id` (Send, Close, Escape below 1024 px, Discard) and, below 1024
   * px, its history entry; with none left, focus goes back to where it was before. */
  function closeSession(id: number) {
    if (sessions.length === 1 && sessions[0].id === id) restoreFocusAfterCompose.current = true
    setSessions((prev) => prev.filter((session) => session.id !== id))
    composeHandles.current.delete(id)
    setDirtyCompose((prev) => {
      if (!prev.has(id)) return prev
      const next = new Set(prev)
      next.delete(id)
      return next
    })
    setComposeSummaries((prev) => {
      const next = { ...prev }
      delete next[id]
      return next
    })
    popComposeEntry()
    // Sent or discarded drafts leave Drafts: its count in the sidebar follows.
    refetchFolders()
  }

  /** Closes the compose in front and its history entry. */
  function closeComposeAndPop() {
    if (frontCompose !== null) closeSession(frontCompose.id)
  }

  function updateSession(id: number, patch: Partial<Omit<ComposeSession, 'id'>>) {
    setSessions((prev) => prev.map((session) => (session.id === id ? { ...session, ...patch } : session)))
  }

  /** Brings compose `id` to the front, restored if minimised. */
  function focusCompose(id: number) {
    const top = sessions.reduce((max, session) => Math.max(max, session.z), 0)
    const session = sessions.find((candidate) => candidate.id === id)
    if (session === undefined || (session.z === top && !session.minimised)) return
    updateSession(id, { z: top + 1, minimised: false })
  }

  /** After a compose with a saved draft closes (not sent, not discarded): says it is in
   * Drafts, so closing never feels like losing it, with Open to bring it back. */
  function noteDraftKept(uid: number | undefined) {
    if (uid === undefined) return
    const drafts = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')
    notify({
      tone: 'neutral',
      text: t('shell.mailbox.savedToDrafts'),
      action:
        drafts === undefined
          ? undefined
          : {
              label: t('shell.mailbox.open'),
              onAction: () => {
                loadDraft(accountId, drafts.name, uid, undefined)
                  .then((values) => openCompose(values))
                  .catch((err: unknown) => {
                    console.warn('Opening the draft failed', err)
                    notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
                  })
              },
            },
    })
  }

  /** Discard of a saved draft: compose is already closed; the draft stays in Drafts while
   * the message offers Undo, then is deleted. Undo reopens it (this account's only; one
   * the From picker moved elsewhere is just kept). Leaving the page first keeps it. */
  function discardDraft(draft: { accountId: string; uid: number }) {
    let undone = false
    const timer = window.setTimeout(() => {
      if (undone) return
      deleteDraft(draft.accountId, draft.uid)
        .catch((err: unknown) => console.warn('discard: draft not deleted', err))
        .finally(() => refetchFolders())
    }, DEFAULT_NOTICE_MS)
    const drafts = folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')
    notify({
      tone: 'neutral',
      text: t('shell.mailbox.draftDiscarded'),
      duration: DEFAULT_NOTICE_MS,
      action: {
        label: t('notices.undo'),
        onAction: () => {
          undone = true
          window.clearTimeout(timer)
          if (draft.accountId !== accountId || drafts === undefined) return
          loadDraft(accountId, drafts.name, draft.uid, undefined)
            .then((values) => openCompose(values))
            .catch((err: unknown) => {
              console.warn('Opening the draft failed', err)
              notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
            })
        },
      },
    })
  }

  /** A message taken back out of the schedule is in Drafts as `uid`: open it in compose. Only
   * this account's; one sent from another account through From stays in that one's Drafts. */
  function reopenScheduledDraft(draft: { accountId: string; uid: number }) {
    refetchFolders()
    if (draft.accountId !== accountId) return
    loadCancelledDraft(accountId, draft.uid, folders)
      .then((values) => openCompose(values))
      .catch((err: unknown) => {
        console.warn('Opening the draft failed', err)
        notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
      })
  }

  /** Close on compose `id`: closes once its unsaved changes are in Drafts. */
  function requestCloseSession(id: number) {
    const handle = composeHandles.current.get(id)
    if (handle === undefined || !dirtyCompose.has(id)) {
      const uid = handle?.draftUid()
      // A draft reopened from Drafts and closed unchanged was already there: nothing to say.
      const reopened = sessions.find((session) => session.id === id)?.initialValues?.draft?.uid
      closeSession(id)
      if (uid !== reopened) noteDraftKept(uid)
      return
    }
    void handle.flush().then((saved) => {
      if (!saved) {
        notify({ tone: 'danger', text: draftNotSaved() })
        return
      }
      closeSession(id)
      noteDraftKept(handle.draftUid())
    })
  }

  // Where focus was as compose opened, for when it closes.
  const composeReturnFocus = useRef<HTMLElement | null>(null)
  const restoreFocusAfterCompose = useRef(false)
  // Compose closed itself and focus went back.
  const focusRestored = useRef(false)
  useEffect(() => {
    if (composing || !restoreFocusAfterCompose.current) return
    restoreFocusAfterCompose.current = false
    focusRestored.current = true
    restoreComposeFocus()
  }, [composing])

  /** Focuses the element focused before compose opened, if it is still usable, else
   * the open row (else the list's first). */
  function restoreComposeFocus() {
    const before = composeReturnFocus.current
    if (before !== null && before !== document.body && before.isConnected && before.closest('[inert]') === null) {
      before.focus()
      return
    }
    messageListRef.current?.focusList()
  }

  /** Close (or Escape below 1024 px) on the compose in front. */
  function requestCloseCompose() {
    if (frontCompose !== null) requestCloseSession(frontCompose.id)
  }

  function openCompose(initialValues: ComposeInitialValues | undefined) {
    // A message's Reply, Reply all, Forward and Forward as attachment each open one compose:
    // pressing it again brings that one back rather than a second copy of the same email.
    const open = sameOpener(sessions, initialValues)
    if (open !== undefined) {
      focusCompose(open.id)
      return
    }
    // Kept from the first compose only: a reply replacing an open draft returns to the
    // same place.
    if (!composing) {
      composeReturnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    }
    restoreFocusAfterCompose.current = false
    focusRestored.current = false
    const top = sessions.reduce((max, session) => Math.max(max, session.z), 0)
    const session: ComposeSession = {
      id: nextComposeId.current++,
      initialValues,
      minimised: false,
      maximised: false,
      z: top + 1,
    }
    if (singlePane) {
      // One compose at a time below 1024 px: the new one replaces it (already saved).
      composeHandles.current.clear()
      setDirtyCompose(new Set())
      setComposeSummaries({})
      setSessions([session])
      pushComposeEntry()
      return
    }
    if (tilesFull) {
      notify({ tone: 'neutral', text: t('shell.tiles.full') })
      return
    }
    if (sessions.length >= MAX_COMPOSE) {
      notify({ tone: 'neutral', text: t('shell.mailbox.composeLimit') })
      return
    }
    setSessions((prev) => [...prev, session])
  }

  /** Compose, or with `inNewWindow` (Shift) a new message in a window of its own. */
  function handleCompose(inNewWindow = false) {
    if (inNewWindow) {
      openNewComposeWindow(accountId, (path) => {
        // Blocked: this tab goes there, once the composes open here are in Drafts.
        void flushAllCompose().then((saved) => {
          if (saved) void navigate(path)
          else notify({ tone: 'danger', text: draftNotSaved() })
        })
      })
      return
    }
    guardDraft(() => openCompose(undefined))
  }

  /**
   * Moves compose `id` into a browser window of its own: its draft is saved, the window shows it, and
   * only then does the tile close, the draft kept. A failed save shows why and keeps the tile, and so
   * does a blocked window.
   */
  function moveComposeToWindow(id: number) {
    const handle = composeHandles.current.get(id)
    if (handle === undefined) return
    const uid = handle.draftUid()
    if (!dirtyCompose.has(id) && uid !== undefined) {
      if (openDraftComposeWindow(handle.draftAccount() ?? accountId, uid)) closeSession(id)
      return
    }
    // The window opens now, while the click still allows one; saving can take longer than that. Its
    // name is new each time, so it never finds a window already in use.
    const pending = openPendingComposeWindow(`imapio-compose-${encodeURIComponent(accountId)}-moving-${Date.now()}`)
    if (pending === null) return
    void handle.flush().then((saved) => {
      const savedUid = handle.draftUid()
      if (!saved) {
        pending.cancel()
        notify({ tone: 'danger', text: draftNotSaved() })
        return
      }
      // Nothing worth keeping saves no draft: the window starts a new message instead. A window closed
      // while the draft saved leaves the tile where it is.
      const shown = savedUid === undefined ? pending.showNew() : pending.show(handle.draftAccount() ?? accountId, savedUid)
      if (shown) closeSession(id)
    })
  }

  function handleReply(initialValues: ComposeInitialValues) {
    guardDraft(() => openCompose(initialValues))
  }

  // The open message's row: a conversation row holds it as a member, so the
  // row is the one whose members include it; otherwise the message's own.
  const openRowKey = useMemo(() => {
    if (selectedKey === null || !listGroups) return selectedKey
    const row = messageOrder.find(
      (candidate) =>
        keyOf(candidate) === selectedKey ||
        candidate.conversation?.members.some((member) => rowKey(member.folder, member.uid) === selectedKey),
    )
    return row ? keyOf(row) : selectedKey
  }, [selectedKey, listGroups, messageOrder])
  const currentMessageIndex = openRowKey === null ? -1 : messageOrder.findIndex((row) => keyOf(row) === openRowKey)
  const hasPreviousMessage = currentMessageIndex > 0
  const hasNextMessage = currentMessageIndex !== -1 && currentMessageIndex < messageOrder.length - 1
  // The folder's count is of messages, so a list of conversations shows no position.
  const messagePositionLabel = positionLabel(
    currentMessageIndex,
    orderIsSearch
      ? messageOrder.length
      : selectedMessage !== null && selectedMessage.folder === selectedFolder && !listGroups
        ? folders?.find((f) => f.name === selectedFolder)?.exists
        : undefined,
    messageOrder.length,
  )

  function handleSelectPreviousMessage() {
    if (!hasPreviousMessage) return
    handleSelectMessage(messageOrder[currentMessageIndex - 1], true)
  }

  function handleSelectNextMessage() {
    if (!hasNextMessage) return
    handleSelectMessage(messageOrder[currentMessageIndex + 1], true)
  }

  // J/K held: repeats move a highlight through the rows, and the row it
  // stops on opens once the key has been quiet for `HOLD_SETTLE_MS`, so holding the key
  // loads one message, not one per row. `openHeldRef` is this render's opener for the
  // timer, so it sees the open message and draft as they are when it fires.
  const [highlightKey, setHighlightKey] = useState<string | null>(null)
  const highlightTimer = useRef<number | null>(null)
  const openHeldRef = useRef<((key: string) => void) | null>(null)
  useEffect(() => {
    openHeldRef.current = (key) => {
      setHighlightKey(null)
      const row = orderRef.current.find((candidate) => keyOf(candidate) === key)
      if (row) handleSelectMessage(row, selectedRef.current !== null)
    }
  })
  useEffect(
    () => () => {
      if (highlightTimer.current !== null) window.clearTimeout(highlightTimer.current)
    },
    [],
  )

  // J/K pressed before the folder's rows arrived: taken once they do, in that
  // folder. The rows shown are another folder's until the new ones load.
  const orderStale = orderLoading || (!orderIsSearch && messageOrder.some((row) => row.folder !== selectedFolder))
  useEffect(() => {
    const pending = pendingStep.current
    if (pending === null || orderStale || pending.folder !== selectedFolder) return
    pendingStep.current = null
    stepMessage(pending.direction, false)
  })

  /** J (`direction` 1) or K (-1): the next or previous row from the highlight, else the
   * open message; with nothing open J starts at the first row. A single press opens it
   * at once; `held` (the key repeating) only moves the highlight. Pressed while a folder's
   * rows are still loading, it waits for them. */
  function stepMessage(direction: 1 | -1, held: boolean) {
    if (orderStale) {
      if (!held) pendingStep.current = { folder: selectedFolder, direction }
      return
    }
    const fromKey = highlightKey ?? openRowKey
    const index = fromKey === null ? -1 : messageOrder.findIndex((row) => keyOf(row) === fromKey)
    const target = index === -1 ? (direction === 1 ? messageOrder[0] : undefined) : messageOrder[index + direction]
    if (highlightTimer.current !== null) {
      window.clearTimeout(highlightTimer.current)
      highlightTimer.current = null
    }
    if (!held) {
      setHighlightKey(null)
      // At the end of the list a press still opens a pending highlight.
      const row = target ?? (highlightKey === null ? undefined : messageOrder[index])
      if (row && keyOf(row) !== openRowKey) handleSelectMessage(row, selectedKey !== null)
      return
    }
    const key = target ? keyOf(target) : highlightKey
    if (key === null) return
    setHighlightKey(key)
    highlightTimer.current = window.setTimeout(() => {
      highlightTimer.current = null
      openHeldRef.current?.(key)
    }, HOLD_SETTLE_MS)
  }

  /** E # U X: on the open message through the reading pane's toolbar
   * handlers (X ticks its row), else on the list's focused row through the row's. */
  function actOnMessage(action: RowAction) {
    if (messageShown && selectedMessage !== null) {
      const view = messageViewRef.current
      // The open message's row: in a list of conversations, its conversation's.
      const openRow = messageOrder.find((row) => keyOf(row) === openRowKey)
      const target = openRow
        ? { folder: openRow.folder, uid: openRow.message.uid }
        : { folder: selectedMessage.folder, uid: selectedMessage.message.uid }
      switch (action) {
        case 'archive':
          view?.archive()
          return
        case 'delete':
          view?.delete()
          return
        case 'toggleRead':
          // A read message is marked unread from the pane, which then goes back to the list.
          // An unread one toggles through its row, which reads its current flags; a message
          // not in the list can only be marked unread from the pane.
          if (!openRow || openRow.message.flags.includes('\\Seen')) view?.markUnread()
          else if (!messageListRef.current?.rowAction('toggleRead', target)) view?.markUnread()
          return
        case 'toggleSelect':
          messageListRef.current?.rowAction('toggleSelect', target)
          return
        case 'spam':
          view?.spam()
          return
      }
    }
    if (listShown) messageListRef.current?.rowAction(action)
  }

  /** Escape: closes compose (saving the draft first), else the
   * open message. Open dialogs and menus close themselves first. */
  function handleEscape() {
    // Desktop compose windows minimise themselves on Escape.
    if (composing && singlePane) {
      requestCloseCompose()
      return
    }
    if (hasOpenMessage) closeAddressMessage()
  }

  /** Called by `MessageList`'s row archive/delete actions when the removed message
   * was the one currently selected — settles the selection on the sensible next
   * message `MessageList` already computed, rather than leaving the reading pane
   * pointed at a message that no longer exists in this folder. */
  function handleMessageRemoved(next: ListRow | null) {
    // "After archive/delete: back to the list".
    if (next && preferenceOf(preferences, 'afterMove') !== 'list') showMessage(next, true)
    else go(listPath(), true)
  }

  /** Called by `MessageView`'s header archive/delete actions — those act on the
   * message currently open in the reading pane, so `MessageList`'s own accumulated
   * list needs to be told separately to drop it too (its imperative handle mirrors
   * the same next-message logic `handleMessageRemoved` above relies on). */
  function handleMessageMovedFromView(folder: string, uid: number) {
    const key = rowKey(folder, uid)
    const startOrder = moveStartOrders.current.get(key)
    moveStartOrders.current.delete(key)
    const listNext = messageListRef.current?.removeMessage(folder, uid) ?? null
    // Another message was opened while this one moved: keep it.
    if (selectedRef.current === null || keyOf(selectedRef.current) !== key) return
    // One pane at a time: back to the list, where the bottom message offers Undo.
    if (historyRef.current.singlePane) {
      closeMessagePane()
      return
    }
    // "Next" comes from the order before the request; a live removal may already
    // have dropped it from the list.
    const next = startOrder?.some((row) => keyOf(row) === key)
      ? nextStillListed(startOrder, key, orderRef.current, preferenceOf(preferences, 'afterMove'))
      : listNext
    handleMessageRemoved(next)
  }

  function handleMoveStart(folder: string, uid: number) {
    const key = rowKey(folder, uid)
    moveStartOrders.current.set(key, orderRef.current)
    const open = selectedRef.current
    if (open !== null && keyOf(open) === key) movedRows.current.set(key, open)
  }

  /** The open conversation (`memberKeys`) moved out of the folder from the pane: the
   * list drops its row, and the next one opens as after a message's move. */
  function handleConversationMoved(memberKeys: string[]) {
    const listNext = messageListRef.current?.removeConversation(memberKeys) ?? null
    const open = selectedRef.current
    // Another message was opened while this one moved: keep it.
    if (open === null || !memberKeys.includes(keyOf(open))) return
    if (historyRef.current.singlePane) {
      closeMessagePane()
      return
    }
    handleMessageRemoved(listNext)
  }

  /** The pane's Undo moved `folder:uid` back as `newUid`: the list puts its row back. */
  function handleMessageRestored(folder: string, uid: number, newUid: number | null, uidValidity?: number) {
    const key = rowKey(folder, uid)
    const opened = movedRows.current.get(key)?.message
    movedRows.current.delete(key)
    messageListRef.current?.restoreMessage(folder, uid, newUid, uidValidity, opened)
  }

  // The active account's address is compose's From; every connected mailbox's
  // address is "me" for replies.
  const activeAccount = accounts?.find((account) => account.id === accountId)
  const fromAddress = activeAccount ? accountAddress(activeAccount) : ''
  // The person's signatures; each account's defaults are on `fromAccounts`.
  const { data: signatures } = useSignatures()
  // Every account compose can send from (the From picker, specs/021).
  const fromAccounts = useMemo(
    () =>
      (accounts ?? []).map((account) => ({
        id: account.id,
        address: accountAddress(account),
        newSignatureId: account.newSignatureId,
        replySignatureId: account.replySignatureId,
      })),
    [accounts],
  )
  const ownAddresses = useMemo(
    () => (accounts ?? []).map((account) => accountAddress(account).trim().toLowerCase()),
    [accounts],
  )

  // When a message is already open, Compose/Reply dock as a floating panel over it
  // instead of taking over the reading pane — the open message stays visible and
  // readable underneath. With nothing open there's no message to stay visible next
  // to, so compose falls back to filling the whole pane as before.
  // The URL names a message: the pane shows it, or why it can't.
  // A draft's URL never shows the draft in the reading pane: it opens in compose.
  const hasOpenMessage = urlUid !== null && draftRow === null
  // Below 1024 px compose fills the content area; on desktop it floats in windows.
  const composeFillsPane = composing && singlePane
  // Desktop: the open message and each open compose tile the pane (specs/021 R9, owner:
  // "feels like Wayland"); minimised composes are bars along its bottom edge, and a
  // maximised one takes the whole pane.
  const [mainElement, setMainElement] = useState<HTMLElement | null>(null)
  // The person's arrangement of tiles (splits, their shares), reconciled each render with
  // the tiles there are.
  const [tileTree, setTileTree] = useState<TileNode<TileOwner> | null>(null)
  // While a split's handle is being dragged the tiles follow it at once, unanimated.
  const [resizingTiles, setResizingTiles] = useState(false)
  // The tile being carried (a compose by its title bar, a message by its bar's empty
  // space): where it was grabbed, its size, and the pointer, in the pane's coordinates.
  const [carry, setCarry] = useState<{
    id: TileOwner
    dx: number
    dy: number
    x: number
    y: number
    width: number
    height: number
  } | null>(null)
  // Where a carried tile would land; the tiles show that layout while dragging.
  const [dropTarget, setDropTarget] = useState<{ dragged: TileOwner; owner: TileOwner; zone: DropZone } | null>(
    null,
  )
  const mainSize = useElementSize(mainElement)
  // The tiles are laid out from the reading start: a rect's `left` is its distance from
  // the pane's start edge, and the pointer is measured the same way. In right to left that
  // edge is the pane's right one, so a rect is mirrored only when it is put on screen.
  const rtl = useDirection() === 'rtl'
  const onScreen = <R extends Rect | null>(rect: R): R =>
    rect === null || !rtl ? rect : { ...rect, left: mainSize.width - rect.left - rect.width }
  // Every tile counts toward the limit: the open message, the dropped ones and each
  // compose, minimised or not, since a minimised one comes back as a tile.
  const tileCount = (hasOpenMessage ? 1 : 0) + messageTiles.length + sessions.length
  const tilesFull = tileCount >= MAX_TILES
  // A dragged row already open stays where it is; a drop just makes it the one in use.
  const rowOpenAt = rowDrag === null || singlePane ? null : openOwnerOf(rowDrag)
  // What a dragged row would become: a new tile beside the open message, or the open
  // message itself when there is none. Nothing at the limit or for a row already open.
  const rowIncoming: TileOwner | null =
    rowDrag === null || singlePane || tilesFull || rowOpenAt !== null ? null : hasOpenMessage ? INCOMING_TILE : 'message'
  const rowHover = rowIncoming !== null ? rowTarget : null
  const tiling = !singlePane && (composing || messageTiles.length > 0 || rowHover !== null)
  const openComposes = sessions.filter((session) => !session.minimised)
  const maximisedCompose = openComposes.find((session) => session.maximised) ?? null
  const barCount = sessions.length - openComposes.length
  const tileArea: Rect = {
    left: TILE_GAP,
    top: TILE_GAP,
    width: Math.max(mainSize.width - 2 * TILE_GAP, 0),
    height: Math.max(mainSize.height - 2 * TILE_GAP - (barCount > 0 ? BAR_HEIGHT + TILE_GAP : 0), 0),
  }
  // The tiles: the open message (or the empty pane, with nothing else open), each dropped
  // message and each open compose, in the person's arrangement; a maximised compose takes
  // the whole pane.
  const treeTiles: TileOwner[] = [
    ...(hasOpenMessage || (openComposes.length === 0 && messageTiles.length === 0) ? ['message' as const] : []),
    ...messageTiles.map((tile) => tile.id),
    ...openComposes.map((session) => session.id),
  ]
  // Laid out whenever the list is beside the pane, so a row dragged over the open
  // message alone can already find where it would land.
  const tree = singlePane ? null : reconcile(tileTree, treeTiles, tileArea, TILE_GAP, 'message')
  // A carried tile leaves the layout: the others re-tile without it (and are what the
  // pointer is tested against), and over a drop zone they show the drop's layout, with a
  // dashed slot where the carried one would land. It follows the pointer as a ghost. A
  // dragged row is new, so nothing leaves; over a zone the slot shows where it would open.
  const settled = maximisedCompose
    ? { tiles: new Map<TileOwner, Rect>([[maximisedCompose.id, tileArea]]), splits: [] }
    : layout(tree, tileArea, TILE_GAP)
  const carrying = carry !== null && tree !== null && maximisedCompose === null
  const withoutCarried = carrying ? layout(removeTile(tree, carry.id), tileArea, TILE_GAP) : settled
  let previewTree: TileNode<TileOwner> | null = null
  if (tree !== null && maximisedCompose === null) {
    if (carrying && dropTarget !== null) previewTree = dropTile(tree, carry.id, dropTarget.owner, dropTarget.zone)
    else if (rowIncoming !== null && rowHover !== null) previewTree = placeTile(tree, rowIncoming, rowHover)
  }
  const laid = previewTree !== null ? layout(previewTree, tileArea, TILE_GAP) : withoutCarried
  const slotOwner = carrying ? carry.id : rowIncoming
  const carrySlot = previewTree !== null && slotOwner !== null ? (laid.tiles.get(slotOwner) ?? null) : null
  const tileOf = (owner: TileOwner): Rect | null => laid.tiles.get(owner) ?? null
  const ghostRect: Rect | null =
    carry === null
      ? null
      : { left: carry.x - carry.dx, top: carry.y - carry.dy, width: carry.width, height: carry.height }

  /** `base` with `owner` added on `target`'s `zone`. A new tile has nothing to swap
   * with, so the middle splits the target along its longer side. */
  function placeTile(
    base: TileNode<TileOwner>,
    owner: TileOwner,
    target: { owner: TileOwner; zone: DropZone },
  ): TileNode<TileOwner> {
    const withOwner = leaves(base).includes(owner) ? base : appendTile(base, owner)
    const rect = settled.tiles.get(target.owner)
    const zone = target.zone !== 'center' ? target.zone : rect !== undefined && rect.height > rect.width ? 'bottom' : 'right'
    return dropTile(withOwner, owner, target.owner, zone)
  }

  /** `base` with `owner` splitting the last tile, as a new compose does. */
  function appendTile(base: TileNode<TileOwner>, owner: TileOwner): TileNode<TileOwner> {
    return reconcile(base, [...leaves(base), owner], tileArea, TILE_GAP, 'message') ?? base
  }

  /** (`clientX`, `clientY`) in the pane's own coordinates. */
  function inPane(clientX: number, clientY: number): { x: number; y: number } | null {
    if (mainElement === null) return null
    const box = mainElement.getBoundingClientRect()
    return { x: rtl ? box.right - clientX : clientX - box.left, y: clientY - box.top }
  }

  /** The tile under a pointer at (`clientX`, `clientY`) and the zone of it, if any. */
  function dropAt(clientX: number, clientY: number): { owner: TileOwner; zone: DropZone } | null {
    const point = inPane(clientX, clientY)
    if (point === null || maximisedCompose) return null
    const { x, y } = point
    for (const [owner, t] of withoutCarried.tiles) {
      if (x >= t.left && x <= t.left + t.width && y >= t.top && y <= t.top + t.height) {
        return { owner, zone: zoneAt(t, x, y) }
      }
    }
    return null
  }

  /** The nearest tile from `owner`'s in `direction` on screen, by their centres. */
  function tileToward(owner: TileOwner, onScreenDirection: 'left' | 'right' | 'up' | 'down'): TileOwner | null {
    // Tiles are measured from the start edge, which is on the right in right to left.
    const direction =
      rtl && onScreenDirection === 'left' ? 'right' : rtl && onScreenDirection === 'right' ? 'left' : onScreenDirection
    const from = tileOf(owner)
    if (from === null) return null
    const cx = from.left + from.width / 2
    const cy = from.top + from.height / 2
    let best: TileOwner | null = null
    let bestDistance = Infinity
    for (const [other, t] of laid.tiles) {
      const dx = t.left + t.width / 2 - cx
      const dy = t.top + t.height / 2 - cy
      const ahead =
        direction === 'left' ? dx < 0 : direction === 'right' ? dx > 0 : direction === 'up' ? dy < 0 : dy > 0
      const distance = Math.hypot(dx, dy)
      if (other !== owner && ahead && distance < bestDistance) {
        best = other
        bestDistance = distance
      }
    }
    return best
  }

  /** Drops tile `dragged` on `target`'s `zone`: split there, or swap in the middle. */
  function moveTile(dragged: TileOwner, target: TileOwner, zone: DropZone) {
    if (tree === null) return
    setTileTree(dropTile(tree, dragged, target, zone))
  }

  /** Carrying tile `owner` by its bar, the same for a compose and a message: it leaves the
   * layout and follows the pointer, and lands where it is let go. Points are in viewport
   * coordinates. Only the tree moves, so a message tile keeps its message and the address
   * stays as it is. */
  function carryHandlers(owner: TileOwner): TileCarry {
    return {
      onStart(startX, startY) {
        const tile = settled.tiles.get(owner)
        const start = inPane(startX, startY)
        if (tile === undefined || start === null) return
        setCarry({
          id: owner,
          dx: start.x - tile.left,
          dy: start.y - tile.top,
          x: start.x,
          y: start.y,
          width: tile.width,
          height: tile.height,
        })
      },
      onMove(x, y) {
        const point = inPane(x, y)
        if (point !== null) setCarry((prev) => (prev === null ? prev : { ...prev, ...point }))
        const target = dropAt(x, y)
        setDropTarget((prev) => {
          const next = target === null || target.owner === owner ? null : { dragged: owner, ...target }
          if (prev?.owner === next?.owner && prev?.zone === next?.zone) return prev
          return next
        })
      },
      onEnd(x, y) {
        const target = dropAt(x, y)
        setDropTarget(null)
        setCarry(null)
        if (target !== null && target.owner !== owner) moveTile(owner, target.owner, target.zone)
      },
      onCancel() {
        // The tree was never changed while carrying, so clearing the carry puts the tile
        // back where it was.
        setDropTarget(null)
        setCarry(null)
      },
    }
  }
  const messageTile = tiling ? tileOf('message') : null
  // With no compose open on desktop the message fills the pane, square and borderless; the
  // motion runs between that and its tile, so it rounds and gains its border as a compose
  // opens beside it (owner, 2026-10-27: all tiles match).
  const messageFill: Rect | null =
    !singlePane && hasOpenMessage && mainSize.width > 0
      ? { left: 0, top: 0, width: mainSize.width, height: mainSize.height }
      : null
  // The open message's slot is the dashed drop slot while a row would open there.
  const addressIsSlot = rowIncoming === 'message' && carrySlot !== null
  // The open message's tile is being carried by its bar.
  const addressCarried = carry?.id === 'message'

  /** Which tile shows `row` already: the open message's, a dropped one's, or none. */
  function openOwnerOf(row: ListRow): TileOwner | null {
    const key = keyOf(row)
    if (hasOpenMessage && selectedMessage !== null && keyOf(selectedMessage) === key) return 'message'
    return messageTiles.find((tile) => keyOf(tile.row) === key)?.id ?? null
  }

  /** A row dropped on the reading area at (`clientX`, `clientY`): it opens as a tile
   * there, or as the open message when none is open. */
  function dropRow(clientX: number, clientY: number) {
    const row = rowDrag
    const target = rowHover ?? (rowIncoming === null ? null : dropAt(clientX, clientY))
    setRowDrag(null)
    setRowTarget(null)
    if (row === null || singlePane || tree === null) return
    const openAt = openOwnerOf(row)
    if (openAt !== null) {
      if (openAt !== 'message') activateTile(openAt)
      return
    }
    if (tilesFull) {
      notify({ tone: 'neutral', text: t('shell.tiles.full') })
      return
    }
    // Moved or deleted elsewhere while it was carried.
    if (!orderRef.current.some((listed) => keyOf(listed) === keyOf(row))) {
      notify({ tone: 'neutral', text: messageNotFound() })
      return
    }
    if (isDraftRow(row)) {
      openDraft(row)
      return
    }
    const number = nextTileNumber.current++
    const owner: TileOwner = hasOpenMessage ? `m:${number}` : 'message'
    setTileTree(target === null ? appendTile(tree, owner) : placeTile(tree, owner, target))
    if (owner === 'message') {
      handleSelectMessage(row)
      return
    }
    rememberUidValidity(accountId, row.folder, row.message.uid, row.uidValidity)
    setMessageTiles((prev) => [...prev, { id: owner, slot: `s${number}`, row, gone: false }])
  }

  /** Focus went into tile `id`: its message becomes the open one, in the address, and the
   * message open until now takes the tile's place, so nothing on screen moves. */
  function activateTile(id: TileOwner) {
    const tile = messageTiles.find((candidate) => candidate.id === id)
    if (tile === undefined || tile.gone || tree === null) return
    const previous = hasOpenMessage ? selectedMessage : null
    if (previous === null) {
      promoteTile(tile)
      return
    }
    setTileTree(dropTile(tree, 'message', tile.id, 'center'))
    previousAddressTile.current = tile.id
    setMessageTiles((prev) =>
      prev.map((candidate) =>
        candidate.id === tile.id ? { ...candidate, slot: addressSlot, row: previous, gone: openMessageGone } : candidate,
      ),
    )
    setAddressSlot(tile.slot)
    showMessage(tile.row, true)
  }

  /** `tile` becomes the open message in its own place; the open one, if any, closes. */
  function promoteTile(tile: MessageTile) {
    if (tree !== null) setTileTree(renameTile(removeTile(tree, 'message'), tile.id, 'message'))
    setMessageTiles((prev) => prev.filter((candidate) => candidate.id !== tile.id))
    setAddressSlot(tile.slot)
    showMessage(tile.row, true)
  }

  /** Closing the open message beside tiles hands the address to the one open before it,
   * else the newest. */
  function closeAddressMessage() {
    const open = messageTiles.filter((tile) => !tile.gone)
    const next = singlePane
      ? undefined
      : (open.find((tile) => tile.id === previousAddressTile.current) ?? open[open.length - 1])
    if (next === undefined) {
      closeMessagePane()
      return
    }
    promoteTile(next)
  }

  function closeTile(id: TileOwner) {
    setMessageTiles((prev) => prev.filter((tile) => tile.id !== id))
  }

  function updateTile(id: TileOwner, patch: Partial<Pick<MessageTile, 'row' | 'gone'>>) {
    setMessageTiles((prev) => prev.map((tile) => (tile.id === id ? { ...tile, ...patch } : tile)))
  }

  /** Tiles follow a folder renamed from the folder menu, its subfolders too. */
  function folderRenamed(from: string, to: string) {
    const delimiter = folders?.find((folder) => folder.name === from)?.delimiter ?? ''
    const renamed = (name: string) =>
      name === from ? to : delimiter !== '' && name.startsWith(from + delimiter) ? to + name.slice(from.length) : name
    setMessageTiles((prev) =>
      prev.some((tile) => renamed(tile.row.folder) !== tile.row.folder)
        ? prev.map((tile) => ({ ...tile, row: { ...tile.row, folder: renamed(tile.row.folder) } }))
        : prev,
    )
  }

  /** Tiles on a deleted folder, or one inside it, close. */
  function folderRemoved(name: string) {
    const delimiter = folders?.find((folder) => folder.name === name)?.delimiter ?? ''
    const inside = (folder: string) => folder === name || (delimiter !== '' && folder.startsWith(name + delimiter))
    setMessageTiles((prev) => (prev.some((tile) => inside(tile.row.folder)) ? prev.filter((tile) => !inside(tile.row.folder)) : prev))
  }

  /** The rows before and after `row` in the list shown, for a tile's Previous and Next. */
  function neighboursOf(row: ListRow): { previous?: ListRow; next?: ListRow } {
    const key = keyOf(row)
    const index = messageOrder.findIndex(
      (candidate) =>
        keyOf(candidate) === key ||
        candidate.conversation?.members.some((member) => rowKey(member.folder, member.uid) === key),
    )
    if (index === -1) return {}
    return { previous: messageOrder[index - 1], next: messageOrder[index + 1] }
  }

  /** Tile `id` steps to `row`; a draft opens in compose instead. */
  function stepTile(id: TileOwner, row: ListRow | undefined) {
    if (row === undefined) return
    if (isDraftRow(row)) {
      openDraft(row)
      return
    }
    rememberUidValidity(accountId, row.folder, row.message.uid, row.uidValidity)
    updateTile(id, { row, gone: false })
  }

  /** A tile's message loaded: marked read by the same setting as the open message. */
  function handleTileLoaded(id: TileOwner, folder: string, uid: number) {
    const markRead = preferenceOf(preferences, 'markRead')
    if (markRead === 'manual') return
    const run = () => {
      const tile = tilesRef.current.find((candidate) => candidate.id === id)
      if (tile === undefined || tile.gone || keyOf(tile.row) !== rowKey(folder, uid)) return
      void markTileRead(tile)
    }
    if (markRead === 'open') run()
    else window.setTimeout(run, preferenceOf(preferences, 'markReadSeconds') * 1000)
  }

  async function markTileRead(tile: MessageTile) {
    const { folder, message, uidValidity } = tile.row
    if (
      folderIgnoresReadState(folder, folders) ||
      message.flags.includes('\\Seen') ||
      protectedRef.current.has(rowKey(folder, message.uid))
    )
      return
    try {
      await setMessageFlags(accountId, folder, message.uid, ['\\Seen'], [], uidValidity)
      messageListRef.current?.markRead(folder, message.uid)
      refetchFolders()
    } catch (err) {
      // As for the open message: it reads fine either way, so log, don't show.
      console.warn('Mark-as-read of a tile failed', err)
      if (isUidValidityChanged(err)) messageListRef.current?.uidValidityChanged()
    }
  }

  // The open message's view and each tile's, in the order their keys were made: a swap
  // trades keys, never places in this list, so no view is moved in the page (a moved
  // frame would reload its mail).
  const slots: { slot: string; tile: MessageTile | null }[] = [
    { slot: addressSlot, tile: null as MessageTile | null },
    ...messageTiles.map((tile) => ({ slot: tile.slot, tile })),
  ].sort((a, b) => Number(a.slot.slice(1)) - Number(b.slot.slice(1)))

  /** Opens a message in a window of its own; a blocked window opens it in this tab. */
  function openInWindow(message: { folder: string; uid: number; uidValidity?: number }) {
    openMessageWindow({ accountId, ...message }, (path) => void navigate(path))
  }

  /** A dropped message's view: the message or its conversation, as its folder shows
   * them, with its own toolbar acting on its own folder and UID. */
  function tileView(tile: MessageTile) {
    const { row } = tile
    const close = () => closeTile(tile.id)
    const { previous, next } = neighboursOf(row)
    const navigation = {
      onPrevious: () => stepTile(tile.id, previous),
      onNext: () => stepTile(tile.id, next),
      hasPrevious: previous !== undefined,
      hasNext: next !== undefined,
    }
    if (conversationsOn && folderGroupsConversations(row.folder, folders)) {
      return (
        <ConversationView
          accountId={accountId}
          folder={row.folder}
          anchor={{ folder: row.folder, uid: row.message.uid, uidValidity: row.uidValidity }}
          envelope={row.message.envelope}
          refreshKey={row.folder === selectedFolder ? conversationRefresh : 0}
          specialFolders={specialFolders}
          folders={folders}
          ownAddresses={ownAddresses}
          onReply={handleReply}
          // Kept open as "removed" rather than closed, so the move's Undo stays.
          onMoved={(memberKeys) => {
            messageListRef.current?.removeConversation(memberKeys)
            updateTile(tile.id, { gone: true })
          }}
          onRestored={() => messageListRef.current?.applyLive.reload()}
          onStateChanged={(memberKeys, state) => messageListRef.current?.conversationChanged(memberKeys, state)}
          onFoldersChanged={refetchFolders}
          onUidValidityChanged={(folder) => messageListRef.current?.uidValidityChanged(folder)}
          {...navigation}
          gone={tile.gone}
          onBackToList={close}
          onClose={close}
          listSelecting={listSelecting}
          onOpenInWindow={openInWindow}
        />
      )
    }
    return (
      <MessageView
        accountId={accountId}
        folder={row.folder}
        uid={row.message.uid}
        uidValidity={row.uidValidity}
        envelope={row.message.envelope}
        specialFolders={specialFolders}
        folders={folders}
        ownAddresses={ownAddresses}
        onReply={handleReply}
        // Kept open as "removed" rather than closed, so the move's Undo stays.
        onMessageMoved={(folder, uid) => {
          messageListRef.current?.removeMessage(folder, uid)
          updateTile(tile.id, { gone: true })
        }}
        onMessageRestored={(folder, uid, newUid, uidValidity) => {
          messageListRef.current?.restoreMessage(folder, uid, newUid, uidValidity, row.message)
          updateTile(tile.id, {
            gone: false,
            row: { ...row, message: { ...row.message, uid: newUid ?? uid }, uidValidity: uidValidity ?? row.uidValidity },
          })
        }}
        onMarkedUnread={(folder, uid) => {
          protectUnread(rowKey(folder, uid))
          messageListRef.current?.markUnread(folder, uid)
        }}
        flags={row.message.flags}
        onFlagsChanged={(folder, uid, add, remove) => messageListRef.current?.setFlags(folder, uid, add, remove)}
        onLoaded={(folder, uid) => handleTileLoaded(tile.id, folder, uid)}
        onNotFound={() => updateTile(tile.id, { gone: true })}
        onFoldersChanged={refetchFolders}
        onUidValidityChanged={(folder) => messageListRef.current?.uidValidityChanged(folder)}
        {...navigation}
        gone={tile.gone}
        onBackToList={close}
        onClose={close}
        listSelecting={listSelecting}
        onOpenInWindow={() => openInWindow({ folder: row.folder, uid: row.message.uid, uidValidity: row.uidValidity })}
      />
    )
  }
  const barOf = (id: number): Rect | null => {
    const at = sessions.filter((session) => session.minimised).findIndex((session) => session.id === id)
    if (at === -1) return null
    return {
      left: TILE_GAP + at * (BAR_WIDTH + TILE_GAP),
      top: mainSize.height - TILE_GAP - BAR_HEIGHT,
      width: BAR_WIDTH,
      height: BAR_HEIGHT,
    }
  }
  // The one pane shown when single-pane; otherwise list and pane both show.
  // While the password card shows, it is the one pane: the reading pane stays empty.
  const pane: 'list' | 'message' | 'compose' = composeFillsPane
    ? 'compose'
    : hasOpenMessage && !needsPassword
      ? 'message'
      : 'list'
  const listShown = !singlePane || pane === 'list'
  const mainShown = !singlePane || pane !== 'list'
  // The list's Menu (phones); the message view has Back instead.
  const menuButton = layoutMode === 'phone' ? <SidebarTrigger aria-label={t('shell.mailbox.menu')} /> : undefined
  // Phones have no rail: Compose floats over the list pane.
  const floatingCompose = layoutMode === 'phone' && pane === 'list'

  // The keyboard shortcuts list (`?`, spec 020 R6); the dialog lives in the app shell's
  // `ShortcutsProvider` so the user menu opens the same one.
  const showShortcuts = useShowShortcuts()
  // The reading pane's reply group is reachable while its toolbar is on screen.
  const messageShown = selectedMessage !== null && mainShown && !composeFillsPane
  // Z runs the bottom message's Undo; registered so Undo buttons show the key.
  const undoKey = useUndoKey()
  useEffect(() => undoKey?.registerUndoKey(), [undoKey])
  // Offline, the keys for what needs the server do nothing, as their buttons do.
  const online = offlineReason === undefined
  useGlobalShortcuts({
    onCompose: online ? () => handleCompose() : undefined,
    onComposeInNewWindow: online ? () => handleCompose(true) : undefined,
    onReply: online && messageShown ? () => messageViewRef.current?.reply() : undefined,
    onReplyAll: online && messageShown ? () => messageViewRef.current?.replyAll() : undefined,
    onForward: online && messageShown ? () => messageViewRef.current?.forward() : undefined,
    onArchive: online ? () => actOnMessage('archive') : undefined,
    onDelete: online ? () => actOnMessage('delete') : undefined,
    onToggleRead: online ? () => actOnMessage('toggleRead') : undefined,
    onToggleSelect: () => actOnMessage('toggleSelect'),
    onSpam: online ? () => actOnMessage('spam') : undefined,
    onUndo: online && undoKey ? () => void undoKey.undoCurrent() : undefined,
    onFocusSearch: listShown ? () => messageListRef.current?.focusSearch() : undefined,
    onOpenFilters: listShown ? () => messageListRef.current?.openFilters() : undefined,
    onShowShortcuts: showShortcuts ?? undefined,
    // J/K: next/previous from anywhere on the mail screen, like the pane's arrows.
    onNextMessage: (held) => stepMessage(1, held),
    onPreviousMessage: (held) => stepMessage(-1, held),
    onEscape: handleEscape,
  })

  // A refused password leaves nothing to show: no folders, no mail, no sending. The account's
  // screen is the password and the ways out, on its own like the sign-in page.
  if (needsPassword) {
    return (
      <AccountSwitchContext value={requestAccountSwitch}>
        <AccountPasswordCard
          accountId={accountId}
          address={accountAddress(shownAccount)}
          otherAccounts={(accounts ?? []).filter((account) => account.id !== accountId)}
          onUpdated={handlePasswordTaken}
        />
      </AccountSwitchContext>
    )
  }

  return (
    <AccountSwitchContext value={requestAccountSwitch}>
      <SidebarProvider
        ref={appRef}
        defaultOpen={sidebarOpenFromCookie()}
        className={`h-app ${RAIL_WIDTH}`}
        style={{ '--sidebar-width': `${sidebarWidth}px` } as React.CSSProperties}
      >
        <AppSidebar
          folders={folders}
          foldersLoading={foldersLoading}
          foldersError={foldersError}
          selectedFolder={selectedFolder}
          folderHref={(folderName) => mailPath(folderName)}
          onSelectFolder={handleSelectFolder}
          onCompose={handleCompose}
          folderMenu={{
            accountId,
            specialFolders,
            subscriptionKnown,
            refetch: refetchFolders,
            // The open folder renamed or deleted: follow it, or go back to Inbox.
            onRenamed: (from, to) => {
              folderRenamed(from, to)
              if (selectedFolder === from) selectFolder(to)
            },
            onRemoved: (name) => {
              folderRemoved(name)
              if (selectedFolder === name) selectFolder('INBOX')
            },
            onMarkAllRead: (folder) => messageListRef.current?.markAllRead(folder),
          }}
          messageDrop={{
            // Offline a move can't reach the server, so no folder takes the drop.
            accepts: (folder) => offlineReason === undefined && (messageListRef.current?.canDropOn(folder) ?? false),
            drop: (folder) => messageListRef.current?.dropOn(folder.name),
          }}
        />
        <SidebarResizeHandle
          value={sidebarWidth}
          min={sidebarBounds.min}
          max={sidebarMax}
          defaultValue={sidebarDefault}
          onChange={(px) => setSidebarOverride({ px, base: preferences.sidebarWidth })}
          onCommit={(px) => {
            setSidebarOverride(null)
            setPreference('sidebarWidth', px)
          }}
        />
        {/* Below 1024 px compose fills the content area: the bottom message sits above
            its footer instead of over Attach files. */}
        <SidebarInset
          className={cn(
            'min-w-0',
            singlePane && composing && '[--notice-bottom:4.5rem]',
            floatingCompose && '[--notice-bottom:calc(4rem+env(safe-area-inset-bottom))]',
          )}
        >
          {/* Below 1024 px the list and the pane share one cell and the one not shown
              is made invisible and inert, not unmounted or `display: none`: the list
              keeps its live state and its scroll offset for Back. */}
          <div
            ref={mailRef}
            className={cn('grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)]', singlePane && 'grid-cols-1')}
            style={singlePane ? undefined : { gridTemplateColumns: `${listWidth}px minmax(0, 1fr)` }}
          >
            <section
              inert={!listShown}
              className={cn(
                'relative flex min-h-0 min-w-0 flex-col',
                singlePane ? 'col-start-1 row-start-1' : 'border-e',
                !listShown && 'invisible',
              )}
            >
              <div className="min-h-0 flex-1">
              {              <MessageList
                ref={messageListRef}
                accountId={accountId}
                folder={selectedFolder}
                selectedKey={openRowKey}
                highlightKey={highlightKey}
                onSelectMessage={handleSelectMessage}
                onComposeFrom={handleComposeFrom}
                specialFolders={specialFolders}
                folders={folders}
                onMessageRemoved={handleMessageRemoved}
                onFoldersChanged={refetchFolders}
                onMessagesChanged={handleMessagesChanged}
                onReadStateChanged={(folder, uid, read) =>
                  read ? unprotectUnread(rowKey(folder, uid)) : protectUnread(rowKey(folder, uid))
                }
                liveReconnecting={live.reconnecting}
                menuButton={menuButton}
                notices={
                  <>
                    <NotificationOffer onDismissed={() => messageListRef.current?.focusAfterRemoval()} />
                    <AutoReplyNotice accountId={accountId} onDismissed={() => messageListRef.current?.focusAfterRemoval()} />
                    {folderNotice && (
                      <div role="status" className="flex items-center justify-between gap-2 border-b px-3 py-2 text-xs text-muted-foreground pointer-coarse:py-0">
                        <span className="min-w-0 ps-1 wrap-break-word">{folderNotice}</span>
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          onClick={() => setFolderNotice(null)}
                          className="shrink-0 text-muted-foreground hover:text-foreground"
                        >
                          {t('shell.mailbox.dismiss')}
                        </Button>
                      </div>
                    )}
                  </>
                }
                onSelectionSizeChanged={handleSelectionSizeChanged}
                conversations={listGroups}
                ownAddresses={ownAddresses}
                onRowDrag={(row) => {
                  setRowDrag(row)
                  setRowTarget(null)
                }}
              />
              }
              </div>
              {!singlePane && (
                <ResizeHandle
                  aria-label={t('shell.mailbox.resizeList')}
                  value={listWidth}
                  min={listBounds.min}
                  max={listMax}
                  defaultValue={listDefault}
                  onChange={(px) => setListOverride({ px, base: preferences.listWidth })}
                  onCommit={(px) => {
                    setListOverride(null)
                    setPreference('listWidth', px)
                  }}
                  className="absolute inset-y-0 end-0 mx-0 translate-x-1/2 rtl:-translate-x-1/2"
                />
              )}
            </section>
            <main
              ref={setMainElement}
              inert={!mainShown}
              className={cn(
                // Positions the tiles on desktop and the full-pane compose below 1024 px
                // (specs/021 R9).
                'relative flex min-h-0 min-w-0 flex-col',
                singlePane && 'col-start-1 row-start-1',
                !mainShown && 'invisible',
              )}
            >
              {slots.map((entry) =>
                entry.tile === null ? (
                  <MessageSlot
                    key={entry.slot}
                    rect={onScreen(addressCarried ? ghostRect : (messageTile ?? messageFill))}
                    tiled={messageTile !== null || addressCarried}
                    animate={!resizingTiles && !addressCarried}
                    hidden={composeFillsPane || (tiling && messageTile === null && !addressCarried) || addressIsSlot}
                    inUse={messageTile !== null && messageTiles.length > 0}
                    ghost={addressCarried}
                    carry={messageTile !== null || addressCarried ? carryHandlers('message') : undefined}
                  >
                    {conversationPane ? (
                      <ConversationView
                        ref={messageViewRef}
                        accountId={accountId}
                        folder={selectedFolder}
                        anchor={
                          selectedMessage === null
                            ? null
                            : {
                                folder: selectedMessage.folder,
                                uid: selectedMessage.message.uid,
                                uidValidity: selectedMessage.uidValidity,
                              }
                        }
                        envelope={selectedMessage?.message.envelope}
                        refreshKey={conversationRefresh}
                        specialFolders={specialFolders}
                        folders={folders}
                        ownAddresses={ownAddresses}
                        onReply={handleReply}
                        composeOnLoad={composeOnLoad}
                        onComposeStarted={() => setPendingCompose(null)}
                        onMoved={handleConversationMoved}
                        onRestored={() => messageListRef.current?.applyLive.reload()}
                        onStateChanged={(memberKeys, state) => messageListRef.current?.conversationChanged(memberKeys, state)}
                        onFoldersChanged={refetchFolders}
                        onMarkedUnread={backToListUnread}
                        onUidValidityChanged={(folder) => messageListRef.current?.uidValidityChanged(folder)}
                        onPrevious={handleSelectPreviousMessage}
                        onNext={handleSelectNextMessage}
                        hasPrevious={hasPreviousMessage}
                        hasNext={hasNextMessage}
                        positionLabel={messagePositionLabel}
                        gone={openMessageGone}
                        missing={missingMessage ?? undefined}
                        onBackToList={closeAddressMessage}
                        onBack={singlePane ? closeMessagePane : undefined}
                        onClose={singlePane ? undefined : closeAddressMessage}
                        listSelecting={listSelecting}
                        onOpenInWindow={openInWindow}
                      />
                    ) : (
                    <MessageView
                      ref={messageViewRef}
                      accountId={accountId}
                      folder={draftRow === null ? (selectedMessage?.folder ?? null) : null}
                      uid={draftRow === null ? (selectedMessage?.message.uid ?? null) : null}
                      uidValidity={selectedMessage?.uidValidity}
                      envelope={selectedMessage?.message.envelope}
                      specialFolders={specialFolders}
                      folders={folders}
                      ownAddresses={ownAddresses}
                      onReply={handleReply}
                      onMessageMoved={handleMessageMovedFromView}
                      onMessageRestored={handleMessageRestored}
                      onMoveStart={handleMoveStart}
                      onMarkedUnread={(folder, uid) => {
                        protectUnread(rowKey(folder, uid))
                        messageListRef.current?.markUnread(folder, uid)
                        backToListUnread()
                      }}
                      flags={selectedMessage?.message.flags}
                      onFlagsChanged={(folder, uid, add, remove) =>
                        messageListRef.current?.setFlags(folder, uid, add, remove)
                      }
                      onLoaded={handleBodyLoaded}
                      composeOnLoad={composeOnLoad}
                      onComposeStarted={() => setPendingCompose(null)}
                      onNotFound={handleBodyNotFound}
                      onFoldersChanged={refetchFolders}
                      onUidValidityChanged={(folder) => messageListRef.current?.uidValidityChanged(folder)}
                      onPrevious={handleSelectPreviousMessage}
                      onNext={handleSelectNextMessage}
                      hasPrevious={hasPreviousMessage}
                      hasNext={hasNextMessage}
                      positionLabel={messagePositionLabel}
                      gone={openMessageGone}
                      missing={missingMessage ?? undefined}
                      onBackToList={closeAddressMessage}
                      onBack={singlePane ? closeMessagePane : undefined}
                      onClose={singlePane ? undefined : closeAddressMessage}
                      listSelecting={listSelecting}
                      onOpenInWindow={
                        selectedMessage === null || draftRow !== null
                          ? undefined
                          : () =>
                              openInWindow({
                                folder: selectedMessage.folder,
                                uid: selectedMessage.message.uid,
                                uidValidity: selectedMessage.uidValidity,
                              })
                      }
                    />
                    )}
                  </MessageSlot>
                ) : (
                  <MessageSlot
                    key={entry.slot}
                    rect={onScreen(carry?.id === entry.tile.id ? ghostRect : tileOf(entry.tile.id))}
                    tiled
                    animate={!resizingTiles && carry?.id !== entry.tile.id}
                    hidden={singlePane || (tileOf(entry.tile.id) === null && carry?.id !== entry.tile.id)}
                    ghost={carry?.id === entry.tile.id}
                    carry={singlePane || maximisedCompose !== null ? undefined : carryHandlers(entry.tile.id)}
                    onActivate={activateTile}
                    owner={entry.tile.id}
                  >
                    {tileView(entry.tile)}
                  </MessageSlot>
                ),
              )}
              {(carry === null && rowHover === null ? laid.splits : []).map((split) => {
                const across = split.axis === 'y'
                const region = onScreen(split.region)
                // The line between the two sides, from the pane's top or its left edge on screen.
                const edge = across
                  ? split.region.top + split.size + TILE_GAP / 2
                  : rtl
                    ? mainSize.width - (split.region.left + split.size + TILE_GAP / 2)
                    : split.region.left + split.size + TILE_GAP / 2
                const resize = (px: number, done: boolean) => {
                  setResizingTiles(!done)
                  if (tree !== null && split.available > 0) setTileTree(setRatio(tree, split.path, px / split.available))
                }
                return (
                  <ResizeHandle
                    key={`split-${split.path.join('')}`}
                    aria-label={t('shell.mailbox.resizeTiles')}
                    orientation={across ? 'horizontal' : 'vertical'}
                    value={split.size}
                    min={Math.min(MIN_TILE, split.available / 2)}
                    max={Math.max(split.available - MIN_TILE, split.available / 2)}
                    defaultValue={Math.round(split.available / 2)}
                    onChange={(px) => resize(px, false)}
                    onCommit={(px) => resize(px, true)}
                    style={
                      across
                        ? { top: edge, left: region.left, width: region.width, zIndex: 900 }
                        : { left: edge, top: region.top, height: region.height, zIndex: 900 }
                    }
                    className="absolute"
                  />
                )
              })}
              {carrySlot !== null && (
                <div
                  aria-hidden="true"
                  style={onScreen(carrySlot)}
                  className="pointer-events-none absolute flex items-start overflow-hidden rounded-lg border-2 border-dashed border-ring bg-muted/40"
                >
                  {/* A row's ghost names what would open there. */}
                  {carry === null && rowDrag !== null && (
                    <span className="min-w-0 truncate px-4 py-3 text-sm font-medium text-muted-foreground">
                      {rowDrag.message.envelope.subject || t('list.row.noSubject')}
                    </span>
                  )}
                </div>
              )}
              {/* While a list row is dragged, one surface over the whole reading area takes
                  the drag: the mail inside a tile is its own document and would swallow it. */}
              {rowDrag !== null && !singlePane && maximisedCompose === null && offlineReason === undefined && (
                <div
                  aria-hidden="true"
                  className="absolute inset-0"
                  style={{ zIndex: 2100 }}
                  onDragOver={(event) => {
                    if (!carries(event, MESSAGES_DRAG_TYPE)) return
                    event.preventDefault()
                    event.dataTransfer.dropEffect = 'move'
                    const target = rowIncoming === null ? null : dropAt(event.clientX, event.clientY)
                    setRowTarget((prev) => (prev?.owner === target?.owner && prev?.zone === target?.zone ? prev : target))
                  }}
                  onDragLeave={() => setRowTarget(null)}
                  onDrop={(event) => {
                    event.preventDefault()
                    dropRow(event.clientX, event.clientY)
                  }}
                />
              )}
              {/* Every compose at one place in the tree, desktop window or full pane, so
                  a draft survives the width crossing 1024 px (specs/021 R9). */}
              {sessions.map((session) => {
                const summary = composeSummaries[session.id]
                const title = summary?.title ?? t('shell.mailbox.newMessage')
                const sessionCarry = carryHandlers(session.id)
                return (
                  <ComposeWindow
                    key={session.id}
                    mode={singlePane ? 'pane' : 'window'}
                    hiddenInPane={singlePane && session.id !== frontCompose?.id}
                    title={title}
                    status={summary?.status}
                    tile={onScreen(carry?.id === session.id ? ghostRect : tileOf(session.id))}
                    ghost={carry?.id === session.id}
                    bar={onScreen(barOf(session.id))}
                    minimised={session.minimised}
                    maximised={session.maximised}
                    animate={!resizingTiles && carry?.id !== session.id}
                    zIndex={carry?.id === session.id ? 2000 : 40 + session.z}
                    onFocusWindow={() => focusCompose(session.id)}
                    onMinimise={() => updateSession(session.id, { minimised: true })}
                    onRestore={() => focusCompose(session.id)}
                    onToggleMaximise={() => updateSession(session.id, { maximised: !session.maximised })}
                    onClose={() => requestCloseSession(session.id)}
                    onOpenInWindow={() => moveComposeToWindow(session.id)}
                    onDragStart={sessionCarry.onStart}
                    onDragMove={sessionCarry.onMove}
                    onDragEnd={sessionCarry.onEnd}
                    onDragCancel={sessionCarry.onCancel}
                    onSwapToward={(direction) => {
                      const target = tileToward(session.id, direction)
                      if (target !== null) moveTile(session.id, target, 'center')
                    }}
                  >
                    {(chrome) => (
                      <ComposeView
                        ref={(handle) => {
                          if (handle) composeHandles.current.set(session.id, handle)
                        }}
                        accountId={accountId}
                        fromAddress={fromAddress}
                        signatures={signatures}
                        fromAccounts={fromAccounts}
                        onClose={() => closeSession(session.id)}
                        onRequestClose={() => requestCloseSession(session.id)}
                        onDiscard={discardDraft}
                        onReopenDraft={reopenScheduledDraft}
                        initialValues={session.initialValues}
                        chrome={chrome}
                        onSummaryChange={(next) =>
                          setComposeSummaries((prev) => {
                            const old = prev[session.id]
                            if (old && old.title === next.title && old.status === next.status) return prev
                            return { ...prev, [session.id]: next }
                          })
                        }
                        onDirtyChange={(dirty) => {
                          // A save just landed in Drafts: the sidebar's draft count follows.
                          if (!dirty) refetchFolders()
                          setDirtyCompose((prev) => {
                            if (prev.has(session.id) === dirty) return prev
                            const next = new Set(prev)
                            if (dirty) next.add(session.id)
                            else next.delete(session.id)
                            return next
                          })
                        }}
                      />
                    )}
                  </ComposeWindow>
                )
              })}
            </main>
          </div>
          {floatingCompose && offlineReason !== undefined && (
            <Unavailable reason={offlineReason}>
              <Button
                type="button"
                size="icon"
                aria-label={t('shell.mailbox.compose')}
                className="fixed end-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-30 size-14 rounded-full shadow-lg pointer-coarse:size-14"
              >
                <PenSquareIcon className="size-6" />
              </Button>
            </Unavailable>
          )}
          {floatingCompose && offlineReason === undefined && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    size="icon"
                    onClick={(event) => handleCompose(event.shiftKey)}
                    aria-label={t('shell.mailbox.compose')}
                    className="fixed end-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-30 size-14 rounded-full shadow-lg pointer-coarse:size-14"
                  />
                }
              >
                <PenSquareIcon className="size-6" />
              </TooltipTrigger>
              <TooltipContent side="inline-start">{t('shell.mailbox.compose')}</TooltipContent>
            </Tooltip>
          )}
          <NoticeSlot />
        </SidebarInset>
      </SidebarProvider>
    </AccountSwitchContext>
  )
}

/** The header's position readout: "4 of 300" with the folder's message count
 * (or the search's result count), nothing while that count is unknown, because a lone
 * "4" means nothing to a reader (lists of conversations have no count). `index` is the
 * open message's place in the loaded order; a total behind the loaded rows (a count not
 * yet refreshed after new mail) is raised to them. */
function positionLabel(index: number, total: number | undefined, loaded: number): string | undefined {
  if (index === -1 || total === undefined) return undefined
  return t('shell.mailbox.position', { index: index + 1, total: Math.max(total, loaded) })
}


/** At most this many compose windows on desktop. */
const MAX_COMPOSE = 3

/** A tile in the reading pane: the open message, a dropped message ("m:" and a number),
 * or a compose by its id. */
type TileOwner = 'message' | number | `m:${string}`

/** Where a row being dragged would open, while it is over the reading area. */
const INCOMING_TILE: TileOwner = 'm:incoming'

/** A message dropped beside the open one. */
interface MessageTile {
  id: `m:${string}`
  /** Its view's React key, traded with the open message's when it is focused. */
  slot: string
  /** The message, its folder and the folder's UIDVALIDITY when it was opened. */
  row: ListRow
  /** Moved or deleted (here or elsewhere): the tile says so until closed. */
  gone: boolean
}

/** What a tile's bar does with a drag: viewport points, as `carryHandlers` takes them. */
interface TileCarry {
  onStart: (x: number, y: number) => void
  onMove: (x: number, y: number) => void
  onEnd: (x: number, y: number) => void
  /** Esc, the window losing focus or the pointer taken away: the tile goes back. */
  onCancel: () => void
}

/** How far the pointer moves before a press on a tile's bar is a drag, not a click. */
const DRAG_THRESHOLD = 4

/** What in a bar is a control, not empty space to grab it by. */
const BAR_CONTROL = 'button, a, input, [role="button"], [tabindex]'

/** The bar of the message view in `slot`, if (`target`) is its empty space. The toolbar
 * marks itself; its parent is the whole bar, padding included, so that counts too. */
function barHandleAt(slot: HTMLElement | null, target: EventTarget): HTMLElement | null {
  if (slot === null || !(target instanceof Element)) return null
  const bar = slot.querySelector('[data-pane-toolbar]')?.parentElement ?? null
  if (bar === null || !bar.contains(target)) return null
  const control = target.closest(BAR_CONTROL)
  return control !== null && bar.contains(control) ? null : bar
}

/** A tile's bar shows it can be grabbed, on its empty space only: the controls keep the
 * plain cursor (a disabled one keeps its own). */
const GRAB_BAR = [
  '[&_:is([data-pane-toolbar],:has(>[data-pane-toolbar]))]:cursor-grab',
  '[&_:is([data-pane-toolbar],:has(>[data-pane-toolbar]))]:active:cursor-grabbing',
  '[&_:has(>[data-pane-toolbar])]:touch-none [&_:has(>[data-pane-toolbar])]:select-none',
  '[&_[data-pane-toolbar]_:is(button,a,input,[role=button],[tabindex]):not([aria-disabled=true])]:cursor-default',
].join(' ')

/** One message view in the reading pane, laid out as a tile or filling the pane. */
function MessageSlot({
  rect,
  tiled,
  animate,
  hidden,
  inUse = false,
  ghost = false,
  carry,
  owner,
  onActivate,
  children,
}: {
  rect: Rect | null
  tiled: boolean
  animate: boolean
  hidden: boolean
  /** The message the shortcuts act on, among several: marked like its row in the list. */
  inUse?: boolean
  /** Being carried: a translucent ghost following the pointer. */
  ghost?: boolean
  /** Set while it can be carried by its bar's empty space, as a compose by its title bar. */
  carry?: TileCarry
  owner?: TileOwner
  /** Focus or a press inside: this tile becomes the one in use. */
  onActivate?: (owner: TileOwner) => void
  children: React.ReactNode
}) {
  const ref = useRef<HTMLDivElement>(null)
  const drag = useRef<{
    x: number
    y: number
    moved: boolean
    bar: HTMLElement
    pointerId: number
    // Ends the drag's other exits once the press has become a drag.
    stop: (() => void) | null
  } | null>(null)
  useTileMotion(ref, rect, animate, tiled)
  const activate = onActivate === undefined || owner === undefined ? undefined : () => onActivate(owner)
  return (
    <div
      ref={ref}
      style={tiled && rect !== null ? { position: 'absolute', ...rect, zIndex: ghost ? 2000 : undefined } : undefined}
      onPointerDownCapture={(event) => {
        // A press on the bar's empty space may be a move, which leaves the address alone;
        // it makes the tile the one in use only if it ends as a click.
        if (carry === undefined || barHandleAt(ref.current, event.target) === null) activate?.()
      }}
      onFocusCapture={activate}
      onPointerDown={(event) => {
        if (carry === undefined || event.button !== 0) return
        const bar = barHandleAt(ref.current, event.target)
        if (bar === null) return
        drag.current = { x: event.clientX, y: event.clientY, moved: false, bar, pointerId: event.pointerId, stop: null }
        bar.setPointerCapture(event.pointerId)
      }}
      onPointerMove={(event) => {
        const start = drag.current
        if (start === null || carry === undefined) return
        if (!start.moved && Math.hypot(event.clientX - start.x, event.clientY - start.y) < DRAG_THRESHOLD) return
        if (!start.moved) {
          start.moved = true
          carry.onStart(start.x, start.y)
          // The open HTML mail's frame would swallow the pointer once it is crossed.
          document.body.classList.add('[&_iframe]:pointer-events-none')
          const cancel = carry.onCancel
          // Esc, the window losing focus or the pointer being taken away puts the tile back.
          start.stop = whileDragging(() => {
            if (drag.current !== start) return
            drag.current = null
            if (start.bar.hasPointerCapture(start.pointerId)) start.bar.releasePointerCapture(start.pointerId)
            document.body.classList.remove('[&_iframe]:pointer-events-none')
            cancel()
          })
        }
        carry.onMove(event.clientX, event.clientY)
      }}
      onPointerUp={(event) => {
        const start = drag.current
        drag.current = null
        if (start === null) return
        // Before releasing the capture: losing it is one of the ways a drag is abandoned.
        start.stop?.()
        if (start.bar.hasPointerCapture(event.pointerId)) start.bar.releasePointerCapture(event.pointerId)
        if (!start.moved) {
          activate?.()
          return
        }
        document.body.classList.remove('[&_iframe]:pointer-events-none')
        carry?.onEnd(event.clientX, event.clientY)
      }}
      onPointerCancel={() => {
        // Taken away before it became a drag: nothing to put back. A drag has its own exit.
        if (drag.current !== null && !drag.current.moved) drag.current = null
      }}
      className={cn(
        'min-h-0 flex-1',
        hidden && 'hidden',
        // Only a tile has a border: a clear one around the full pane would push its bar
        // 1 px below the list's.
        tiled && 'overflow-hidden rounded-lg border',
        inUse && 'border-(--selection-bar)',
        carry !== undefined && GRAB_BAR,
        ghost && 'pointer-events-none border-ring opacity-60 shadow-2xl',
      )}
    >
      {children}
    </div>
  )
}

/** The gap between tiles in the reading pane. */
const TILE_GAP = 8

/** One open compose: its starting values and, on desktop, its window. */
interface ComposeSession {
  id: number
  initialValues?: ComposeInitialValues
  minimised: boolean
  maximised: boolean
  /** Stacking order; the highest is in front. */
  z: number
}

/** What a compose reports for its window title and minimised bar. */
interface ComposeSummary {
  title: string
  status?: string
}

/** What a history entry carries besides its URL: shown compose below
 * 1024 px (`pane`), and whether the entry below is the list this message was opened
 * from (`listBelow`), so Back pops to it. */
interface HistoryEntry {
  pane?: 'compose'
  listBelow?: boolean
}

function entryOf(state: unknown): HistoryEntry | null {
  if (typeof state !== 'object' || state === null) return null
  const entry: HistoryEntry = {}
  if ('pane' in state && state.pane === 'compose') entry.pane = 'compose'
  if ('listBelow' in state && state.listBelow === true) entry.listBelow = true
  return entry.pane === undefined && entry.listBelow === undefined ? null : entry
}

// Outside the component, so effects can say these without depending on the component's `t`.
function messageNotFound(): string {
  return t('shell.mailbox.messageNotFound')
}

function draftNotSaved(): string {
  return t('shell.mailbox.draftNotSaved')
}

/** What the pane says when the message in the URL couldn't be looked up. */
function openErrorText(err: unknown, offline: boolean): string {
  if (err instanceof ApiError && err.code === 'not_found') return messageNotFound()
  if (offline && loadFailureCode(err) === 'imap_unavailable') return t('reading.message.notAvailableOffline')
  if (err instanceof ApiError && err.code === 'imap_unavailable') return t('shell.mailbox.serverUnreachable')
  return t('shell.mailbox.messageNotLoaded')
}

/** The row to open after `key` leaves the list: the first row after it in
 * `startOrder` that is still in `currentOrder`, else the nearest one before it; with
 * `afterMove` "previous" the nearest one before it first. */
function nextStillListed(
  startOrder: ListRow[],
  key: string,
  currentOrder: ListRow[],
  afterMove: AfterMove,
): ListRow | null {
  const current = new Map(currentOrder.map((row) => [keyOf(row), row]))
  const kept = startOrder.filter((row) => keyOf(row) === key || current.has(keyOf(row)))
  const next = nextAfterRemoval(kept, new Set([key]), key, afterMove)
  return next ? (current.get(keyOf(next)) ?? null) : null
}

/** The mail server refused the account's stored password. */
function isReauthRequired(err: unknown): boolean {
  return loadFailureCode(err) === 'reauth_required'
}
