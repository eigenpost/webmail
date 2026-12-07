/** MessageView: the header actions and the bottom message. */
import { screen, waitFor, fireEvent, within } from '@testing-library/react'
import { act, type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageView } from '@/components/message-view'
import { installMatchMedia } from '@/test-utils/match-media'
import { useUndoKey, type UndoKey } from '@eigenpost/ui/lib/notify'
import {
  attachment,
  bothSpecialFolders,
  bottomMessage,
  findBottomMessage,
  jsonErrorResponse,
  render,
  serve,
  stubWindowOpen,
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

import {
  copyMessage,
  downloadAuthorizedFile,
  listTrustedSenders,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
  trustSender,
} from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedCopyMessage = vi.mocked(copyMessage)
const mockedPermanentlyDeleteMessage = vi.mocked(permanentlyDeleteMessage)
const mockedDownloadAuthorizedFile = vi.mocked(downloadAuthorizedFile)
const mockedListTrustedSenders = vi.mocked(listTrustedSenders)
const mockedTrustSender = vi.mocked(trustSender)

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

describe('MessageView', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedCopyMessage.mockReset()
    mockedPermanentlyDeleteMessage.mockReset()
    mockedDownloadAuthorizedFile.mockReset()
    mockedListTrustedSenders.mockReset().mockResolvedValue([])
    mockedTrustSender.mockReset()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  describe('header actions', () => {
    it('renders Archive, Delete and Flag on the pane bar, then Reply, Reply all and Forward on the header, when both special folders resolve', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(<MessageView accountId="test" folder="INBOX" uid={1} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())

      // Icon-only buttons: accessible name comes from aria-label, not visible text.
      const buttons = screen
        .getAllByRole('button')
        .filter((b) =>
          ['Reply', 'Reply all', 'Forward', 'Archive', 'Delete', 'Flag'].includes(b.getAttribute('aria-label') ?? ''),
        )
      expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual([
        'Archive',
        'Delete',
        'Flag',
        'Reply',
        'Reply all',
        'Forward',
      ])
    })

    it('hides Mark unread in Drafts', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="Work in progress"
          uid={1}
          specialFolders={bothSpecialFolders}
          folders={[
            { name: 'Work in progress', delimiter: '/', attributes: ['\\Drafts'], uidValidity: 1, exists: 1, unseen: 0, uidNext: 1 },
          ]}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Reply' })).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      await screen.findByRole('menuitem', { name: 'Forward as attachment' })
      expect(screen.queryByRole('button', { name: 'Mark as unread' })).not.toBeInTheDocument()
    })

    it('offers Archive when specialFolders.archive is null: its first use makes the folder', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: 'Trash', archive: null }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Archive' })).toBeEnabled()
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled()
    })

    it('offers Delete when specialFolders.trash is null: its first use makes Trash', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={1}
          specialFolders={{ trash: null, archive: 'Archive' }}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled()
    })

    it('hides both Archive and Delete when specialFolders is not provided', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))

      render(<MessageView accountId="test" folder="INBOX" uid={1} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('shows Unarchive instead of Archive when viewing the Archive folder itself, moving the message to INBOX', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })

      render(
        <MessageView accountId="test" folder="Archive" uid={42} uidValidity={7} specialFolders={bothSpecialFolders} />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      const unarchive = screen.getByRole('button', { name: 'Unarchive' })
      expect(within(unarchive).getByText('Unarchive')).toHaveClass('hidden', 'not-pointer-coarse:@min-[59rem]:inline')
      fireEvent.click(unarchive)

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 42, 'INBOX', 7))
    })

    it('archives the open message via move, calls onMessageMoved, and notifies onFoldersChanged', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onMessageMoved = vi.fn()
      const onFoldersChanged = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Archive', 7))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42))
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('reports the move start first and does not show "gone" while its own move is in flight', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      let finishMove: () => void = () => {}
      mockedMoveMessage.mockReturnValueOnce(
        new Promise((resolve) => {
          finishMove = () => resolve({ newUid: 501 })
        }),
      )
      const onMoveStart = vi.fn()
      const props = {
        accountId: 'test',
        folder: 'INBOX',
        uid: 42,
        specialFolders: bothSpecialFolders,
        onMoveStart,
      }

      const { rerender } = render(<MessageView {...props} />)
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      expect(onMoveStart).toHaveBeenCalledWith('INBOX', 42)

      rerender(<MessageView {...props} gone />)
      expect(screen.queryByText('Message removed')).not.toBeInTheDocument()

      finishMove()
      await waitFor(() => expect(screen.getByText('Message removed')).toBeInTheDocument())
    })

    it('deletes (moves to trash) the open message via move', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onMessageMoved = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 42, 'Trash', 7))
      await waitFor(() => expect(onMessageMoved).toHaveBeenCalledWith('INBOX', 42))
    })

    it('marks the open message unread via PATCH flags and notifies onFoldersChanged', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)
      const onFoldersChanged = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))

      await waitFor(() =>
        expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 42, [], ['\\Seen'], 7),
      )
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('a 409 uid_validity_changed shows the error and reports it once', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'uid_validity_changed', message: 'folder changed; reload' }),
      )
      const onUidValidityChanged = vi.fn()
      const onMessageMoved = vi.fn()

      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          onMessageMoved={onMessageMoved}
          onUidValidityChanged={onUidValidityChanged}
        />,
      )

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      expect(await screen.findByText('Folder changed')).toBeInTheDocument()
      expect(onUidValidityChanged).toHaveBeenCalledTimes(1)
      expect(onMessageMoved).not.toHaveBeenCalled()
    })

    it('renders a distinct message for imap_unavailable action failures', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
    })

    it('renders a distinct message for reauth_required action failures', async () => {
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { ApiError } = await import('@/lib/api')
      mockedSetMessageFlags.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      )

      render(<MessageView accountId="test" folder="INBOX" uid={42} specialFolders={bothSpecialFolders} />)

      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))

      await waitFor(() => expect(screen.getByText(/password changed/i)).toBeInTheDocument())
    })
  })

  describe('bottom message', () => {
    async function openArchived(props: Partial<ComponentProps<typeof MessageView>> = {}) {
      serve(textMessage('Body.', { subject: 'Hi' }))
      render(
        <MessageView
          accountId="test"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          specialFolders={bothSpecialFolders}
          {...props}
        />,
      )
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
    }

    it('archive says "Archived" with an Undo that moves the message back by its new UID', async () => {
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      const onMessageRestored = vi.fn()
      const onFoldersChanged = vi.fn()
      await openArchived({ onMessageRestored, onFoldersChanged })

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Archived/)
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()

      fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
      await waitFor(() => expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7))
      expect(onFoldersChanged).toHaveBeenCalledTimes(2)
      await waitFor(() => expect(screen.queryByText('Archived')).not.toBeInTheDocument())
    })

    it('unarchive says "Moved to Inbox" and delete says "Deleted"', async () => {
      mockedMoveMessage.mockResolvedValue({ newUid: 501, uidValidity: 9 })
      serve(textMessage('Body.', { subject: 'Hi' }))
      const { unmount } = render(
        <MessageView accountId="test" folder="Archive" uid={42} specialFolders={bothSpecialFolders} />,
      )
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Unarchive' }))
      expect(await findBottomMessage('status')).toHaveTextContent(/^Moved to Inbox/)
      unmount()

      await openArchived()
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      const deleted = await findBottomMessage('status')
      expect(deleted).toHaveTextContent(/^Deleted/)
      expect(within(deleted).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    })

    it('offers no Undo when the server reports no new UID', async () => {
      mockedMoveMessage.mockResolvedValueOnce({ newUid: null })
      await openArchived()

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Archived/)
      expect(within(message).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('a failed Undo is a danger message with Retry, but none once the message is gone', async () => {
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))
      const onMessageRestored = vi.fn()
      await openArchived({ onMessageRestored })

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(within(await findBottomMessage('status')).getByRole('button', { name: 'Undo' }))
      const failed = await findBottomMessage('alert')
      expect(failed).toHaveTextContent(/^Server unreachable/)

      fireEvent.click(within(failed).getByRole('button', { name: 'Retry' }))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
      const gone = await waitFor(() => {
        const message = bottomMessage('alert')
        expect(message).toHaveTextContent(/^Message not found/)
        return message
      })
      expect(within(gone).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
      expect(onMessageRestored).not.toHaveBeenCalled()
    })

    describe('Z while the move is in flight', () => {
      let undoKey: UndoKey | null = null
      function UndoKeyCapture() {
        undoKey = useUndoKey()
        return null
      }

      function deferred<T>() {
        let resolve!: (value: T) => void
        let reject!: (reason: unknown) => void
        const promise = new Promise<T>((res, rej) => {
          resolve = res
          reject = rej
        })
        return { promise, resolve, reject }
      }

      async function openWithKey(props: Partial<ComponentProps<typeof MessageView>> = {}) {
        serve(textMessage('Body.', { subject: 'Hi' }))
        render(
          <>
            <UndoKeyCapture />
            <MessageView
              accountId="test"
              folder="INBOX"
              uid={42}
              uidValidity={7}
              specialFolders={bothSpecialFolders}
              {...props}
            />
          </>,
        )
        await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())
      }

      function pressZ(): boolean {
        let handled = false
        act(() => {
          handled = undoKey?.undoCurrent() ?? false
        })
        return handled
      }

      it('undoes once the reply arrives, and the message stays busy until the undo succeeds', async () => {
        const move = deferred<{ newUid: number; uidValidity: number }>()
        const undo = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage.mockReturnValueOnce(move.promise).mockReturnValueOnce(undo.promise)
        const onMessageRestored = vi.fn()
        await openWithKey({ onMessageRestored })

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(1)

        await act(async () => {
          move.resolve({ newUid: 501, uidValidity: 9 })
        })

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(2))
        expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
        const message = bottomMessage('status')
        expect(message).toHaveTextContent(/^Archived/)
        const button = within(message).getByRole('button', { name: 'Undo' })
        expect(button).toBeDisabled()
        expect(button).toHaveAttribute('aria-busy', 'true')
        // Z again while the undo runs does nothing more.
        expect(pressZ()).toBe(false)

        await act(async () => {
          undo.resolve({ newUid: 77, uidValidity: 7 })
        })

        await waitFor(() => expect(screen.queryByText('Archived')).not.toBeInTheDocument())
        expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 77, 7)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(2)
      })

      it('shows a failed undo as danger with Retry, which also waits for its reply', async () => {
        const { ApiError } = await import('@/lib/api')
        const move = deferred<{ newUid: number; uidValidity: number }>()
        const retry = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage
          .mockReturnValueOnce(move.promise)
          .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
          .mockReturnValueOnce(retry.promise)
        const onMessageRestored = vi.fn()
        await openWithKey({ onMessageRestored })

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        await act(async () => {
          move.resolve({ newUid: 501, uidValidity: 9 })
        })

        const failed = await findBottomMessage('alert')
        expect(failed).toHaveAttribute('data-tone', 'danger')
        expect(failed).toHaveTextContent(/^Server unreachable/)
        expect(screen.queryByText('Archived')).not.toBeInTheDocument()

        fireEvent.click(within(failed).getByRole('button', { name: 'Retry' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
        expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
        const waiting = bottomMessage('alert')
        expect(waiting).toHaveTextContent(/^Server unreachable/)
        expect(within(waiting).getByRole('button', { name: 'Retry' })).toBeDisabled()
        expect(within(waiting).getByRole('button', { name: 'Retry' })).toHaveAttribute('aria-busy', 'true')
        expect(onMessageRestored).not.toHaveBeenCalled()

        await act(async () => {
          retry.resolve({ newUid: 78, uidValidity: 7 })
        })

        await waitFor(() => expect(screen.queryByText(/^Server unreachable/)).not.toBeInTheDocument())
        expect(onMessageRestored).toHaveBeenCalledWith('INBOX', 42, 78, 7)
      })

      it('a Z pressed after the reply runs the shown Undo as before', async () => {
        mockedMoveMessage
          .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
          .mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
        await openWithKey()

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await findBottomMessage('status')
        expect(pressZ()).toBe(true)

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
      })

      it('a Z for a move that failed does nothing more', async () => {
        const { ApiError } = await import('@/lib/api')
        const move = deferred<{ newUid: number; uidValidity: number }>()
        mockedMoveMessage.mockReturnValueOnce(move.promise)
        await openWithKey()

        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(1))
        expect(pressZ()).toBe(true)
        await act(async () => {
          move.reject(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        })

        expect(await findBottomMessage('alert')).toHaveTextContent(/^Server unreachable/)
        expect(mockedMoveMessage).toHaveBeenCalledTimes(1)
        expect(pressZ()).toBe(false)
      })
    })

    it('a failed archive, delete or mark unread is a danger bottom message, not inline', async () => {
      const { ApiError } = await import('@/lib/api')
      mockedMoveMessage
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))
      mockedSetMessageFlags.mockRejectedValueOnce(new ApiError({ status: 409, code: 'conflict', message: '' }))
      await openArchived()

      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Server unreachable/)

      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      await waitFor(() => expect(bottomMessage('alert')).toHaveTextContent(/^Message not found/))

      fireEvent.click(await screen.findByRole('button', { name: 'Mark as unread' }))
      await waitFor(() =>
        expect(bottomMessage('alert')).toHaveTextContent(/^Something went wrong performing that action$/),
      )
      expect(screen.getAllByRole('alert')).toHaveLength(1)
    })

    it('a failed attachment download is a danger bottom message naming it', async () => {
      serve(textMessage('Body.', {}, [attachment('2', 'application/zip', 'report.zip')]))
      mockedDownloadAuthorizedFile.mockRejectedValueOnce(new Error('network error'))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Download report.zip' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't download "report\.zip"/)
    })

    it('a failed attachment open closes its tab and is a danger bottom message naming it', async () => {
      serve(textMessage('Body.', {}, [{ ...attachment('2', 'application/pdf', 'report.pdf'), status: 500 }]))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      const { tab } = stubWindowOpen()
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Open report.pdf' }))
      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't open "report\.pdf"/)
      expect(tab.close).toHaveBeenCalled()
    })

    it('a failed print is a danger bottom message', async () => {
      serve(textMessage('Body.', { subject: 'Hello' }))
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)
      await waitFor(() => expect(screen.getByText('Body.')).toBeInTheDocument())

      const appendChild = document.body.appendChild.bind(document.body)
      const spy = vi.spyOn(document.body, 'appendChild').mockImplementation(<T extends Node>(node: T): T => {
        const appended = appendChild(node)
        if (node instanceof HTMLIFrameElement) Object.defineProperty(node, 'contentWindow', { value: null })
        return appended
      })
      fireEvent.click(screen.getByRole('button', { name: 'More' }))
      fireEvent.click(await screen.findByRole('menuitem', { name: /print/i }))
      spy.mockRestore()

      expect(await findBottomMessage('alert')).toHaveTextContent(/^Couldn't print this message/)
    })

    it('a body load error stays inline in the pane', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(
        jsonErrorResponse(502, { error: 'imap_unavailable', message: 'down' }),
      )
      render(<MessageView accountId="test" folder="INBOX" uid={42} />)

      const alert = await screen.findByRole('alert')
      await waitFor(() => expect(alert).toHaveTextContent('Server unreachable'))
      expect(within(alert).queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
    })
  })
})
