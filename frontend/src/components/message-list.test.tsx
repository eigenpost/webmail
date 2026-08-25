import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { ApiError, BULK_ACTION_MAX_TARGETS } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { Folder, MessageSummary, SearchResult, SpecialFolders } from '@/lib/api-types'

vi.mock('@/hooks/use-messages', () => ({
  useMessages: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    setMessageFlags: vi.fn(),
    moveMessage: vi.fn(),
    searchMessages: vi.fn(),
    emptyTrash: vi.fn(),
    bulkMessageAction: vi.fn(),
    // Overridden to a small number (rather than the real 500) purely so the
    // batch-cap-guard test below can exceed it without rendering hundreds of real
    // rows — `api.test.ts` is the one place that asserts the real exported value
    // (500, matching specs/005's backend cap) unmocked.
    BULK_ACTION_MAX_TARGETS: 3,
  }
})

import { useMessages } from '@/hooks/use-messages'
import { bulkMessageAction, emptyTrash, moveMessage, searchMessages, setMessageFlags } from '@/lib/api'

const mockedUseMessages = vi.mocked(useMessages)
const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedSearchMessages = vi.mocked(searchMessages)
const mockedEmptyTrash = vi.mocked(emptyTrash)
const mockedBulkMessageAction = vi.mocked(bulkMessageAction)

