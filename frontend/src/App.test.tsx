import {
  forwardRef,
  useCallback,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react'
import { act, createEvent, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Link } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'
import App from '@/App'
import type { AppSidebarProps } from '@/components/app-sidebar'
import type { MessageListHandle, MessageListProps } from '@/components/message-list'
import type { MessageViewHandle, MessageViewProps } from '@/components/message-view'
import type { ConversationViewProps } from '@/components/conversation-view'
import { useAccountSwitch } from '@/context/account-switch-context'
import { useConnection, useMailConnection } from '@/context/connection-context'
import { useNotify } from '@imapio/ui/lib/notify'
import { useSidebar } from '@imapio/ui/components/sidebar'
import type { SessionContextValue } from '@/context/session-context'
import type { Folder, MessageSummary, SearchResult, SendMessageResponse } from '@imapio/api/types'
import { ApiError, authorizedFetch } from '@/lib/api'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { MESSAGES_DRAG_TYPE } from '@/lib/drag'
import { rememberAccount, resolveAccount, setTabAccount } from '@/lib/tab-account'

// The signed-in user's saved preferences; a test sets them with `savePreferences`.
const prefs = vi.hoisted(() => ({
  saved: {} as Record<string, unknown>,
  autoReply: { available: false } as Record<string, unknown>,
}))

vi.mock('@/context/session-context', async () => {
  const actual = await vi.importActual<typeof import('@/context/session-context')>('@/context/session-context')
  return { ...actual, SessionProvider: ({ children }: { children: ReactNode }) => children }
})
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
// The shared sign-in screens and route guard read the same stubbed session.
vi.mock('@imapio/session/use-session', async () => ({ useSession: (await import('@/hooks/use-session')).useSession }))
vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-folders', () => ({ useFolders: vi.fn() }))
vi.mock('@/hooks/use-live-folder', () => ({ useLiveFolder: vi.fn() }))
vi.mock('@/hooks/use-send-message', () => ({ useSendMessage: vi.fn() }))
vi.mock('@/hooks/use-signatures', () => ({ useSignatures: () => ({ data: [], error: null, refetch: () => {} }) }))
// The client itself, so the shared sign-in screen's requests are stubbed too.
vi.mock('@imapio/api', async () => {
  const actual = await vi.importActual<typeof import('@imapio/api')>('@imapio/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    listMessages: vi.fn(),
    listMessagesByUid: vi.fn(),
    saveDraft: vi.fn(),
    // PreferencesProvider loads the signed-in user's preferences: `prefs.saved`.
    getPreferences: () => Promise.resolve({ preferences: prefs.saved, updatedAt: null }),
    // The mail screen's auto-reply line reads the account's auto-reply.
    getAutoReply: () => Promise.resolve(prefs.autoReply),
    // The sign-in screen asks which providers are on: none here.
    getAuthOptions: () => Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [] }),
  }
})

// The sidebar, list and reading pane are stood in for by buttons that call App's
// handlers; ComposeView is the real one. The sidebar's name says what App's real
// sidebar provider makes of the width: the icon rail, or the phone's sheet.
vi.mock('@/components/app-sidebar', () => ({
  AppSidebar: (props: AppSidebarProps) => <FakeSidebar {...props} />,
}))

function FakeSidebar({ folders, onSelectFolder, onCompose }: AppSidebarProps) {
  const { isMobile } = useSidebar()
  return (
    <nav aria-label={isMobile ? 'Sheet' : 'Rail'}>
      <button type="button" onClick={() => onCompose(false)}>
        New message
      </button>
      <SwitchToBob />
      <MarkMailDown />
      <MarkImapioDown />
      <Link to="/login">Go to login</Link>
      {folders?.map((folder) => (
        <button key={folder.name} type="button" onClick={() => onSelectFolder(folder.name)}>
          {`Folder ${folder.name}`}
        </button>
      ))}
    </nav>
  )
}
vi.mock('@/components/message-list', () => ({
  MessageList: forwardRef<MessageListHandle, MessageListProps>(function MessageList(
    {
      accountId,
      folder,
      selectedKey,
      highlightKey,
      onSelectMessage,
      onMessagesChanged,
      menuButton,
      notices,
      onSelectionSizeChanged,
      conversations,
      onRowDrag,
    },
    ref,
  ) {
    const [rows, setRows] = useState(messages)
    // Stands in for an all-folders search: shown instead of the folder's rows.
    const [results, setResults] = useState(searchResults)
    // Stands in for the real list's Undo after an archive: a bottom message the list
    // closes when it goes away, as the real one does.
    const notify = useNotify()
    const closeUndo = useRef<(() => void) | null>(null)
    const closeOnUnmount = useCallback(() => closeUndo.current?.(), [])
    useEffect(() => closeOnUnmount, [closeOnUnmount])
    listAccountIds.push(accountId)
    // A folder in `slowFolders` hasn't loaded until "Rows arrive" is pressed: it shows no
    // rows (`loading`) or still the INBOX's (`stale`).
    const [arrived, setArrived] = useState<string[]>([])
    const slow = folder !== null && !arrived.includes(folder) ? slowFolders.get(folder) : undefined
    const shown = useMemo(
      () =>
        results ??
        (slow === 'loading'
          ? []
          : rows.map((message) => ({ folder: slow === 'stale' ? 'INBOX' : (folder ?? ''), message, uidValidity: 7 }))),
      [results, rows, folder, slow],
    )
    const loading = slow === 'loading'
    useEffect(
      () => onMessagesChanged?.(shown, results !== null, loading),
      [shown, results, loading, onMessagesChanged],
    )
    useImperativeHandle(ref, () => ({
      removeMessage: (rowFolder, uid) => {
        const index = shown.findIndex((row) => row.folder === rowFolder && row.message.uid === uid)
        if (index === -1) return null
        if (results) setResults(results.filter((_, i) => i !== index))
        else setRows(rows.filter((row) => row.uid !== uid))
        return shown[index + 1] ?? shown[index - 1] ?? null
      },
      removeConversation: () => null,
      conversationChanged: () => {},
      markRead: () => {},
      markUnread: () => {},
      setFlags: () => {},
      markAllRead: () => {},
      canDropOn: () => false,
      dropOn: () => {},
      uidValidityChanged: (changedFolder) => {
        listReloads += 1
        staleFolders.push(changedFolder)
      },
      restoreMessage: (...args) => {
        restoredRows.push(args)
      },
      reloadIfFailed: () => {
        failedListReloads += 1
      },
      focusSearch: () => listFocusSearch(),
      openFilters: () => {},
      focusAfterRemoval: () => listFocusSearch(),
      focusList: () => false,
      rowAction: (action, target) => listRowAction(action, target),
      applyLive: {
        insert: () => {},
        previews: () => {},
        remove: (uids) => setRows((prev) => prev.filter((row) => !uids.includes(row.uid))),
        flags: () => {},
        reload: () => {},
      },
    }))
    return (
      <>
        {menuButton}
        {notices}
        <ul aria-label={`List ${folder}`} data-conversations={conversations ? 'on' : 'off'}>
          {shown.map((row) => (
            <li
              key={`${row.folder}:${row.message.uid}`}
              data-open={selectedKey === `${row.folder}:${row.message.uid}` || undefined}
              data-highlight={highlightKey === `${row.folder}:${row.message.uid}` || undefined}
              // Like the real list: a row's drag tells the mailbox which row it carries.
              draggable
              onDragStart={() => onRowDrag?.(row)}
              onDragEnd={() => onRowDrag?.(null)}
            >
              <button type="button" onClick={() => onSelectMessage(row)}>
                {results ? `Open ${row.folder} ${row.message.envelope.subject}` : `Open ${row.message.envelope.subject}`}
              </button>
            </li>
          ))}
        </ul>
        <button
          type="button"
          onClick={() => {
            closeUndo.current = notify({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => listUndo() } })
          }}
        >
          Archive
        </button>
        {/* The real list reports its selection size whenever it changes. */}
        <button type="button" onClick={() => onSelectionSizeChanged?.(1)}>
          Tick a row
        </button>
        <button type="button" onClick={() => onSelectionSizeChanged?.(0)}>
          Untick all
        </button>
        <button type="button" onClick={() => folder !== null && setArrived((done) => [...done, folder])}>
          Rows arrive
        </button>
      </>
    )
  }),
}))
vi.mock('@/components/message-view', () => ({
  MessageView: (props: MessageViewProps) => <FakeMessageView {...props} />,
}))
vi.mock('@/components/conversation-view', () => ({
  ConversationView: (props: ConversationViewProps) => <FakeConversationView {...props} />,
}))

/** The conversation pane: which message it opened, and its Close. */
function FakeConversationView({ anchor, onClose }: ConversationViewProps) {
  if (anchor === null) return null
  return (
    <article aria-label={`Conversation ${anchor.uid}`} data-folder={anchor.folder}>
      {onClose && (
        <button type="button" onClick={onClose}>
          Close conversation
        </button>
      )}
    </article>
  )
}

