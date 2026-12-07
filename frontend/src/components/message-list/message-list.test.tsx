/** MessageList: loading, rows, row actions, keyboard and the row design. */
import { act, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, useLayoutEffect } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { ApiError } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { MessageSummary } from '@eigenpost/api/types'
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

import {
  bulkMessageAction,
  deleteAll,
  fetchPreviews,
  moveMessage,
  permanentlyDeleteMessage,
  searchMessages,
  setMessageFlags,
} from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedPermanentlyDeleteMessage = vi.mocked(permanentlyDeleteMessage)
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

  it('renders a placeholder when no folder is selected', () => {
    mockedUseMessages.mockReturnValue(makeResult({}))

    render(
      <MessageList accountId="test" folder={null} selectedKey={null} onSelectMessage={vi.fn()} />,
    )
    expect(screen.getByText(/select a folder/i)).toBeInTheDocument()
  })

  it('keeps the menu button while there is no folder (folders loading or failed)', () => {
    mockedUseMessages.mockReturnValue(makeResult({}))
    const onMenu = vi.fn()

    render(
      <MessageList
        accountId="test"
        folder={null}
        selectedKey={null}
        onSelectMessage={vi.fn()}
        menuButton={<button type="button" onClick={onMenu}>Menu</button>}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: 'Menu' }))
    expect(onMenu).toHaveBeenCalledOnce()
  })

  it('shows the menu button in the folder header', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList
        accountId="test"
        folder="INBOX"
        selectedKey={null}
        onSelectMessage={vi.fn()}
        menuButton={<button type="button">Menu</button>}
      />,
    )

    expect(screen.getAllByRole('button', { name: 'Menu' })).toHaveLength(1)
  })

  it('renders an enabled search input above the messages', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByRole('searchbox', { name: /search mail/i })).toBeEnabled()
  })

  it('renders message subjects/from/date from data', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Middle')).toBeInTheDocument()
    expect(screen.getAllByText('a@example.com').length).toBe(2)
  })

  it('shows an unread indicator only for messages missing \\Seen', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getAllByRole('img', { name: 'Unread' }).length).toBe(1)
  })

  it('exposes the unread dot to assistive tech as an image named Unread', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    const unreadRow = screen.getByText('Middle').closest('button')
    const readRow = screen.getByText('Newest').closest('button')
    if (!unreadRow || !readRow) throw new Error('row buttons not found')
    expect(within(unreadRow).getByRole('img', { name: 'Unread' })).toBeInTheDocument()
    expect(within(readRow).queryByRole('img', { name: 'Unread' })).toBeNull()
  })

  it('calls onSelectMessage with the full message when a message is clicked', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
    const onSelectMessage = vi.fn()

    render(
      <MessageList
        accountId="test"
        folder="INBOX"
        selectedKey={null}
        onSelectMessage={onSelectMessage}
      />,
    )
    fireEvent.click(screen.getByText('Newest'))

    expect(onSelectMessage).toHaveBeenCalledWith({ folder: 'INBOX', message: page1[0], uidValidity: 7 })
  })

  it('highlights the selected message', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey="INBOX:9" onSelectMessage={vi.fn()} />,
    )

    const button = screen.getByText('Middle').closest('button')
    expect(button).toHaveAttribute('aria-current', 'true')
  })

  it("never shows or acts on the previous folder's rows as the new folder's", () => {
    mockedUseMessages.mockImplementation((_accountId: string, renderFolder: string | null) =>
      renderFolder === 'INBOX' ? makeResult({ data: page1 }) : makeResult({ loading: true }),
    )
    const onSelectMessage = vi.fn()
    // Runs at every commit the rerender causes, before the list's own reset effect:
    // records the rows on screen and clicks one if there is any.
    const shownAtCommit: string[][] = []
    let armed = false
    function Probe() {
      useLayoutEffect(() => {
        if (!armed) return
        const rows = Array.from(document.querySelectorAll<HTMLElement>('[data-row-key]'))
        shownAtCommit.push(rows.map((row) => row.dataset.rowKey ?? ''))
        if (rows.length > 0) fireEvent.click(screen.getByText('Newest'))
      })
      return null
    }

    const { rerender } = render(
      <>
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={onSelectMessage} />
        <Probe />
      </>,
    )
    expect(screen.getByText('Newest')).toBeInTheDocument()
    armed = true

    rerender(
      <>
        <MessageList accountId="test" folder="Archive" selectedKey={null} onSelectMessage={onSelectMessage} />
        <Probe />
      </>,
    )

    expect(shownAtCommit.flat()).toEqual([])
    expect(onSelectMessage).not.toHaveBeenCalled()
    expect(screen.queryByText('Newest')).not.toBeInTheDocument()
    expect(screen.getByText('Loading messages…')).toBeInTheDocument()
  })

  it('loads and appends the next page using the last loaded message as the (date, uid) cursor', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: page2 })
    })

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.queryByText('Oldest')).not.toBeInTheDocument()

    triggerLoadMoreIntersection()

    expect(mockedUseMessages).toHaveBeenLastCalledWith('test', 'INBOX', {
      limit: 50,
      before: 9,
      beforeDate: '2026-07-24T10:00:00Z',
    })
    expect(screen.getByText('Newest')).toBeInTheDocument()
    expect(screen.getByText('Oldest')).toBeInTheDocument()
  })

  it('scrolls in a plain element that is no Tab stop of its own, and still loads more at its bottom', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) =>
      makeResult({ data: win.before === undefined ? fullPage : page2 }),
    )
    render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

    const scroller = screen.getByText('Newest').closest('[data-slot="scroll-area-viewport"]')
    expect(scroller).not.toBeNull()
    // Chrome makes a scroller a Tab stop unless it opts out; jsdom doesn't model that, so the
    // opt-out itself is what's checked. The rows carry focus.
    expect(scroller).toHaveAttribute('tabindex', '-1')

    // Load-more watches the sentinel within the scroller, so reaching its bottom is what counts.
    const observer = FakeIntersectionObserver.instances[FakeIntersectionObserver.instances.length - 1]
    expect(observer.root).toBe(scroller)
    const sentinel = observer.observe.mock.lastCall?.[0] as Element | undefined
    expect(sentinel !== undefined && scroller?.contains(sentinel)).toBe(true)

    triggerLoadMoreIntersection()
    expect(screen.getByText('Oldest')).toBeInTheDocument()
  })

  // Regression: scrolling on before a page's previews arrived used to leave that
  // page's rows on the placeholder forever (the next page's load cancelled them).
  it("fills a page's previews even after the next page has loaded", async () => {
    // Built once: the list reloads on every new `data` array, so a mock that
    // returned fresh arrays per render would loop forever.
    const pending = (rows: MessageSummary[]) => rows.map((m) => ({ ...m, snippet: '', previewPending: true }))
    const pendingFirst = pending(fullPage)
    const pendingSecond = pending(page2)
    let resolveFirst: (p: Record<number, string>) => void = () => {}
    vi.mocked(fetchPreviews).mockReset()
    vi.mocked(fetchPreviews)
      .mockReturnValueOnce(new Promise((r) => (resolveFirst = r)))
      .mockResolvedValueOnce(Object.fromEntries(page2.map((m) => [m.uid, `preview ${m.uid}`])))
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) =>
      makeResult({ data: win.before === undefined ? pendingFirst : pendingSecond }),
    )

    render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
    triggerLoadMoreIntersection()
    await waitFor(() => expect(fetchPreviews).toHaveBeenCalledTimes(2))

    // Page 1's previews come back last.
    await act(async () => resolveFirst(Object.fromEntries(fullPage.map((m) => [m.uid, `preview ${m.uid}`]))))

    await waitFor(() => expect(screen.queryByTestId('preview-pending')).not.toBeInTheDocument())
    expect(screen.getByText(`preview ${fullPage[0]!.uid}`)).toBeInTheDocument()
    expect(screen.getByText(`preview ${page2[0]!.uid}`)).toBeInTheDocument()
  })

  it('hides the load-more sentinel once a page comes back shorter than the page size', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: [summary(1, 'Only one', true)] }))

    render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

    expect(screen.getByText('Only one')).toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('hides the load-more sentinel after the last page is exhausted mid-pagination', () => {
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: page2 })
    })

    render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

    expect(screen.getByRole('status')).toBeInTheDocument()
    triggerLoadMoreIntersection()

    expect(screen.getByText('Oldest')).toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('does not append a page twice when the sentinel fires again before the previous page lands', () => {
    // Regression test for the race `handleLoadMore`'s own comment calls out: since
    // the observer effect re-observes on every render, two intersection events can
    // fire for the same in-flight page before its data ever arrives. `data: null` +
    // `loading: true` models that pending window without a real Promise — the
    // component's own `data === null` early-return (in the effect that appends
    // pages) means it never resets `isLoadMoreRef`, so a second sentinel fire while
    // still pending must be a no-op; once the page actually lands, it should be
    // appended exactly once.
    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: null, loading: true })
    })

    const { rerender } = render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    triggerLoadMoreIntersection()
    // Fires again while the first load-more's page is still pending (`data: null`
    // above) — this is the exact back-to-back scenario the ref guard exists for.
    triggerLoadMoreIntersection()

    mockedUseMessages.mockImplementation((_accountId: string, _folder: string | null, win: MessageWindow) => {
      if (win.before === undefined) {
        return makeResult({ data: fullPage })
      }
      return makeResult({ data: page2 })
    })
    rerender(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

    expect(screen.getAllByText('Oldest')).toHaveLength(1)
  })

  it('renders a loading indicator on initial load', () => {
    mockedUseMessages.mockReturnValue(makeResult({ loading: true }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('renders an empty state when the folder has no messages', () => {
    mockedUseMessages.mockReturnValue(makeResult({ data: [] }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 409, code: 'reauth_required', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/password changed/i)).toBeInTheDocument()
  })

  it('renders a distinct message for not_found', () => {
    mockedUseMessages.mockReturnValue(
      makeResult({ error: new ApiError({ status: 404, code: 'not_found', message: 'x' }) }),
    )

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/folder not found/i)).toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    mockedUseMessages.mockReturnValue(makeResult({ error: new Error('boom') }))

    render(
      <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
    )

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
  })

  describe('row actions', () => {
    it("keeps a row's own avatar-checkbox circular with visible initials by default, turning into a letter-free square only while the avatar itself is hovered", () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const checkbox = screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })
      // `size-8` is fixed (never conditional), so the row's text column never reflows.
      // Hovering the row changes nothing; only hovering the avatar squares it.
      expect(checkbox.className).toContain('size-8')
      expect(checkbox.className).toContain('rounded-full')
      expect(checkbox.className).toContain('pointer-fine:hover:rounded-lg')
      expect(checkbox.className).not.toContain('group-hover:')
      expect(checkbox.className).not.toContain('group-focus-within:')
      // Excluded from sequential Tab order on purpose — every row would otherwise
      // add its own checkbox as a second Tab stop alongside the roving row button.
      // Still fully operable via click/tap or the "x" keyboard shortcut.
      expect(checkbox).toHaveAttribute('tabindex', '-1')

      const initials = checkbox.querySelector('span')
      expect(initials?.textContent).toBe('A@')
      // Hidden while the avatar is hovered with a fine pointer only; keyboard focus keeps
      // them.
      expect(initials?.className).toContain('pointer-fine:group-hover/avatar:opacity-0')
      expect(initials?.className).not.toContain('group-focus-within:opacity-0')
    })

    it("leaves the currently open row's avatar-checkbox round with its initials: one open-row style", () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey="INBOX:10" onSelectMessage={vi.fn()} />)

      const openCheckbox = screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })
      expect(openCheckbox.className).toContain('rounded-full')
      // The list toolbar no longer acts on the open message, so no ring.
      expect(openCheckbox.className).not.toContain('ring-primary/50')

      // The open row keeps its initials; only hovering the avatar hides them.
      const initials = openCheckbox.querySelector('span')
      expect(initials?.className).not.toMatch(/(^|\s)opacity-0(\s|$)/)
    })

    it('offers Archive when specialFolders.archive is null: its first use makes the folder', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: 'Trash', archive: null }}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      expect(screen.getByRole('button', { name: 'Archive' })).toBeEnabled()
      expect(screen.getAllByRole('button', { name: 'Delete' }).length).toBeGreaterThan(0)
    })

    it('offers Delete when specialFolders.trash is null: its first use makes Trash', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: null, archive: 'Archive' }}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled()
    })

    it('hides both Archive and Delete when specialFolders is not provided', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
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
          selectedKey="Archive:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      expect(screen.queryAllByRole('button', { name: 'Archive' })).toHaveLength(0)
      pressOnOpenRow('e')

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 10, 'INBOX', 7))
      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/^Moved to Inbox/))
    })

    it('deletes for good from Trash once confirmed, without moving the message', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedPermanentlyDeleteMessage.mockResolvedValueOnce(undefined)

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey="Trash:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      expect(screen.queryAllByRole('button', { name: 'Delete' })).toHaveLength(0)
      pressOnOpenRow('#')

      await userEvent.click(await screen.findByRole('button', { name: 'Delete forever' }))
      await waitFor(() => expect(mockedPermanentlyDeleteMessage).toHaveBeenCalledWith('test', 10, 7))
      expect(mockedMoveMessage).not.toHaveBeenCalled()
      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/^Deleted/))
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
          selectedKey="INBOX:9"
          onSelectMessage={onSelectMessage}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      pressOnOpenRow('u')

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 9, ['\\Seen'], [], 7))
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
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('u')

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 10, [], ['\\Seen'], 7))
    })

    it('archives a message via move, removes it from the list, shows undo, and notifies onFoldersChanged', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })
      const onFoldersChanged = vi.fn()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      pressOnOpenRow('e')

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Archive', 7))
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      expect(screen.getByRole('status')).toHaveTextContent(/^Archived/)
      expect(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' })).toBeInTheDocument()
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
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('#')

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash', 7))
      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/^Deleted/))
    })

    it('undo moves the message back using its destination-folder UID, not the stale original UID', async () => {
      // IMAP UIDs are only unique within one mailbox: message 10 becomes UID 501 once
      // archived into "Archive". Undo MUST address it there as 501, never as 10 --
      // reusing 10 could hit a completely different message that now holds that UID
      // number in "Archive".
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501, uidValidity: 9 }).mockResolvedValueOnce({ newUid: 10 })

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
      await waitFor(() => expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument())

      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9))
      await waitFor(() => expect(screen.getByText('Newest')).toBeInTheDocument())
    })

    it('a replaced Undo can no longer be used: only the newest move is undone', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockResolvedValueOnce({ newUid: 502, uidValidity: 9 })
        .mockResolvedValueOnce({ newUid: 9, uidValidity: 7 })
      const props = { accountId: 'test', folder: 'INBOX', onSelectMessage: vi.fn(), specialFolders: bothSpecialFolders }
      const { rerender } = render(<MessageList {...props} selectedKey="INBOX:10" />)

      pressOnOpenRow('e')
      await screen.findByRole('button', { name: 'Undo' })
      rerender(<MessageList {...props} selectedKey="INBOX:9" />)
      pressOnOpenRow('e')
      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())

      expect(screen.getAllByRole('button', { name: 'Undo' })).toHaveLength(1)
      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 502, 'INBOX', 9)
      expect(await screen.findByText('Middle')).toBeInTheDocument()
      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
    })

    it('Undo is gone once its message times out', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      try {
        mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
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
        await screen.findByRole('button', { name: 'Undo' })
        await act(async () => {})
        act(() => {
          vi.advanceTimersByTime(5000)
        })

        expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
        expect(mockedMoveMessage).toHaveBeenCalledTimes(1)
      } finally {
        vi.useRealTimers()
      }
    })

    it('Undo is gone once the folder changes', async () => {
      const dataByFolder = new Map<string, MessageSummary[]>()
      mockedUseMessages.mockImplementation((_accountId: string, renderFolder: string | null) => {
        if (renderFolder === null) return makeResult({})
        if (!dataByFolder.has(renderFolder)) dataByFolder.set(renderFolder, [...page1])
        return makeResult({ data: dataByFolder.get(renderFolder) })
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
      const props = { accountId: 'test', selectedKey: 'INBOX:10', onSelectMessage: vi.fn(), specialFolders: bothSpecialFolders }
      const { rerender } = render(<MessageList {...props} folder="INBOX" />)

      pressOnOpenRow('e')
      await screen.findByRole('button', { name: 'Undo' })
      rerender(<MessageList {...props} folder="Work" />)

      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('Undo that fails to reach the server offers Retry', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage
        .mockResolvedValueOnce({ newUid: 501, uidValidity: 9 })
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }))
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
      expect(await screen.findByRole('alert')).toHaveTextContent(/^Server unreachable/)
      fireEvent.click(within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledTimes(3))
      expect(mockedMoveMessage).toHaveBeenLastCalledWith('test', 'Archive', 501, 'INBOX', 9)
      expect(await screen.findByText('Newest')).toBeInTheDocument()
    })

    it('does not offer Undo when the server does not report a destination UID (no UIDPLUS)', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: null })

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

      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/^Archived/))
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
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          onMessageRemoved={onMessageRemoved}
        />,
      )

      pressOnOpenRow('e')

      await waitFor(() => expect(onMessageRemoved).toHaveBeenCalledWith({ folder: 'INBOX', message: page1[1], uidValidity: 7 }))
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
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('e')

      await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
    })

    it('renders a distinct message for reauth_required action failures', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSetMessageFlags.mockRejectedValueOnce(
        new ApiError({ status: 409, code: 'reauth_required', message: 'x' }),
      )

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:9"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('u')

      await waitFor(() => expect(screen.getByText(/password changed/i)).toBeInTheDocument())
    })

    it('renders a distinct message for not_found action failures', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'x' }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:10"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      pressOnOpenRow('#')

      await waitFor(() => expect(screen.getByText(/message not found/i)).toBeInTheDocument())
    })
  })

  describe('keyboard navigation and shortcuts (adapt)', () => {
    function openButtonFor(subject: string): HTMLButtonElement {
      const button = screen.getByText(subject).closest('button')
      if (!button) throw new Error(`no row open-message button found for "${subject}"`)
      return button
    }

    it('keeps exactly one row in the Tab order (roving tabindex), defaulting to the first', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(openButtonFor('Newest')).toHaveAttribute('tabindex', '0')
      expect(openButtonFor('Middle')).toHaveAttribute('tabindex', '-1')
    })

    it('ArrowDown/ArrowUp move both DOM focus and the roving tabindex between rows', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      const second = openButtonFor('Middle')
      first.focus()

      fireEvent.keyDown(first, { key: 'ArrowDown' })

      expect(document.activeElement).toBe(second)
      expect(second).toHaveAttribute('tabindex', '0')
      expect(first).toHaveAttribute('tabindex', '-1')

      fireEvent.keyDown(second, { key: 'ArrowUp' })

      expect(document.activeElement).toBe(first)
      expect(first).toHaveAttribute('tabindex', '0')
    })

    it('clamps at the first/last row instead of wrapping or moving focus off the list', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      first.focus()
      fireEvent.keyDown(first, { key: 'ArrowUp' })
      expect(document.activeElement).toBe(first)

      const last = openButtonFor('Middle')
      last.focus()
      fireEvent.keyDown(last, { key: 'ArrowDown' })
      expect(document.activeElement).toBe(last)
    })

    it('Home/End jump straight to the first/last visible row', () => {
      // fullPage's own doc comment: Newest first, Middle last, 48 filler rows between.
      mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      first.focus()
      fireEvent.keyDown(first, { key: 'End' })

      const last = openButtonFor('Middle')
      expect(document.activeElement).toBe(last)

      fireEvent.keyDown(last, { key: 'Home' })
      expect(document.activeElement).toBe(first)
    })

    it('"x" toggles the focused row\'s own selection checkbox (Gmail\'s own mnemonic)', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, 'x')

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).toBeChecked()
      expect(screen.getByText('1 selected')).toBeInTheDocument()
    })

    it('"u" toggles read/unread for the focused row without needing to reach the hover-revealed button', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSetMessageFlags.mockResolvedValueOnce(undefined)

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const middle = openButtonFor('Middle') // unread in the page1 fixture
      middle.focus()
      pressShortcut(middle, 'u')

      await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 9, ['\\Seen'], [], 7))
    })

    it('"e" archives the focused row when specialFolders.archive is resolved', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 501 })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, 'e')

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Archive', 7))
    })

    it('"#" deletes (moves to trash) the focused row when specialFolders.trash is resolved', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 502 })

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, '#')

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash', 7))
    })

    it('"#" asks to delete for good when the focused row is already in Trash, and moves nothing', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, '#')

      expect(await screen.findByText('Delete this message forever?')).toBeInTheDocument()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('does nothing for "e"/"#" when the corresponding special folder is unresolved, same as the hover buttons being hidden', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, 'e')
      pressShortcut(first, '#')

      expect(mockedMoveMessage).not.toHaveBeenCalled()
    })

    it('ignores shortcut letters when a modifier key is held, so a browser/OS shortcut sharing the letter is never shadowed', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const first = openButtonFor('Newest')
      first.focus()
      fireEvent.keyDown(first, { key: 'x', ctrlKey: true })

      expect(screen.queryByText('1 selected')).not.toBeInTheDocument()
    })

    // Each move used to write back the list it captured before its await, so the
    // second response brought the first moved row back.
    it('two quick moves both stay gone', async () => {
      const rows = [summary(10, 'Newest', true), summary(9, 'Middle', false), summary(8, 'Oldest', true)]
      mockedUseMessages.mockReturnValue(makeResult({ data: rows }))
      let resolveFirst: (value: { newUid: number | null }) => void = () => {}
      let resolveSecond: (value: { newUid: number | null }) => void = () => {}
      mockedMoveMessage
        .mockReturnValueOnce(new Promise((r) => (resolveFirst = r)))
        .mockReturnValueOnce(new Promise((r) => (resolveSecond = r)))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      const first = openButtonFor('Newest')
      first.focus()
      pressShortcut(first, 'e')
      const second = openButtonFor('Middle')
      second.focus()
      pressShortcut(second, 'e')
      expect(mockedMoveMessage).toHaveBeenCalledTimes(2)

      await act(async () => resolveFirst({ newUid: 501 }))
      await act(async () => resolveSecond({ newUid: 502 }))

      expect(screen.queryByText('Newest')).not.toBeInTheDocument()
      expect(screen.queryByText('Middle')).not.toBeInTheDocument()
      expect(screen.getByText('Oldest')).toBeInTheDocument()
    })
  })

  describe('row redesign', () => {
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
          envelope: {
            from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
            to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
            subject: 'Today',
            date: earlierToday,
          },
          flags: ['\\Seen'],
          size: 100,
          snippet: '',
          hasAttachments: false,
        },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: todays }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      // Compact time-only (e.g. "9:41 AM"), never the old full verbose date-and-time
      // string `Date.prototype.toLocaleString()` used to produce.
      expect(screen.getByText(/^\d{1,2}:\d{2}\s?[AP]M$/i)).toBeInTheDocument()
      expect(screen.queryByText(/2026/)).not.toBeInTheDocument()
    })

    it("keeps the row's checkbox inside the same highlighted card as its open-message button, not a disconnected sibling to its left", () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const checkbox = screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })
      const openButton = screen.getByText('Newest').closest('button')!
      const card = checkbox.parentElement

      expect(card).not.toBeNull()
      expect(card?.contains(checkbox)).toBe(true)
      expect(card?.contains(openButton)).toBe(true)
      // Both the row's own hover state and its selected state live on this one
      // shared card, not on the open-message button alone.
      expect(card?.className).toMatch(/hover:bg-muted|bg-muted/)
    })

    it('truncates a very long subject with an ellipsis instead of wrapping or overflowing the row', () => {
      const longSubject =
        'This is an extremely long subject line that would otherwise wrap to a second line or overflow the row if it were not truncated cleanly with an ellipsis'
      const longSubjectData: MessageSummary[] = [
        {
          uid: 1,
          envelope: {
            from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
            to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
            subject: longSubject,
            date: '2026-07-24T10:00:00Z',
          },
          flags: ['\\Seen'],
          size: 100,
          snippet: '',
          hasAttachments: false,
        },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: longSubjectData }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const subjectEl = screen.getByText(longSubject)
      // `truncate` (Tailwind's overflow-hidden/text-ellipsis/whitespace-nowrap) only
      // actually ellipsizes a flex child when the flex chain constrains its width —
      // `min-w-0` overrides the browser's default `min-width: auto` flex-item floor
      // that would otherwise let long text force the row wider instead of clipping.
      expect(subjectEl.className).toContain('truncate')
      expect(subjectEl.className).toContain('min-w-0')
      expect(subjectEl.className).not.toMatch(/whitespace-normal|break-words/)
    })

    it('shows a paperclip indicator only for rows whose message has attachments', () => {
      const mixed: MessageSummary[] = [
        { ...summary(1, 'With attachment', true), hasAttachments: true },
        { ...summary(2, 'Without attachment', true), hasAttachments: false },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: mixed }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('With attachment').closest('li')?.querySelector('[aria-label="Has attachments"]')).not.toBeNull()
      expect(screen.getByText('Without attachment').closest('li')?.querySelector('[aria-label="Has attachments"]')).toBeNull()
    })

    it('renders the selection bar with clean, non-overlapping button spacing', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey="INBOX:9"
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' }))
      const markReadButton = screen.getByRole('button', { name: 'Mark as read' })
      const cluster = markReadButton.parentElement as HTMLElement
      // Every button in the toolbar gets a real gap between it and its neighbors —
      // not just touching icons — so the group never reads as cramped/overlapping.
      expect(cluster.className).toContain('gap-1')
      expect(cluster.children.length).toBeGreaterThan(1)
    })

    it('keeps the timestamp always visible now that row actions live in the fixed toolbar, not a hover-revealed cluster', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const row = screen.getByText('Newest').closest('li')
      const timestamp = row?.querySelector('.tabular-nums')
      expect(timestamp?.className).not.toContain('opacity-0')
    })

    it("renders an avatar with the sender's initials", () => {
      const withName: MessageSummary[] = [
        {
          ...summary(1, 'Hello', false),
          envelope: {
            ...summary(1, 'Hello', false).envelope,
            from: [{ name: 'Jane Doe', mailbox: 'jane', host: 'example.com', email: 'jane@example.com' }],
          },
        },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: withName }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('JD')).toBeInTheDocument()
    })

    it('renders a snippet line under the subject when the message has one, and nothing when it does not', () => {
      const withSnippet: MessageSummary[] = [
        { ...summary(1, 'Newest', true), snippet: 'This is a short preview of the message body.' },
        { ...summary(2, 'Middle', false), snippet: '' },
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: withSnippet }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('This is a short preview of the message body.')).toBeInTheDocument()
    })

    // Mail text keeps its own direction, whatever the interface's.
    it('gives the sender, subject and snippet their own direction', () => {
      const message: MessageSummary = {
        ...summary(1, 'Quarterly numbers', true),
        envelope: {
          ...summary(1, 'Quarterly numbers', true).envelope,
          from: [{ name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
        },
        snippet: 'First words here',
      }
      mockedUseMessages.mockReturnValue(makeResult({ data: [message] }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.getByText('Alice')).toHaveAttribute('dir', 'auto')
      expect(screen.getByText('Quarterly numbers')).toHaveAttribute('dir', 'auto')
      expect(screen.getByText('First words here')).toHaveAttribute('dir', 'auto')
    })

    it('holds the preview line while the preview is pending, then shows the snippet', () => {
      const pending: MessageSummary[] = [{ ...summary(1, 'Newest', true), snippet: '', previewPending: true }]
      mockedUseMessages.mockReturnValue(makeResult({ data: pending }))

      const { rerender } = render(
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
      )
      expect(screen.getByTestId('preview-pending')).toBeInTheDocument()

      mockedUseMessages.mockReturnValue(
        makeResult({ data: [{ ...pending[0]!, snippet: 'Arrived preview', previewPending: false }] }),
      )
      rerender(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
      expect(screen.queryByTestId('preview-pending')).not.toBeInTheDocument()
      expect(screen.getByText('Arrived preview')).toBeInTheDocument()
    })

    it("renders the sender's name above the subject line, not below it", () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      // page1's fixture uses the same sender address for every row, so this scopes
      // to the first ("Newest") row's own sender element specifically.
      const sender = screen.getAllByText('a@example.com')[0]!
      const subject = screen.getByText('Newest')
      // DOCUMENT_POSITION_FOLLOWING on `subject` relative to `sender` means sender
      // comes first in document order — i.e. renders above the subject visually,
      // since both sit in the same top-to-bottom text column.
      const position = sender.compareDocumentPosition(subject)
      expect(Math.floor(position / Node.DOCUMENT_POSITION_FOLLOWING) % 2).toBe(1)
    })
  })

  describe('answered and forwarded marks', () => {
    function rowFor(subject: string): HTMLElement {
      const row = screen.getByText(subject).closest('li')
      if (!row) throw new Error(`row ${subject} not found`)
      return row
    }

    it('marks answered and forwarded rows from their flags, in any case', () => {
      mockedUseMessages.mockReturnValue(
        makeResult({
          data: [
            { ...summary(5, 'Replied', true), flags: ['\\Seen', '\\Answered'] },
            { ...summary(4, 'Dollar forwarded', true), flags: ['$Forwarded'] },
            { ...summary(3, 'Plain forwarded', true), flags: ['forwarded'] },
            { ...summary(2, 'Both', true), flags: ['\\answered', '$FORWARDED'] },
            { ...summary(1, 'Neither', true), flags: ['\\Seen', '\\Flagged'] },
          ],
        }),
      )

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      const marks = (subject: string) => ({
        answered: within(rowFor(subject)).queryByRole('img', { name: 'Answered' }),
        forwarded: within(rowFor(subject)).queryByRole('img', { name: 'Forwarded' }),
      })
      expect(marks('Replied').answered).not.toBeNull()
      expect(marks('Replied').forwarded).toBeNull()
      expect(marks('Dollar forwarded').answered).toBeNull()
      expect(marks('Dollar forwarded').forwarded).not.toBeNull()
      expect(marks('Plain forwarded').forwarded).not.toBeNull()
      expect(marks('Both').answered).not.toBeNull()
      expect(marks('Both').forwarded).not.toBeNull()
      expect(marks('Neither').answered).toBeNull()
      expect(marks('Neither').forwarded).toBeNull()
    })

    it('shows the answered mark when a live flag event adds \\Answered', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const ref = createRef<MessageListHandle>()

      render(<MessageList ref={ref} accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(within(rowFor('Newest')).queryByRole('img', { name: 'Answered' })).toBeNull()
      act(() => ref.current?.applyLive.flags([{ uid: 10, flags: ['\\Seen', '\\Answered'] }]))
      expect(within(rowFor('Newest')).getByRole('img', { name: 'Answered' })).toBeInTheDocument()
      expect(within(rowFor('Middle')).queryByRole('img', { name: 'Answered' })).toBeNull()
    })
  })

})
