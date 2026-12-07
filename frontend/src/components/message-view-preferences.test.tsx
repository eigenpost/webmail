/** MessageView: the reading preferences, and Spam / Not spam. */
import { screen, waitFor, fireEvent, within } from '@testing-library/react'
import { act, createRef, type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
import { PreferencesContext } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { installMatchMedia } from '@/test-utils/match-media'
import type { Folder } from '@eigenpost/api/types'
import {
  allFolders,
  bothSpecialFolders,
  findBottomMessage,
  folder,
  frameDocument,
  htmlMessage,
  moreButton,
  render,
  serve,
  srcDoc,
  textMessage,
} from './message-view.test-utils'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    copyMessage: vi.fn(),
    permanentlyDeleteMessage: vi.fn(),
    downloadAuthorizedFile: vi.fn(),
    // No trusted senders unless a test says otherwise.
    listTrustedSenders: vi.fn(() => Promise.resolve([])),
    trustSender: vi.fn(),
    bulkMessageAction: vi.fn(),
  }
})

import { bulkMessageAction, listTrustedSenders, moveMessage } from '@/lib/api'

const mockedMoveMessage = vi.mocked(moveMessage)
const mockedListTrustedSenders = vi.mocked(listTrustedSenders)
const mockedBulkMessageAction = vi.mocked(bulkMessageAction)

// A desktop viewport unless a test sets its own: a phone moves the message's actions to a bar
// at the bottom.
let desktopViewport: ReturnType<typeof installMatchMedia> | null = null
beforeEach(() => {
  desktopViewport = installMatchMedia(1280)
})
afterEach(() => {
  desktopViewport?.restore()
  desktopViewport = null
})

describe('MessageView preferences', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    mockedMoveMessage.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function renderWith(preferences: Preferences, props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const value = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
    return render(
      <MessageView
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={allFolders}
        {...props}
      />,
      {
        wrapper: ({ children }) => <PreferencesContext value={value}>{children}</PreferencesContext>,
      },
    )
  }

  it('remote images "always" loads them for any sender, with no bar', async () => {
    serve(htmlMessage('<p>News</p><img src="https://example.com/img/logo.png" alt="Example Weekly">'))

    renderWith({ remoteImages: 'always' })

    await waitFor(async () =>
      expect((await frameDocument()).querySelector('img')?.getAttribute('src')).toBe('https://example.com/img/logo.png'),
    )
    expect(await srcDoc()).toContain('img-src data: https: http:')
    expect(screen.queryByRole('button', { name: 'Load images' })).not.toBeInTheDocument()
  })

  it('remote images "ask" keeps them hidden behind Load images', async () => {
    serve(htmlMessage('<p>News</p><img src="https://example.com/img/logo.png" alt="Example Weekly">'))

    renderWith({ remoteImages: 'ask' })

    expect(await screen.findByRole('button', { name: 'Load images' })).toBeInTheDocument()
    expect(await srcDoc()).not.toMatch(/\ssrc="https:/)
  })

  it('plain-text font monospace sets plain text in mono', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({ plainTextFont: 'monospace' })
    expect(await screen.findByText('Body.')).toHaveClass('font-mono')
  })

  it('plain-text font proportional (default) does not', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({})
    expect(await screen.findByText('Body.')).not.toHaveClass('font-mono')
  })

  it('confirm delete "always" asks before Delete; Delete in the dialog moves to Trash', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ confirmDelete: 'always' })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete message?' })
    expect(mockedMoveMessage).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
  })

  it('confirm delete "always": Cancel keeps the message', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    renderWith({ confirmDelete: 'always' })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete message?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(mockedMoveMessage).not.toHaveBeenCalled()
    expect(screen.getByText('Body.')).toBeInTheDocument()
  })

  it.each(['several', 'never'] as const)('confirm delete "%s" deletes one message at once', async (confirmDelete) => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ confirmDelete })
    await screen.findByText('Body.')

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('# through the handle asks first with confirm delete "always"', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    const ref = createRef<MessageViewHandle>()
    renderWith({ confirmDelete: 'always' }, { ref })
    await screen.findByText('Body.')

    act(() => ref.current?.delete())

    expect(await screen.findByRole('alertdialog', { name: 'Delete message?' })).toBeInTheDocument()
    expect(mockedMoveMessage).not.toHaveBeenCalled()
  })

  it('undo time 20 s keeps Undo for 20 s', async () => {
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
    renderWith({ undoSeconds: 20 })
    await screen.findByText('Body.')
    vi.useFakeTimers({ shouldAdvanceTime: true })

    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
    await screen.findByRole('button', { name: 'Undo' })
    // The bottom message's timer starts in an effect.
    await act(async () => {})

    act(() => {
      vi.advanceTimersByTime(19_000)
    })
    expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(1_500)
    })
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })
})

