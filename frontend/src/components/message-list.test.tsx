import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { createRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { ApiError } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { MessageSummary, SearchResult, SpecialFolders } from '@/lib/api-types'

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
  }
})

import { useMessages } from '@/hooks/use-messages'
import { emptyTrash, moveMessage, searchMessages, setMessageFlags } from '@/lib/api'

const mockedUseMessages = vi.mocked(useMessages)
const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedSearchMessages = vi.mocked(searchMessages)
const mockedEmptyTrash = vi.mocked(emptyTrash)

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
})
