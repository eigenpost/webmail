/** MessageList: Delete all, Sent and Drafts, a changed uidValidity and the selection bar's More. */
import { act, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { ApiError } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { Folder } from '@eigenpost/api/types'
import {
  FakeIntersectionObserver,
  bothSpecialFolders,
  fullPage,
  makeResult,
  page1,
  page2,
  pressOnOpenRow,
  pressShortcut,
  render,
  selectAllVisible,
  summary,
  triggerLoadMoreIntersection,
  type MockResult,
} from './message-list.test-utils'

const mockedUseMessages = vi.hoisted(() =>
  vi.fn<(accountId: string, folder: string | null, win: MessageWindow) => MockResult>(),
)

vi.mock('@/hooks/use-messages', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-messages')>('@/hooks/use-messages')
  return {
    ...actual,
    useMessages: (accountId: string, folder: string | null, win: MessageWindow): UseMessagesResult => {
      const result = mockedUseMessages(accountId, folder, win)
      return { ...result, dataFor: result.dataFor ?? (folder === null ? null : { accountId, folder }) }
    },
  }
})

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    permanentlyDeleteMessage: vi.fn(),
    searchMessages: vi.fn(),
    deleteAll: vi.fn(),
    bulkMessageAction: vi.fn(),
    fetchPreviews: vi.fn(),
    markAllRead: vi.fn(),
    ensureSpecialFolder: vi.fn(),
    // A small cap (rather than the real 500) so the batch-cap tests can exceed it without
    // rendering hundreds of rows; `api.test.ts` asserts the real value.
    BULK_ACTION_MAX_TARGETS: 3,
  }
})

import { bulkMessageAction, deleteAll, moveMessage, searchMessages, setMessageFlags } from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedSearchMessages = vi.mocked(searchMessages)
const mockedDeleteAll = vi.mocked(deleteAll)
const mockedBulkMessageAction = vi.mocked(bulkMessageAction)