// Loads the body through `fetchBody` with no cancellation of its own, like a request
// that is still in flight when the account changes. A rejected body is a 404.
function FakeMessageView({
  ref,
  missing,
  accountId,
  folder,
  uid,
  uidValidity,
  gone,
  onReply,
  onUidValidityChanged,
  onMoveStart,
  onMessageMoved,
  onMessageRestored,
  onBackToList,
  onLoaded,
  onNotFound,
  onPrevious,
  onNext,
  onBack,
  positionLabel,
  ownAddresses,
  listSelecting,
}: MessageViewProps) {
  const [body, setBody] = useState<string | null>(null)
  // The toolbar's actions for App's shortcuts.
  useImperativeHandle(ref, () => viewHandle, [])
  // Like the real pane: its Undo is a bottom message that closes when the pane unmounts.
  const notify = useNotify()
  const lastNotice = useRef<(() => void) | null>(null)
  useEffect(() => {
    const notices = lastNotice
    return () => notices.current?.()
  }, [])
  const loaded = useEffectEvent((loadedFolder: string, loadedUid: number) => onLoaded?.(loadedFolder, loadedUid))
  const notFound = useEffectEvent((loadedFolder: string, loadedUid: number) => onNotFound?.(loadedFolder, loadedUid))
  useEffect(() => {
    if (uid === null || folder === null) return
    void fetchBody(accountId, folder, uid).then(
      (text) => {
        setBody(text)
        loaded(folder, uid)
      },
      () => notFound(folder, uid),
    )
  }, [accountId, folder, uid])
  if (missing !== undefined && (uid === null || folder === null)) return <p role="status">{missing}</p>
  if (uid === null || folder === null) return null
  if (gone) return <p>Gone</p>
  return (
    <article
      aria-label={`Message ${uid}`}
      data-folder={folder}
      data-uid-validity={uidValidity}
      data-own-addresses={ownAddresses?.join(' ')}
    >
      {body && <p>{body}</p>}
      {positionLabel && <p>{positionLabel}</p>}
      <button type="button" onClick={() => onReply?.({ to: 'bob@example.com', subject: `Re: ${uid}`, body: '> hi' })}>
        Reply
      </button>
      <button type="button" onClick={() => onReply?.({ subject: `Fwd: ${uid}`, body: '> hi' })}>
        Forward
      </button>
      <button
        type="button"
        onClick={() => {
          onMoveStart?.(folder, uid)
          void pendingMove.promise.then(() => onMessageMoved?.(folder, uid))
        }}
      >
        Delete
      </button>
      <button type="button" onClick={onPrevious}>
        Previous
      </button>
      <button type="button" onClick={onNext}>
        Next
      </button>
      <button type="button" onClick={onBackToList}>
        Back
      </button>
      {onBack && (
        <button type="button" onClick={onBack}>
          Header back
        </button>
      )}
      {/* Like the real pane: the message actions go while the list has a selection. */}
      {!listSelecting && (
        <button
          type="button"
          onClick={() => {
            onMoveStart?.(folder, uid)
            void pendingMove.promise.then(() => {
              onMessageMoved?.(folder, uid)
              lastNotice.current = notify({
                tone: 'neutral',
                text: 'Archived',
                // Like the real pane's Undo: the message comes back under a new UID.
                action: { label: 'Undo', onAction: () => onMessageRestored?.(folder, uid, 900, 7) },
              })
            })
          }}
        >
          Archive message
        </button>
      )}
      <button type="button" onClick={() => onUidValidityChanged?.()}>
        Stale
      </button>
      <button type="button" onClick={() => onUidValidityChanged?.('Archive')}>
        Stale undo
      </button>
      <button type="button" onClick={() => onMessageRestored?.(folder, uid, 900, 7)}>
        Undone
      </button>
    </article>
  )
}

function SwitchToBob() {
  const { requestAccountSwitch } = useAccountSwitch()
  return (
    <button type="button" onClick={() => requestAccountSwitch('acct-2')}>
      Switch to acct-2
    </button>
  )
}

function MarkMailDown() {
  const { setMailDown } = useMailConnection()
  return (
    <button type="button" onClick={() => setMailDown(true)}>
      Mark mail down
    </button>
  )
}

function MarkImapioDown() {
  const { setImapioDown } = useConnection()
  return (
    <button type="button" onClick={() => setImapioDown(true)}>
      Mark Imapio down
    </button>
  )
}

let fetchBody = vi.fn((accountId: string, _folder: string, uid: number) => Promise.resolve(`Body ${accountId} ${uid}`))
// Rows the fake list shows as search results instead of the folder's; null for none.
let searchResults: SearchResult[] | null = null
// The accountId of every MessageList render, in order.
let listAccountIds: string[] = []
// Calls of the fake list's `uidValidityChanged` (a reload).
let listReloads = 0
// The folder passed with each `uidValidityChanged` call (undefined: the open folder's).
let staleFolders: (string | undefined)[] = []
// Calls of the fake list's `restoreMessage` (the pane's Undo).
let restoredRows: Parameters<MessageListHandle['restoreMessage']>[] = []
// Calls of the fake list's `reloadIfFailed`.
let failedListReloads = 0
// Folders the fake list shows as not loaded yet, until "Rows arrive".
let slowFolders = new Map<string, 'loading' | 'stale'>()

// The fake list's `focusSearch`, `rowAction` and its Undo's action; the pane's handle.
let listFocusSearch = vi.fn()
let listRowAction = vi.fn<MessageListHandle['rowAction']>(() => false)
let listUndo = vi.fn()
let viewHandle = makeViewHandle()

function makeViewHandle(): { [K in keyof MessageViewHandle]: Mock<MessageViewHandle[K]> } {
  return {
    reply: vi.fn(),
    replyAll: vi.fn(),
    forward: vi.fn(),
    archive: vi.fn(),
    delete: vi.fn(),
    markUnread: vi.fn(),
    spam: vi.fn(),
    nextMessage: vi.fn(),
    previousMessage: vi.fn(),
    toggleMessage: vi.fn(),
  }
}

// The reading pane's Delete resolves when the test calls `pendingMove.resolve()`.
let pendingMove = deferred()

function deferred() {
  let resolve: () => void = () => {}
  const promise = new Promise<void>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'
import { listMessagesByUid, saveDraft, setMessageFlags } from '@/lib/api'

function makeMessage(uid: number): MessageSummary {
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

const messages = [makeMessage(1), makeMessage(2), makeMessage(3)]

function makeSession(): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
}

/** The current URL's path and query (the mailbox state lives in it). */
const currentUrl = () => window.location.pathname + window.location.search

// The viewport: desktop (1280 px) unless a test sets another width.
let media: MatchMediaControl

beforeEach(() => {
  media = installMatchMedia(1280)
  vi.mocked(saveDraft).mockReset().mockResolvedValue({ uid: 1, folder: 'Drafts', attachments: [] })
  window.history.pushState({}, '', '/')
  pendingMove = deferred()
  fetchBody = vi.fn((accountId: string, _folder: string, uid: number) => Promise.resolve(`Body ${accountId} ${uid}`))
  searchResults = null
  listAccountIds = []
  listReloads = 0
  staleFolders = []
  restoredRows = []
  failedListReloads = 0
  slowFolders = new Map()
  listFocusSearch = vi.fn()
  listRowAction = vi.fn<MessageListHandle['rowAction']>(() => false)
  listUndo = vi.fn()
  viewHandle = makeViewHandle()
  // Plain-text compose; formatted compose is tested after approval.
  window.localStorage.removeItem('imapio-preferences')
  savePreferences({ composeFormat: 'plain' })
  window.localStorage.removeItem('imapio-last-folder')
  // The tab's account, its opened messages and Back to Mail live in per-tab storage.
  window.sessionStorage.clear()
  window.localStorage.removeItem('imapio-last-account')
  vi.mocked(useSession).mockReturnValue(makeSession())
  vi.mocked(useAccounts).mockReturnValue({
    data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
    error: null,
    loading: false,
    refetch: vi.fn(),
  })
  vi.mocked(useFolders).mockReturnValue({
    data: [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 },
      { name: 'Work', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    ],
    specialFolders: { trash: null, archive: null },
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
    subscriptionKnown: true,
  })
  vi.mocked(useLiveFolder).mockReturnValue({ status: null, reconnecting: false })
  vi.mocked(useSendMessage).mockReturnValue({
    status: 'idle',
    result: null,
    error: null,
    send: vi.fn(),
    reset: vi.fn(),
  })
})

afterEach(() => {
  media.restore()
})

describe('App connection banner', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows "You\'re offline" on a non-mailbox route', () => {
    window.history.pushState({}, '', '/login')
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(false)
    render(<App />)
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^You're offline$/)
  })

  it('keeps "Server not responding" for Imapio after leaving the mailbox', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Mark Imapio down' }))
    // Signed out: `/login` while signed in goes back to the mail screen.
    vi.mocked(useSession).mockReturnValue({ ...makeSession(), session: { status: 'unauthenticated' } })
    fireEvent.click(screen.getByRole('link', { name: 'Go to login' }))

    expect(await screen.findByLabelText(/password/i)).toBeInTheDocument()
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
  })

  const API = 'http://localhost:8080/api/v1/accounts'
  const json = (status: number, body: unknown) =>
    new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  const unavailable = () => json(502, { error: 'imap_unavailable', message: 'down' })
  /** Runs one request through the real `authorizedFetch` with `response` as the answer. */
  async function request(url: string, response: Response) {
    vi.mocked(fetch).mockResolvedValueOnce(response)
    await act(async () => {
      await authorizedFetch(url, {}, 'http://localhost:8080')
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
  }
  const liveHandlers = () => vi.mocked(useLiveFolder).mock.calls.filter(([id]) => id === 'acct-1').at(-1)?.[2]

  it('a live count in the open folder updates its total', async () => {
    const setFolderCounts = vi.fn()
    vi.mocked(useFolders).mockReturnValue({ ...vi.mocked(useFolders)(''), setFolderCounts })
    window.history.pushState({}, '', '/mail/Work')
    render(<App />)
    await screen.findByRole('list', { name: 'List Work' })

    act(() => vi.mocked(useLiveFolder).mock.lastCall?.[2]?.onExists?.(1235))

    expect(setFolderCounts).toHaveBeenCalledWith('Work', { exists: 1235 })
  })

  it("INBOX's total waits for the inbox event, which brings the unread count too", async () => {
    const setFolderCounts = vi.fn()
    vi.mocked(useFolders).mockReturnValue({ ...vi.mocked(useFolders)(''), setFolderCounts })
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    act(() => liveHandlers()?.onExists?.(9))
    expect(setFolderCounts).not.toHaveBeenCalled()

    act(() => liveHandlers()?.onInbox?.({ messages: 9, unseen: 2 }))
    expect(setFolderCounts).toHaveBeenCalledWith('INBOX', { exists: 9, unseen: 2 })
  })

  it('a server event false shows "Server not responding" and true clears it', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    act(() => liveHandlers()?.onServer?.(false))
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)

    act(() => liveHandlers()?.onServer?.(true))
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
  })

  describe('request outcomes', () => {
    beforeEach(() => {
      vi.stubGlobal('fetch', vi.fn())
    })
    afterEach(() => {
      vi.unstubAllGlobals()
    })

    it('a 502 imap_unavailable for the shown account sets the banner and a later 200 clears it', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })

      await request(`${API}/acct-1/folders`, unavailable())
      expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)

      await request(`${API}/acct-1/folders/INBOX/messages?limit=50`, json(200, { messages: [] }))
      expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
    })

    it('a 502 imap_unavailable for another account does nothing', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })

      await request(`${API}/acct-2/folders`, unavailable())

      expect(screen.queryByRole('status')).not.toBeInTheDocument()
    })

    it('a 200 for another account does not clear the banner', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      await request(`${API}/acct-1/folders`, unavailable())

      await request(`${API}/acct-2/folders`, json(200, { folders: [] }))

      expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
    })

    it('reauth_required and a sieve 502 do nothing', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })

      await request(`${API}/acct-1/folders`, json(409, { error: 'reauth_required', message: 'x' }))
      await request(`${API}/acct-1/sieve/scripts`, unavailable())

      expect(screen.queryByRole('status')).not.toBeInTheDocument()
    })
  })

  describe('mail server recovery', () => {
    it('refetches the folders and reloads a failed list once', async () => {
      const refetch = vi.fn()
      vi.mocked(useFolders).mockReturnValue({ ...vi.mocked(useFolders)(''), refetch })
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })

      act(() => liveHandlers()?.onServer?.(false))
      expect(refetch).not.toHaveBeenCalled()
      expect(failedListReloads).toBe(0)

      act(() => liveHandlers()?.onServer?.(true))
      expect(refetch).toHaveBeenCalledTimes(1)
      expect(failedListReloads).toBe(1)

      // Staying up (another ok) does nothing more.
      act(() => liveHandlers()?.onServer?.(true))
      expect(refetch).toHaveBeenCalledTimes(1)
      expect(failedListReloads).toBe(1)
    })

    it('does not refetch folders that were missing during the outage', async () => {
      const refetch = vi.fn()
      const failed = {
        data: null,
        specialFolders: null,
        error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
        loading: false,
        refetch,
        setFolderCounts: vi.fn(),
        subscriptionKnown: true,
      }
      vi.mocked(useFolders).mockReturnValue(failed)
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Mark mail down' }))
      expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)

      // The folders' own retry succeeds; its ok clears the banner in the same render.
      vi.mocked(useFolders).mockReturnValue({
        ...failed,
        data: [{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 }],
        specialFolders: { trash: null, archive: null },
        error: null,
      })
      act(() => liveHandlers()?.onServer?.(true))

      expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
      expect(refetch).not.toHaveBeenCalled()
    })
  })

  it("clears the account's mail-down banner after leaving the mailbox", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Mark mail down' }))
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)

    // Signed out: `/login` while signed in goes back to the mail screen.
    vi.mocked(useSession).mockReturnValue({ ...makeSession(), session: { status: 'unauthenticated' } })
    fireEvent.click(screen.getByRole('link', { name: 'Go to login' }))

    expect(await screen.findByLabelText(/password/i)).toBeInTheDocument()
    expect(screen.queryByText('Server not responding')).not.toBeInTheDocument()
  })
})

