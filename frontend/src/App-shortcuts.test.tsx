/** App: keyboard shortcuts, URLs and the tab's account. */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useSyncExternalStore, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { SessionContextValue } from '@/context/session-context'
import { rememberAccount, resolveAccount, setTabAccount } from '@/lib/tab-account'
import { useFolders } from '@/hooks/use-folders'
import { useSession } from '@/hooks/use-session'
import { listMessagesByUid } from '@/lib/api'
import { useAccounts } from '@/hooks/use-accounts'
import { fakes, makeMessage } from './App.test-state'
import { currentUrl, makeSession, press, savePreferences, setUpApp, tearDownApp } from './App.test-utils'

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
    await waitFor(() => expect(fakes.fetchBody.mock.calls.map((call) => call[2])).toEqual([1, 2, 3]))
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
    expect(fakes.viewHandle.reply).not.toHaveBeenCalled()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Open message 1' }))
    press('r')
    press('a')
    press('f')

    expect(fakes.viewHandle.reply).toHaveBeenCalledTimes(1)
    expect(fakes.viewHandle.replyAll).toHaveBeenCalledTimes(1)
    expect(fakes.viewHandle.forward).toHaveBeenCalledTimes(1)
  })

  it('E # U X act on the open message', async () => {
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

    press('e')
    press('#')
    press('u')
    press('x')

    expect(fakes.viewHandle.archive).toHaveBeenCalledTimes(1)
    expect(fakes.viewHandle.delete).toHaveBeenCalledTimes(1)
    // A read message is marked unread in the pane, which then goes back to the list.
    expect(fakes.viewHandle.markUnread).toHaveBeenCalledTimes(1)
    expect(fakes.listRowAction).not.toHaveBeenCalledWith('toggleRead', expect.anything())
    expect(fakes.listRowAction).toHaveBeenCalledWith('toggleSelect', { folder: 'INBOX', uid: 2 })
  })

  it('! acts on the open message, else the focused row', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('!', { shiftKey: true })
    expect(fakes.listRowAction).toHaveBeenCalledWith('spam', undefined)
    expect(fakes.viewHandle.spam).not.toHaveBeenCalled()

    fakes.listRowAction.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Open message 2' }))
    press('!', { shiftKey: true })

    expect(fakes.viewHandle.spam).toHaveBeenCalledTimes(1)
    expect(fakes.listRowAction).not.toHaveBeenCalled()
  })

  it('U on an open read message marks it unread from the pane, not its row', async () => {
    fakes.listRowAction.mockReturnValue(true)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Open message 2' }))

    press('u')

    expect(fakes.viewHandle.markUnread).toHaveBeenCalledTimes(1)
    expect(fakes.listRowAction).not.toHaveBeenCalledWith('toggleRead', expect.anything())
  })

  it('E # U X with nothing open act on the focused row', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('e')
    press('#')
    press('u')
    press('x')

    expect(fakes.listRowAction.mock.calls.map(([action]) => action)).toEqual(['archive', 'delete', 'toggleRead', 'toggleSelect'])
    // No target: the list's focused row.
    expect(fakes.listRowAction.mock.calls.every(([, target]) => target === undefined)).toBe(true)
    expect(fakes.viewHandle.archive).not.toHaveBeenCalled()
  })

  it('/ focuses search; Shift + / opens the shortcuts list', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('/')
    expect(fakes.listFocusSearch).toHaveBeenCalledTimes(1)

    press('?', { code: 'Slash', shiftKey: true })
    expect(await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
    expect(fakes.listFocusSearch).toHaveBeenCalledTimes(1)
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
    expect(fakes.listRowAction).not.toHaveBeenCalled()
  })

  it('ignores keys with Ctrl, Meta or Alt', async () => {
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })

    press('j', { ctrlKey: true })
    press('c', { metaKey: true })
    press('e', { altKey: true })

    expect(openArticle()).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
    expect(fakes.listRowAction).not.toHaveBeenCalled()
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
    expect(fakes.listRowAction).not.toHaveBeenCalled()
    expect(fakes.listFocusSearch).not.toHaveBeenCalled()
    expect(fakes.viewHandle.reply).not.toHaveBeenCalled()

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

      expect(fakes.listUndo).toHaveBeenCalledTimes(1)
      expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    })

    it('Z after clicking Undo does nothing more', async () => {
      render(<App />)
      await screen.findByRole('list', { name: 'List INBOX' })
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

      press('z')

      expect(fakes.listUndo).toHaveBeenCalledTimes(1)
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
      expect(fakes.listUndo).not.toHaveBeenCalled()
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

  it('a folder named like an account is read as a folder', async () => {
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

  it('a folder name with a slash is one segment', async () => {
    setTabAccount('acct-1')
    window.history.pushState({}, '', '/mail/Work%2F2026')
    render(<App />)

    expect(await screen.findByRole('list', { name: 'List Work/2026' })).toBeInTheDocument()
    expect(fakes.listAccountIds.at(-1)).toBe('acct-1')
    expect(currentUrl()).toBe('/mail/Work%2F2026')
  })

  it('/ opens the tab account INBOX', async () => {
    setTabAccount('acct-2')
    window.history.pushState({}, '', '/')
    render(<App />)

    expect(await screen.findByRole('list', { name: 'List INBOX' })).toBeInTheDocument()
    expect(fakes.listAccountIds.at(-1)).toBe('acct-2')
    expect(currentUrl()).toBe('/mail/INBOX')
  })

  it('two tabs keep their own accounts', async () => {
    // This tab shows acct-1; another tab switched to acct-2 since, which made it the device's last-used.
    setTabAccount('acct-1')
    window.localStorage.setItem('imapio-last-account', 'acct-2')
    window.history.pushState({}, '', '/mail/INBOX')
    const first = render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(fakes.listAccountIds.at(-1)).toBe('acct-1')
    first.unmount()

    // A new tab has no per-tab account of its own and starts at the device's last-used.
    window.sessionStorage.clear()
    active = null
    fakes.listAccountIds = []
    render(<App />)
    await screen.findByRole('list', { name: 'List INBOX' })
    expect(fakes.listAccountIds.at(-1)).toBe('acct-2')
    expect(window.sessionStorage.getItem('imapio-tab-account')).toBe('acct-2')
  })

  it('a saved account that is no longer the person\'s falls through to the primary', async () => {
    setTabAccount('acct-9')
    window.localStorage.setItem('imapio-last-account', 'acct-8')
    window.history.pushState({}, '', '/mail/INBOX')
    render(<App />)

    await screen.findByRole('list', { name: 'List INBOX' })
    expect(fakes.listAccountIds.at(-1)).toBe('acct-1')
  })
})