describe('MessageList', () => {
  beforeEach(() => {
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedSearchMessages.mockReset()
    mockedDeleteAll.mockReset()
    mockedBulkMessageAction.mockReset()
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })

  // Empty replaced Empty trash: Delete all on the open folder's snapshot.
  describe('empty trash', () => {
    const trashFolders: Folder[] = [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 3 },
      { name: 'Trash', delimiter: '/', attributes: [], uidValidity: 4, exists: 2, unseen: 0, uidNext: 10 },
    ]

    it('shows "Empty Trash…" only while viewing the folder specialFolders.trash resolves to', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      const { rerender } = render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={trashFolders}
        />,
      )
      expect(screen.queryByRole('button', { name: /^Empty .+…$/ })).not.toBeInTheDocument()

      rerender(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={trashFolders}
        />,
      )
      expect(screen.getByRole('button', { name: /^Empty .+…$/ })).toBeInTheDocument()
    })

    it('empties trash on confirm with the folder snapshot, and does nothing on cancel', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedDeleteAll.mockResolvedValueOnce({ count: 2, result: 'deleted' })
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={trashFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      expect(screen.getByText('Newest')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      expect(await screen.findByText('Empty Trash?')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      await waitFor(() => expect(screen.queryByText('Empty Trash?')).not.toBeInTheDocument())
      expect(mockedDeleteAll).not.toHaveBeenCalled()
      expect(screen.getByText('Newest')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      const dialog = await screen.findByRole('alertdialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Empty' }))

      await waitFor(() => expect(mockedDeleteAll).toHaveBeenCalledWith('test', 'Trash', { uidValidity: 4, uidNext: 10 }))
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(onFoldersChanged).toHaveBeenCalled()
    })

    it('surfaces an empty-trash failure inline and keeps the confirmation open', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedDeleteAll.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
      )

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={trashFolders}
        />,
      )

      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      const dialog = await screen.findByRole('alertdialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Empty' }))

      await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
      expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    })
  })

  describe('Sent and Drafts ignore read state', () => {
    // "Outbox" is Sent only by its attribute, so the role must come from `folders`.
    const sentFolders: Folder[] = [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 1, uidNext: 1 },
      { name: 'Outbox', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 2, unseen: 1, uidNext: 1 },
      { name: 'Projects', delimiter: '/', attributes: [], uidValidity: 1, exists: 1, unseen: 1, uidNext: 1 },
    ]

    it('renders an unread row in Sent as read, with no read/unread action and no "u"', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="Outbox"
          folders={sentFolders}
          selectedKey="Outbox:9"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const unreadInSent = screen.getByText('Middle').closest('button')
      if (!unreadInSent) throw new Error('row button not found')
      expect(within(unreadInSent).queryByRole('img', { name: 'Unread' })).toBeNull()
      expect(within(unreadInSent).getByText('a@example.com').className).not.toContain('font-semibold')
      expect(screen.queryByRole('button', { name: 'Mark as read' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Mark as unread' })).toBeNull()

      unreadInSent.focus()
      pressShortcut(unreadInSent, 'u')
      expect(mockedSetMessageFlags).not.toHaveBeenCalled()
    })

    it('hides bulk mark read/unread when every checked message is in Drafts', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="Drafts" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' }))
      expect(screen.getByText('1 selected')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Mark as read' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Mark as unread' })).toBeNull()
    })

    it('a mixed search selection marks read only the messages outside Sent and Drafts', async () => {
      vi.useFakeTimers()
      try {
        mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
        mockedSearchMessages.mockResolvedValue({
          results: [
            { folder: 'Outbox', uidValidity: 3, message: summary(70, 'Sent hit', false) },
            { folder: 'Projects', uidValidity: 4, message: summary(71, 'Project hit', false) },
          ],
        })
        mockedBulkMessageAction.mockResolvedValueOnce({
          results: [{ folder: 'Projects', uid: 71, error: null }],
        })

        render(
          <MessageList
            accountId="test"
            folder="INBOX"
            folders={sentFolders}
            selectedKey={null}
            onSelectMessage={vi.fn()}
          />,
        )
        fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'hit' } })
        await act(async () => {
          await vi.advanceTimersByTimeAsync(300)
        })

        fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Sent hit' }))
        fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Project hit' }))
        fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
        await act(async () => {
          await vi.advanceTimersByTimeAsync(0)
        })

        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'Projects', uid: 71, uidValidity: 4 }],
          add: ['\\Seen'],
          remove: [],
        })
      } finally {
        vi.useRealTimers()
      }
    })
  })

  // Every action carries the folder's uidValidity, and a
  // uid_validity_changed answer reloads the list once.
  describe('uidValidity', () => {
    const staleError = () =>
      new ApiError({ status: 409, code: 'uid_validity_changed', message: 'folder changed; reload' })

    it('clicking a row reports the row with its uidValidity', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      const onSelectMessage = vi.fn()
      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={onSelectMessage} />)

      fireEvent.click(screen.getByText('Newest'))

      expect(onSelectMessage).toHaveBeenCalledWith({ folder: 'INBOX', message: page1[0], uidValidity: 7 })
    })

    it("row actions send the folder's uidValidity", async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedSetMessageFlags.mockResolvedValue(undefined)
      mockedMoveMessage.mockResolvedValue({ newUid: 501, uidValidity: 9 })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('u')
      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 10, [], ['\\Seen'], 7))

      pressOnOpenRow('#')
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash', 7))
    })

    it("a search row's actions send that result's uidValidity", async () => {
      vi.useFakeTimers()
      try {
        mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
        mockedSearchMessages.mockResolvedValue({
          results: [{ folder: 'Projects', uidValidity: 4, message: summary(77, 'Found it', false) }],
        })
        mockedSetMessageFlags.mockResolvedValue(undefined)
        const onSelectMessage = vi.fn()
        render(
          <MessageList
            accountId="test"
            folder="INBOX"
            selectedKey="Projects:77"
            onSelectMessage={onSelectMessage}
          />,
        )
        fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
        await act(async () => {
          await vi.advanceTimersByTimeAsync(300)
        })

        fireEvent.click(screen.getByText('Found it'))
        expect(onSelectMessage).toHaveBeenCalledWith(expect.objectContaining({ folder: 'Projects', uidValidity: 4 }))

        pressOnOpenRow('u')
        await act(async () => {
          await vi.advanceTimersByTimeAsync(0)
        })
        expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'Projects', 77, ['\\Seen'], [], 4)
      } finally {
        vi.useRealTimers()
      }
    })

    it('bulk targets carry their uidValidity', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })
      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: 'Flag' }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10, uidValidity: 7 }],
          add: ['\\Flagged'],
          remove: [],
        }),
      )
    })

    it('a 409 uid_validity_changed reloads the list once and shows the error', async () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7, refetch }))
      mockedMoveMessage.mockRejectedValueOnce(staleError())
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('e')

      expect(await screen.findByText('Folder changed')).toBeInTheDocument()
      await waitFor(() => expect(refetch).toHaveBeenCalledTimes(1))
      await act(async () => {})
      expect(refetch).toHaveBeenCalledTimes(1)
    })

    it('a bulk move with one stale target reloads the list once', async () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7, refetch }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: 'uid_validity_changed: folder changed; reload' },
        ],
      })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

      await waitFor(() => expect(refetch).toHaveBeenCalledTimes(1))
      await act(async () => {})
      expect(refetch).toHaveBeenCalledTimes(1)
      expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
    })

    it('a later page under a different uidValidity reloads the list from its first page', async () => {
      const refetch = vi.fn()
      const first = makeResult({ data: fullPage, uidValidity: 7, refetch })
      const next = makeResult({ data: page2, uidValidity: 8, refetch })
      mockedUseMessages.mockImplementation((_account, _folder, win) => (win.before === undefined ? first : next))
      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
      expect(screen.getByText('Newest')).toBeInTheDocument()

      triggerLoadMoreIntersection()

      await waitFor(() => expect(refetch).toHaveBeenCalledTimes(1))
      expect(screen.queryByText('Oldest')).not.toBeInTheDocument()
      await waitFor(() => expect(screen.getByText('Newest')).toBeInTheDocument())
      expect(mockedUseMessages).toHaveBeenLastCalledWith('test', 'INBOX', { limit: 50 })
    })

    it("Undo sends the destination's uidValidity", async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockResolvedValueOnce({ newUid: 10, uidValidity: 7 })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('e')
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
    })

    it("bulk Undo sends each item's destination uidValidity", async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 }],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 10, uidValidity: 7 })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 900, 'INBOX', 9))
    })

    it('Undo after the destination message was removed shows the error and sends nothing else', async () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7, refetch }))
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'gone' }))
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('e')
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))

      expect(await screen.findByText('Message not found')).toBeInTheDocument()
      await act(async () => {})
      expect(mockedMoveMessage).toHaveBeenCalledTimes(2)
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
      expect(mockedSetMessageFlags).not.toHaveBeenCalled()
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(refetch).not.toHaveBeenCalled()
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
      // The destination message is gone: Undo can never succeed.
      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    })

    it('bulk Undo drops items whose destination message is gone and keeps the others', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      mockedMoveMessage
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'gone' }))
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }))
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))

      expect(await screen.findByText('2 not restored')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 9, uidValidity: 7 })
      fireEvent.click(within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 901, 'INBOX', 9)
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument())
      expect(await screen.findByText('Middle')).toBeInTheDocument()
    })

    it('bulk Undo with one destination message gone leaves no Undo or Retry once nothing is left', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      mockedMoveMessage
        .mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'gone' }))
        .mockResolvedValueOnce({ newUid: 9, uidValidity: 7 })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))

      expect(await screen.findByText('1 not restored')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    })

    describe('on search results', () => {
      const hit = (uidValidity: number) => ({ folder: 'Projects', uidValidity, message: summary(77, 'Found it', false) })

      async function renderSearch(refetch = vi.fn()) {
        mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7, refetch }))
        mockedSearchMessages
          .mockResolvedValueOnce({ results: [hit(4)] })
          .mockResolvedValueOnce({ results: [hit(5)] })
        render(<MessageList accountId="test" folder="INBOX" selectedKey="Projects:77" onSelectMessage={vi.fn()} />)
        fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
        await act(async () => {
          await vi.advanceTimersByTimeAsync(300)
        })
        expect(mockedSearchMessages).toHaveBeenCalledTimes(1)
      }

      beforeEach(() => {
        vi.useFakeTimers()
      })

      afterEach(() => {
        vi.useRealTimers()
      })

      it('a stale search-row action re-runs the search exactly once', async () => {
        const refetch = vi.fn()
        await renderSearch(refetch)
        mockedSetMessageFlags.mockRejectedValueOnce(staleError())

        pressOnOpenRow('u')
        await act(async () => {
          await vi.advanceTimersByTimeAsync(1000)
        })

        expect(mockedSearchMessages).toHaveBeenCalledTimes(2)
        expect(screen.getByText('Folder changed')).toBeInTheDocument()
        expect(screen.getByText('Found it')).toBeInTheDocument()
        // The row's folder is not the open one: the folder list is left alone.
        expect(refetch).not.toHaveBeenCalled()
      })

      it('a bulk action with a stale search target re-runs the search exactly once', async () => {
        await renderSearch()
        mockedBulkMessageAction.mockResolvedValueOnce({
          results: [{ folder: 'Projects', uid: 77, error: 'uid_validity_changed: folder changed; reload' }],
        })

        fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Found it' }))
        fireEvent.click(screen.getByRole('button', { name: 'Flag' }))
        await act(async () => {
          await vi.advanceTimersByTimeAsync(1000)
        })

        expect(mockedSearchMessages).toHaveBeenCalledTimes(2)
      })
    })

    it('the handle reloads the list once per stale report', () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, uidValidity: 7, refetch }))
      const ref = createRef<MessageListHandle>()
      render(<MessageList ref={ref} accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      act(() => ref.current?.uidValidityChanged())

      expect(refetch).toHaveBeenCalledTimes(1)
    })
  })

  describe('selection bar More menu', () => {
    const moveFolders: Folder[] = [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
      { name: 'Projects', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    ]
    const middle = [{ folder: 'INBOX', uid: 9, uidValidity: 7 }]

    function renderTicked(folder = 'INBOX') {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      render(
        <MessageList
          accountId="test"
          folder={folder}
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={moveFolders}
        />,
      )
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' }))
    }

    it('keeps select all, archive and delete as buttons beside More', () => {
      renderTicked()
      expect(screen.getByRole('checkbox', { name: 'Select all visible messages' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Archive' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'More' })).toBeInTheDocument()
    })

    it('Mark as read in More sends the same flags as the button', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 9, error: null }] })
      renderTicked()
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Mark as read' }))
      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: middle,
          add: ['\\Seen'],
          remove: [],
        }),
      )
    })

    it('Flag in More sends the same flags as the button', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 9, error: null }] })
      renderTicked()
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Flag' }))
      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: middle,
          add: ['\\Flagged'],
          remove: [],
        }),
      )
    })

    it('Move to in More moves the ticked messages', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 501 }] })
      renderTicked()
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Move to' }))
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Projects' }))
      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'move',
          targets: middle,
          destFolder: 'Projects',
        }),
      )
    })

    it('with nothing ticked the header has no actions; Empty shows once in Trash', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey="Trash:9"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={[
            ...moveFolders,
            { name: 'Trash', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 3 },
          ]}
        />,
      )
      expect(screen.queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
      expect(screen.queryByRole('checkbox', { name: 'Select all visible messages' })).not.toBeInTheDocument()
      expect(screen.getAllByRole('button', { name: /^Empty .+…$/ })).toHaveLength(1)
      await userEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      expect(await screen.findByText('Empty Trash?')).toBeInTheDocument()
    })
  })
})
