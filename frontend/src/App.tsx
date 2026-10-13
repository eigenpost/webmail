import { useEffect, useRef, useState } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router'
import { AccountDetailView } from '@/components/account-detail-view'
import { AppSidebar } from '@/components/app-sidebar'
import { ComposeView, type ComposeInitialValues } from '@/components/compose-view'
import { LoginForm } from '@/components/login-form'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { MessageView } from '@/components/message-view'
import { ProtectedRoute } from '@/components/protected-route'
import { SettingsView } from '@/components/settings-view'
import { TwoFactorChallenge } from '@/components/two-factor-challenge'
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
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { SessionProvider } from '@/context/session-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSession } from '@/hooks/use-session'
import { setMessageFlags } from '@/lib/api'
import { folderIgnoresReadState } from '@/lib/folder-role'
import { cn } from '@/lib/utils'
import type { AccountListItem, MessageSummary } from '@/lib/api-types'

/**
 * Once a person is authenticated, `session-context.tsx`'s `activeAccountId` starts out
 * `null` until `use-accounts.ts`'s first fetch resolves and a primary account can be
 * selected (data-model.md's "initialized to the primary account's id on login" note).
 * `Mailbox` owns that one-time initialization itself (rather than relying on
 * `nav-user.tsx`'s account menu to do it as a side effect of being rendered) so
 * `MailboxView` and every child that needs a real `accountId` can assume a non-null id.
 *
 * `MailboxView` is keyed by the account: switching account remounts it, so folder,
 * open message, selection, search, Undo, list state and the live stream all start
 * clean and the old account's requests are dropped (spec 012 US2, research R2).
 */
function Mailbox() {
  const { activeAccountId, setActiveAccountId } = useSession()
  const { data: accounts, loading, error } = useAccounts()

  useEffect(() => {
    if (activeAccountId !== null || !accounts) return
    const primary = accounts.find((account) => account.isPrimary)
    if (primary) {
      setActiveAccountId(primary.id)
    }
  }, [accounts, activeAccountId, setActiveAccountId])

  if (activeAccountId === null) {
    if (error) {
      return (
        <div className="flex h-svh items-center justify-center p-4">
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
        <div className="flex h-svh items-center justify-center p-4">
          <p className="text-sm text-muted-foreground">No accounts</p>
        </div>
      )
    }
    return (
      <div className="flex h-svh items-center justify-center">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    )
  }

  return <MailboxView key={activeAccountId} accountId={activeAccountId} accounts={accounts} />
}

