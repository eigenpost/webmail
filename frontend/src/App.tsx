import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { PenSquareIcon } from 'lucide-react'
import {
  BrowserRouter,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from 'react-router'
import { AppSidebar } from '@/components/app-sidebar'
import { ConnectionBanner } from '@/components/connection-banner'
import { ComposeView, type ComposeHandle, type ComposeInitialValues } from '@/components/compose-view'
import { LoginScreen } from '@/components/login-screen'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import type { RowAction } from '@/components/message-list/types'
import { keyOf, nextAfterRemoval, rowKey, type ListRow } from '@/components/message-list/list-state'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
import { NoticeSlot, NotifyProvider } from '@/components/notice-host'
import { ProtectedRoute } from '@/components/protected-route'
import { SettingsView } from '@/components/settings-view'
import { ShortcutsProvider } from '@/components/shortcuts-dialog'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { ResizeHandle, type ResizeHandleProps } from '@/components/ui/resize-handle'
import { SidebarInset, SidebarProvider, SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { OpenMessageContext, type OpenMessageApi } from '@/context/open-message-context'
import { useMailConnection } from '@/context/connection-context'
import { useNotify, useUndoKey } from '@/context/notify-context'
import { ConnectionProvider, MailConnectionProvider } from '@/context/connection-provider'
import { usePreferences } from '@/context/preferences-context'
import { usePreference } from '@/hooks/use-preference'
import { PreferencesProvider } from '@/context/preferences-provider'
import { SessionProvider } from '@/context/session-context'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useGlobalShortcuts } from '@/hooks/use-global-shortcuts'
import { RAIL_WIDTH } from '@/hooks/use-icon-rail'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useNewMailNotifications } from '@/hooks/use-new-mail-notifications'
import { useUnreadTitle } from '@/hooks/use-unread-title'
import { useSession } from '@/hooks/use-session'
import { ApiError, isUidValidityChanged, listMessagesByUid, setConnectionReporter, setMessageFlags } from '@/lib/api'
import { folderIgnoresReadState } from '@/lib/folder-role'
import { sidebarOpenFromCookie } from '@/lib/sidebar-state'
import { cn } from '@/lib/utils'
import { accountAddress } from '@/lib/account-address'
import { readLastFolder, storeLastFolder } from '@/lib/last-folder'
import { readLastMailUrl, storeLastMailUrl } from '@/lib/last-mail-url'
import { mailPath, parseMailRoute, type MailRoute } from '@/lib/mail-route'
import { DEFAULT_PREFERENCES, preferenceOf, WIDTH_BOUNDS, type AfterMove } from '@/lib/preferences'
import type { AccountListItem } from '@/lib/api-types'

/** The message pane's floor next to the list (spec 020 contracts/ui.md). */
const MESSAGE_PANE_MIN = 384
/** From this width the list's default is `WIDE_LIST_DEFAULT` instead of 384 px. */
const WIDE_LIST_FROM = 1440
const WIDE_LIST_DEFAULT = 448
/** Mark as read "after 3 seconds" (spec 020 R11). */
const MARK_READ_DELAY_MS = 3000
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
  if (state !== 'expanded' || layoutMode === 'phone') return null
  return <ResizeHandle aria-label="Resize folders" {...props} />
}

/**
 * `/` and `/mail/:accountId`: the active account's INBOX, else the primary account's
 * (spec 020 R9). Waits for the account list, which says which accounts exist. With the
 * start folder "last" (R11), the folder last opened on this device instead, once the
 * folder list says it still exists.
 */
function MailRedirect() {
  const { activeAccountId, session } = useSession()
  const { accountId: routeAccountId } = useParams()
  const { data: accounts, loading, error } = useAccounts()
  // `/` (Back to Mail) returns to the mail URL last shown in this tab, if its account
  // is still there (R14).
  const lastUrl =
    routeAccountId === undefined && session.status === 'authenticated' ? readLastMailUrl(session.userId) : null
  const lastAccountId = lastUrl === null ? null : (parseMailRoute(lastUrl.split('?')[0], '')?.accountId ?? null)
  const returnTo = lastUrl !== null && accounts?.some((account) => account.id === lastAccountId) ? lastUrl : null
  const startFolder = usePreference('startFolder')
  const target =
    accounts?.find((account) => account.id === (routeAccountId ?? activeAccountId)) ??
    accounts?.find((account) => account.isPrimary) ??
    accounts?.[0]
  const lastFolder = startFolder === 'last' && target ? readLastFolder(target.id) : null
  const remembered = lastFolder !== null && lastFolder.toUpperCase() !== 'INBOX' ? lastFolder : null
  // No request unless a remembered folder needs checking.
  const { data: folders, error: foldersError } = useFolders(
    returnTo === null && remembered !== null && target ? target.id : '',
  )

  if (returnTo !== null) return <Navigate to={returnTo} replace />

  if (target && remembered !== null && folders === null && foldersError === null) {
    return (
      <div className="flex h-app items-center justify-center">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    )
  }
  if (target) {
    const folder = remembered !== null && folders?.some((f) => f.name === remembered) ? remembered : 'INBOX'
    return <Navigate to={mailPath(target.id, folder)} replace />
  }
  if (error) {
    return (
      <div className="flex h-app items-center justify-center p-4">
        <div role="alert" className="rounded-lg bg-destructive/10 p-4 text-sm text-destructive">
          Couldn't load your accounts: {error.message}
        </div>
      </div>
    )
  }
  if (!loading && accounts && accounts.length === 0) {
    // Shouldn't normally happen (login always establishes a primary account), but
    // fail closed with a clear message rather than a blank screen if it does.
    return (
      <div className="flex h-app items-center justify-center p-4">
        <p className="text-sm text-muted-foreground">No accounts</p>
      </div>
    )
  }
  return (
    <div className="flex h-app items-center justify-center">
      <p className="text-sm text-muted-foreground">Loading…</p>
    </div>
  )
}

