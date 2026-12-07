/** MessageList: search, one message in several folders, and the imperative handle. */
import { act, screen, fireEvent, waitFor } from '@testing-library/react'
import { createRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { ApiError } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { SearchResult } from '@eigenpost/api/types'
import type { ListRow } from './list-state'
import {
  FakeIntersectionObserver,
  bothSpecialFolders,
  makeResult,
  page1,
  pressOnOpenRow,
  render,
  searchFor,
  summary,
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

  describe('search', () => {
    function makeSearchResult(uid: number, subject: string, folder: string, seen: boolean): SearchResult {
      return { folder, uidValidity: 4, message: summary(uid, subject, seen) }
    }

    // With fake timers active, `waitFor`'s own internal polling (built on the same
    // faked `setTimeout`) never fires on its own — so instead of `waitFor`, every
    // interaction below is followed by an explicit flush: `advanceTimersByTimeAsync`
    // both advances any pending debounce timer *and* drains the microtask queue
    // (needed for the already-mocked-resolved `searchMessages`/`setMessageFlags`/
    // `moveMessage` promises to actually settle and commit their state updates).
    async function flush(ms = 0) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(ms)
      })
    }

    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('debounces the search input rather than firing a request per keystroke', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValue({ results: [] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const input = screen.getByRole('searchbox', { name: /search mail/i })
      fireEvent.change(input, { target: { value: 'i' } })
      fireEvent.change(input, { target: { value: 'in' } })
      fireEvent.change(input, { target: { value: 'inv' } })

      expect(mockedSearchMessages).not.toHaveBeenCalled()

      await flush(300)

      expect(mockedSearchMessages).toHaveBeenCalledTimes(1)
      expect(mockedSearchMessages).toHaveBeenCalledWith('test', { q: 'inv', scope: 'folder', folder: 'INBOX' })
    })

    it('toggling the scope switch re-queries with scope: all_folders', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValue({ results: [] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'invoice' } })
      await flush(300)
      expect(mockedSearchMessages).toHaveBeenCalledTimes(1)

      fireEvent.click(screen.getByRole('switch'))
      await flush()

      expect(mockedSearchMessages).toHaveBeenLastCalledWith('test', {
        q: 'invoice',
        scope: 'all_folders',
        folder: 'INBOX',
      })
    })

    it('renders a distinct empty-results state when a search matches nothing', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValueOnce({ results: [] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'nomatch' } })
      await flush(300)

      expect(screen.getByText(/no messages match/i)).toBeInTheDocument()
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
    })

    it('never shows the no-match state between loading and the results', async () => {
      // Real timers, and the results land in waitFor, outside act: React then schedules its work
      // as a browser would, so the DOM between two tasks is what a paint could show.
      vi.useRealTimers()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      let answer: (response: { results: SearchResult[] }) => void = () => {}
      mockedSearchMessages.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))

      const { container } = render(
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
      )
      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await waitFor(() => expect(mockedSearchMessages).toHaveBeenCalledTimes(1))

      // The DOM after each change has settled, before anything could paint it.
      const settled: string[] = []
      const observer = new MutationObserver(() => settled.push(container.textContent ?? ''))
      observer.observe(container, { childList: true, subtree: true, characterData: true })

      answer({ results: [makeSearchResult(77, 'Found it', 'INBOX', true)] })
      await waitFor(() => expect(screen.getByText('Found it')).toBeInTheDocument())
      observer.disconnect()

      expect(settled.length).toBeGreaterThan(0)
      expect(settled.filter((text) => /no messages match/i.test(text))).toEqual([])
    })

    it('clearing the search input returns to the normal unfiltered folder view', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValueOnce({
        results: [makeSearchResult(77, 'Found it', 'INBOX', true)],
      })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const input = screen.getByRole('searchbox', { name: /search mail/i })
      fireEvent.change(input, { target: { value: 'found' } })
      await flush(300)

      expect(screen.getByText('Found it')).toBeInTheDocument()
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()

      fireEvent.change(input, { target: { value: '' } })
      await flush(300)

      expect(screen.getByText('Newest')).toBeInTheDocument()
      expect(screen.queryByText('Found it')).not.toBeInTheDocument()
    })

    it('shows each result labeled with its source folder once scoped to all folders', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValue({
        results: [makeSearchResult(77, 'Found it', 'Projects', true)],
      })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await flush(300)
      expect(screen.getByText('Found it')).toBeInTheDocument()
      expect(screen.queryByText('Projects')).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('switch'))
      await flush()

      expect(screen.getByText('Projects')).toBeInTheDocument()
    })

    it('a rendered search result supports the existing mark-read/archive/delete row actions, acting on the result’s own folder', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValueOnce({
        results: [makeSearchResult(77, 'Found it', 'Projects', false)],
      })
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 900 })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="Projects:77"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await flush(300)
      expect(screen.getByText('Found it')).toBeInTheDocument()

      pressOnOpenRow('u')
      await flush()

      expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'Projects', 77, ['\\Seen'], [], 4)

      pressOnOpenRow('#')
      await flush()

      expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Projects', 77, 'Trash', 4)
      expect(screen.queryByText('Found it')).not.toBeInTheDocument()
      expect(screen.getByRole('status')).toHaveTextContent(/^Deleted/)
    })

    it('moving the open search result calls onMessageRemoved with the next result', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const next = makeSearchResult(76, 'Next hit', 'INBOX', true)
      mockedSearchMessages.mockResolvedValueOnce({
        results: [makeSearchResult(77, 'Found it', 'INBOX', false), next],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 900 })
      const onMessageRemoved = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:77"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onMessageRemoved={onMessageRemoved}
        />,
      )

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await flush(300)

      pressOnOpenRow('e')
      await flush()

      expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 77, 'Archive', 4)
      expect(onMessageRemoved).toHaveBeenCalledTimes(1)
      expect(onMessageRemoved).toHaveBeenCalledWith(next)
    })

    it('moving the open search result opens the next result in its own folder', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValueOnce({
        results: [makeSearchResult(77, 'Found it', 'INBOX', false), makeSearchResult(76, 'Elsewhere', 'Projects', true)],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 900 })
      const onMessageRemoved = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:77"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onMessageRemoved={onMessageRemoved}
        />,
      )

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await flush(300)

      pressOnOpenRow('e')
      await flush()

      expect(onMessageRemoved).toHaveBeenCalledTimes(1)
      expect(onMessageRemoved).toHaveBeenCalledWith(makeSearchResult(76, 'Elsewhere', 'Projects', true))
    })
  })

  describe('message identity across folders', () => {
    // Two all-folders results that share UID 17.
    const archived: SearchResult = { folder: 'Archive', uidValidity: 4, message: summary(17, 'In archive', false) }
    const inInbox: SearchResult = { folder: 'INBOX', uidValidity: 7, message: summary(17, 'In inbox', false) }

    async function searchAllFolders() {
      await searchFor('hit')
      await screen.findByText('In archive')
    }

    beforeEach(() => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValue({ results: [archived, inInbox] })
    })

    it('opening one highlights only that row', async () => {
      render(<MessageList accountId="test" folder="INBOX" selectedKey="Archive:17" onSelectMessage={vi.fn()} />)
      await searchAllFolders()

      expect(screen.getByText('In archive').closest('button')).toHaveAttribute('aria-current', 'true')
      expect(screen.getByText('In inbox').closest('button')).not.toHaveAttribute('aria-current')
    })

    it('checking one selects only that row', async () => {
      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
      await searchAllFolders()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: In archive' }))

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: In archive' })).toBeChecked()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: In inbox' })).not.toBeChecked()
      expect(screen.getByText('1 selected')).toBeInTheDocument()
    })

    it("onSelectMessage receives the result's own folder", async () => {
      const onSelectMessage = vi.fn()
      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={onSelectMessage} />)
      await searchAllFolders()

      fireEvent.click(screen.getByText('In archive'))

      expect(onSelectMessage).toHaveBeenCalledWith(archived)
    })

    it("the open result's actions use its own folder", async () => {
      mockedSetMessageFlags.mockResolvedValue(undefined)
      render(<MessageList accountId="test" folder="INBOX" selectedKey="Archive:17" onSelectMessage={vi.fn()} />)
      await searchAllFolders()

      pressOnOpenRow('u')

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'Archive', 17, ['\\Seen'], [], 4))
      expect(mockedSetMessageFlags).toHaveBeenCalledTimes(1)
    })

    it('reports the shown order with each row’s folder, search results included', async () => {
      const onMessagesChanged = vi.fn()
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          onMessagesChanged={onMessagesChanged}
        />,
      )
      expect(onMessagesChanged).toHaveBeenLastCalledWith(
        page1.map((message) => ({ folder: 'INBOX', message, uidValidity: 7 })),
        false,
        false,
      )

      await searchAllFolders()

      // Search mode reports an empty list first, then its results: under a full parallel run the
      // check can land between the two.
      await waitFor(() => expect(onMessagesChanged).toHaveBeenLastCalledWith([archived, inInbox], true, false))
    })
  })

  describe('imperative handle (removeMessage)', () => {
    it('removes the given uid from the list and returns the next sensible message', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const ref = createRef<MessageListHandle>()

      render(
        <MessageList
          ref={ref}
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      expect(screen.getByText('Newest')).toBeInTheDocument()
      expect(screen.getByText('Middle')).toBeInTheDocument()

      let next: ListRow | null | undefined
      act(() => {
        next = ref.current?.removeMessage('INBOX', 10)
      })

      expect(next).toEqual({ folder: 'INBOX', message: page1[1], uidValidity: 7 })
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
    })

    it('returns null when removing the last remaining message', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: [summary(1, 'Only one', true)] }))
      const ref = createRef<MessageListHandle>()

      render(
        <MessageList
          ref={ref}
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      let next: ListRow | null | undefined
      act(() => {
        next = ref.current?.removeMessage('INBOX', 1)
      })

      expect(next).toBeNull()
    })

    it('restoreMessage puts a removed row back under its new UID', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const ref = createRef<MessageListHandle>()

      render(
        <MessageList
          ref={ref}
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      act(() => {
        ref.current?.removeMessage('INBOX', 10)
      })
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()

      act(() => ref.current?.restoreMessage('INBOX', 10, 99, 7))
      expect(screen.getByText('Newest')).toBeInTheDocument()

      // Once only: a second call has no removed row to restore.
      act(() => ref.current?.restoreMessage('INBOX', 10, 100, 7))
      expect(screen.getAllByText('Newest')).toHaveLength(1)
    })
  })

  describe('imperative handle (reloadIfFailed)', () => {
    function renderWith(result: MockResult) {
      mockedUseMessages.mockReturnValue(result)
      const ref = createRef<MessageListHandle>()
      render(<MessageList ref={ref} accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
      return ref
    }

    it('reloads a failed first page with no rows, once', () => {
      const refetch = vi.fn()
      const ref = renderWith(
        makeResult({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }), refetch }),
      )
      const before = refetch.mock.calls.length

      act(() => ref.current?.reloadIfFailed())
      act(() => ref.current?.reloadIfFailed())

      expect(refetch.mock.calls.length - before).toBe(1)
    })

    it('leaves a list with rows alone', () => {
      const refetch = vi.fn()
      const ref = renderWith(makeResult({ data: page1, refetch }))
      const before = refetch.mock.calls.length

      act(() => ref.current?.reloadIfFailed())

      expect(refetch.mock.calls.length - before).toBe(0)
    })
  })

})
