/** App: options, the review follow-up, compose and message tiles, conversations. */
import { act, createEvent, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App'
import type { Folder, SendMessageResponse } from '@eigenpost/api/types'
import { MESSAGES_DRAG_TYPE } from '@/lib/drag'
import { useFolders } from '@/hooks/use-folders'
import { useSendMessage } from '@/hooks/use-send-message'
import { useSession } from '@/hooks/use-session'
import { listMessagesByUid, setMessageFlags } from '@/lib/api'
import { fakes, makeMessage, messages } from './App.test-state'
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
      fakes.fetchBody = vi.fn(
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
      fakes.fetchBody = vi.fn(() => Promise.reject(new Error('failed')))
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
      await act(async () => fakes.pendingMove.resolve())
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
        fakes.slowFolders.set('Work', mode)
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
      fakes.slowFolders.set('Work', 'loading')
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
      fakes.slowFolders.set('Work', 'loading')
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
    fakes.searchResults = [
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