/**
 * The mailbox at `/mail/:accountId/:folder[/:uid]` (spec 020 R9): the URL names the
 * account, and the session's `activeAccountId` follows it once the account list says
 * the account exists; an unknown account goes to `/`.
 *
 * `MailboxView` is keyed by the account: switching account remounts it, so folder,
 * open message, selection, search, Undo, list state and the live stream all start
 * clean and the old account's requests are dropped (spec 012 US2, research R2).
 * The account's `mailDown` (013) is keyed the same way and clears when it unmounts.
 */
function Mailbox() {
  const location = useLocation()
  const route = parseMailRoute(location.pathname, location.search)
  const routeAccountId = route?.accountId ?? null
  const { activeAccountId, setActiveAccountId, session } = useSession()
  const { data: accounts } = useAccounts()
  const known = routeAccountId !== null && (accounts?.some((account) => account.id === routeAccountId) ?? false)
  const userId = session.status === 'authenticated' ? session.userId : null

  // Back to Mail returns here (R14).
  useEffect(() => {
    if (known && userId !== null) storeLastMailUrl(userId, location.pathname + location.search)
  }, [known, userId, location.pathname, location.search])

  useEffect(() => {
    if (known && routeAccountId !== null && activeAccountId !== routeAccountId) setActiveAccountId(routeAccountId)
  }, [known, routeAccountId, activeAccountId, setActiveAccountId])

  if (route === null || (accounts && !known)) return <Navigate to="/" replace />

  return (
    <MailConnectionProvider key={route.accountId}>
      <MailboxView accountId={route.accountId} route={route} accounts={accounts} />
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
  const { mailDown, setMailDown } = useMailConnection()

  // Request outcomes for this account mark its mail server down or up (013); other
  // accounts' reports are ignored.
  useEffect(() => {
    setConnectionReporter((report) => {
      if (report.accountId === accountId) setMailDown(report.kind === 'unavailable')
    })
    return () => setConnectionReporter(null)
  }, [accountId, setMailDown])

  // The URL is the source of truth for the folder, the open message and the search
  // (spec 020 R9); the state below follows it. A message URL names the message's own
  // folder: opening an all-folders search result from another folder keeps the list on
  // the folder it was searched from.
  const search = useMemo(() => ({ query: route.query, scope: route.scope }), [route.query, route.scope])
  const urlFolder = route.folder
  const urlUid = route.uid
  const urlUidValidity = route.uidValidity
  const keepsListFolder = urlUid !== null && route.query.trim() !== '' && route.scope === 'all_folders'
  const [selectedFolder, setSelectedFolder] = useState(urlFolder)
  if (selectedFolder !== urlFolder && !keepsListFolder) setSelectedFolder(urlFolder)
  // The start folder "last" (spec 020 R11) opens this on the next visit, on this device.
  useEffect(() => {
    storeLastFolder(accountId, selectedFolder)
  }, [accountId, selectedFolder])
  // The open message, the folder it lives in (not always the open folder: a search
  // result can come from any folder, 012 US1, F1) and that folder's UIDVALIDITY, which
  // the reading pane's actions send (012 US4).
  const [selectedMessage, setSelectedMessage] = useState<ListRow | null>(null)
  const selectedKey = selectedMessage ? keyOf(selectedMessage) : null
  // The message the URL names couldn't be opened: what the pane says instead.
  const [missingMessage, setMissingMessage] = useState<string | null>(null)
  const [composing, setComposing] = useState(false)
  // Saves the open draft for "Save draft?" (spec 015).
  const composeRef = useRef<ComposeHandle>(null)
  const [composeInitialValues, setComposeInitialValues] = useState<ComposeInitialValues | undefined>(undefined)
  // A new id per New message / Reply / Forward remounts ComposeView with that
  // action's initial values (F6).
  const [composeKey, setComposeKey] = useState(0)
  // Reported by ComposeView: the draft differs from its initial values.
  const [composeDirty, setComposeDirty] = useState(false)
  // What waits on "Save draft?" (Save or Delete), until the person answers.
  const [pendingDiscard, setPendingDiscard] = useState<(() => void) | null>(null)
  const [savingDraft, setSavingDraft] = useState(false)
  const notify = useNotify()
  // The docked composer's height is a resizable split of `MessageView`'s pane (drag
  // handle below), not a fixed size — `composeFullScreen` overrides that split by
  // having the composer grow to fill all of `<main>` instead of its fixed slice,
  // with `MessageView` hidden (not unmounted, so reopening doesn't re-fetch) rather
  // than a viewport-covering overlay: the icon rail and message list stay visible.
  const [composeDockHeight, setComposeDockHeight] = useState(384)
  const [composeFullScreen, setComposeFullScreen] = useState(false)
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
  // Mark as read "after 3 seconds" (spec 020 R11): the pending timer, and this render's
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
  // group (019 R12). The selection itself stays in the list's reducer.
  const [listSelecting, setListSelecting] = useState(false)
  const handleSelectionSizeChanged = useCallback((size: number) => setListSelecting(size > 0), [])
  // The open message was deleted or moved elsewhere (a live update): the reading
  // pane says so instead of showing it (specs/010 US5).
  const [openMessageGone, setOpenMessageGone] = useState(false)
  // Shown above the list after the open folder was deleted or renamed elsewhere.
  const [folderNotice, setFolderNotice] = useState<string | null>(null)
  // The latest selection and list order, for reading-pane actions that finish after
  // later renders (F9, F10).
  const selectedRef = useRef<ListRow | null>(null)
  const orderRef = useRef<ListRow[]>([])
  useEffect(() => {
    selectedRef.current = selectedMessage
    orderRef.current = messageOrder
  }, [selectedMessage, messageOrder])
  // J/K pressed while a folder was still loading (`stepMessage`).
  const pendingStep = useRef<{ folder: string; direction: 1 | -1 } | null>(null)
  // The list order when each in-flight reading-pane move started, by row key.
  const moveStartOrders = useRef(new Map<string, ListRow[]>())
  // The open message as each reading-pane move started, by row key, for its Undo.
  const movedRows = useRef(new Map<string, ListRow>())

  // The message the URL names. One opened here (a row, Previous/Next) is already the
  // open one; any other (Back, Forward, a reload, a link) is looked up in the rows
  // shown, else fetched by UID. A missing `v`, another UIDVALIDITY or no such message
  // shows "Message not found" in the pane, over the folder.
  useEffect(() => {
    setOpenMessageGone(false)
    setMissingMessage(null)
    if (urlUid === null) {
      setSelectedMessage(null)
      return
    }
    const key = rowKey(urlFolder, urlUid)
    const open = selectedRef.current
    if (open !== null && keyOf(open) === key && (open.uidValidity ?? null) === urlUidValidity) return
    setSelectedMessage(null)
    selectedRef.current = null
    if (urlUidValidity === null) {
      setMissingMessage(MESSAGE_NOT_FOUND)
      return
    }
    const listed = orderRef.current.find((row) => keyOf(row) === key && row.uidValidity === urlUidValidity)
    if (listed) {
      setSelectedMessage(listed)
      selectedRef.current = listed
      return
    }
    let cancelled = false
    listMessagesByUid(accountId, urlFolder, [urlUid])
      .then(({ messages, uidValidity }) => {
        if (cancelled) return
        const message = messages.find((m) => m.uid === urlUid)
        if (uidValidity !== urlUidValidity || !message) {
          setMissingMessage(MESSAGE_NOT_FOUND)
          return
        }
        const row: ListRow = { folder: urlFolder, message, uidValidity }
        setSelectedMessage(row)
        selectedRef.current = row
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the message in the URL failed', err)
        setMissingMessage(openErrorText(err))
      })
    return () => {
      cancelled = true
    }
  }, [accountId, urlFolder, urlUid, urlUidValidity])

  // Below 1024 px, or with the reading pane off (spec 020 R11), one pane fills the
  // content area: the list, the open message or compose (spec 015). The open message is its URL (spec 020 R9), so Back and the
  // browser's back pop it; opening compose pushes `{ pane: 'compose' }` on the same URL,
  // so Back closes compose, after "Save draft?" when the draft was edited.
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()

  // Pane widths (spec 020 R5): the saved preference, or the live value while a handle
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
    return mailPath(accountId, current.folder, null, current.search)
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
  // Leaving a compose entry closes compose, or asks "Save draft?" with the entry put
  // back so Cancel keeps compose open. A compose entry found without compose (a
  // reload, a remount after an account switch, Forward) is replaced.
  const closeComposeAndPopRef = useRef<(() => void) | null>(null)
  useEffect(() => {
    closeComposeAndPopRef.current = closeComposeAndPop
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
        const restored: HistoryEntry = entry?.listBelow ? { pane: 'compose', listBelow: true } : { pane: 'compose' }
        historyRef.current.entry = restored
        navigate(historyRef.current.path, { state: restored })
        setPendingDiscard(() => () => closeComposeAndPopRef.current?.())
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

  // Crossing below 1024 px with compose open shows it on its own, with its entry.
  const wasSinglePane = useRef(singlePane)
  useEffect(() => {
    const crossedDown = singlePane && !wasSinglePane.current
    wasSinglePane.current = singlePane
    if (!crossedDown) return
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
  } = useFolders(accountId)

  const inboxFolder = folders?.find((f) => f.name.toLowerCase() === 'inbox')
  // "(N) Imapio" while INBOX has unread mail (014 FR-007).
  useUnreadTitle(inboxFolder?.unseen ?? 0)

  // The mail server came back (013): folder counts are stale, and a first page that
  // failed during the outage shows no rows. Folders still missing are already being
  // retried by `useFolders` (its success is what cleared `mailDown`), so they aren't
  // fetched twice. A list with rows is left to the live stream's own reload.
  const wasMailDown = useRef(mailDown)
  const hadFolders = useRef(folders !== null)
  useEffect(() => {
    const recovered = wasMailDown.current && !mailDown
    wasMailDown.current = mailDown
    if (mailDown) hadFolders.current = folders !== null
    if (!recovered) return
    if (hadFolders.current) refetchFolders()
    messageListRef.current?.reloadIfFailed()
  }, [mailDown, folders, refetchFolders])

  // Live updates for the open folder (specs/010 US4–US6): applied to the list in
  // place, so new mail appears without a refresh and the scroll position and the
  // open message stay put. Events name messages of `selectedFolder` only, so they touch
  // the open message only when it lives there (a search result may not).
  const openIsInFolder = selectedMessage !== null && selectedMessage.folder === selectedFolder
  // Function declarations below, hoisted.
  const openFromOutside: OpenMessageApi = {
    openMessage: openMessageFromOutside,
    openFolder: openFolderFromOutside,
  }

  // The folder list's INBOX count is the baseline new-mail events compare with.
  const onInboxCount = useNewMailNotifications(accountId, openFromOutside, inboxFolder?.exists ?? null)
  const live = useLiveFolder(accountId, selectedFolder, {
    onInsert: (rows, uidValidity) => messageListRef.current?.applyLive.insert(rows, uidValidity),
    onPreviews: (previews, uids) => messageListRef.current?.applyLive.previews(previews, uids),
    onRemoved: (uids) => {
      messageListRef.current?.applyLive.remove(uids)
      if (openIsInFolder && uids.includes(selectedMessage.message.uid)) setOpenMessageGone(true)
    },
    onFlags: (changes) => messageListRef.current?.applyLive.flags(changes),
    onReload: () => messageListRef.current?.applyLive.reload(),
    onInbox: ({ messages, unseen }) => {
      setFolderCounts('INBOX', { exists: messages, unseen })
      onInboxCount(messages)
    },
    onServer: (reachable) => setMailDown(!reachable),
    onFolderGone: () => {
      setFolderNotice(`Folder "${selectedFolder}" not found`)
      // Back to the inbox, in place of the folder that is gone.
      go(mailPath(accountId, inboxFolder?.name ?? 'INBOX'), true)
      refetchFolders()
    },
  })

  /** Opens `folder` (from a notification, 014 FR-008) after "Save draft?". */
  function openFolderFromOutside(folder: string) {
    guardDraft(() => selectFolder(folder))
  }

  /** Opens `folder` and its message `uid` (from a notification, 014 FR-008) after
   * "Save draft?", through its URL: the message opens if the folder still has
   * `uidValidity`, else the pane says it wasn't found. */
  function openMessageFromOutside(folder: string, uid: number, uidValidity: number) {
    guardDraft(() => {
      setFolderNotice(null)
      closeCompose()
      go(mailPath(accountId, folder, { uid, uidValidity }), false, { listBelow: !historyRef.current.hasMessage })
    })
  }

  /** Runs `action` (which closes compose) now, or after "Save draft?" (Save or
   * Delete) when the open draft has been edited. */
  function guardDraft(action: () => void) {
    if (composing && composeDirty) {
      setPendingDiscard(() => action)
    } else {
      action()
    }
  }

  /** The account switcher's request: asks "Save draft?" first like any other
   * navigation, then opens the other account's inbox (which remounts this view). */
  function requestAccountSwitch(id: string) {
    if (id === accountId) return
    guardDraft(() => {
      closeCompose()
      go(mailPath(id, 'INBOX'), false)
    })
  }

  function handleSelectFolder(folderName: string) {
    guardDraft(() => selectFolder(folderName))
  }

  function selectFolder(folderName: string) {
    setFolderNotice(null)
    setProtectedUnreadKeys(new Set())
    closeCompose()
    pendingStep.current = null
    go(mailPath(accountId, folderName), false)
  }

  /** Opens `row`, whose message lives in `row.folder` (a search result's own folder,
   * else the open one). Previous/Next pass `replace`: they move within the list. */
  function handleSelectMessage(row: ListRow, replace = false) {
    // Re-selecting the open message is not navigation: compose stays as it is.
    if (selectedKey === keyOf(row)) {
      showMessage(row, true)
      return
    }
    guardDraft(() => {
      showMessage(row, replace)
      closeCompose()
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
    const to = mailPath(accountId, row.folder, { uid: row.message.uid, uidValidity: row.uidValidity }, current.search)
    // The list is below a message opened from it; a message replaced keeps what was below.
    const listBelow = replace ? Boolean(current.entry?.listBelow) : !current.hasMessage
    go(to, replace, listBelow ? { listBelow: true } : null)
  }

  /** `MessageView` found the body of `folder:uid`: mark it read if it is still the open
   * message. Done here, after the body request succeeded, rather than on open, so a
   * message that no longer exists (404) sends no flag request (012 edge case).
   *
   * The backend fetches bodies with IMAP's Peek, so reading never sets \Seen on its
   * own. The "mark as read" preference (spec 020 R11) picks when: now (`open`), after
   * the message has been open 3 s (`delay`, cancelled when another message opens) or
   * never (`manual`). A re-selected open message is not refetched, so this runs once
   * per opening. */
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
    }, MARK_READ_DELAY_MS)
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
      // The folder's numbering changed: the list's UIDs are stale (012 US4).
      if (isUidValidityChanged(err)) messageListRef.current?.uidValidityChanged()
    }
  }

  /** The body of `folder:uid` is gone (404), e.g. a search result whose folder was
   * deleted: say so in the pane if it is still the open message. */
  function handleBodyNotFound(folder: string, uid: number) {
    if (selectedRef.current === null || keyOf(selectedRef.current) !== rowKey(folder, uid)) return
    setOpenMessageGone(true)
  }

  function closeCompose() {
    setComposing(false)
    setComposeDirty(false)
    setComposeInitialValues(undefined)
    setComposeFullScreen(false)
  }

  /** Closes compose and its history entry (Send, Close, Escape, or "Save draft?");
   * focus then goes back to where it was before compose opened. */
  function closeComposeAndPop() {
    closeCompose()
    popComposeEntry()
    restoreFocusAfterCompose.current = true
  }

  // Where focus was as compose opened, for when it closes (R14).
  const composeReturnFocus = useRef<HTMLElement | null>(null)
  const restoreFocusAfterCompose = useRef(false)
  // Compose closed itself and focus went back: "Save draft?" closing after it does the same.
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

  /** Compose's Close: closes, after "Save draft?" when the draft was edited. */
  function requestCloseCompose() {
    guardDraft(closeComposeAndPop)
  }

  function openCompose(initialValues: ComposeInitialValues | undefined) {
    // Kept from the first compose only: a reply replacing an open draft returns to the
    // same place.
    if (!composing) {
      composeReturnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    }
    restoreFocusAfterCompose.current = false
    focusRestored.current = false
    setComposeInitialValues(initialValues)
    setComposeKey((key) => key + 1)
    setComposeDirty(false)
    setComposeFullScreen(false)
    setComposing(true)
    pushComposeEntry()
  }

  function handleCompose() {
    guardDraft(() => openCompose(undefined))
  }

  function handleReply(initialValues: ComposeInitialValues) {
    guardDraft(() => openCompose(initialValues))
  }

  /** "Save draft?" → Delete: drops the draft and carries on. */
  function handleDeleteDraft() {
    const action = pendingDiscard
    setPendingDiscard(null)
    action?.()
  }

  /** "Save draft?" → Save: saves to Drafts, then carries on; on failure compose stays
   * open with its draft. */
  async function handleSaveDraft() {
    const action = pendingDiscard
    if (savingDraft || !composeRef.current) return
    setSavingDraft(true)
    try {
      await composeRef.current.saveDraft()
      setPendingDiscard(null)
      notify({ tone: 'success', text: 'Saved to Drafts' })
      action?.()
    } catch (err) {
      setPendingDiscard(null)
      console.warn('Saving the draft failed', err)
      notify({ tone: 'danger', text: draftErrorText(err) })
    } finally {
      setSavingDraft(false)
    }
  }

  const MIN_DOCK_HEIGHT = 220
  const MAX_DOCK_HEIGHT = 760

  /** Drag-to-resize for the split between `MessageView` and the docked composer —
   * tracked via raw `window` mouse listeners (not React state per move) so dragging
   * stays smooth without re-rendering on every pixel through React's event system. */
  function handleDockResizeStart(event: React.MouseEvent) {
    event.preventDefault()
    const startY = event.clientY
    const startHeight = composeDockHeight

    // The open HTML email's frame would swallow the mouse once the cursor crosses it.
    document.body.classList.add('[&_iframe]:pointer-events-none')

    function onMove(moveEvent: MouseEvent) {
      const next = startHeight + (startY - moveEvent.clientY)
      setComposeDockHeight(Math.min(MAX_DOCK_HEIGHT, Math.max(MIN_DOCK_HEIGHT, next)))
    }
    function onUp() {
      document.body.classList.remove('[&_iframe]:pointer-events-none')
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
  }

  /** Keyboard resize for the same split: ArrowUp grows the composer (the handle moves
   * up), ArrowDown shrinks it, Home/End jump to the limits. */
  function handleDockResizeKeyDown(event: React.KeyboardEvent) {
    const STEP = 24
    let next: number
    if (event.key === 'ArrowUp') next = composeDockHeight + STEP
    else if (event.key === 'ArrowDown') next = composeDockHeight - STEP
    else if (event.key === 'Home') next = MIN_DOCK_HEIGHT
    else if (event.key === 'End') next = MAX_DOCK_HEIGHT
    else return
    event.preventDefault()
    setComposeDockHeight(Math.min(MAX_DOCK_HEIGHT, Math.max(MIN_DOCK_HEIGHT, next)))
  }

  const currentMessageIndex = selectedKey === null ? -1 : messageOrder.findIndex((row) => keyOf(row) === selectedKey)
  const hasPreviousMessage = currentMessageIndex > 0
  const hasNextMessage = currentMessageIndex !== -1 && currentMessageIndex < messageOrder.length - 1
  const messagePositionLabel = positionLabel(
    currentMessageIndex,
    orderIsSearch
      ? messageOrder.length
      : selectedMessage !== null && selectedMessage.folder === selectedFolder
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

  // J/K held (spec 020 R13): repeats move a highlight through the rows, and the row it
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

  // J/K pressed before the folder's rows arrived (R14): taken once they do, in that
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
    const fromKey = highlightKey ?? selectedKey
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
      if (row && keyOf(row) !== selectedKey) handleSelectMessage(row, selectedKey !== null)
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

  /** E # U X (spec 020 R13): on the open message through the reading pane's toolbar
   * handlers (X ticks its row), else on the list's focused row through the row's. */
  function actOnMessage(action: RowAction) {
    if (messageShown && selectedMessage !== null) {
      const view = messageViewRef.current
      const target = { folder: selectedMessage.folder, uid: selectedMessage.message.uid }
      switch (action) {
        case 'archive':
          view?.archive()
          return
        case 'delete':
          view?.delete()
          return
        case 'toggleRead':
          // The row's toggle reads its current flags; a message not in the list can only
          // be marked unread from the pane.
          if (!messageListRef.current?.rowAction('toggleRead', target)) view?.markUnread()
          return
        case 'toggleSelect':
          messageListRef.current?.rowAction('toggleSelect', target)
          return
      }
    }
    if (listShown) messageListRef.current?.rowAction(action)
  }

  /** Escape (spec 020 R13): closes compose (asking "Save draft?" when edited), else the
   * open message. Open dialogs and menus close themselves first. */
  function handleEscape() {
    if (composing) {
      requestCloseCompose()
      return
    }
    if (hasOpenMessage) closeMessagePane()
  }

  /** Called by `MessageList`'s row archive/delete actions when the removed message
   * was the one currently selected — settles the selection on the sensible next
   * message `MessageList` already computed, rather than leaving the reading pane
   * pointed at a message that no longer exists in this folder. */
  function handleMessageRemoved(next: ListRow | null) {
    // "After archive/delete: back to the list" (spec 020 R11).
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
    // Another message was opened while this one moved: keep it (F9).
    if (selectedRef.current === null || keyOf(selectedRef.current) !== key) return
    // One pane at a time: back to the list, where the bottom message offers Undo.
    if (historyRef.current.singlePane) {
      closeMessagePane()
      return
    }
    // "Next" comes from the order before the request; a live removal may already
    // have dropped it from the list (F10).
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

  /** The pane's Undo moved `folder:uid` back as `newUid`: the list puts its row back. */
  function handleMessageRestored(folder: string, uid: number, newUid: number | null, uidValidity?: number) {
    const key = rowKey(folder, uid)
    const opened = movedRows.current.get(key)?.message
    movedRows.current.delete(key)
    messageListRef.current?.restoreMessage(folder, uid, newUid, uidValidity, opened)
  }

  // The active account's address is compose's From; every connected mailbox's
  // address is "me" for replies (specs/018 R3).
  const activeAccount = accounts?.find((account) => account.id === accountId)
  const fromAddress = activeAccount ? accountAddress(activeAccount) : ''
  const ownAddresses = useMemo(
    () => (accounts ?? []).map((account) => accountAddress(account).trim().toLowerCase()),
    [accounts],
  )

  // When a message is already open, Compose/Reply dock as a floating panel over it
  // instead of taking over the reading pane — the open message stays visible and
  // readable underneath. With nothing open there's no message to stay visible next
  // to, so compose falls back to filling the whole pane as before.
  // The URL names a message: the pane shows it, or why it can't.
  const hasOpenMessage = urlUid !== null
  const dockedCompose = composing && hasOpenMessage
  // Below 1024 px compose always fills the content area, without a docked split.
  const composeDocked = dockedCompose && !composeFullScreen && !singlePane
  // The one pane shown when single-pane; otherwise list and pane both show.
  const pane: 'list' | 'message' | 'compose' = composing ? 'compose' : hasOpenMessage ? 'message' : 'list'
  const listShown = !singlePane || pane === 'list'
  const mainShown = !singlePane || pane !== 'list'
  // The list's Menu (phones); the message view has Back instead (019 R15).
  const menuButton = layoutMode === 'phone' ? <SidebarTrigger aria-label="Menu" /> : undefined
  // Phones have no rail: Compose floats over the list pane (spec 019 R8).
  const floatingCompose = layoutMode === 'phone' && pane === 'list'

  // The keyboard shortcuts list (`?`, spec 020 R6); the dialog lives in the app shell's
  // `ShortcutsProvider` so the user menu opens the same one.
  const showShortcuts = useShowShortcuts()
  // The reading pane's reply group is reachable while its toolbar is on screen.
  const messageShown = selectedMessage !== null && mainShown && (!composing || composeDocked)
  // Z runs the bottom message's Undo; registered so Undo buttons show the key.
  const undoKey = useUndoKey()
  useEffect(() => undoKey?.registerUndoKey(), [undoKey])
  useGlobalShortcuts({
    onCompose: handleCompose,
    onReply: messageShown ? () => messageViewRef.current?.reply() : undefined,
    onReplyAll: messageShown ? () => messageViewRef.current?.replyAll() : undefined,
    onForward: messageShown ? () => messageViewRef.current?.forward() : undefined,
    onArchive: () => actOnMessage('archive'),
    onDelete: () => actOnMessage('delete'),
    onToggleRead: () => actOnMessage('toggleRead'),
    onToggleSelect: () => actOnMessage('toggleSelect'),
    onUndo: undoKey ? () => void undoKey.undoCurrent() : undefined,
    onFocusSearch: listShown ? () => messageListRef.current?.focusSearch() : undefined,
    onShowShortcuts: showShortcuts ?? undefined,
    // J/K: next/previous from anywhere on the mail screen, like the pane's arrows.
    onNextMessage: (held) => stepMessage(1, held),
    onPreviousMessage: (held) => stepMessage(-1, held),
    onEscape: handleEscape,
  })

  return (
    <AccountSwitchContext value={requestAccountSwitch}>
      <OpenMessageContext value={openFromOutside}>
      <SidebarProvider
        ref={appRef}
        defaultOpen={sidebarOpenFromCookie()}
        className={`h-app ${RAIL_WIDTH}`}
        style={{ '--sidebar-width': `${sidebarWidth}px` } as React.CSSProperties}
      >
        <AppSidebar
          accountId={accountId}
          folders={folders}
          foldersLoading={foldersLoading}
          foldersError={foldersError}
          selectedFolder={selectedFolder}
          folderHref={(folderName) => mailPath(accountId, folderName)}
          onSelectFolder={handleSelectFolder}
          onCompose={handleCompose}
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
                singlePane ? 'col-start-1 row-start-1' : 'border-r',
                !listShown && 'invisible',
              )}
            >
              {folderNotice && (
                <div role="status" className="flex items-center justify-between gap-2 border-b p-2 text-xs text-muted-foreground">
                  <span className="min-w-0 wrap-break-word">{folderNotice}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => setFolderNotice(null)}
                    className="shrink-0 text-muted-foreground hover:text-foreground"
                  >
                    Dismiss
                  </Button>
                </div>
              )}
              <div className="min-h-0 flex-1">
              <MessageList
                ref={messageListRef}
                accountId={accountId}
                folder={selectedFolder}
                selectedKey={selectedKey}
                highlightKey={highlightKey}
                onSelectMessage={handleSelectMessage}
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
                onSelectionSizeChanged={handleSelectionSizeChanged}
              />
              </div>
              {!singlePane && (
                <ResizeHandle
                  aria-label="Resize message list"
                  value={listWidth}
                  min={listBounds.min}
                  max={listMax}
                  defaultValue={listDefault}
                  onChange={(px) => setListOverride({ px, base: preferences.listWidth })}
                  onCommit={(px) => {
                    setListOverride(null)
                    setPreference('listWidth', px)
                  }}
                  className="absolute inset-y-0 right-0 mx-0 translate-x-1/2"
                />
              )}
            </section>
            <main
              inert={!mainShown}
              className={cn(
                'flex min-h-0 min-w-0 flex-col',
                singlePane && 'col-start-1 row-start-1',
                !mainShown && 'invisible',
              )}
            >
              <div className={cn('min-h-0 flex-1', composing && !composeDocked && 'hidden')}>
                <MessageView
                  ref={messageViewRef}
                  accountId={accountId}
                  folder={selectedMessage?.folder ?? null}
                  uid={selectedMessage?.message.uid ?? null}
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
                  }}
                  flags={selectedMessage?.message.flags}
                  onFlagsChanged={(folder, uid, add, remove) =>
                    messageListRef.current?.setFlags(folder, uid, add, remove)
                  }
                  onLoaded={handleBodyLoaded}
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
                  onBackToList={closeMessagePane}
                  onBack={singlePane ? closeMessagePane : undefined}
                  listSelecting={listSelecting}
                />
              </div>
              {composeDocked && (
                <div
                  role="separator"
                  aria-orientation="horizontal"
                  aria-label="Resize compose panel"
                  aria-valuenow={composeDockHeight}
                  aria-valuemin={MIN_DOCK_HEIGHT}
                  aria-valuemax={MAX_DOCK_HEIGHT}
                  tabIndex={0}
                  onMouseDown={handleDockResizeStart}
                  onKeyDown={handleDockResizeKeyDown}
                  className="h-1.5 shrink-0 cursor-row-resize bg-border outline-none transition-colors hover:bg-primary/50 focus-visible:bg-primary/50 focus-visible:ring-3 focus-visible:ring-ring"
                />
              )}
              {/* One ComposeView at one place in the tree whether docked or filling the
                  pane, so the draft survives the switch when the open message goes away. */}
              {composing && (
                <div
                  // Escape closes compose even from its fields (useGlobalShortcuts).
                  data-compose=""
                  style={composeDocked ? { height: composeDockHeight } : undefined}
                  className={cn(
                    'flex flex-col',
                    composeDocked ? 'shrink-0 border-t' : 'min-h-0 flex-1',
                    dockedCompose && composeFullScreen && !singlePane && 'border-t',
                  )}
                >
                  <ComposeView
                    key={composeKey}
                    ref={composeRef}
                    accountId={accountId}
                    fromAddress={fromAddress}
                    onClose={closeComposeAndPop}
                    onRequestClose={requestCloseCompose}
                    initialValues={composeInitialValues}
                    isFullScreen={dockedCompose && !singlePane ? composeFullScreen : undefined}
                    onToggleFullScreen={
                      dockedCompose && !singlePane ? () => setComposeFullScreen((full) => !full) : undefined
                    }
                    onDirtyChange={setComposeDirty}
                  />
                </div>
              )}
            </main>
          </div>
          {floatingCompose && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    size="icon"
                    onClick={handleCompose}
                    aria-label="Compose"
                    className="fixed right-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-30 size-14 rounded-full shadow-lg pointer-coarse:size-14"
                  />
                }
              >
                <PenSquareIcon className="size-6" />
              </TooltipTrigger>
              <TooltipContent side="left">Compose</TooltipContent>
            </Tooltip>
          )}
          <NoticeSlot />
        </SidebarInset>
        <AlertDialog
          open={pendingDiscard !== null}
          onOpenChange={(open) => {
            if (!open && !savingDraft) setPendingDiscard(null)
          }}
        >
          <AlertDialogContent
            size="sm"
            // Compose closed (Save or Delete): focus goes where it was before compose.
            finalFocus={() => {
              if (historyRef.current.composing || !focusRestored.current) return true
              restoreComposeFocus()
              return false
            }}
          >
            <AlertDialogHeader>
              <AlertDialogTitle>Save draft?</AlertDialogTitle>
            </AlertDialogHeader>
            <AlertDialogFooter className="group-data-[size=sm]/alert-dialog-content:grid-cols-3">
              <AlertDialogCancel disabled={savingDraft}>Cancel</AlertDialogCancel>
              <AlertDialogAction variant="destructive" onClick={handleDeleteDraft} disabled={savingDraft}>
                Delete
              </AlertDialogAction>
              <AlertDialogAction onClick={() => void handleSaveDraft()} disabled={savingDraft}>
                Save
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </SidebarProvider>
      </OpenMessageContext>
    </AccountSwitchContext>
  )
}