async function openReplyToFirstMessage() {
  render(<App />)
  fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
  fireEvent.click(screen.getByRole('button', { name: 'Reply' }))
  expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
}

describe('App compose draft guard', () => {
  it('Forward right after Reply shows the forward', async () => {
    await openReplyToFirstMessage()

    fireEvent.click(screen.getByRole('button', { name: 'Forward' }))

    // On desktop the forward opens in a second compose window.
    const subjects = screen.getAllByLabelText('Subject')
    expect(subjects.at(-1)).toHaveValue('Fwd: 1')
  })

  it('shows the account address as From', async () => {
    await openReplyToFirstMessage()

    expect(screen.getByLabelText('From')).toHaveValue('alice@example.com')
    expect(screen.getByLabelText('From')).toHaveAttribute('readonly')
  })
})

describe('App account addresses', () => {
  beforeEach(() => {
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'test', address: 'Test@Example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'Bob@example.org', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
  })

  it("own addresses are every account's address, else its login, lower-cased", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toHaveAttribute(
      'data-own-addresses',
      'test@example.com bob@example.org',
    )
  })

  it('compose shows and sends the account address as From', async () => {
    const send = vi.fn()
    vi.mocked(useSendMessage).mockReturnValue({ status: 'idle', result: null, error: null, send, reset: vi.fn() })
    await openReplyToFirstMessage()

    // Two accounts: From is a picker showing the open account.
    expect(screen.getByLabelText('From')).toHaveTextContent('Test@Example.com')
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'Body text' } })
    fireEvent.click(screen.getByRole('button', { name: /send/i }))

    expect(send).toHaveBeenCalledWith(expect.objectContaining({ from: 'Test@Example.com' }))
  })
})

describe('App reading-pane actions', () => {
  it('an action finishing after another message was opened leaves the selection alone', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    fireEvent.click(screen.getByRole('button', { name: 'Open message 3' }))

    await act(async () => pendingMove.resolve())

    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open message 1' })).not.toBeInTheDocument()
  })

  it('a live removal before the response still moves to the next message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    const handlers = vi.mocked(useLiveFolder).mock.lastCall?.[2]
    act(() => handlers?.onRemoved?.([1]))
    await act(async () => pendingMove.resolve())

    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(screen.queryByText('Gone')).not.toBeInTheDocument()
  })

  it('moving from the docked panel to the full pane keeps the typed draft', async () => {
    await openReplyToFirstMessage()
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    fireEvent.click(screen.getByRole('button', { name: 'Back' }))

    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
  })
})

describe('App position label', () => {
  function foldersWith(data: Folder[] | null) {
    return { ...vi.mocked(useFolders)(''), data }
  }

  it("counts against the open folder's message count, not the rows loaded", async () => {
    vi.mocked(useFolders).mockReturnValue(
      foldersWith([{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 300, unseen: 0, uidNext: 1 }]),
    )
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

    expect(screen.getByText('2 of 300')).toBeInTheDocument()
  })

  it('shows no position while the count is unknown', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    vi.mocked(useFolders).mockReturnValue(foldersWith(null))
    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))

    expect(screen.queryByText('2')).not.toBeInTheDocument()
    expect(screen.queryByText(/ of /)).not.toBeInTheDocument()
  })
})

describe('App auto-mark-read on open', () => {
  function withUnreadMessage2(run: () => Promise<void>) {
    return async () => {
      messages[1].flags = []
      try {
        await run()
      } finally {
        messages[1].flags = ['\\Seen']
      }
    }
  }

  beforeEach(() => {
    savePreferences({ markRead: 'open' })
    vi.mocked(setMessageFlags).mockReset()
    vi.mocked(setMessageFlags).mockResolvedValue(undefined)
    vi.mocked(useFolders).mockReturnValue({
      data: [
        { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 1, uidNext: 1 },
        { name: 'Outbox', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 3, unseen: 1, uidNext: 1 },
      ],
      specialFolders: { trash: null, archive: null },
      error: null,
      loading: false,
      refetch: vi.fn(),
      setFolderCounts: vi.fn(),
      subscriptionKnown: true,
    })
  })

  it(
    'marks an unread message read when opened in INBOX',
    withUnreadMessage2(async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

      await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 2, ['\\Seen'], [], 7))
    }),
  )

  it(
    'sends no flag request when an unread message is opened in Sent',
    withUnreadMessage2(async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Folder Outbox' }))
      await screen.findByRole('list', { name: 'List Outbox' })
      fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))

      expect(await screen.findByRole('article', { name: 'Message 2' })).toBeInTheDocument()
      await act(async () => {})
      expect(setMessageFlags).not.toHaveBeenCalled()
    }),
  )
})

describe('App compose resize handle', () => {
})

describe('App account switch', () => {
  // A session whose active account really changes, so the mailbox re-renders.
  let activeAccountId = 'acct-1'
  const listeners = new Set<() => void>()
  const setActiveAccountId = vi.fn((id: string | null) => {
    activeAccountId = id ?? 'acct-1'
    listeners.forEach((listener) => listener())
  })
  function subscribe(listener: () => void) {
    listeners.add(listener)
    return () => listeners.delete(listener)
  }
  const sessionBase = makeSession()
  function useSwitchableSession(): SessionContextValue {
    const id = useSyncExternalStore(subscribe, () => activeAccountId)
    return { ...sessionBase, activeAccountId: id, setActiveAccountId }
  }

  const foldersA = {
    data: [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0, uidNext: 1 },
      { name: 'Work', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0, uidNext: 1 },
    ],
    specialFolders: { trash: null, archive: null },
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
    subscriptionKnown: true,
  }
  // B has no "Work" folder.
  const foldersB = {
    ...foldersA,
    data: [{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 0, uidNext: 1 }],
  }

  beforeEach(() => {
    activeAccountId = 'acct-1'
    setActiveAccountId.mockClear()
    vi.mocked(useSession).mockImplementation(useSwitchableSession)
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
    vi.mocked(useFolders).mockImplementation((accountId) => (accountId === 'acct-2' ? foldersB : foldersA))
  })

  /** In A: opens Work, opens message 1, archives (Undo showing). */
  async function openWorkMessageInA() {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Folder Work' }))
    await screen.findByRole('list', { name: 'List Work' })
    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    expect(await screen.findByText('Body acct-1 1')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  }

  it("shows B's INBOX with nothing open and no Undo", async () => {
    await openWorkMessageInA()

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-2')
    expect(screen.queryByRole('list', { name: 'List Work' })).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    expect(vi.mocked(useLiveFolder).mock.lastCall?.slice(0, 2)).toEqual(['acct-2', 'INBOX'])
  })

  it("a late body response for A does not render after the switch", async () => {
    let resolveA: (body: string) => void = () => {}
    fetchBody.mockImplementation((accountId: string, _folder: string, uid: number) =>
      accountId === 'acct-1'
        ? new Promise<string>((resolve) => {
            resolveA = resolve
          })
        : Promise.resolve(`Body ${accountId} ${uid}`),
    )
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    await act(async () => resolveA('Body acct-1 1'))

    expect(screen.queryByText('Body acct-1 1')).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })

  it("A's live stream emitting after the switch changes nothing", async () => {
    await openWorkMessageInA()
    const handlersA = vi.mocked(useLiveFolder).mock.calls.filter(([accountId]) => accountId === 'acct-1').at(-1)?.[2]

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))
    await screen.findByRole('list', { name: 'List INBOX' })
    act(() => {
      handlersA?.onRemoved?.([1, 2])
      handlersA?.onFolderGone?.()
      handlersA?.onServer?.(false)
    })

    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Open message/ })).toHaveLength(3)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByText('Gone')).not.toBeInTheDocument()
  })

  it("clears A's mail-down banner on switching to B", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Mark mail down' }))
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-2')
    expect(screen.queryByText('Server not responding')).not.toBeInTheDocument()
  })

  it("after switching to B, a 502 for A does nothing and one for B shows the banner", async () => {
    vi.stubGlobal('fetch', vi.fn())
    try {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Switch to acct-2' }))
      await waitFor(() => expect(listAccountIds.at(-1)).toBe('acct-2'))
      const send = async (accountId: string) => {
        vi.mocked(fetch).mockResolvedValueOnce(
          new Response(JSON.stringify({ error: 'imap_unavailable', message: 'down' }), { status: 502 }),
        )
        await act(async () => {
          await authorizedFetch(`http://localhost:8080/api/v1/accounts/${accountId}/folders`, {}, 'http://localhost:8080')
          await new Promise((resolve) => setTimeout(resolve, 0))
        })
      }

      await send('acct-1')
      expect(screen.queryByRole('status')).not.toBeInTheDocument()

      await send('acct-2')
      expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it("below 1024 a switch over an open message opens the other account's inbox", async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    const routerState = () => (window.history.state as { usr?: unknown } | null)?.usr ?? null
    expect(currentUrl()).toBe('/mail/INBOX/1')

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    await waitFor(() => expect(listAccountIds.at(-1)).toBe('acct-2'))
    expect(currentUrl()).toBe('/mail/INBOX')
    expect(routerState()).toBeNull()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.getByRole('list', { name: 'List INBOX' }).closest('section')).not.toHaveAttribute('inert')
  })

  it('switches at once when compose is clean', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'New message' }))

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
    expect(screen.queryByLabelText('Message')).not.toBeInTheDocument()
  })
})