function MailboxView({ accountId, accounts }: { accountId: string; accounts: AccountListItem[] | null }) {
  const { setActiveAccountId } = useSession()

  const [selectedFolder, setSelectedFolder] = useState<string | null>(null)
  const [selectedMessage, setSelectedMessage] = useState<MessageSummary | null>(null)
  const [composing, setComposing] = useState(false)
  const [composeInitialValues, setComposeInitialValues] = useState<ComposeInitialValues | undefined>(undefined)
  // A new id per New message / Reply / Forward remounts ComposeView with that
  // action's initial values (F6).
  const [composeKey, setComposeKey] = useState(0)
  // Reported by ComposeView: the draft differs from its initial values.
  const [composeDirty, setComposeDirty] = useState(false)
  // A navigation held back by "Discard draft?" until the person answers.
  const [pendingDiscard, setPendingDiscard] = useState<(() => void) | null>(null)
  // The docked composer's height is a resizable split of `MessageView`'s pane (drag
  // handle below), not a fixed size — `composeFullScreen` overrides that split by
  // having the composer grow to fill all of `<main>` instead of its fixed slice,
  // with `MessageView` hidden (not unmounted, so reopening doesn't re-fetch) rather
  // than a viewport-covering overlay: the icon rail and message list stay visible.
  const [composeDockHeight, setComposeDockHeight] = useState(384)
  const [composeFullScreen, setComposeFullScreen] = useState(false)
  // Mirrors `MessageList`'s own accumulated page ordering (kept in sync via its
  // `onMessagesChanged` prop below) purely so `message-view.tsx`'s Previous/Next
  // header buttons can step through the same order the list renders in.
  const [messageOrder, setMessageOrder] = useState<MessageSummary[]>([])
  // UIDs explicitly marked unread by the person, tracked independently of any
  // message's own `flags` (which are just a snapshot that can go stale/racy across
  // MessageList/MessageView/App's three separate copies of "the current message
  // list"). Auto-mark-read checks this set directly instead of trusting flags, so an
  // explicit "mark unread" can never be silently overridden by automatic read-on-open
  // logic, no matter how or when that message gets re-selected. Reset on folder
  // change; never needs cleanup otherwise since IMAP UIDs are never reused within a
  // folder (UIDVALIDITY), so a stale entry for an archived/deleted message is inert.
  const [protectedUnreadUids, setProtectedUnreadUids] = useState<Set<number>>(new Set())
  const messageListRef = useRef<MessageListHandle>(null)
  // The open message was deleted or moved elsewhere (a live update): the reading
  // pane says so instead of showing it (specs/010 US5).
  const [openMessageGone, setOpenMessageGone] = useState(false)
  // Shown above the list after the open folder was deleted or renamed elsewhere.
  const [folderNotice, setFolderNotice] = useState<string | null>(null)
  // The latest selection and list order, for reading-pane actions that finish after
  // later renders (F9, F10).
  const selectedRef = useRef<MessageSummary | null>(null)
  const orderRef = useRef<MessageSummary[]>([])
  useEffect(() => {
    selectedRef.current = selectedMessage
    orderRef.current = messageOrder
  }, [selectedMessage, messageOrder])
  // The list order when each in-flight reading-pane move started, by uid.
  const moveStartOrders = useRef(new Map<number, MessageSummary[]>())

  function protectUnread(uid: number) {
    setProtectedUnreadUids((prev) => new Set(prev).add(uid))
  }

  function unprotectUnread(uid: number) {
    setProtectedUnreadUids((prev) => {
      if (!prev.has(uid)) return prev
      const next = new Set(prev)
      next.delete(uid)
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

  // Once the folder list first loads, open a sensible default rather than leaving the
  // mailbox on a blank "no folder selected" state the person has to click past every
  // time. Prefers INBOX (case-insensitive, matching folder-list.tsx's own icon-guessing
  // convention for the same folder); falls back to the first folder the server reports
  // if there's no INBOX. Only runs while nothing is selected yet, so it never overrides
  // a folder the person has since navigated to or away from.
  useEffect(() => {
    if (selectedFolder !== null || !folders || folders.length === 0) return
    const inbox = folders.find((f) => f.name.toLowerCase() === 'inbox')
    // Falling back to "the first folder" must skip \Noselect entries (pure
    // hierarchy nodes, e.g. Gmail's "[Gmail]" container) the same way
    // folder-list.tsx's own rail already does — opening one isn't possible
    // and would just surface as an error instead of a mailbox.
    const firstSelectable = folders.find((f) => !f.attributes.includes('\\Noselect'))
    const fallback = inbox ?? firstSelectable
    if (fallback) setSelectedFolder(fallback.name)
  }, [folders, selectedFolder])

  // Live updates for the open folder (specs/010 US4–US6): applied to the list in
  // place, so new mail appears without a refresh and the scroll position and the
  // open message stay put.
  const live = useLiveFolder(accountId, selectedFolder, {
    onInsert: (rows) => messageListRef.current?.applyLive.insert(rows),
    onPreviews: (previews, uids) => messageListRef.current?.applyLive.previews(previews, uids),
    onRemoved: (uids) => {
      messageListRef.current?.applyLive.remove(uids)
      if (selectedMessage && uids.includes(selectedMessage.uid)) setOpenMessageGone(true)
    },
    onFlags: (changes) => messageListRef.current?.applyLive.flags(changes),
    onReload: () => messageListRef.current?.applyLive.reload(),
    onInbox: ({ messages, unseen }) => setFolderCounts('INBOX', { exists: messages, unseen }),
    onFolderGone: () => {
      setFolderNotice(`Folder "${selectedFolder}" not found`)
      setSelectedFolder(null) // the default-folder effect opens the inbox again
      setSelectedMessage(null)
      setOpenMessageGone(false)
      refetchFolders()
    },
  })

  /** Runs `action` (which closes compose) now, or after "Discard draft?" when the
   * open draft has been edited. */
  function guardDraft(action: () => void) {
    if (composing && composeDirty) {
      setPendingDiscard(() => action)
    } else {
      action()
    }
  }

  /** The account switcher's request: asks "Discard draft?" first like any other
   * navigation, then changes account (which remounts this view). */
  function requestAccountSwitch(id: string) {
    if (id === accountId) return
    guardDraft(() => setActiveAccountId(id))
  }

  function handleSelectFolder(folderName: string) {
    guardDraft(() => selectFolder(folderName))
  }

  function selectFolder(folderName: string) {
    setFolderNotice(null)
    setOpenMessageGone(false)
    setSelectedFolder(folderName)
    setSelectedMessage(null)
    setProtectedUnreadUids(new Set())
    closeCompose()
  }

  function handleSelectMessage(message: MessageSummary) {
    // Re-selecting the open message is not navigation: compose stays as it is.
    if (selectedMessage?.uid === message.uid) {
      void openMessage(message)
      return
    }
    guardDraft(() => void openMessage(message))
  }

  async function openMessage(message: MessageSummary) {
    // Re-selecting the message that's already open (e.g. clicking its row again
    // right after marking it unread from that same row) must not re-run the
    // auto-mark-read logic below — otherwise an explicit "mark unread" on the open
    // message gets silently flipped back to read the moment anything re-fires
    // `onSelectMessage` for it. Auto-mark-read should only fire when a message is
    // genuinely being newly opened, not on every re-selection of the same one.
    const isAlreadyOpen = selectedMessage?.uid === message.uid
    setOpenMessageGone(false)
    setSelectedMessage(message)
    if (isAlreadyOpen) return
    closeCompose()
    // Opening a message never implicitly marks it read on its own: the backend
    // fetches the body with IMAP's Peek flag specifically to avoid that side effect
    // (body.go), so the frontend has to do it explicitly here. Best-effort — if the
    // flag sync fails, the message still opens and reads fine, it just may not
    // update its unread indicator in the list until the next real toggle/refetch.
    //
    // `protectedUnreadUids` wins over `message.flags` here on purpose: flags are just
    // a snapshot that can lag behind an explicit "mark unread" elsewhere, but this set
    // is updated synchronously the moment that action happens, so it's the one check
    // that can't be fooled by stale data flowing back through a re-selection.
    if (
      selectedFolder === null ||
      // Sent and Drafts: read state means nothing there.
      folderIgnoresReadState(selectedFolder, folders) ||
      message.flags.includes('\\Seen') ||
      protectedUnreadUids.has(message.uid)
    )
      return
    try {
      await setMessageFlags(accountId, selectedFolder, message.uid, ['\\Seen'], [])
      messageListRef.current?.markRead(message.uid)
      refetchFolders()
    } catch (err) {
      // Best-effort (see above): the message is open either way, so log, don't show.
      console.warn('Mark-as-read on open failed', err)
    }
  }

  function closeCompose() {
    setComposing(false)
    setComposeDirty(false)
    setComposeInitialValues(undefined)
    setComposeFullScreen(false)
  }

  function openCompose(initialValues: ComposeInitialValues | undefined) {
    setComposeInitialValues(initialValues)
    setComposeKey((key) => key + 1)
    setComposeDirty(false)
    setComposeFullScreen(false)
    setComposing(true)
  }

  function handleCompose() {
    guardDraft(() => openCompose(undefined))
  }

  function handleReply(initialValues: ComposeInitialValues) {
    guardDraft(() => openCompose(initialValues))
  }

  function handleDiscardDraft() {
    const action = pendingDiscard
    setPendingDiscard(null)
    action?.()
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

    function onMove(moveEvent: MouseEvent) {
      const next = startHeight + (startY - moveEvent.clientY)
      setComposeDockHeight(Math.min(MAX_DOCK_HEIGHT, Math.max(MIN_DOCK_HEIGHT, next)))
    }
    function onUp() {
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

  const currentMessageIndex = selectedMessage
    ? messageOrder.findIndex((message) => message.uid === selectedMessage.uid)
    : -1
  const hasPreviousMessage = currentMessageIndex > 0
  const hasNextMessage = currentMessageIndex !== -1 && currentMessageIndex < messageOrder.length - 1
  // "1 of 149" for the header's position readout — only meaningful once the open
  // message has actually been found in the list `MessageList` mirrored up.
  const messagePositionLabel =
    currentMessageIndex !== -1 && messageOrder.length > 0
      ? `${currentMessageIndex + 1} of ${messageOrder.length}`
      : undefined

  function handleSelectPreviousMessage() {
    if (hasPreviousMessage) handleSelectMessage(messageOrder[currentMessageIndex - 1])
  }

  function handleSelectNextMessage() {
    if (hasNextMessage) handleSelectMessage(messageOrder[currentMessageIndex + 1])
  }

  /** Called by `MessageList`'s row archive/delete actions when the removed message
   * was the one currently selected — settles the selection on the sensible next
   * message `MessageList` already computed, rather than leaving the reading pane
   * pointed at a message that no longer exists in this folder. */
  function handleMessageRemoved(nextMessage: MessageSummary | null) {
    setOpenMessageGone(false)
    setSelectedMessage(nextMessage)
  }

  /** Called by `MessageView`'s header archive/delete actions — those act on the
   * message currently open in the reading pane, so `MessageList`'s own accumulated
   * list needs to be told separately to drop it too (its imperative handle mirrors
   * the same next-message logic `handleMessageRemoved` above relies on). */
  function handleMessageMovedFromView(uid: number) {
    const startOrder = moveStartOrders.current.get(uid)
    moveStartOrders.current.delete(uid)
    const listNext = messageListRef.current?.removeMessage(uid) ?? null
    // Another message was opened while this one moved: keep it (F9).
    if (selectedRef.current?.uid !== uid) return
    // "Next" comes from the order before the request; a live removal may already
    // have dropped `uid` from the list (F10).
    const next = startOrder?.some((message) => message.uid === uid)
      ? nextStillListed(startOrder, uid, orderRef.current)
      : listNext
    setOpenMessageGone(false)
    setSelectedMessage(next)
  }

  function handleMoveStart(uid: number) {
    moveStartOrders.current.set(uid, orderRef.current)
  }

  // Reply-All's self-exclusion match (specs/008-message-actions-frontend, research.md
  // §1) — the only "which address is me" signal available client-side, threaded from
  // this component's existing `useAccounts()` call rather than a new fetch.
  const imapUsername = accounts?.find((account) => account.id === accountId)?.imapUsername

  // When a message is already open, Compose/Reply dock as a floating panel over it
  // instead of taking over the reading pane — the open message stays visible and
  // readable underneath. With nothing open there's no message to stay visible next
  // to, so compose falls back to filling the whole pane as before.
  const hasOpenMessage = selectedMessage !== null
  const dockedCompose = composing && hasOpenMessage

  return (
    <AccountSwitchContext value={requestAccountSwitch}>
      <SidebarProvider className="h-svh">
        <AppSidebar
          accountId={accountId}
          folders={folders}
          foldersLoading={foldersLoading}
          foldersError={foldersError}
          selectedFolder={selectedFolder}
          onSelectFolder={handleSelectFolder}
          onCompose={handleCompose}
        />
        <SidebarInset>
          <div className="grid min-h-0 flex-1 grid-cols-[24rem_1fr]">
            <section className="flex min-h-0 flex-col border-r">
              {folderNotice && (
                <div role="status" className="flex items-center justify-between gap-2 border-b p-2 text-xs text-muted-foreground">
                  <span>{folderNotice}</span>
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
                selectedUid={selectedMessage?.uid ?? null}
                onSelectMessage={handleSelectMessage}
                specialFolders={specialFolders}
                folders={folders}
                onMessageRemoved={handleMessageRemoved}
                onFoldersChanged={refetchFolders}
                onMessagesChanged={setMessageOrder}
                onReadStateChanged={(uid, read) => (read ? unprotectUnread(uid) : protectUnread(uid))}
                liveReconnecting={live.reconnecting}
              />
              </div>
            </section>
            <main className="flex min-h-0 flex-col">
              <div className={cn('min-h-0 flex-1', composing && (!hasOpenMessage || composeFullScreen) && 'hidden')}>
                <MessageView
                  accountId={accountId}
                  folder={selectedFolder}
                  uid={selectedMessage?.uid ?? null}
                  envelope={selectedMessage?.envelope}
                  specialFolders={specialFolders}
                  folders={folders}
                  imapUsername={imapUsername}
                  onReply={handleReply}
                  onMessageMoved={handleMessageMovedFromView}
                  onMoveStart={handleMoveStart}
                  onMarkedUnread={(uid) => {
                    protectUnread(uid)
                    messageListRef.current?.markUnread(uid)
                  }}
                  onFoldersChanged={refetchFolders}
                  onPrevious={handleSelectPreviousMessage}
                  onNext={handleSelectNextMessage}
                  hasPrevious={hasPreviousMessage}
                  hasNext={hasNextMessage}
                  positionLabel={messagePositionLabel}
                  gone={openMessageGone}
                  onBackToList={() => {
                    setOpenMessageGone(false)
                    setSelectedMessage(null)
                  }}
                />
              </div>
              {dockedCompose && !composeFullScreen && (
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
                  className="h-1.5 shrink-0 cursor-row-resize bg-border outline-none transition-colors hover:bg-primary/50 focus-visible:bg-primary/50 focus-visible:ring-3 focus-visible:ring-ring/50"
                />
              )}
              {/* One ComposeView at one place in the tree whether docked or filling the
                  pane, so the draft survives the switch when the open message goes away. */}
              {composing && (
                <div
                  style={dockedCompose && !composeFullScreen ? { height: composeDockHeight } : undefined}
                  className={cn(
                    'flex flex-col',
                    dockedCompose && !composeFullScreen ? 'shrink-0 border-t' : 'min-h-0 flex-1',
                    dockedCompose && composeFullScreen && 'border-t',
                  )}
                >
                  <ComposeView
                    key={composeKey}
                    accountId={accountId}
                    fromAddress={imapUsername ?? ''}
                    onClose={closeCompose}
                    initialValues={composeInitialValues}
                    isFullScreen={dockedCompose ? composeFullScreen : undefined}
                    onToggleFullScreen={dockedCompose ? () => setComposeFullScreen((full) => !full) : undefined}
                    onDirtyChange={setComposeDirty}
                  />
                </div>
              )}
            </main>
          </div>
        </SidebarInset>
        <AlertDialog
          open={pendingDiscard !== null}
          onOpenChange={(open) => {
            if (!open) setPendingDiscard(null)
          }}
        >
          <AlertDialogContent size="sm">
            <AlertDialogHeader>
              <AlertDialogTitle>Discard draft?</AlertDialogTitle>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Keep editing</AlertDialogCancel>
              <AlertDialogAction variant="destructive" onClick={handleDiscardDraft}>
                Discard
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </SidebarProvider>
    </AccountSwitchContext>
  )
}

/** The message to open after `uid` leaves the list: the first message after it in
 * `startOrder` that is still in `currentOrder`, else the nearest one before it. */
function nextStillListed(startOrder: MessageSummary[], uid: number, currentOrder: MessageSummary[]) {
  const current = new Map(currentOrder.map((message) => [message.uid, message]))
  const index = startOrder.findIndex((message) => message.uid === uid)
  if (index === -1) return null
  for (let i = index + 1; i < startOrder.length; i++) {
    const message = current.get(startOrder[i].uid)
    if (message) return message
  }
  for (let i = index - 1; i >= 0; i--) {
    const message = current.get(startOrder[i].uid)
    if (message) return message
  }
  return null
}

/**
 * `/login` route: renders `TwoFactorChallenge` while `session-context.tsx`'s state is
 * `two-factor-pending` (FR-006's second step), `LoginForm` otherwise — including
 * while `authenticated` (a person navigating back to `/login` mid-session sees the
 * form rather than a blank screen; `ProtectedRoute` is what actually keeps them out
 * of protected content, not this screen) (FR-002, FR-003).
 */
function LoginScreen() {
  const { session } = useSession()

  if (session.status === 'two-factor-pending') {
    return <TwoFactorChallenge pendingLoginToken={session.pendingLoginToken} />
  }

  return <LoginForm />
}

function App() {
  return (
    <SessionProvider>
      <BrowserRouter>
        <Routes>
          <Route path="/login" element={<LoginScreen />} />
          <Route
            path="/settings"
            element={
              <ProtectedRoute>
                <SettingsView />
              </ProtectedRoute>
            }
          />
          <Route
            path="/accounts/:accountId"
            element={
              <ProtectedRoute>
                <AccountDetailView />
              </ProtectedRoute>
            }
          />
          <Route
            path="/"
            element={
              <ProtectedRoute>
                <Mailbox />
              </ProtectedRoute>
            }
          />
        </Routes>
      </BrowserRouter>
    </SessionProvider>
  )
}

export default App