/** The bottom message for a failed "Save draft?" → Save. */
/** The header's position readout (019 R19): "4 of 300" with the folder's message count
 * (or the search's result count), just "4" while that count is unknown. `index` is the
 * open message's place in the loaded order; a total behind the loaded rows (a count not
 * yet refreshed after new mail) is raised to them. */
function positionLabel(index: number, total: number | undefined, loaded: number): string | undefined {
  if (index === -1) return undefined
  const n = index + 1
  return total === undefined ? `${n}` : `${n} of ${Math.max(total, loaded)}`
}

function draftErrorText(err: unknown): string {
  if (err instanceof ApiError && err.code === 'imap_unavailable') return 'Server unreachable'
  if (err instanceof ApiError && err.code === 'reauth_required') return 'Sign in again'
  return 'Draft not saved'
}

/** What a history entry carries besides its URL (spec 015, 020 R9): shown compose below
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

const MESSAGE_NOT_FOUND = 'Message not found'

/** What the pane says when the message in the URL couldn't be looked up. */
function openErrorText(err: unknown): string {
  if (err instanceof ApiError && err.code === 'not_found') return MESSAGE_NOT_FOUND
  if (err instanceof ApiError && err.code === 'imap_unavailable') return 'Server unreachable'
  if (err instanceof ApiError && err.code === 'reauth_required') return 'Sign in again'
  return 'Message not loaded'
}