describe('MessageView Spam / Not spam', () => {
  const spamFolders: Folder[] = [folder('INBOX'), folder('Trash'), { ...folder('Bulk'), attributes: ['\\Junk'] }]

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    serve(textMessage('Body.', { subject: 'Hi' }))
    mockedBulkMessageAction.mockReset()
    mockedMoveMessage.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  async function open(props: Partial<ComponentProps<typeof MessageView>> = {}) {
    const ref = createRef<MessageViewHandle>()
    render(
      <MessageView
        ref={ref}
        accountId="test"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        specialFolders={bothSpecialFolders}
        folders={spamFolders}
        {...props}
      />,
    )
    await screen.findByText('Body.')
    return ref
  }

  it('offers Spam outside Spam, and marks with Undo', async () => {
    mockedBulkMessageAction
      .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }] })
      .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 77, error: null }] })
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
    const onMessageMoved = vi.fn()
    const onMessageRestored = vi.fn()
    await open({ onMessageMoved, onMessageRestored })

    expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

    const message = await findBottomMessage('status')
    expect(message).toHaveTextContent(/^Marked as spam/)
    expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'spam',
      targets: [{ folder: 'INBOX', uid: 42, uidValidity: 7 }],
    })
    expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42)

    fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Bulk', 501, 'INBOX', 9))
    await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7))
    // Undo of Spam takes `$Junk` off again.
    expect(mockedBulkMessageAction).toHaveBeenLastCalledWith('test', {
      action: 'set_flags',
      targets: [{ folder: 'INBOX', uid: 77, uidValidity: 7 }],
      add: [],
      remove: ['$Junk'],
    })
  })

  it('offers Not spam in Spam, which moves to Inbox; its Undo leaves $NotJunk', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'Bulk', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
    })
    mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
    const onMessageRestored = vi.fn()
    await open({ folder: 'Bulk', onMessageRestored })

    expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Not spam' }))

    const message = await findBottomMessage('status')
    expect(message).toHaveTextContent(/^Moved to Inbox/)
    expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
      action: 'not_spam',
      targets: [{ folder: 'Bulk', uid: 42, uidValidity: 7 }],
    })

    fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('Bulk', 42, 77, 7))
    expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 501, 'Bulk', 9)
    expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
  })

  it('narrow: folds into More, which runs the same action', async () => {
    // jsdom has no container queries: hiding `.hidden` is what a narrow pane does.
    const narrow = document.createElement('style')
    narrow.textContent = '.hidden { display: none; }'
    document.head.appendChild(narrow)
    try {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
      })
      await open()
      expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()

      fireEvent.click(moreButton('bar'))
      fireEvent.click(within(await screen.findByRole('menu')).getByRole('menuitem', { name: 'Report spam' }))

      expect(await findBottomMessage('status')).toHaveTextContent(/^Marked as spam/)
    } finally {
      narrow.remove()
    }
  })

  it('! (through the handle) does the same as the button', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'INBOX', uid: 42, error: null, newUid: 501, uidValidity: 9 }],
    })
    const ref = await open()

    act(() => ref.current?.spam())

    expect(await findBottomMessage('status')).toHaveTextContent(/^Marked as spam/)
    expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
  })

  it('without a Spam folder, Report spam is still offered: its first use makes one', async () => {
    await open({ folders: [folder('INBOX'), folder('Trash')] })

    expect(screen.getByRole('button', { name: 'Report spam' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
  })

  describe('in Spam, on an account with no Inbox', () => {
    const noInbox: Folder[] = [folder('Trash'), { ...folder('Bulk'), attributes: ['\\Junk'] }]

    it('shows Not spam disabled, with the reason', async () => {
      await open({ folder: 'Bulk', folders: noInbox })

      const notSpam = screen.getByRole('button', { name: 'Not spam' })
      expect(notSpam).toHaveAttribute('aria-disabled', 'true')
      expect(notSpam).toHaveAttribute('aria-description', 'This account has no Inbox')
      fireEvent.click(notSpam)
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('! (through the handle) sends no move', async () => {
      const ref = await open({ folder: 'Bulk', folders: noInbox })

      act(() => ref.current?.spam())

      // Give a request the chance to go out before saying none did.
      await act(async () => {})
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })
  })

  it('goes while rows are ticked: the selection owns the actions', async () => {
    await open({ listSelecting: true })

    expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
  })

  it('a refused target reports the error and keeps the message', async () => {
    mockedBulkMessageAction.mockResolvedValueOnce({
      results: [{ folder: 'INBOX', uid: 42, error: 'Refused by the mail server' }],
    })
    const onMessageMoved = vi.fn()
    await open({ onMessageMoved })

    fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

    expect(await findBottomMessage('alert')).toHaveTextContent(/^Refused by the mail server/)
    expect(onMessageMoved).not.toHaveBeenCalled()
  })
})