describe('App opens search results in their own folder', () => {
  function unread(uid: number, subject: string): MessageSummary {
    return { ...makeMessage(uid), flags: [], envelope: { ...makeMessage(uid).envelope, subject } }
  }

  beforeEach(() => {
    savePreferences({ markRead: 'open' })
    vi.mocked(setMessageFlags).mockReset()
    vi.mocked(setMessageFlags).mockResolvedValue(undefined)
    vi.mocked(useFolders).mockReturnValue({
      data: [
        { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 3, unseen: 1, uidNext: 1 },
        { name: 'Archive', delimiter: '/', attributes: ['\\Archive'], uidValidity: 1, exists: 1, unseen: 1, uidNext: 1 },
        { name: 'Sent', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 1, unseen: 1, uidNext: 1 },
        { name: 'Trash', delimiter: '/', attributes: ['\\Trash'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
      ],
      specialFolders: { trash: 'Trash', archive: 'Archive' },
      error: null,
      loading: false,
      refetch: vi.fn(),
      setFolderCounts: vi.fn(),
      subscriptionKnown: true,
    })
    // INBOX is open with an all-folders search; its results share UID 17 across
    // Archive and INBOX.
    window.history.pushState({}, '', '/mail/INBOX?q=hit&scope=all')
    searchResults = [
      { folder: 'Archive', uidValidity: 4, message: unread(17, 'archived') },
      { folder: 'INBOX', uidValidity: 7, message: unread(17, 'inboxed') },
      { folder: 'Sent', uidValidity: 5, message: unread(5, 'sent') },
    ]
  })

  it('opening Archive:17 fetches and marks read Archive:17, never INBOX:17', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive archived' }))

    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'Archive', 17, ['\\Seen'], [], 4))
    expect(setMessageFlags).toHaveBeenCalledTimes(1)
    expect(fetchBody).toHaveBeenCalledWith('acct-1', 'Archive', 17)
    expect(fetchBody).not.toHaveBeenCalledWith('acct-1', 'INBOX', 17)
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'Archive')
  })

  it('a Sent result is not marked read', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Sent sent' }))

    expect(await screen.findByText('Body acct-1 5')).toBeInTheDocument()
    await act(async () => {})
    expect(setMessageFlags).not.toHaveBeenCalled()
  })

  it("the pane's Delete acts on Archive:17 and opens the next result in its own folder", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive archived' }))
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'Archive')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    await act(async () => pendingMove.resolve())

    expect(screen.queryByRole('button', { name: 'Open Archive archived' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Open INBOX inboxed' })).toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'INBOX')
  })

  it('Next and Previous open neighbours in their own folders', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive archived' }))
    expect(screen.getByText('1 of 3')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'INBOX')
    expect(screen.getByText('2 of 3')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByRole('article', { name: 'Message 5' })).toHaveAttribute('data-folder', 'Sent')

    fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'INBOX')
    await waitFor(() => expect(fetchBody).toHaveBeenCalledWith('acct-1', 'INBOX', 17))
  })

  it('a 404 body marks the pane gone and sends no flag request', async () => {
    fetchBody.mockImplementation((accountId: string, folder: string, uid: number) =>
      folder === 'Archive' ? Promise.reject(new Error('not_found')) : Promise.resolve(`Body ${accountId} ${uid}`),
    )
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive archived' }))

    expect(await screen.findByText('Gone')).toBeInTheDocument()
    await act(async () => {})
    expect(setMessageFlags).not.toHaveBeenCalled()
  })

  it("a live removal in INBOX leaves an open Archive result with the same UID alone", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive archived' }))

    const handlers = vi.mocked(useLiveFolder).mock.lastCall?.[2]
    act(() => handlers?.onRemoved?.([17]))

    expect(screen.queryByText('Gone')).not.toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-folder', 'Archive')
  })
})

describe('App sends the open message\'s uidValidity', () => {
  function unread(uid: number): MessageSummary {
    return { ...makeMessage(uid), flags: [] }
  }

  beforeEach(() => {
    savePreferences({ markRead: 'open' })
    vi.mocked(setMessageFlags).mockReset()
    vi.mocked(setMessageFlags).mockResolvedValue(undefined)
    searchResults = [
      { folder: 'Archive', uidValidity: 4, message: unread(17) },
      { folder: 'INBOX', uidValidity: 7, message: unread(18) },
    ]
  })

  it("the pane gets the open row's uidValidity and auto-read sends it", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open INBOX message 18' }))

    await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 18, ['\\Seen'], [], 7))
    expect(screen.getByRole('article', { name: 'Message 18' })).toHaveAttribute('data-uid-validity', '7')

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
    expect(screen.getByRole('article', { name: 'Message 17' })).toHaveAttribute('data-uid-validity', '4')
  })

  it('a 409 on auto-read reloads the list once', async () => {
    vi.mocked(setMessageFlags).mockRejectedValue(
      new ApiError({ status: 409, code: 'uid_validity_changed', message: 'folder changed; reload' }),
    )
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

      await waitFor(() => expect(listReloads).toBe(1))
      await act(async () => {})
      expect(listReloads).toBe(1)
      expect(setMessageFlags).toHaveBeenCalledTimes(1)
    } finally {
      warn.mockRestore()
    }
  })

  it("the pane's uid_validity_changed reloads the list once", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Stale' }))

    expect(listReloads).toBe(1)
    expect(staleFolders).toEqual([undefined])
  })

  it("a refused pane Undo names the destination folder to the list", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Stale undo' }))

    expect(staleFolders).toEqual(['Archive'])
  })

  it("the pane's Undo puts the row back through the list", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Undone' }))

    expect(restoredRows).toEqual([['Archive', 17, 900, 7, undefined]])
  })
})

describe('App one pane below 1024', () => {
  /** The router's state in the current history entry. */
  const paneState = () => (window.history.state as { usr?: unknown } | null)?.usr ?? null
  const listPane = (folder = 'INBOX') => screen.getByRole('list', { name: `List ${folder}` }).closest('section')
  const readingPane = () => screen.getByRole('article').closest('[data-reading-area]')

  it("desktop shows the list and the pane side by side; the message's URL is pushed", async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const before = window.history.length

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).not.toHaveAttribute('inert')
    expect(readingPane()).not.toHaveAttribute('inert')
    expect(window.history.length).toBe(before + 1)
    expect(currentUrl()).toBe('/mail/INBOX/1')
    expect(screen.queryByRole('button', { name: 'Header back' })).not.toBeInTheDocument()
  })

  it('opening a message shows only it and pushes one entry; opening another from it replaces the entry', async () => {
    media.setWidth(390)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const before = window.history.length

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(readingPane()).not.toHaveAttribute('inert')
    expect(window.history.length).toBe(before + 1)
    expect(currentUrl()).toBe('/mail/INBOX/1')
    expect(paneState()).toEqual({ listBelow: true })

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))

    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(window.history.length).toBe(before + 1)
    expect(currentUrl()).toBe('/mail/INBOX/2')
    expect(paneState()).toEqual({ listBelow: true })
  })

  it("Back and the browser's back return to the same list at the same scroll offset", async () => {
    media.setWidth(820)
    render(<App />)
    const list = await screen.findByRole('list', { name: 'List INBOX' })
    list.scrollTop = 120

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Header back' }))

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
    expect(screen.getByRole('list', { name: 'List INBOX' })).toBe(list)
    expect(list.scrollTop).toBe(120)
    expect(paneState()).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))
    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    act(() => window.history.back())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
    expect(screen.getByRole('list', { name: 'List INBOX' })).toBe(list)
    expect(list.scrollTop).toBe(120)
  })

  it('popping the message entry after crossing to desktop closes the open message', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    act(() => media.setWidth(1280))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()

    act(() => window.history.back())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
  })

  it('crossing 1024 keeps the open message: both panes above, the message alone below', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(listPane()).not.toHaveAttribute('inert')

    act(() => media.setWidth(820))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ listBelow: true })

    act(() => media.setWidth(1280))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).not.toHaveAttribute('inert')
    expect(readingPane()).not.toHaveAttribute('inert')

    act(() => media.setWidth(820))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
  })

  it('archive from the open message opens the next, one pane still, with Undo', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => pendingMove.resolve())

    await waitFor(() => expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument())
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ listBelow: true })
    expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('Undo after archiving from the open message opens it again, under its new UID', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => pendingMove.resolve())
    await screen.findByRole('article', { name: 'Message 2' })

    fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(currentUrl()).toBe('/mail/INBOX/900'))
  })

  it('Undo leaves alone a message opened since', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => pendingMove.resolve())
    await screen.findByRole('article', { name: 'Message 2' })
    fireEvent.click(screen.getByRole('button', { name: 'Open message 3' }))

    fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX/3')
  })

  it('archive with "back to the list" returns to the list with Undo', async () => {
    savePreferences({ afterMove: 'list' })
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => pendingMove.resolve())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
    expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('compose fills the content area below 1024 and keeps its draft across a resize', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
    expect(screen.queryByRole('separator', { name: 'Resize compose panel' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Full screen' })).not.toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ pane: 'compose', listBelow: true })
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    act(() => media.setWidth(1280))
    // A compose window on desktop, the same compose.
    expect(screen.getByRole('dialog', { name: 'Re: 1' })).toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')

    act(() => media.setWidth(390))
    expect(screen.queryByRole('dialog', { name: 'Re: 1' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')
    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
  })

  it("Close on an untouched draft closes without asking", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'New message' }))

    fireEvent.click(screen.getByRole('button', { name: 'Close' }))

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Message')).not.toBeInTheDocument()
  })

})