/** The row to open after `key` leaves the list: the first row after it in
 * `startOrder` that is still in `currentOrder`, else the nearest one before it; with
 * `afterMove` "previous" (spec 020 R11) the nearest one before it first. */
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

/** `/login`: the sign-in screen, or while signed in the mail screen (`returnTo` when it
 * is a path here) (R14). */
function LoginRoute() {
  const { session } = useSession()
  const [searchParams] = useSearchParams()
  if (session.status === 'authenticated') {
    const returnTo = searchParams.get('returnTo')
    const to = returnTo !== null && returnTo.startsWith('/') && !returnTo.startsWith('//') ? returnTo : '/'
    return <Navigate to={to} replace />
  }
  return <LoginScreen />
}

/** `/accounts/:accountId` (before spec 020): the account's row in Settings. */
function AccountRedirect() {
  const { accountId = '' } = useParams()
  return <Navigate to={`/settings/accounts/${encodeURIComponent(accountId)}`} replace />
}

/** The trusted senders of whoever is signed in (spec 017), started afresh per user. */
function UserTrustedSenders({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null
  return <TrustedSendersProvider key={userId ?? ''}>{children}</TrustedSendersProvider>
}

function App() {
  return (
    <SessionProvider>
      <ConnectionProvider>
        <PreferencesProvider>
          <ConnectionBanner />
          {/* URL changes render at once, not in a transition: the search field is controlled
              by the URL (`q`), and a transition dropped keys typed faster than it settled;
              keys pressed right after a folder click acted on the old folder (R14). */}
          <BrowserRouter useTransitions={false}>
            <NotifyProvider>
              <UserTrustedSenders>
                <ShortcutsProvider>
                  <Routes>
                    <Route path="/login" element={<LoginRoute />} />
                    <Route path="/mail" element={<Navigate to="/" replace />} />
                    <Route path="/settings" element={<Navigate to="/settings/appearance" replace />} />
                    <Route
                      path="/settings/:section"
                      element={
                        <ProtectedRoute>
                          <SettingsView />
                        </ProtectedRoute>
                      }
                    />
                    <Route
                      path="/settings/accounts/:accountId"
                      element={
                        <ProtectedRoute>
                          <SettingsView />
                        </ProtectedRoute>
                      }
                    />
                    <Route path="/accounts/:accountId" element={<AccountRedirect />} />
                    <Route
                      path="/"
                      element={
                        <ProtectedRoute>
                          <MailRedirect />
                        </ProtectedRoute>
                      }
                    />
                    <Route
                      path="/mail/:accountId"
                      element={
                        <ProtectedRoute>
                          <MailRedirect />
                        </ProtectedRoute>
                      }
                    />
                    <Route
                      path="/mail/:accountId/:folder/:uid?"
                      element={
                        <ProtectedRoute>
                          <Mailbox />
                        </ProtectedRoute>
                      }
                    />
                  </Routes>
                </ShortcutsProvider>
              </UserTrustedSenders>
            </NotifyProvider>
          </BrowserRouter>
        </PreferencesProvider>
      </ConnectionProvider>
    </SessionProvider>
  )
}

export default App
