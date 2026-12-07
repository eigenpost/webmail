/** App: the connection banner, compose guard, account addresses, reading-pane actions and account switch. */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useSyncExternalStore, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { SessionContextValue } from '@/context/session-context'
import type { Folder } from '@eigenpost/api/types'
import { ApiError, authorizedFetch } from '@/lib/api'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'
import { setMessageFlags } from '@/lib/api'
import { useAccounts } from '@/hooks/use-accounts'
import { fakes, messages } from './App.test-state'
import {
  currentUrl,
  makeSession,
  openReplyToFirstMessage,
  savePreferences,
  setUpApp,
  setWidth,
  tearDownApp,
} from './App.test-utils'

vi.mock('@/context/session-context', async () => {
  const actual = await vi.importActual<typeof import('@/context/session-context')>('@/context/session-context')
  return { ...actual, SessionProvider: ({ children }: { children: ReactNode }) => children }
})
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
// The shared sign-in screens and route guard read the same stubbed session.
vi.mock('@eigenpost/session/use-session', async () => ({ useSession: (await import('@/hooks/use-session')).useSession }))
vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-folders', () => ({ useFolders: vi.fn() }))
vi.mock('@/hooks/use-live-folder', () => ({ useLiveFolder: vi.fn() }))
vi.mock('@/hooks/use-send-message', () => ({ useSendMessage: vi.fn() }))
vi.mock('@/hooks/use-signatures', () => ({ useSignatures: () => ({ data: [], error: null, refetch: () => {} }) }))
// The client itself, so the shared sign-in screen's requests are stubbed too.
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  const { prefs } = await import('./App.test-state')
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
    // The calendars load for the signed-in app; these accounts have no calendar server.
    listCalendars: () => Promise.resolve({ available: false, reason: 'no_calendar_server' }),
    listEvents: () => Promise.resolve([]),
    listCalendarLinks: () => Promise.resolve([]),
    listCalendarSubscriptions: () => Promise.resolve([]),
    // The sign-in screen asks which providers are on: none here.
    getAuthOptions: () => Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [] }),
  }
})

// The sidebar, list and reading pane are stood in for by the fakes in App.test-fakes.tsx.
vi.mock('@/components/app-sidebar', async () => ({ AppSidebar: (await import('./App.test-fakes')).FakeSidebar }))
vi.mock('@/components/message-list', async () => ({ MessageList: (await import('./App.test-fakes')).FakeMessageList }))
vi.mock('@/components/message-view', async () => ({ MessageView: (await import('./App.test-fakes')).FakeMessageView }))
vi.mock('@/components/conversation-view', async () => ({
  ConversationView: (await import('./App.test-fakes')).FakeConversationView,
}))

beforeEach(setUpApp)
afterEach(tearDownApp)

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

  it('keeps "Server not responding" for Eigenpost after leaving the mailbox', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Mark Eigenpost down' }))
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
      expect(fakes.failedListReloads).toBe(0)

      act(() => liveHandlers()?.onServer?.(true))
      expect(refetch).toHaveBeenCalledTimes(1)
      expect(fakes.failedListReloads).toBe(1)

      // Staying up (another ok) does nothing more.
      act(() => liveHandlers()?.onServer?.(true))
      expect(refetch).toHaveBeenCalledTimes(1)
      expect(fakes.failedListReloads).toBe(1)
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

    await act(async () => fakes.pendingMove.resolve())

    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open message 1' })).not.toBeInTheDocument()
  })

  it('a live removal before the response still moves to the next message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    const handlers = vi.mocked(useLiveFolder).mock.lastCall?.[2]
    act(() => handlers?.onRemoved?.([1]))
    await act(async () => fakes.pendingMove.resolve())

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
    expect(fakes.listAccountIds.at(-1)).toBe('acct-2')
    expect(screen.queryByRole('list', { name: 'List Work' })).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    expect(vi.mocked(useLiveFolder).mock.lastCall?.slice(0, 2)).toEqual(['acct-2', 'INBOX'])
  })

  it("a late body response for A does not render after the switch", async () => {
    let resolveA: (body: string) => void = () => {}
    fakes.fetchBody.mockImplementation((accountId: string, _folder: string, uid: number) =>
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
    expect(fakes.listAccountIds.at(-1)).toBe('acct-2')
    expect(screen.queryByText('Server not responding')).not.toBeInTheDocument()
  })

  it("after switching to B, a 502 for A does nothing and one for B shows the banner", async () => {
    vi.stubGlobal('fetch', vi.fn())
    try {
      render(<App />)
      fireEvent.click(await screen.findByRole('button', { name: 'Switch to acct-2' }))
      await waitFor(() => expect(fakes.listAccountIds.at(-1)).toBe('acct-2'))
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
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    const routerState = () => (window.history.state as { usr?: unknown } | null)?.usr ?? null
    expect(currentUrl()).toBe('/mail/INBOX/1')

    fireEvent.click(screen.getByRole('button', { name: 'Switch to acct-2' }))

    await waitFor(() => expect(fakes.listAccountIds.at(-1)).toBe('acct-2'))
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