describe('App tablet, 768 to 1023', () => {
  const listPane = () => screen.getByRole('list', { name: 'List INBOX' }).closest('section')
  const mainPane = () => document.querySelector('[data-reading-area]')

  beforeEach(() => media.setWidth(820))

  it('keeps the rail, with no menu button, and the list fills the content area', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    expect(screen.getByRole('navigation', { name: 'Rail' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Menu' })).not.toBeInTheDocument()
    expect(listPane()).not.toHaveAttribute('inert')
    expect(mainPane()).toHaveAttribute('inert')
  })

  it('opening a message shows only the message, with Back, beside the rail', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(mainPane()).not.toHaveAttribute('inert')
    expect(listPane()).toHaveAttribute('inert')
    expect(screen.getByRole('button', { name: 'Header back' })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Rail' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Menu' })).not.toBeInTheDocument()
  })

  it('compose fills the content area, from the list and over an open message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'New message' }))

    expect(screen.getByLabelText('Message')).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(mainPane()).not.toHaveAttribute('inert')
    expect(screen.queryByRole('separator', { name: 'Resize compose panel' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByLabelText('Message')).not.toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
    expect(screen.queryByRole('separator', { name: 'Resize compose panel' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Full screen' })).not.toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
  })

  it('a phone gets the sheet and the menu button instead', async () => {
    media.setWidth(390)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    expect(screen.getByRole('navigation', { name: 'Sheet' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Menu' })).toBeInTheDocument()
  })
})

describe('App floating Compose', () => {
  const fab = () => screen.queryByRole('button', { name: 'Compose' })

  it('floats over the phone list and opens compose', async () => {
    media.setWidth(390)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    fireEvent.click(screen.getByRole('button', { name: 'Compose' }))

    expect(screen.getByLabelText('Message')).toBeInTheDocument()
    expect(fab()).not.toBeInTheDocument()
  })

  it('is gone while a message is open on a phone', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(fab()).not.toBeInTheDocument()
  })

  it.each([820, 1280])('is not shown at %i px, where the rail has Compose', async (width) => {
    media.setWidth(width)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    expect(fab()).not.toBeInTheDocument()
  })
})

describe('App auto-reply line', () => {
  it('Dismiss moves focus to Search mail', async () => {
    prefs.autoReply = { available: true, dates: true, on: true, ended: false, scheduled: false, subject: 'Away', body: 'Back', days: 7 }
    try {
      render(<App />)

      fireEvent.click(await screen.findByRole('button', { name: 'Dismiss auto-reply line' }))

      expect(listFocusSearch).toHaveBeenCalledTimes(1)
      expect(screen.queryByText('Auto-reply on')).not.toBeInTheDocument()
    } finally {
      prefs.autoReply = { available: false }
    }
  })
})

describe('App review follow-up', () => {
  const listPane = () => screen.getByRole('list', { name: 'List INBOX' }).closest('section')

  it('a ticked row in the list hides the open message’s actions; unticking brings them back', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    const article = screen.getByRole('article', { name: 'Message 1' })
    expect(within(article).getByRole('button', { name: 'Archive message' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Tick a row' }))
    expect(within(article).queryByRole('button', { name: 'Archive message' })).not.toBeInTheDocument()
    expect(within(article).getByRole('button', { name: 'Reply' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Untick all' }))
    expect(within(article).getByRole('button', { name: 'Archive message' })).toBeInTheDocument()
  })

  it('sizes the list column 384 px when no width is saved', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(listPane()?.parentElement).toHaveStyle({ gridTemplateColumns: '384px minmax(0, 1fr)' })
  })

  it('on a phone the Menu button stays with the list, not the open message', async () => {
    media.setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    const article = screen.getByRole('article', { name: 'Message 1' })
    expect(within(article).queryByRole('button', { name: 'Menu' })).not.toBeInTheDocument()
    expect(within(article).getByRole('button', { name: 'Header back' })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Menu' })).toHaveLength(1)
    expect(listPane()).toContainElement(screen.getByRole('button', { name: 'Menu' }))
  })
})

/** Saves `preferences` for the signed-in user, on the server and in this device's copy,
 * so they apply from the first render. */
function savePreferences(preferences: Record<string, unknown>) {
  // These tests cover the per-message reading pane: conversations are off.
  const saved = { conversations: false, ...preferences }
  prefs.saved = saved
  window.localStorage.setItem('imapio-preferences', JSON.stringify({ prefs: saved, pending: {}, owner: 'user-1' }))
}

/** A key pressed with focus on the page (nothing focused). */
function press(key: string, init: Partial<KeyboardEventInit> = {}) {
  fireEvent.keyDown(document.body, { key, ...init })
}

describe('App shortcuts', () => {
  const openArticle = () => screen.queryByRole('article')

  it('J with nothing open opens the first message and pushes its URL', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const before = window.history.length

    press('j')

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX/1')
    expect(window.history.length).toBe(before + 1)
  })

  it('K with nothing open does nothing', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('k')

    expect(openArticle()).not.toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('J and K move to the next and previous message in place of the URL', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    const before = window.history.length

    press('j')
    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX/2')
    press('j')
    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    // At the end J stays.
    press('j')
    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    press('k')
    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()

    expect(window.history.length).toBe(before)
    expect(currentUrl()).toBe('/mail/INBOX/2')
  })

  it('J held moves a highlight and opens once, after the key stops repeating', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    await screen.findByText('Body acct-1 1')
    vi.useFakeTimers()
    try {
      press('j')
      expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
      press('j', { repeat: true })
      press('j', { repeat: true })

      const highlighted = () =>
        screen.getAllByRole('listitem').filter((item) => item.hasAttribute('data-highlight')).map((item) => item.textContent)
      expect(highlighted()).toEqual(['Open message 3'])
      expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()

      act(() => {
        vi.advanceTimersByTime(149)
      })
      expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
      act(() => {
        vi.advanceTimersByTime(1)
      })
      expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
      expect(highlighted()).toEqual([])
      expect(currentUrl()).toBe('/mail/INBOX/3')
    } finally {
      vi.useRealTimers()
    }
    // One body per opening: 1, 2, 3 — the held key loaded nothing in between.
    await waitFor(() => expect(fetchBody.mock.calls.map((call) => call[2])).toEqual([1, 2, 3]))
  })

  it('C opens a new message with the cursor in To', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('c')

    expect(screen.getByLabelText('To')).toHaveFocus()
    expect(screen.getByLabelText('Subject')).toHaveValue('')
  })

  it('R A F act through the open message, and do nothing with none open', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    press('r')
    press('a')
    press('f')
    expect(viewHandle.reply).not.toHaveBeenCalled()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    press('r')
    press('a')
    press('f')

    expect(viewHandle.reply).toHaveBeenCalledTimes(1)
    expect(viewHandle.replyAll).toHaveBeenCalledTimes(1)
    expect(viewHandle.forward).toHaveBeenCalledTimes(1)
  })

  it('E # U X act on the open message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

    press('e')
    press('#')
    press('u')
    press('x')

    expect(viewHandle.archive).toHaveBeenCalledTimes(1)
    expect(viewHandle.delete).toHaveBeenCalledTimes(1)
    // A read message is marked unread in the pane, which then goes back to the list.
    expect(viewHandle.markUnread).toHaveBeenCalledTimes(1)
    expect(listRowAction).not.toHaveBeenCalledWith('toggleRead', expect.anything())
    expect(listRowAction).toHaveBeenCalledWith('toggleSelect', { folder: 'INBOX', uid: 2 })
  })

  it('! acts on the open message, else the focused row', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('!', { shiftKey: true })
    expect(listRowAction).toHaveBeenCalledWith('spam', undefined)
    expect(viewHandle.spam).not.toHaveBeenCalled()

    listRowAction.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))
    press('!', { shiftKey: true })

    expect(viewHandle.spam).toHaveBeenCalledTimes(1)
    expect(listRowAction).not.toHaveBeenCalled()
  })

  it('U on an open read message marks it unread from the pane, not its row', async () => {
    listRowAction.mockReturnValue(true)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

    press('u')

    expect(viewHandle.markUnread).toHaveBeenCalledTimes(1)
    expect(listRowAction).not.toHaveBeenCalledWith('toggleRead', expect.anything())
  })

  it('E # U X with nothing open act on the focused row', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('e')
    press('#')
    press('u')
    press('x')

    expect(listRowAction.mock.calls.map(([action]) => action)).toEqual(['archive', 'delete', 'toggleRead', 'toggleSelect'])
    // No target: the list's focused row.
    expect(listRowAction.mock.calls.every(([, target]) => target === undefined)).toBe(true)
    expect(viewHandle.archive).not.toHaveBeenCalled()
  })

  it('/ focuses search; Shift + / opens the shortcuts list', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('/')
    expect(listFocusSearch).toHaveBeenCalledTimes(1)

    press('?', { code: 'Slash', shiftKey: true })
    expect(await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
    expect(listFocusSearch).toHaveBeenCalledTimes(1)
  })

  it('keys do nothing while the shortcuts list is open', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    press('?', { code: 'Slash', shiftKey: true })
    await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })

    press('j')
    press('c')

    expect(openArticle()).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
  })

  it('keys typed in compose stay in compose', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    press('c')

    fireEvent.keyDown(screen.getByLabelText('Message'), { key: 'j' })
    fireEvent.keyDown(screen.getByLabelText('Subject'), { key: 'e' })

    expect(openArticle()).not.toBeInTheDocument()
    expect(listRowAction).not.toHaveBeenCalled()
  })

  it('ignores keys with Ctrl, Meta or Alt', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('j', { ctrlKey: true })
    press('c', { metaKey: true })
    press('e', { altKey: true })

    expect(openArticle()).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
    expect(listRowAction).not.toHaveBeenCalled()
  })

  it('with shortcuts off single keys do nothing, and Esc still closes', async () => {
    savePreferences({ shortcuts: false })
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    for (const key of ['j', 'k', 'c', 'r', 'e', '#', 'u', 'x', 'z', '/']) press(key)
    press('?', { code: 'Slash', shiftKey: true })

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(listRowAction).not.toHaveBeenCalled()
    expect(listFocusSearch).not.toHaveBeenCalled()
    expect(viewHandle.reply).not.toHaveBeenCalled()

    press('Escape')
    await waitFor(() => expect(openArticle()).not.toBeInTheDocument())
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  describe('Escape', () => {
    it('closes the open message, back to the folder URL in its place', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      const length = window.history.length

      press('Escape')

      await waitFor(() => expect(openArticle()).not.toBeInTheDocument())
      expect(currentUrl()).toBe('/mail/INBOX')
      expect(window.history.length).toBe(length)
    })

    it('does nothing in the search field (it clears itself)', async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
      const field = document.createElement('input')
      document.body.append(field)
      try {
        fireEvent.keyDown(field, { key: 'Escape' })
        expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
      } finally {
        field.remove()
      }
    })
  })

  describe('Z and Undo', () => {
    it("Z runs the bottom message's Undo once", async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      press('z')
      press('z')

      expect(listUndo).toHaveBeenCalledTimes(1)
      expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    })

    it('Z after clicking Undo does nothing more', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

      press('z')

      expect(listUndo).toHaveBeenCalledTimes(1)
    })

    it('the Undo button shows the Z keycap on the mail screen', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      const undo = within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })
      expect(undo).toHaveAttribute('aria-keyshortcuts', 'z')
      expect(undo.querySelector('kbd')).toHaveClass('pointer-coarse:hidden')
    })

    it('no keycap and no Z with shortcuts off', async () => {
      savePreferences({ shortcuts: false })
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      const undo = within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })
      expect(undo.querySelector('kbd')).toBeNull()
      press('z')
      expect(listUndo).not.toHaveBeenCalled()
    })
  })
})