function makeResult(overrides: Partial<UseMessagesResult>): UseMessagesResult {
  return {
    data: null,
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function summary(uid: number, subject: string, seen: boolean): MessageSummary {
  return {
    uid,
    envelope: { from: ['a@example.com'], to: ['b@example.com'], subject, date: '2026-07-24T10:00:00Z' },
    flags: seen ? ['\\Seen'] : [],
    size: 100,
  }
}

const page1: MessageSummary[] = [summary(10, 'Newest', true), summary(9, 'Middle', false)]
const page2: MessageSummary[] = [summary(8, 'Oldest', true)]

// A full 50-message page (PAGE_SIZE) so the "has more" heuristic (page length ==
// PAGE_SIZE means there may be another page) keeps "Load more" visible for the
// pagination tests below — page1 above is intentionally short and used only by tests
// that don't care about Load more's visibility.
const fullPage: MessageSummary[] = [
  summary(60, 'Newest', true),
  ...Array.from({ length: 48 }, (_, i) => summary(59 - i, `Filler ${i}`, true)),
  summary(9, 'Middle', false),
]

const bothSpecialFolders: SpecialFolders = { trash: 'Trash', archive: 'Archive' }

describe('MessageList', () => {
  beforeEach(() => {
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedSearchMessages.mockReset()
    mockedEmptyTrash.mockReset()
    mockedBulkMessageAction.mockReset()
  })

  it('renders a placeholder when no folder is selected', () => {
    mockedUseMessages.mockReturnValue(makeResult({}))

    render(
      <MessageList accountId="test" folder={null} selectedUid={null} onSelectMessage={vi.fn()} />,
    )
    expect(screen.getByText(/select a folder/i)).toBeInTheDocument()
  })

  it('renders an enabled search input above the messages', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByRole('searchbox', { name: /search mail/i })).toBeEnabled()
  })

  it('renders message subjects/from/date from data', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Middle')).toBeInTheDocument()
    expect(screen.getAllByText('a@example.com').length).toBe(2)
  })

  it('shows an unread indicator only for messages missing \\Seen', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getAllByLabelText('unread').length).toBe(1)
  })

  it('calls onSelectMessage with the full message when a message is clicked', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
    const onSelectMessage = vi.fn()

    render(
      <MessageList
        accountId="test"
        folder="INBOX"
        selectedUid={null}
        onSelectMessage={onSelectMessage}
      />,
    )
    fireEvent.click(screen.getByText('Newest'))

    expect(onSelectMessage).toHaveBeenCalledWith(page1[0])
  })

  it('highlights the selected message', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={9} onSelectMessage={vi.fn()} />,
    )

    const button = screen.getByText('Middle').closest('button')
    expect(button).toHaveAttribute('aria-current', 'true')
  })

  it('loads and appends the next page using the oldest loaded uid as the before cursor', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: page2 })
    })

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.queryByText('Oldest')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /load more/i }))

    expect(mockedUseMessages).toHaveBeenLastCalledWith('test', 'INBOX', { limit: 50, before: 9 })
    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Oldest')).toBeInTheDocument()
  })

  it('hides Load more once a page comes back shorter than the page size', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: [summary(1, 'Only one', true)] }))

    render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

    expect(screen.getByText('Only one')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /load more/i })).not.toBeInTheDocument()
  })

  it('hides Load more after the last page is exhausted mid-pagination', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: page2 })
    })

    render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

    expect(screen.getByRole('button', { name: /load more/i })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /load more/i }))

    expect(screen.getByText('Oldest')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /load more/i })).not.toBeInTheDocument()
  })

  it('renders a loading indicator on initial load', () => {
    mockedUseMessages.mockReturnValue(makeResult({ loading: true }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('renders an empty state when the folder has no messages', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: [] }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 401, code: 'reauth_required', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 404, code: 'not_found', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/folder not found/i)).toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    mockedUseMessages.mockReturnValue(makeResult({ error: new Error('boom') }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
  })

  describe('row actions', () => {
    it('reveals the action cluster on hover/focus via group-hover/group-focus-within classes', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const cluster = screen.getAllByRole('button', { name: 'Archive' })[0].parentElement
      expect(cluster?.className).toContain('opacity-0')
      expect(cluster?.className).toContain('group-hover:opacity-100')
      expect(cluster?.className).toContain('group-focus-within:opacity-100')
    })

    it('hides Archive when specialFolders.archive is null', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: 'Trash', archive: null }}
        />,
      )

      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.getAllByRole('button', { name: 'Delete' }).length).toBeGreaterThan(0)
    })

    it('hides Delete when specialFolders.trash is null', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: null, archive: 'Archive' }}
        />,
      )

      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('hides both Archive and Delete when specialFolders is not provided', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('shows Unarchive instead of Archive when viewing the Archive folder itself, moving the message to INBOX', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })

      render(
        <MessageList
          accountId="test"
          folder="Archive"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      expect(screen.queryAllByRole('button', { name: 'Archive' })).toHaveLength(0)
      fireEvent.click(screen.getAllByRole('button', { name: 'Unarchive' })[0])

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 10, 'INBOX'))
      await waitFor(() => expect(screen.getByText(/message moved to inbox/i)).toBeInTheDocument())
    })

    it('marks a message read via PATCH flags, does not trigger row selection, and notifies onFoldersChanged', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)
      const onSelectMessage = vi.fn()
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={onSelectMessage}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 9, ['\\Seen'], []))
      expect(onSelectMessage).not.toHaveBeenCalled()
      // Marking read/unread changes a folder's unseen count — the sidebar rail's
      // badge (App.tsx's shared useFolders call) has no other way to learn that.
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('marks a message unread via PATCH flags', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Mark as unread' })[0])

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 10, [], ['\\Seen']))
    })

    it('archives a message via move, removes it from the list, shows undo, and notifies onFoldersChanged', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Archive' })[0])

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Archive'))
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      expect(screen.getByText(/message archived/i)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
      // Archiving removes the message from this folder's unseen count (if it was
      // unread) and adds it to the destination's — the sidebar rail needs to know.
      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalled())
    })

    it('deletes (moves to trash) a message via move and removes it from the list', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 502 })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Delete' })[0])

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash'))
      await waitFor(() => expect(screen.getByText(/message moved to trash/i)).toBeInTheDocument())
    })

    it('undo moves the message back using its destination-folder UID, not the stale original UID', async () => {
      // IMAP UIDs are only unique within one mailbox: message 10 becomes UID 501 once
      // archived into "Archive". Undo MUST address it there as 501, never as 10 --
      // reusing 10 could hit a completely different message that now holds that UID
      // number in "Archive".
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 }).mockResolvedValueOnce({ newUid: 10 })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Archive' })[0])
      await waitFor(() => expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument())

      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX'))
      await waitFor(() => expect(screen.getByText('Newest')).toBeInTheDocument())
    })

    it('does not offer Undo when the server does not report a destination UID (no UIDPLUS)', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: null })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Archive' })[0])

      await waitFor(() => expect(screen.getByText(/message archived/i)).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('calls onMessageRemoved with the next message when the removed message was selected', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 503 })
      const onMessageRemoved = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={10}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onMessageRemoved={onMessageRemoved}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Archive' })[0])

      await waitFor(() => expect(onMessageRemoved).toHaveBeenCalledWith(page1[1]))
    })

    it('renders a distinct message for imap_unavailable action failures', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }),
      )

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Archive' })[0])

      await waitFor(() => expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument())
    })

    it('renders a distinct message for reauth_required action failures', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSetMessageFlags.mockRejectedValueOnce(
        new ApiError({ status: 401, code: 'reauth_required', message: 'x' }),
      )

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Mark as read' })[0])

      await waitFor(() => expect(screen.getByText(/sign in again/i)).toBeInTheDocument())
    })

    it('renders a distinct message for not_found action failures', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getAllByRole('button', { name: 'Delete' })[0])

      await waitFor(() => expect(screen.getByText(/message not found/i)).toBeInTheDocument())
    })
  })

  describe('row redesign (US2)', () => {
    const NOW = new Date(2026, 6, 31, 14, 30, 0) // Jul 31 2026, 2:30 PM local

    beforeEach(() => {
      vi.useFakeTimers()
      vi.setSystemTime(NOW)
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it("shows a compact time-only timestamp for a message received earlier today", () => {
      const earlierToday = new Date(2026, 6, 31, 9, 41, 0).toISOString()
      const todays: MessageSummary[] = [
        {
          uid: 1,
          envelope: { from: ['a@example.com'], to: ['b@example.com'], subject: 'Today', date: earlierToday },
          flags: ['\\Seen'],
          size: 100,
        },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: todays }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      // Compact time-only (e.g. "9:41 AM"), never the old full verbose date-and-time
      // string `Date.prototype.toLocaleString()` used to produce.
      expect(screen.getByText(/^\d{1,2}:\d{2}\s?[AP]M$/i)).toBeInTheDocument()
      expect(screen.queryByText(/2026/)).not.toBeInTheDocument()
    })

    it('truncates a very long subject with an ellipsis instead of wrapping or overflowing the row', () => {
      const longSubject =
        'This is an extremely long subject line that would otherwise wrap to a second line or overflow the row if it were not truncated cleanly with an ellipsis'
      const longSubjectData: MessageSummary[] = [
        {
          uid: 1,
          envelope: { from: ['a@example.com'], to: ['b@example.com'], subject: longSubject, date: '2026-07-24T10:00:00Z' },
          flags: ['\\Seen'],
          size: 100,
        },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: longSubjectData }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      const subjectEl = screen.getByText(longSubject)
      // `truncate` (Tailwind's overflow-hidden/text-ellipsis/whitespace-nowrap) only
      // actually ellipsizes a flex child when the flex chain constrains its width —
      // `min-w-0` overrides the browser's default `min-width: auto` flex-item floor
      // that would otherwise let long text force the row wider instead of clipping.
      expect(subjectEl.className).toContain('truncate')
      expect(subjectEl.className).toContain('min-w-0')
      expect(subjectEl.className).not.toMatch(/whitespace-normal|break-words/)
    })

    it('renders the hover/focus action-button cluster with clean, non-overlapping spacing', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const markAsReadButton = screen.getAllByRole('button', { name: 'Mark as read' })[0]
      const cluster = markAsReadButton.parentElement as HTMLElement
      // Every button in the cluster gets a real gap between it and its neighbors —
      // not just touching icons — so the group never reads as cramped/overlapping.
      expect(cluster.className).toContain('gap-1')
      expect(cluster.children.length).toBeGreaterThan(1)
      // The compact timestamp fades out exactly as the cluster fades in (both driven
      // by the same group-hover/group-focus-within state), so the revealed buttons
      // never render on top of visible timestamp text.
      const row = cluster.closest('li')
      const timestamp = row?.querySelector('.tabular-nums')
      expect(timestamp?.className).toContain('group-hover:opacity-0')
      expect(timestamp?.className).toContain('group-focus-within:opacity-0')
    })
  })

  describe('search', () => {
    function makeSearchResult(uid: number, subject: string, folder: string, seen: boolean): SearchResult {
      return { folder, message: summary(uid, subject, seen) }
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

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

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

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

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

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'nomatch' } })
      await flush(300)

      expect(screen.getByText(/no messages match/i)).toBeInTheDocument()
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
    })

    it('clearing the search input returns to the normal unfiltered folder view', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValueOnce({
        results: [makeSearchResult(77, 'Found it', 'INBOX', true)],
      })

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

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

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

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
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'found' } })
      await flush(300)
      expect(screen.getByText('Found it')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
      await flush()

      expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'Projects', 77, ['\\Seen'], [])

      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      await flush()

      expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Projects', 77, 'Trash')
      expect(screen.queryByText('Found it')).not.toBeInTheDocument()
      expect(screen.getByText(/message moved to trash/i)).toBeInTheDocument()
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
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      expect(screen.getByText('Newest')).toBeInTheDocument()
      expect(screen.getByText('Middle')).toBeInTheDocument()

      let next: MessageSummary | null | undefined
      act(() => {
        next = ref.current?.removeMessage(10)
      })

      expect(next).toEqual(page1[1])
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
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      let next: MessageSummary | null | undefined
      act(() => {
        next = ref.current?.removeMessage(1)
      })

      expect(next).toBeNull()
    })
  })

  describe('empty trash', () => {
    it('shows "Empty trash" only while viewing the folder specialFolders.trash resolves to', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      const { rerender } = render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )
      expect(screen.queryByRole('button', { name: /empty trash/i })).not.toBeInTheDocument()

      rerender(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )
      expect(screen.getByRole('button', { name: /empty trash/i })).toBeInTheDocument()
    })

    it('empties trash on confirm, clearing the list, and does nothing on cancel', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedEmptyTrash.mockResolvedValueOnce(undefined)
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      expect(screen.getByText('Newest')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /empty trash/i }))
      expect(await screen.findByText('Empty trash?')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      await waitFor(() => expect(screen.queryByText('Empty trash?')).not.toBeInTheDocument())
      expect(mockedEmptyTrash).not.toHaveBeenCalled()
      expect(screen.getByText('Newest')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /empty trash/i }))
      const dialog = await screen.findByRole('alertdialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Empty trash' }))

      await waitFor(() => expect(mockedEmptyTrash).toHaveBeenCalledWith('test'))
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      expect(screen.getByText(/no messages in this folder/i)).toBeInTheDocument()
      expect(onFoldersChanged).toHaveBeenCalled()
    })

    it('surfaces an empty-trash failure inline and keeps the confirmation open', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedEmptyTrash.mockRejectedValueOnce(
        new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
      )

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getByRole('button', { name: /empty trash/i }))
      const dialog = await screen.findByRole('alertdialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Empty trash' }))

      await waitFor(() => expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument())
      expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    })
  })

  describe('bulk select (US5)', () => {
    function folder(name: string): Folder {
      return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 }
    }

    const allFolders: Folder[] = [folder('INBOX'), folder('Archive'), folder('Projects')]

    /** Selects `optionName` from the bulk "Move to…" picker — `userEvent`, not a raw
     * `fireEvent.click`, mirroring `copy-to-folder-dialog.test.tsx`'s own note: `@base-
     * ui/react`'s Select popup only commits a selection from a fuller pointer sequence. */
    async function chooseMoveDestination(user: ReturnType<typeof userEvent.setup>, optionName: string) {
      await user.click(screen.getByRole('combobox', { name: /move to folder/i }))
      await user.click(await screen.findByRole('option', { name: optionName }))
    }

    it('toggles an individual row via its own checkbox, updating the selection count', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('Select messages')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).toBeChecked()
      expect(screen.getByText('1 selected')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).not.toBeChecked()
      expect(screen.getByText('Select messages')).toBeInTheDocument()
    })

    it('a row checkbox click does not also open the message', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={onSelectMessage} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(onSelectMessage).not.toHaveBeenCalled()
    })

    it('"select all visible" selects every currently-rendered row, and toggling it again clears them', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))

      expect(screen.getByText('2 selected')).toBeInTheDocument()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).toBeChecked()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' })).toBeChecked()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Deselect all visible messages' }))

      expect(screen.getByText('Select messages')).toBeInTheDocument()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).not.toBeChecked()
    })

    it('applies a bulk mark-read action to every selected message and clears the selection on full success', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null },
          { folder: 'INBOX', uid: 9, error: null },
        ],
      })
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      fireEvent.click(screen.getByRole('button', { name: /mark read/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [
            { folder: 'INBOX', uid: 10 },
            { folder: 'INBOX', uid: 9 },
          ],
          add: ['\\Seen'],
          remove: [],
        }),
      )
      // Full success clears the selection (FR-017) — the bar collapses back to its
      // resting "Select messages" state.
      await waitFor(() => expect(screen.getByText('Select messages')).toBeInTheDocument())
      expect(onFoldersChanged).toHaveBeenCalled()
    })

    it('applies a bulk mark-unread action with the opposite set_flags request', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: /mark unread/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10 }],
          add: [],
          remove: ['\\Seen'],
        }),
      )
    })

    it('applies a bulk flag action', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: /^flag$/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10 }],
          add: ['\\Flagged'],
          remove: [],
        }),
      )
    })

    it('applies a bulk unflag action', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: /^unflag$/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10 }],
          add: [],
          remove: ['\\Flagged'],
        }),
      )
    })

    it('applies a bulk move action once a destination is chosen from the "Move to…" picker, removing moved rows', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 10, error: null, newUid: 900 }],
      })
      const user = userEvent.setup()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          folders={allFolders}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      await chooseMoveDestination(user, 'Projects')

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'move',
          targets: [{ folder: 'INBOX', uid: 10 }],
          destFolder: 'Projects',
        }),
      )
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
    })

    it('does not offer a Move destination when no folder list is available', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.queryByRole('combobox', { name: /move to folder/i })).not.toBeInTheDocument()
    })

    it('applies a bulk delete action, moving every selected message to trash', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null },
          { folder: 'INBOX', uid: 9, error: null },
        ],
      })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedUid={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      fireEvent.click(screen.getByRole('button', { name: /delete selected/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'delete',
          targets: [
            { folder: 'INBOX', uid: 10 },
            { folder: 'INBOX', uid: 9 },
          ],
        }),
      )
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
    })

    it('does not offer bulk Delete when specialFolders.trash is unavailable', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.queryByRole('button', { name: /delete selected/i })).not.toBeInTheDocument()
    })

    it('reports per-message success/failure on a mixed bulk result and keeps the selection so the user can retry', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null },
          { folder: 'INBOX', uid: 9, error: 'imap_unavailable: connection reset' },
        ],
      })

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      fireEvent.click(screen.getByRole('button', { name: /mark read/i }))

      await waitFor(() => expect(screen.getByText(/1 of 2 selected messages/i)).toBeInTheDocument())
      const failureBanner = screen.getByRole('alert')
      expect(within(failureBanner).getByText(/middle/i)).toBeInTheDocument()
      expect(within(failureBanner).getByText(/imap_unavailable: connection reset/i)).toBeInTheDocument()
      // Partial failure leaves the selection in place — the person can see exactly
      // what failed rather than having it silently cleared out from under them.
      expect(screen.getByText('2 selected')).toBeInTheDocument()
    })

    it('blocks submission and warns instead of sending an over-cap bulk request', async () => {
      // `BULK_ACTION_MAX_TARGETS` is mocked to 3 for this test file (see the
      // `vi.mock('@/lib/api', ...)` factory above) so this only needs 4 real rows to
      // exceed it, rather than rendering hundreds of rows just to prove the guard.
      const overCapMessages: MessageSummary[] = Array.from({ length: BULK_ACTION_MAX_TARGETS + 1 }, (_, i) =>
        summary(i + 1, `Message ${i + 1}`, true),
      )
      mockedUseMessages.mockReturnValue(makeResult({ data: overCapMessages }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      expect(screen.getByText(`${BULK_ACTION_MAX_TARGETS + 1} selected`)).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /mark read/i }))

      expect(screen.getByText(new RegExp(`up to ${BULK_ACTION_MAX_TARGETS} messages`, 'i'))).toBeInTheDocument()
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
    })

    it('clears the whole selection via the bulk bar\'s Clear control', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      expect(screen.getByText('2 selected')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Clear' }))

      expect(screen.getByText('Select messages')).toBeInTheDocument()
    })

    it('clears the selection on folder navigation', () => {
      // One stable array reference per distinct folder (rather than a single static
      // `mockReturnValue`, or a fresh array on every call) — the component's own
      // `data`-dependent effect only needs to see a *new* `data` reference once, the
      // first time a given folder's data loads, the same way a real `useMessages` call
      // returns a stable reference across re-renders of the same folder/window; a
      // reference that changed on every render would re-trigger that effect every
      // render and loop forever.
      const dataByFolder = new Map<string, MessageSummary[]>()
      mockedUseMessages.mockImplementation((_accountId: string, renderFolder: string | null) => {
        if (renderFolder === null) return makeResult({})
        if (!dataByFolder.has(renderFolder)) {
          dataByFolder.set(renderFolder, [...page1])
        }
        return makeResult({ data: dataByFolder.get(renderFolder) })
      })

      const { rerender } = render(
        <MessageList accountId="test" folder="INBOX" selectedUid={null} onSelectMessage={vi.fn()} />,
      )
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
      expect(screen.getByText('2 selected')).toBeInTheDocument()

      rerender(<MessageList accountId="test" folder="Archive" selectedUid={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('Select messages')).toBeInTheDocument()
    })
  })
})
