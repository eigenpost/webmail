/** App: search results, uidValidity, one pane and tablet widths, floating Compose, the auto-reply line. */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { MessageSummary } from '@eigenpost/api/types'
import { ApiError } from '@/lib/api'
import { useFolders } from '@/hooks/use-folders'
import { useLiveFolder } from '@/hooks/use-live-folder'
import { setMessageFlags } from '@/lib/api'
import { fakes, makeMessage, prefs } from './App.test-state'
import { currentUrl, savePreferences, setUpApp, setWidth, tearDownApp } from './App.test-utils'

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
    fakes.searchResults = [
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
    expect(fakes.fetchBody).toHaveBeenCalledWith('acct-1', 'Archive', 17)
    expect(fakes.fetchBody).not.toHaveBeenCalledWith('acct-1', 'INBOX', 17)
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
    await act(async () => fakes.pendingMove.resolve())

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
    await waitFor(() => expect(fakes.fetchBody).toHaveBeenCalledWith('acct-1', 'INBOX', 17))
  })

  it('a 404 body marks the pane gone and sends no flag request', async () => {
    fakes.fetchBody.mockImplementation((accountId: string, folder: string, uid: number) =>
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
    fakes.searchResults = [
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

      await waitFor(() => expect(fakes.listReloads).toBe(1))
      await act(async () => {})
      expect(fakes.listReloads).toBe(1)
      expect(setMessageFlags).toHaveBeenCalledTimes(1)
    } finally {
      warn.mockRestore()
    }
  })

  it("the pane's uid_validity_changed reloads the list once", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Stale' }))

    expect(fakes.listReloads).toBe(1)
    expect(fakes.staleFolders).toEqual([undefined])
  })

  it("a refused pane Undo names the destination folder to the list", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Stale undo' }))

    expect(fakes.staleFolders).toEqual(['Archive'])
  })

  it("the pane's Undo puts the row back through the list", async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open Archive message 17' }))

    fireEvent.click(screen.getByRole('button', { name: 'Undone' }))

    expect(fakes.restoredRows).toEqual([['Archive', 17, 900, 7, undefined]])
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
    setWidth(390)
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
    setWidth(820)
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
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    act(() => setWidth(1280))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()

    act(() => window.history.back())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
  })

  it('crossing 1024 keeps the open message: both panes above, the message alone below', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    expect(listPane()).not.toHaveAttribute('inert')

    act(() => setWidth(820))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ listBelow: true })

    act(() => setWidth(1280))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).not.toHaveAttribute('inert')
    expect(readingPane()).not.toHaveAttribute('inert')

    act(() => setWidth(820))
    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
  })

  it('archive from the open message opens the next, one pane still, with Undo', async () => {
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => fakes.pendingMove.resolve())

    await waitFor(() => expect(screen.getByRole('article', { name: 'Message 2' })).toBeInTheDocument())
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ listBelow: true })
    expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('Undo after archiving from the open message opens it again, under its new UID', async () => {
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => fakes.pendingMove.resolve())
    await screen.findByRole('article', { name: 'Message 2' })

    fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(currentUrl()).toBe('/mail/INBOX/900'))
  })

  it('Undo leaves alone a message opened since', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => fakes.pendingMove.resolve())
    await screen.findByRole('article', { name: 'Message 2' })
    fireEvent.click(screen.getByRole('button', { name: 'Open message 3' }))

    fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

    expect(screen.getByRole('article', { name: 'Message 3' })).toBeInTheDocument()
    expect(currentUrl()).toBe('/mail/INBOX/3')
  })

  it('archive with "back to the list" returns to the list with Undo', async () => {
    savePreferences({ afterMove: 'list' })
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    fireEvent.click(screen.getByRole('button', { name: 'Archive message' }))
    await act(async () => fakes.pendingMove.resolve())

    await waitFor(() => expect(screen.queryByRole('article')).not.toBeInTheDocument())
    expect(listPane()).not.toHaveAttribute('inert')
    expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('compose fills the content area below 1024 and keeps its draft across a resize', async () => {
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))
    fireEvent.click(screen.getByRole('button', { name: 'Reply' }))

    expect(screen.getByLabelText('Subject')).toHaveValue('Re: 1')
    expect(screen.queryByRole('separator', { name: 'Resize compose panel' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Full screen' })).not.toBeInTheDocument()
    expect(listPane()).toHaveAttribute('inert')
    expect(paneState()).toEqual({ pane: 'compose', listBelow: true })
    fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'typed text' } })

    act(() => setWidth(1280))
    // A compose window on desktop, the same compose.
    expect(screen.getByRole('dialog', { name: 'Re: 1' })).toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toHaveValue('typed text')

    act(() => setWidth(390))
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

  beforeEach(() => setWidth(820))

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
    setWidth(390)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    expect(screen.getByRole('navigation', { name: 'Sheet' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Menu' })).toBeInTheDocument()
  })
})

describe('App floating Compose', () => {
  const fab = () => screen.queryByRole('button', { name: 'Compose' })

  it('floats over the phone list and opens compose', async () => {
    setWidth(390)
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    fireEvent.click(screen.getByRole('button', { name: 'Compose' }))

    expect(screen.getByLabelText('Message')).toBeInTheDocument()
    expect(fab()).not.toBeInTheDocument()
  })

  it('is gone while a message is open on a phone', async () => {
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    expect(screen.getByRole('article', { name: 'Message 1' })).toBeInTheDocument()
    expect(fab()).not.toBeInTheDocument()
  })

  it.each([820, 1280])('is not shown at %i px, where the rail has Compose', async (width) => {
    setWidth(width)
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

      expect(fakes.listFocusSearch).toHaveBeenCalledTimes(1)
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
    setWidth(390)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 1' }))

    const article = screen.getByRole('article', { name: 'Message 1' })
    expect(within(article).queryByRole('button', { name: 'Menu' })).not.toBeInTheDocument()
    expect(within(article).getByRole('button', { name: 'Header back' })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Menu' })).toHaveLength(1)
    expect(listPane()).toContainElement(screen.getByRole('button', { name: 'Menu' }))
  })
})