describe('App URLs', () => {
  it('/ goes to the active account’s INBOX', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('a folder URL opens that folder, name decoded', async () => {
    window.history.pushState({}, '', '/mail/Lists%2FNews')
    render(<App />)
    expect(await screen.findByRole('list', { name: 'List Lists/News' })).toBeInTheDocument()
  })

  it('choosing a folder pushes its URL, encoded', async () => {
    vi.mocked(useFolders).mockReturnValue({
      ...vi.mocked(useFolders)(''),
      data: [
        { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 },
        { name: 'Lists/News', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
      ],
    })
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const before = window.history.length

    fireEvent.click(screen.getByRole('button', { name: 'Folder Lists/News' }))

    expect(await screen.findByRole('list', { name: 'List Lists/News' })).toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/Lists%2FNews')
    expect(window.history.length).toBe(before + 1)
  })

  it('a message URL opens the folder with that message', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(2)], uidValidity: 7 })
    window.history.pushState({}, '', '/mail/INBOX/2')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 2' })).toBeInTheDocument()
    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
  })

  it('a message URL for a message not listed is looked up by UID', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(40)], uidValidity: 7 })
    window.history.pushState({}, '', '/mail/INBOX/40')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 40' })).toBeInTheDocument()
    expect(listMessagesByUid).toHaveBeenCalledWith('acct-1', 'INBOX', [40])
  })

  it('a message gone shows "Message not found" over the folder', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [], uidValidity: 7 })
    window.history.pushState({}, '', '/mail/INBOX/40')
    render(<App />)

    expect(await screen.findByText('Message not found')).toBeInTheDocument()
    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })

  it('a message this tab opened, now under another UIDVALIDITY, shows "Message not found"', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(40)], uidValidity: 7 })
    window.history.pushState({}, '', '/mail/INBOX/40')
    const first = render(<App />)
    expect(await screen.findByRole('article', { name: 'Message 40' })).toBeInTheDocument()
    first.unmount()

    // The server rebuilt the folder, and another message took UID 40. Same tab, reloaded.
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(40)], uidValidity: 99 })
    render(<App />)

    expect(await screen.findByText('Message not found')).toBeInTheDocument()
    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })

  it('a tab that never opened the message shows it under any UIDVALIDITY', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(40)], uidValidity: 99 })
    window.history.pushState({}, '', '/mail/INBOX/40')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 40' })).toHaveAttribute('data-uid-validity', '99')
  })

  it('a search URL keeps its query while a message opens and closes', async () => {
    window.history.pushState({}, '', '/mail/INBOX?q=hello')
    render(<App />)

    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(currentUrl()).toBe('/mail/INBOX/1?q=hello')

    press('Escape')
    await waitFor(() => expect(currentUrl()).toBe('/mail/INBOX?q=hello'))
  })

  it("Back pops an opened message; the pane's Next replaced it", async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(currentUrl()).toBe('/mail/INBOX/2')

    act(() => window.history.back())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('an old address whose first segment is not an account is read as a folder name', async () => {
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(5)], uidValidity: 7 })
    window.history.pushState({}, '', '/mail/acct-9/5')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 5' })).toHaveAttribute('data-folder', 'acct-9')
    expect(screen.getByRole('list', { name: 'List acct-9' })).toBeInTheDocument()
    expect(listMessagesByUid).toHaveBeenCalledWith('acct-1', 'acct-9', [5])
    expect(currentUrl()).toBe('/mail/acct-9/5')
  })

  it('a uid that is not a number shows the folder, and the address drops it', async () => {
    window.history.pushState({}, '', '/mail/INBOX/abc')
    render(<App />)

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    await waitFor(() => expect(currentUrl()).toBe('/mail/INBOX'))
  })

  it('a refetch of the accounts that fails keeps the mailbox open', async () => {
    window.history.pushState({}, '', '/mail/INBOX')
    const { rerender } = render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    vi.mocked(useAccounts).mockReturnValue({ data: null, error: new Error('boom'), loading: false, refetch: vi.fn() })
    rerender(<App />)

    expect(screen.getByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it("accounts that fail to load show the load error, not a blank screen", async () => {
    vi.mocked(useAccounts).mockReturnValue({ data: null, error: new Error('boom'), loading: false, refetch: vi.fn() })
    window.history.pushState({}, '', '/mail/INBOX')
    render(<App />)

    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load your accounts: boom")
  })
})

describe('App tab account', () => {
  // A session that keeps the tab's account the way the real one does: through per-tab and per-device
  // storage, so two tabs are two sessionStorages over one localStorage.
  let active: string | null = null
  const listeners = new Set<() => void>()
  const emit = () => listeners.forEach((listener) => listener())
  function subscribe(listener: () => void) {
    listeners.add(listener)
    return () => listeners.delete(listener)
  }
  const setActiveAccountId = vi.fn((id: string | null) => {
    if (id !== null) rememberAccount(id)
    active = id
    emit()
  })
  const adoptAccounts = (accountIds: string[], primaryId: string | null) => {
    if (active !== null && accountIds.includes(active)) return
    active = resolveAccount(accountIds, primaryId)
    if (active !== null) setTabAccount(active)
    emit()
  }
  const sessionBase = makeSession()
  function useTabSession(): SessionContextValue {
    const id = useSyncExternalStore(subscribe, () => active)
    return { ...sessionBase, activeAccountId: id, setActiveAccountId, adoptAccounts }
  }

  beforeEach(() => {
    active = null
    setActiveAccountId.mockClear()
    vi.mocked(useSession).mockImplementation(useTabSession)
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
    vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(12)], uidValidity: 7 })
  })

  it('a new address shows the tab account and stays as it is', async () => {
    setTabAccount('acct-1')
    window.history.pushState({}, '', '/mail/INBOX/12')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 12' })).toBeInTheDocument()
    expect(listMessagesByUid).toHaveBeenCalledWith('acct-1', 'INBOX', [12])
    expect(currentUrl()).toBe('/mail/INBOX/12')
  })

  it('an old address naming an account switches the tab to it and is rewritten', async () => {
    setTabAccount('acct-1')
    window.history.pushState({}, '', '/mail/acct-2/INBOX/12?v=9')
    render(<App />)

    expect(await screen.findByRole('article', { name: 'Message 12' })).toBeInTheDocument()
    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
    expect(listMessagesByUid).toHaveBeenCalledWith('acct-2', 'INBOX', [12])
    expect(listMessagesByUid).not.toHaveBeenCalledWith('acct-1', expect.anything(), expect.anything())
    expect(currentUrl()).toBe('/mail/INBOX/12')
    expect(window.sessionStorage.getItem('imapio-tab-account')).toBe('acct-2')
  })

  it('a folder name with a slash is one segment', async () => {
    setTabAccount('acct-1')
    window.history.pushState({}, '', '/mail/Work%2F2026')
    render(<App />)

    expect(await screen.findByRole('list', { name: 'List Work/2026' })).toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-1')
    expect(currentUrl()).toBe('/mail/Work%2F2026')
  })

  it('/mail opens the tab account INBOX', async () => {
    setTabAccount('acct-2')
    window.history.pushState({}, '', '/mail')
    render(<App />)

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(listAccountIds.at(-1)).toBe('acct-2')
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('two tabs keep their own accounts', async () => {
    // This tab shows acct-1; another tab switched to acct-2 since, which made it the device's last-used.
    setTabAccount('acct-1')
    window.localStorage.setItem('imapio-last-account', 'acct-2')
    window.history.pushState({}, '', '/mail/INBOX')
    const first = render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(listAccountIds.at(-1)).toBe('acct-1')
    first.unmount()

    // A new tab has no per-tab account of its own and starts at the device's last-used.
    window.sessionStorage.clear()
    active = null
    listAccountIds = []
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(listAccountIds.at(-1)).toBe('acct-2')
    expect(window.sessionStorage.getItem('imapio-tab-account')).toBe('acct-2')
  })

  it('a saved account that is no longer the person\'s falls through to the primary', async () => {
    setTabAccount('acct-9')
    window.localStorage.setItem('imapio-last-account', 'acct-8')
    window.history.pushState({}, '', '/mail/INBOX')
    render(<App />)

    await screen.findByRole('list', { name: 'List INBOX' })
    expect(listAccountIds.at(-1)).toBe('acct-1')
  })
})

describe('App options', () => {
  function unreadInbox() {
    vi.mocked(setMessageFlags).mockReset().mockResolvedValue(undefined)
    messages.forEach((message) => {
      message.flags = []
    })
  }

  afterEach(() => {
    vi.useRealTimers()
    messages.forEach((message) => {
      message.flags = ['\\Seen']
    })
  })

  describe('mark as read', () => {
    it('"open" marks it read when the body loads', async () => {
      unreadInbox()
      savePreferences({ markRead: 'open' })
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
      await waitFor(() => expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 1, ['\\Seen'], [], 7))
    })

    it('after a delay: marks it read only after that long open', async () => {
      unreadInbox()
      savePreferences({ markReadSeconds: 3 })
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      vi.useFakeTimers()

      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      await act(async () => {})
      act(() => {
        vi.advanceTimersByTime(2_999)
      })
      expect(setMessageFlags).not.toHaveBeenCalled()

      await act(async () => {
        vi.advanceTimersByTime(1)
      })
      expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 1, ['\\Seen'], [], 7)
    })

    it('after a delay: moving on before then marks nothing (skimming)', async () => {
      unreadInbox()
      savePreferences({ markRead: 'delay', markReadSeconds: 3 })
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      vi.useFakeTimers()

      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      await act(async () => {})
      act(() => {
        vi.advanceTimersByTime(2_000)
      })
      press('j')
      await act(async () => {})
      act(() => {
        vi.advanceTimersByTime(2_000)
      })
      expect(setMessageFlags).not.toHaveBeenCalled()

      await act(async () => {
        vi.advanceTimersByTime(1_000)
      })
      expect(setMessageFlags).toHaveBeenCalledTimes(1)
      expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 2, ['\\Seen'], [], 7)
    })

    it('after a delay: counts from when the body has loaded, not from opening', async () => {
      unreadInbox()
      savePreferences({ markRead: 'delay', markReadSeconds: 3 })
      let bodyArrives: (text: string) => void = () => {}
      fetchBody = vi.fn(
        () =>
          new Promise<string>((resolve) => {
            bodyArrives = resolve
          }),
      )
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      vi.useFakeTimers()

      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      await act(async () => {
        vi.advanceTimersByTime(10_000)
      })
      expect(setMessageFlags).not.toHaveBeenCalled()

      await act(async () => bodyArrives('Body'))
      act(() => {
        vi.advanceTimersByTime(2_999)
      })
      expect(setMessageFlags).not.toHaveBeenCalled()

      await act(async () => {
        vi.advanceTimersByTime(1)
      })
      expect(setMessageFlags).toHaveBeenCalledWith('acct-1', 'INBOX', 1, ['\\Seen'], [], 7)
    })

    it.each(['open', 'delay'] as const)('a body that fails marks nothing (%s)', async (markRead) => {
      unreadInbox()
      savePreferences({ markRead, markReadSeconds: 1 })
      fetchBody = vi.fn(() => Promise.reject(new Error('failed')))
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      vi.useFakeTimers()

      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      await act(async () => {
        vi.advanceTimersByTime(10_000)
      })

      expect(setMessageFlags).not.toHaveBeenCalled()
    })

    it('"manually" never marks it read', async () => {
      unreadInbox()
      savePreferences({ markRead: 'manual' })
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      vi.useFakeTimers()

      fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
      await act(async () => {
        vi.advanceTimersByTime(10_000)
      })

      expect(setMessageFlags).not.toHaveBeenCalled()
    })
  })

  describe('after archive or delete', () => {
    async function archiveOpenMessage2() {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))
      fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
      await act(async () => pendingMove.resolve())
    }

    it('"next" (default) opens the next message', async () => {
      await archiveOpenMessage2()
      expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX/3')
    })

    it('"previous" opens the one before', async () => {
      savePreferences({ afterMove: 'previous' })
      await archiveOpenMessage2()
      expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX/1')
    })

    it('"back to the list" closes the message', async () => {
      savePreferences({ afterMove: 'list' })
      await archiveOpenMessage2()
      await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
      expect(currentUrl()).toBe('/mail/INBOX')
    })
  })

  it('reading pane off shows one pane at a time on desktop, with Back', async () => {
    savePreferences({ readingPane: 'off' })
    render(<App />)
    const list = await screen.findByRole('list', { name: 'List INBOX' })
    expect(list.closest('section')).not.toHaveAttribute('inert')
    expect(screen.queryByRole('separator', { name: 'Resize message list' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(list.closest('section')).toHaveAttribute('inert')
    expect(list.closest('section')).toHaveClass('invisible')
    fireEvent.click(screen.getByRole('button', { name: 'Header back' }))
    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(list.closest('section')).not.toHaveAttribute('inert')
  })

  it('reading pane right (default) shows both on desktop', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(screen.getByRole('list', { name: 'List INBOX' }).closest('section')).not.toHaveAttribute('inert')
    expect(screen.queryByRole('button', { name: 'Header back' })).not.toBeInTheDocument()
  })

  describe('start in', () => {
    const remember = (folder: string) =>
      window.localStorage.setItem('imapio-last-folder', JSON.stringify({ 'acct-1': folder }))

    it('"last folder" opens the folder last opened on this device', async () => {
      savePreferences({ startFolder: 'last' })
      remember('Work')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List Work' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/Work')
    })

    it('"last folder" falls back to INBOX when that folder is gone', async () => {
      savePreferences({ startFolder: 'last' })
      remember('Old')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    })

    it('"Inbox" (default) ignores the remembered folder', async () => {
      remember('Work')
      render(<App />)
      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    })

    it('the folder opened is remembered on this device', async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Folder Work' }))
      await screen.findByRole('list', { name: 'List Work' })

      expect(JSON.parse(window.localStorage.getItem('imapio-last-folder') ?? '{}')).toEqual({ 'acct-1': 'Work' })
    })
  })
})

describe('App review follow-up', () => {
  describe('J and K before the rows arrive', () => {
    it.each(['loading', 'stale'] as const)(
      'J pressed while a new folder is %s waits and opens its first message once',
      async (mode) => {
        slowFolders.set('Work', mode)
        render(<App />)
        await screen.findByRole('list', { name: 'List INBOX' })
        fireEvent.click(screen.getByRole('button', { name: 'Folder Work' }))
        await screen.findByRole('list', { name: 'List Work' })

        press('j')

        expect(screen.queryByRole('article')).not.toBeInTheDocument()
        expect(currentUrl()).toBe('/mail/Work')

        fireEvent.click(screen.getByRole('button', { name: 'Rows arrive' }))

        const article = await screen.findByRole('article', { name: 'Message 1' })
        expect(article).toHaveAttribute('data-folder', 'Work')
        expect(currentUrl()).toBe('/mail/Work/1')
      },
    )

    it('a held J (key repeat) while loading is not kept', async () => {
      slowFolders.set('Work', 'loading')
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Folder Work' }))
      await screen.findByRole('list', { name: 'List Work' })

      press('j', { repeat: true })
      fireEvent.click(screen.getByRole('button', { name: 'Rows arrive' }))

      await act(async () => {})
      expect(screen.queryByRole('article')).not.toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/Work')
    })

    it('a J kept for one folder is dropped when another folder is chosen', async () => {
      slowFolders.set('Work', 'loading')
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Folder Work' }))
      await screen.findByRole('list', { name: 'List Work' })

      press('j')
      fireEvent.click(screen.getByRole('button', { name: 'Folder INBOX' }))
      await screen.findByRole('list', { name: 'List INBOX' })

      await act(async () => {})
      expect(screen.queryByRole('article')).not.toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX')
    })
  })

  describe('focus after compose', () => {
    async function composeFrom(name: string) {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      if (name === 'Reply') {
        fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
        await screen.findByText('Body acct-1 1')
      }
      const origin = screen.getByRole('button', { name })
      origin.focus()
      fireEvent.click(origin)
      // Typing in compose: focus is in it, away from where compose was opened.
      const body = await screen.findByLabelText('Message')
      body.focus()
      expect(origin).not.toHaveFocus()
      return origin
    }

    it('Close returns focus there too', async () => {
      const origin = await composeFrom('New message')

      fireEvent.click(screen.getByRole('button', { name: 'Close' }))

      await waitFor(() => expect(screen.queryByLabelText('Message')).not.toBeInTheDocument())
      await waitFor(() => expect(origin).toHaveFocus())
    })

    it('Send returns focus there too', async () => {
      const sent: SendMessageResponse = {
        accepted: ['bob@example.com'],
        rejected: {},
        messageId: '<1@example.com>',
        sentCopy: 'saved',
        draftRemoved: null,
      }
      vi.mocked(useSendMessage).mockImplementation(function useFakeSend() {
        const [result, setResult] = useState<SendMessageResponse | null>(null)
        return {
          status: result === null ? 'idle' : 'sent',
          result,
          error: null,
          send: async () => setResult(sent),
          reset: () => setResult(null),
        }
      })
      const origin = await composeFrom('Reply')

      fireEvent.click(screen.getByRole('button', { name: 'Send' }))

      await waitFor(() => expect(screen.queryByLabelText('Message')).not.toBeInTheDocument())
      await waitFor(() => expect(origin).toHaveFocus())
    })

  })

  describe('Back to Mail returns to the last mail URL', () => {
    const LAST = 'imapio-last-mail-url'
    const remember = (userId: string, path: string) =>
      window.sessionStorage.setItem(LAST, JSON.stringify({ userId, path }))

    it('remembers the mail URL shown, per user, in this tab', async () => {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

      await waitFor(() =>
        expect(JSON.parse(window.sessionStorage.getItem(LAST) ?? 'null')).toEqual({
          userId: 'user-1',
          path: '/mail/INBOX/2',
        }),
      )
    })

    it('/ opens the remembered URL, message and search included', async () => {
      vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(2)], uidValidity: 7 })
      remember('user-1', '/mail/Work/2?q=hello')
      render(<App />)

      expect(await screen.findByRole('article', { name: 'Message 2' })).toHaveAttribute('data-folder', 'Work')
      expect(currentUrl()).toBe('/mail/Work/2?q=hello')
    })

    it("/ ignores another user's URL", async () => {
      remember('user-2', '/mail/Work')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX')
    })

    it('/ opens a URL remembered in the old form, in the new form', async () => {
      vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(3)], uidValidity: 7 })
      remember('user-1', '/mail/acct-1/Work/3?v=7')
      render(<App />)

      expect(await screen.findByRole('article', { name: 'Message 3' })).toHaveAttribute('data-folder', 'Work')
      await waitFor(() => expect(currentUrl()).toBe('/mail/Work/3'))
    })

    it("/ ignores an old-form URL whose account is gone", async () => {
      remember('user-1', '/mail/acct-9/Work/3')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX')
    })

    it('/ ignores a stored path that is not a mail URL', async () => {
      remember('user-1', '/settings/reading')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX')
    })

    it('leaving the mail screen and coming back by / reopens the message', async () => {
      vi.mocked(listMessagesByUid).mockReset().mockResolvedValue({ messages: [makeMessage(3)], uidValidity: 7 })
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Folder Work' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Open message 3' }))
      expect(currentUrl()).toBe('/mail/Work/3')

      // Signed in, /login goes back to /, which returns here.
      fireEvent.click(screen.getByRole('link', { name: 'Go to login' }))

      await waitFor(() => expect(currentUrl()).toBe('/mail/Work/3'))
      expect(await screen.findByRole('article', { name: 'Message 3' })).toHaveAttribute('data-folder', 'Work')
    })
  })

  describe('redirects', () => {
    it('/login while signed in goes to a returnTo on this site', async () => {
      window.history.pushState({}, '', `/login?returnTo=${encodeURIComponent('/mail/Work')}`)
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List Work' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/Work')
    })

    it.each(['//example.com/mail', '/\\example.com/mail', 'https://example.com/', 'mail/Work'])(
      '/login while signed in ignores the returnTo %s',
      async (returnTo) => {
        window.history.pushState({}, '', `/login?returnTo=${encodeURIComponent(returnTo)}`)
        render(<App />)

        expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
        expect(currentUrl()).toBe('/mail/INBOX')
      },
    )

    it('/login while signed out shows sign-in', async () => {
      vi.mocked(useSession).mockReturnValue({ ...makeSession(), session: { status: 'unauthenticated' } })
      window.history.pushState({}, '', '/login?returnTo=%2Fmail%2FWork')
      render(<App />)

      expect(await screen.findByLabelText(/password/i)).toBeInTheDocument()
      expect(window.location.pathname).toBe('/login')
    })

    it('/mail goes to /, the mail screen', async () => {
      window.history.pushState({}, '', '/mail')
      render(<App />)

      expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
      expect(currentUrl()).toBe('/mail/INBOX')
    })
  })
})

describe('App compose tiles', () => {
  async function openNew(subject: string) {
    fireEvent.click(screen.getByRole('button', { name: 'New message' }))
    const subjects = screen.getAllByLabelText('Subject')
    fireEvent.change(subjects[subjects.length - 1], { target: { value: subject } })
    return screen.getByRole('dialog', { name: subject })
  }

  it('opens up to three composes; a fourth is refused with a notice', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    await openNew('One')
    await openNew('Two')
    await openNew('Three')
    fireEvent.click(screen.getByRole('button', { name: 'New message' }))

    expect(screen.getAllByRole('dialog')).toHaveLength(3)
    expect(screen.getAllByLabelText('Subject').map((field) => (field as HTMLInputElement).value)).toEqual([
      'One',
      'Two',
      'Three',
    ])
    expect(await screen.findByText('Close a draft to open another')).toBeInTheDocument()
  })

  it('each compose is a non-modal dialog named by its subject', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    const pane = await openNew('Plan')

    expect(pane).toHaveAttribute('aria-modal', 'false')
    // The list beside it stays usable.
    expect(screen.getByRole('button', { name: 'Open message 1' })).not.toHaveAttribute('inert')
  })

  it('Esc minimises a compose to a bar; the bar restores it', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    await openNew('Plan')

    fireEvent.keyDown(screen.getByLabelText('Subject'), { key: 'Escape' })

    expect(screen.queryByRole('dialog', { name: 'Plan' })).not.toBeInTheDocument()
    // Still mounted, with what was typed.
    expect(screen.getByDisplayValue('Plan')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /^Plan/ }))

    expect(screen.getByRole('dialog', { name: 'Plan' })).toBeInTheDocument()
    expect(screen.getByLabelText('Subject')).toHaveValue('Plan')
  })

  it('Minimise and Close are on the title bar', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const pane = await openNew('Plan')

    fireEvent.click(within(pane).getByRole('button', { name: 'Minimise' }))
    expect(screen.queryByRole('dialog', { name: 'Plan' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Close Plan' }))
    await waitFor(() => expect(screen.queryByDisplayValue('Plan')).not.toBeInTheDocument())
  })

  it('Full size toggles to Exit full size', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    const pane = await openNew('Plan')

    fireEvent.click(within(pane).getByRole('button', { name: 'Full size' }))

    expect(within(pane).getByRole('button', { name: 'Exit full size' })).toBeInTheDocument()
  })

  it('Ctrl+Enter sends', async () => {
    const send = vi.fn()
    vi.mocked(useSendMessage).mockReturnValue({ status: 'idle', result: null, error: null, send, reset: vi.fn() })
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    await openNew('Plan')
    fireEvent.change(screen.getByLabelText('To'), { target: { value: 'bob@example.org' } })

    fireEvent.keyDown(screen.getByLabelText('Subject'), { key: 'Enter', ctrlKey: true })

    await waitFor(() => expect(send).toHaveBeenCalledTimes(1))
    expect(send.mock.calls[0][0]).toMatchObject({ subject: 'Plan', to: ['bob@example.org'] })
  })
})

describe('App conversations', () => {
  const folder = (name: string, attributes: string[] = []): Folder => ({
    name,
    delimiter: '/',
    attributes,
    uidValidity: 1,
    exists: 2,
    unseen: 0,
    uidNext: 1,
  })

  beforeEach(() => {
    savePreferences({ composeFormat: 'plain', conversations: true })
    vi.mocked(useFolders).mockReturnValue({
      data: [
        folder('INBOX'),
        folder('Archive', ['\\Archive']),
        folder('Drafts', ['\\Drafts']),
        folder('Trash', ['\\Trash']),
        folder('Junk', ['\\Junk']),
      ],
      specialFolders: { trash: 'Trash', archive: 'Archive' },
      error: null,
      loading: false,
      refetch: vi.fn(),
      setFolderCounts: vi.fn(),
      subscriptionKnown: true,
    })
  })

  it('on: the folder lists conversations and a row opens its conversation', async () => {
    render(<App />)
    const list = await screen.findByRole('list', { name: 'List INBOX' })
    expect(list).toHaveAttribute('data-conversations', 'on')

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))

    expect(await screen.findByRole('article', { name: 'Conversation 1' })).toHaveAttribute('data-folder', 'INBOX')
    expect(screen.queryByRole('article', { name: 'Message 1' })).not.toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX/1')
  })

  it('off: the old list and the single-message pane', async () => {
    savePreferences({ composeFormat: 'plain', conversations: false })
    render(<App />)
    const list = await screen.findByRole('list', { name: 'List INBOX' })
    expect(list).toHaveAttribute('data-conversations', 'off')

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))

    expect(await screen.findByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Conversation 1' })).not.toBeInTheDocument()
  })

  it.each(['Drafts', 'Trash', 'Junk'])('%s stays one row and one pane per message', async (name) => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    fireEvent.click(screen.getByRole('button', { name: `Folder ${name}` }))

    const list = await screen.findByRole('list', { name: `List ${name}` })
    expect(list).toHaveAttribute('data-conversations', 'off')
    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    expect(await screen.findByRole('article', { name: 'Message 1' })).toHaveAttribute('data-folder', name)
  })

  it('Archive lists conversations too', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    fireEvent.click(screen.getByRole('button', { name: 'Folder Archive' }))
    expect(await screen.findByRole('list', { name: 'List Archive' })).toHaveAttribute('data-conversations', 'on')
  })

  it('a search result opens its conversation, in its own folder; a Trash result opens alone', async () => {
    window.history.pushState({}, '', '/mail/INBOX?q=hit&scope=all')
    searchResults = [
      { folder: 'Archive', uidValidity: 4, message: makeMessage(17) },
      { folder: 'Trash', uidValidity: 5, message: makeMessage(18) },
    ]
    render(<App />)

    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))
    expect(await screen.findByRole('article', { name: 'Conversation 17' })).toHaveAttribute('data-folder', 'Archive')

    fireEvent.click(screen.getByRole('button', { name: 'Open Trash message 18' }))
    expect(await screen.findByRole('article', { name: 'Message 18' })).toHaveAttribute('data-folder', 'Trash')
  })

  it('Close closes the conversation, back to the folder URL', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    await screen.findByRole('article', { name: 'Conversation 1' })

    fireEvent.click(screen.getByRole('button', { name: 'Close conversation' }))

    await waitFor(() => expect(screen.queryByRole('article', { name: 'Conversation 1' })).not.toBeInTheDocument())
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('Esc closes the conversation', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    await screen.findByRole('article', { name: 'Conversation 1' })

    press('Escape')

    await waitFor(() => expect(screen.queryByRole('article', { name: 'Conversation 1' })).not.toBeInTheDocument())
    expect(currentUrl()).toBe('/mail/INBOX')
  })
})

describe('App message tiles', () => {
  // jsdom lays nothing out; the reading area measures once (there's no ResizeObserver), so
  // giving it a size is enough for the tiles to be laid out in it.
  const AREA = { width: 1000, height: 800 }
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.hasAttribute('data-reading-area') ? new DOMRect(0, 0, AREA.width, AREA.height) : new DOMRect()
    })
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  const row = (subject: string) => screen.getByRole('button', { name: `Open ${subject}` }).closest('li') as HTMLElement
  const slotOf = (uid: number) => screen.getByRole('article', { name: `Message ${uid}` }).parentElement as HTMLElement

  /** A drag event over the right side of the reading area. jsdom has no DragEvent, so the
   * event is a plain Event and the pointer's place is set on it by hand. */
  function dragEventAt(type: 'dragOver' | 'drop', target: HTMLElement, dataTransfer: object) {
    const event = createEvent[type](target, { dataTransfer })
    Object.defineProperties(event, { clientX: { value: 900 }, clientY: { value: 400 } })
    return event
  }

  /** Drags the row for `subject` onto the reading area and lets go, as the browser would:
   * dragstart on the row, then dragover and drop on the surface that takes row drags. */
  function dropRow(subject: string) {
    const dataTransfer = { types: [MESSAGES_DRAG_TYPE], dropEffect: 'none' }
    fireEvent.dragStart(row(subject), { dataTransfer })
    // It has no role or name (it's only a drag target, hidden from screen readers), so it's
    // found by what sets it apart: the layer above every tile.
    const layer = document.querySelector<HTMLElement>('[data-reading-area] > [style*="z-index: 2100"]')
    if (layer === null) throw new Error('no drop layer while dragging a row')
    fireEvent(layer, dragEventAt('dragOver', layer, dataTransfer))
    fireEvent(layer, dragEventAt('drop', layer, dataTransfer))
    fireEvent.dragEnd(row(subject), { dataTransfer })
  }

  async function openFirst() {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    await screen.findByText('Body acct-1 1')
  }

  it('a row dropped on the reading area opens beside the open message', async () => {
    await openFirst()

    dropRow('message 2')

    expect(await screen.findByText('Body acct-1 2')).toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    const first = slotOf(1).style
    const second = slotOf(2).style
    // Dropped on the right side: beside the first, same top and height, after it.
    expect(first.position).toBe('absolute')
    expect(second.position).toBe('absolute')
    expect(second.top).toBe(first.top)
    expect(second.height).toBe(first.height)
    expect(parseFloat(second.left)).toBeGreaterThan(parseFloat(first.left) + parseFloat(first.width))
    // The address still names the message opened first.
    expect(currentUrl()).toBe('/mail/INBOX/1')
  })

  it('at four tiles, counting composes, a drop is refused with a notice', async () => {
    await openFirst()
    dropRow('message 2')
    await screen.findByText('Body acct-1 2')
    fireEvent.click(screen.getByRole('button', { name: 'New message' }))
    fireEvent.click(screen.getByRole('button', { name: 'New message' }))
    await waitFor(() => expect(screen.getAllByLabelText('Subject')).toHaveLength(2))

    dropRow('message 3')

    expect(await screen.findByText('Close a tile first')).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Message 3' })).not.toBeInTheDocument()
  })

  it('focusing a dropped tile puts its message in the address', async () => {
    await openFirst()
    dropRow('message 2')
    await screen.findByText('Body acct-1 2')

    act(() => within(screen.getByRole('article', { name: 'Message 2' })).getByRole('button', { name: 'Reply' }).focus())

    await waitFor(() => expect(currentUrl()).toBe('/mail/INBOX/2'))
    // Both stay open where they were.
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument()
  })

  it('closing a tile gives its space to the tile beside it', async () => {
    await openFirst()
    dropRow('message 2')
    await screen.findByText('Body acct-1 2')
    dropRow('message 3')
    await screen.findByText('Body acct-1 3')
    // Three tiles: the third was dropped on the second's right side and split its space.
    const shared = parseFloat(slotOf(3).style.width)
    expect(shared).toBeLessThan(parseFloat(slotOf(1).style.width))

    // A real press: it reaches the tile (making it the one in use) before its Back closes it.
    await userEvent.click(within(screen.getByRole('article', { name: 'Message 2' })).getByRole('button', { name: 'Back' }))

    await waitFor(() => expect(screen.queryByRole('article', { name: 'Message 2' })).not.toBeInTheDocument())
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    // The third takes all of the second's half back.
    await waitFor(() => expect(parseFloat(slotOf(3).style.width)).toBe(parseFloat(slotOf(1).style.width)))
    expect(parseFloat(slotOf(3).style.width)).toBeGreaterThan(shared)
  })
})
