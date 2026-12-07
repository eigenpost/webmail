import { act, render as rtlRender, screen, fireEvent, waitFor, within, type RenderOptions } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  cloneElement,
  createRef,
  isValidElement,
  useLayoutEffect,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
  type Ref,
} from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { MemoryRouter } from 'react-router'
import { ApiError, BULK_ACTION_MAX_TARGETS } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { Folder, MessageSummary, SearchResult, SpecialFolders } from '@eigenpost/api/types'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { PreferencesContext } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { rowKey, type ListRow } from './list-state'

/** The app's router (the search lives in the URL) and its bottom-message slot. */
function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

/** The rendered list's handle, for the E # U X shortcuts, which `App.tsx` runs through
 * it. */
let listHandle: MessageListHandle | null = null

/** `ui` with the list's handle also kept in `listHandle` (alongside the test's own ref). */
function withHandle(ui: ReactElement): ReactElement {
  if (!isValidElement(ui) || ui.type !== MessageList) return ui
  const own = (ui.props as { ref?: Ref<MessageListHandle> }).ref
  return cloneElement(ui as ReactElement<{ ref?: Ref<MessageListHandle> }>, {
    ref: (handle: MessageListHandle | null) => {
      if (handle !== null) listHandle = handle
      if (typeof own === 'function') own(handle)
      else if (own) own.current = handle
    },
  })
}

/** Renders inside the app's bottom-message slot, where the list reports results. */
function render(ui: ReactElement, options?: RenderOptions) {
  const result = rtlRender(withHandle(ui), { wrapper: Providers, ...options })
  return { ...result, rerender: (next: ReactElement) => result.rerender(withHandle(next)) }
}

const SHORTCUT_ACTIONS = { e: 'archive', '#': 'delete', u: 'toggleRead', x: 'toggleSelect', '!': 'spam' } as const

/** Presses E, #, U or X on the focused row: the global shortcut's call into the list. */
function pressShortcut(row: HTMLElement, key: keyof typeof SHORTCUT_ACTIONS) {
  row.focus()
  act(() => {
    listHandle?.rowAction(SHORTCUT_ACTIONS[key])
  })
}

/** A mocked `useMessages` result; `dataFor` defaults to the request it was called with. */
type MockResult = Omit<UseMessagesResult, 'dataFor'> & Partial<Pick<UseMessagesResult, 'dataFor'>>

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
    // Overridden to a small number (rather than the real 500) purely so the
    // batch-cap-guard test below can exceed it without rendering hundreds of real
    // rows — `api.test.ts` is the one place that asserts the real exported value
    // (500, matching the backend's cap) unmocked.
    BULK_ACTION_MAX_TARGETS: 3,
  }
})

import {
  bulkMessageAction,
  deleteAll,
  ensureSpecialFolder,
  fetchPreviews,
  markAllRead,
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

function makeResult(overrides: Partial<UseMessagesResult>): MockResult {
  return {
    data: null,
    uidValidity: 7,
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function summary(uid: number, subject: string, seen: boolean): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
      to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
      subject,
      date: '2026-07-24T10:00:00Z',
    },
    flags: seen ? ['\\Seen'] : [],
    size: 100,
    snippet: '',
    hasAttachments: false,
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

// message-list.tsx replaced the "Load more" button with an IntersectionObserver-
// triggered sentinel (jsdom has no real IntersectionObserver implementation) — this
// fake captures every instance the component constructs (it re-observes on every
// render, by design — see the component's own comment) so tests can simulate the
// sentinel scrolling into view via `triggerLoadMoreIntersection()` below.
class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = []
  callback: IntersectionObserverCallback
  root: Element | Document | null
  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    this.callback = callback
    this.root = options?.root ?? null
    FakeIntersectionObserver.instances.push(this)
  }
  observe = vi.fn()
  unobserve = vi.fn()
  disconnect = vi.fn()
  takeRecords = vi.fn(() => [])
  rootMargin = ''
  thresholds: number[] = []
}

/** With nothing ticked the list header has no actions: a single message
 * is acted on from its own row. Presses `key` ("e", "#", "u") on the open row. */
function pressOnOpenRow(key: keyof typeof SHORTCUT_ACTIONS) {
  const row = document.querySelector<HTMLElement>('button[aria-current="true"]')
  if (!row) throw new Error('no open row')
  pressShortcut(row, key)
}

/** Select all lives in the selection bar: tick the first row, then select all. */
function selectAllVisible() {
  fireEvent.click(screen.getAllByRole('checkbox', { name: /^Select message from / })[0])
  fireEvent.click(screen.getByRole('checkbox', { name: 'Select all visible messages' }))
}

function triggerLoadMoreIntersection() {
  const observer = FakeIntersectionObserver.instances[FakeIntersectionObserver.instances.length - 1]
  act(() => {
    observer.callback(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      observer as unknown as IntersectionObserver,
    )
  })
}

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
      await act(async () => {
        fireEvent.change(screen.getByRole('searchbox', { name: /search mail/i }), { target: { value: 'hit' } })
        await new Promise((resolve) => setTimeout(resolve, 350))
      })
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

  describe('bulk select', () => {
    function folder(name: string): Folder {
      return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
    }

    const allFolders: Folder[] = [folder('INBOX'), folder('Archive'), folder('Projects')]

    /** Selects `optionName` from the bulk "Move to folder" menu, with `userEvent`'s full
     * pointer sequence. */
    async function chooseMoveDestination(user: ReturnType<typeof userEvent.setup>, optionName: string) {
      await user.click(screen.getByRole('button', { name: 'Move to' }))
      await user.click(await screen.findByRole('menuitem', { name: optionName }))
    }

    it('toggles an individual row via its own checkbox, updating the selection count', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).toBeChecked()
      expect(screen.getByText('1 selected')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).not.toBeChecked()
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
    })

    it('announces the selection count to screen readers via a live region', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      const status = screen.getByRole('status')
      expect(status).toHaveTextContent('1 selected')
      expect(status).toHaveAttribute('aria-live', 'polite')
    })

    it('a row checkbox click does not also open the message', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={onSelectMessage} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(onSelectMessage).not.toHaveBeenCalled()
    })

    it('"select all visible" selects every currently-rendered row, and toggling it again clears them', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      selectAllVisible()

      expect(screen.getByText('2 selected')).toBeInTheDocument()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).toBeChecked()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' })).toBeChecked()

      fireEvent.click(screen.getByRole('checkbox', { name: 'Deselect all visible messages' }))

      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' })).not.toBeChecked()
    })

    it('Shift+click extends the selection from the last-toggled row through the clicked row (Alex persona: no range-select existed at all)', () => {
      // fullPage: Newest, Filler 0, Filler 1, Filler 2, ... — shift-clicking Filler 2
      // after a plain click on Newest should select all 4 rows in between, inclusive.
      mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Filler 2' }), {
        shiftKey: true,
      })

      expect(screen.getByText('4 selected')).toBeInTheDocument()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Filler 0' })).toBeChecked()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Filler 1' })).toBeChecked()
      expect(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Filler 2' })).toBeChecked()
    })

    it('a Shift+click against a stale anchor (row no longer rendered) falls back to a plain toggle instead of a bogus range', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      // Shift+click with no prior toggle at all -- no anchor exists yet.
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Middle' }), {
        shiftKey: true,
      })

      expect(screen.getByText('1 selected')).toBeInTheDocument()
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
          selectedKey={null}
          onSelectMessage={vi.fn()}
          onFoldersChanged={onFoldersChanged}
        />,
      )

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [
            { folder: 'INBOX', uid: 10, uidValidity: 7 },
            { folder: 'INBOX', uid: 9, uidValidity: 7 },
          ],
          add: ['\\Seen'],
          remove: [],
        }),
      )
      // Full success clears the selection — the bar collapses back to its
      // resting (nothing-checked) state.
      await waitFor(() => expect(screen.queryByText(/selected/)).not.toBeInTheDocument())
      expect(onFoldersChanged).toHaveBeenCalled()
    })

    it('applies a bulk mark-unread action with the opposite set_flags request', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: 'Mark as unread' }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10, uidValidity: 7 }],
          add: [],
          remove: ['\\Seen'],
        }),
      )
    })

    it('applies a bulk flag action', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: /^flag$/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10, uidValidity: 7 }],
          add: ['\\Flagged'],
          remove: [],
        }),
      )
    })

    it('applies a bulk unflag action', async () => {
      // The merged flag/unflag toggle only offers "Unflag" once every checked
      // message is already flagged (`toolbarIsFlagged`) — page1's fixture is never
      // flagged, so this needs its own already-flagged message to reach that state.
      const flaggedMessage: MessageSummary = { ...summary(10, 'Newest', true), flags: ['\\Seen', '\\Flagged'] }
      mockedUseMessages.mockReturnValue(makeResult({ data: [flaggedMessage, page1[1]!] }))
      mockedBulkMessageAction.mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 10, error: null }] })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      fireEvent.click(screen.getByRole('button', { name: /^unflag$/i }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 10, uidValidity: 7 }],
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
          selectedKey={null}
          onSelectMessage={vi.fn()}
          folders={allFolders}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      await chooseMoveDestination(user, 'Projects')

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'move',
          targets: [{ folder: 'INBOX', uid: 10, uidValidity: 7 }],
          destFolder: 'Projects',
        }),
      )
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
    })

    it('does not offer a Move destination when no folder list is available', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.queryByRole('button', { name: 'Move to' })).not.toBeInTheDocument()
    })

    it('excludes Sent/Drafts from the "Move to…" picker — filing an arbitrary message there makes no sense', async () => {
      const foldersWithSentAndDrafts: Folder[] = [
        folder('INBOX'),
        folder('Projects'),
        { ...folder('Sent Items'), attributes: [] }, // name-only match (no SPECIAL-USE attribute)
        { ...folder('Entwürfe'), attributes: ['\\Drafts'] }, // attribute match, non-English name
        // Whole-word matching, not a raw substring check: neither of these
        // legitimately contains "sent"/"draft" as its own folder role, even
        // though the letters appear inside a longer word.
        folder('Presentations'),
        folder('Consent Forms'),
      ]
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const user = userEvent.setup()

      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          folders={foldersWithSentAndDrafts}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      await user.click(screen.getByRole('button', { name: 'Move to' }))

      expect(await screen.findByRole('menuitem', { name: 'Projects' })).toBeInTheDocument()
      expect(screen.getByRole('menuitem', { name: 'Presentations' })).toBeInTheDocument()
      expect(screen.getByRole('menuitem', { name: 'Consent Forms' })).toBeInTheDocument()
      expect(screen.queryByRole('menuitem', { name: 'Sent Items' })).not.toBeInTheDocument()
      expect(screen.queryByRole('menuitem', { name: 'Entwürfe' })).not.toBeInTheDocument()
    })

    it('still allows moving a message out of Sent/Drafts to a normal folder — only Sent/Drafts as a *destination* is excluded', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'Sent', uid: 10, error: null, newUid: 900 }],
      })

      render(
        <MessageList
          accountId="test"
          folder="Sent"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          folders={[folder('Sent'), folder('Projects')]}
        />,
      )

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))
      await chooseMoveDestination(userEvent.setup(), 'Projects')

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'move',
          targets: [{ folder: 'Sent', uid: 10, uidValidity: 7 }],
          destFolder: 'Projects',
        }),
      )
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
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'delete',
          targets: [
            { folder: 'INBOX', uid: 10, uidValidity: 7 },
            { folder: 'INBOX', uid: 9, uidValidity: 7 },
          ],
        }),
      )
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
    })

    it('applies a bulk restore action (via the Restore button shown while viewing Trash), moving every selected message to Inbox', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'Trash', uid: 10, error: null },
          { folder: 'Trash', uid: 9, error: null },
        ],
      })

      render(
        <MessageList
          accountId="test"
          folder="Trash"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
        />,
      )

      selectAllVisible()
      expect(screen.queryAllByRole('button', { name: 'Delete' })).toHaveLength(0)
      fireEvent.click(screen.getByRole('button', { name: 'Restore' }))

      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
          action: 'move',
          targets: [
            { folder: 'Trash', uid: 10, uidValidity: 7 },
            { folder: 'Trash', uid: 9, uidValidity: 7 },
          ],
          destFolder: 'INBOX',
        }),
      )
      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
    })

    it('shows a bulk undo message (announced via role="status") after a bulk move, and Undo restores every message via its own destination UID', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 10 }).mockResolvedValueOnce({ newUid: 9 })
      const user = userEvent.setup()

      render(
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} folders={allFolders} />,
      )

      selectAllVisible()
      await chooseMoveDestination(user, 'Projects')

      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      const banner = screen.getByRole('status')
      expect(within(banner).getByText('2 messages moved')).toBeInTheDocument()
      const undoButton = within(banner).getByRole('button', { name: 'Undo' })

      fireEvent.click(undoButton)

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Projects', 900, 'INBOX', 9))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Projects', 901, 'INBOX', 9))
      await waitFor(() => expect(screen.getByText('Newest')).toBeInTheDocument())
      await waitFor(() => expect(screen.getByText('Middle')).toBeInTheDocument())
    })

    it('shows a bulk undo message after a bulk delete, since the server now reports a destination UID for delete results too', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 10 }).mockResolvedValueOnce({ newUid: 9 })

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
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      const banner = screen.getByRole('status')
      expect(within(banner).getByText('2 messages deleted')).toBeInTheDocument()

      fireEvent.click(within(banner).getByRole('button', { name: 'Undo' }))

      // Undo moves each message back out of Trash (specialFolders.trash) using the
      // UID it was confirmed to have there, same contract as the single-row path.
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Trash', 900, 'INBOX', 9))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Trash', 901, 'INBOX', 9))
      await waitFor(() => expect(screen.getByText('Newest')).toBeInTheDocument())
    })

    it('confirms a bulk move happened but omits Undo when no target got a destination UID (no UIDPLUS)', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: null },
          { folder: 'INBOX', uid: 9, error: null, newUid: null },
        ],
      })
      const user = userEvent.setup()

      render(
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} folders={allFolders} />,
      )

      selectAllVisible()
      await chooseMoveDestination(user, 'Projects')

      await waitFor(() => expect(screen.queryByText('Newest')).not.toBeInTheDocument())
      const banner = screen.getByRole('status')
      expect(within(banner).getByText("2 messages moved, 2 can't be undone")).toBeInTheDocument()
      expect(within(banner).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('does not offer bulk Delete when specialFolders.trash is unavailable', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from a@example.com: Newest' }))

      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    })

    it('reports per-message success/failure on a mixed bulk result and keeps the selection so the user can retry', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null },
          { folder: 'INBOX', uid: 9, error: 'imap_unavailable: connection reset' },
        ],
      })

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))

      await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/^1 not updated/))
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

      render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)

      selectAllVisible()
      expect(screen.getByText(`${BULK_ACTION_MAX_TARGETS + 1} selected`)).toBeInTheDocument()

      // Every fixture row here is already read, so the merged toggle offers "Mark
      // unread" — the cap guard fires regardless of which direction is clicked.
      fireEvent.click(screen.getByRole('button', { name: 'Mark as unread' }))

      expect(screen.getByText(`Max ${BULK_ACTION_MAX_TARGETS} messages`)).toBeInTheDocument()
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
    })

    it('confirms before applying a bulk delete above the large-action threshold, and Cancel leaves the selection untouched', async () => {
      // 21 exceeds LARGE_BULK_ACTION_THRESHOLD (20) — the confirmation gate fires
      // before `handleBulkAction` is ever called, independent of the (much lower,
      // mocked-to-3) BULK_ACTION_MAX_TARGETS cap.
      const manyMessages: MessageSummary[] = Array.from({ length: 21 }, (_, i) => summary(i + 1, `Message ${i + 1}`, true))
      mockedUseMessages.mockReturnValue(makeResult({ data: manyMessages }))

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
      expect(screen.getByText('21 selected')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      expect(await screen.findByText('Delete 21 messages?')).toBeInTheDocument()
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByText('Delete 21 messages?')).not.toBeInTheDocument())
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(screen.getByText('21 selected')).toBeInTheDocument()
    })

    it('proceeds with the bulk delete once the large-action confirmation is accepted', async () => {
      const manyMessages: MessageSummary[] = Array.from({ length: 21 }, (_, i) => summary(i + 1, `Message ${i + 1}`, true))
      mockedUseMessages.mockReturnValue(makeResult({ data: manyMessages }))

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
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      const dialog = await screen.findByRole('alertdialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))

      // Confirming hands off to the real `handleBulkAction`, which then hits its
      // own (mocked-to-3) batch cap — proving the confirmation actually invoked
      // the underlying action rather than silently no-op'ing.
      await waitFor(() =>
        expect(screen.getByText(`Max ${BULK_ACTION_MAX_TARGETS} messages`)).toBeInTheDocument(),
      )
    })

    it('phrases the large-action confirmation as a move (with destination) for Archive, not a delete', async () => {
      const manyMessages: MessageSummary[] = Array.from({ length: 21 }, (_, i) => summary(i + 1, `Message ${i + 1}`, true))
      mockedUseMessages.mockReturnValue(makeResult({ data: manyMessages }))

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

      expect(await screen.findByText('Move 21 messages to Archive?')).toBeInTheDocument()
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
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />,
      )
      selectAllVisible()
      expect(screen.getByText('2 selected')).toBeInTheDocument()

      rerender(<MessageList accountId="test" folder="Archive" selectedKey={null} onSelectMessage={vi.fn()} />)

      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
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

describe('mail design pass', () => {
  const designFolders: Folder[] = [
    { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    { name: 'Archive', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    { name: 'Projects', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
  ]

  beforeEach(() => {
    mockedSetMessageFlags.mockReset()
    mockedMoveMessage.mockReset()
    mockedSearchMessages.mockReset()
    mockedBulkMessageAction.mockReset()
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  function renderList(props: Partial<ComponentProps<typeof MessageList>> = {}) {
    return render(
      <MessageList
        accountId="test"
        folder="INBOX"
        selectedKey={null}
        onSelectMessage={vi.fn()}
        specialFolders={bothSpecialFolders}
        folders={designFolders}
        {...props}
      />,
    )
  }

  /** The row's open button, found by its subject. */
  function rowButton(subject: string): HTMLButtonElement {
    const button = screen.getByText(subject).closest('button')
    if (button === null) throw new Error(`no row for ${subject}`)
    return button
  }

  const rowBox = (subject: string) =>
    screen.getByRole('checkbox', { name: `Select message from a@example.com: ${subject}` })

  /** The highlighted card around a row's avatar and text. */
  function rowCard(subject: string): HTMLElement {
    const card = rowBox(subject).parentElement
    if (card === null) throw new Error(`no card for ${subject}`)
    return card
  }

  function touchDown(element: HTMLElement, clientX = 10, clientY = 10) {
    fireEvent.pointerDown(element, { pointerType: 'touch', isPrimary: true, clientX, clientY })
  }

  /** A finger's tap: down, up, then the click it makes (`detail` 1, unlike a key). */
  function tap(element: HTMLElement) {
    touchDown(element)
    fireEvent.pointerUp(element, { pointerType: 'touch', isPrimary: true })
    fireEvent.click(element, { detail: 1 })
  }

  describe('rows', () => {
    it('sets unread rows apart: semibold sender and subject, a faint tint; read rows mute the subject', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      // Middle is unread, Newest is read.
      expect(within(rowButton('Middle')).getByTitle('a@example.com')).toHaveClass('font-semibold', 'text-foreground')
      expect(screen.getByText('Middle')).toHaveClass('font-semibold', 'text-foreground')
      expect(rowCard('Middle')).toHaveClass('bg-muted/35')
      expect(within(rowButton('Middle')).getByRole('img', { name: 'Unread' })).toBeInTheDocument()

      expect(within(rowButton('Newest')).getByTitle('a@example.com')).toHaveClass('font-normal')
      expect(screen.getByText('Newest')).toHaveClass('text-muted-foreground')
      expect(screen.getByText('Newest')).not.toHaveClass('font-semibold')
      expect(rowCard('Newest')).not.toHaveClass('bg-muted/35')
    })

    it('shows the address when the sender has no name', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()
      expect(within(rowButton('Newest')).getByText('a@example.com')).toBeInTheDocument()
    })

    it('tints a ticked row with the primary colour', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      fireEvent.click(rowBox('Newest'))

      expect(rowCard('Newest')).toHaveClass('bg-primary/8')
      expect(rowCard('Middle')).not.toHaveClass('bg-primary/8')
    })

    it('the open row keeps its initials, in bulk mode too', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList({ selectedKey: 'INBOX:10' })

      fireEvent.click(rowBox('Middle'))

      const initials = rowBox('Newest').querySelector('span')
      expect(initials?.textContent).toBe('A@')
      // Shown at rest; only hovering the avatar itself hides them.
      expect(initials?.className ?? '').not.toMatch(/(^|\s)opacity-0(\s|$)/)
      expect(rowBox('Newest')).toHaveClass('rounded-lg')
    })

    it('a 500 ms touch ticks the row and enters selection; the click that follows is dropped', () => {
      vi.useFakeTimers()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()
      renderList({ onSelectMessage })

      touchDown(rowButton('Middle'))
      act(() => vi.advanceTimersByTime(499))
      expect(rowBox('Middle')).not.toBeChecked()

      act(() => vi.advanceTimersByTime(1))
      expect(rowBox('Middle')).toBeChecked()
      expect(screen.getByRole('status')).toHaveTextContent('1 selected')

      fireEvent.pointerUp(rowButton('Middle'), { pointerType: 'touch', isPrimary: true })
      fireEvent.click(rowButton('Middle'), { detail: 1 })
      expect(onSelectMessage).not.toHaveBeenCalled()
      expect(rowBox('Middle')).toBeChecked()
    })

    it('while selecting, a tap toggles a row instead of opening it', () => {
      vi.useFakeTimers()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()
      renderList({ onSelectMessage })

      touchDown(rowButton('Middle'))
      act(() => vi.advanceTimersByTime(500))
      fireEvent.pointerUp(rowButton('Middle'), { pointerType: 'touch', isPrimary: true })
      fireEvent.click(rowButton('Middle'), { detail: 1 })

      tap(rowButton('Newest'))
      expect(rowBox('Newest')).toBeChecked()
      expect(screen.getByRole('status')).toHaveTextContent('2 selected')

      tap(rowButton('Newest'))
      expect(rowBox('Newest')).not.toBeChecked()
      expect(onSelectMessage).not.toHaveBeenCalled()
    })

    it('moving more than 10 px cancels the long press; up to 10 px does not', () => {
      vi.useFakeTimers()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()
      renderList({ onSelectMessage })

      touchDown(rowButton('Middle'), 10, 10)
      fireEvent.pointerMove(rowButton('Middle'), { pointerType: 'touch', isPrimary: true, clientX: 21, clientY: 10 })
      act(() => vi.advanceTimersByTime(600))
      expect(rowBox('Middle')).not.toBeChecked()
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()

      touchDown(rowButton('Newest'), 10, 10)
      fireEvent.pointerMove(rowButton('Newest'), { pointerType: 'touch', isPrimary: true, clientX: 16, clientY: 18 })
      act(() => vi.advanceTimersByTime(500))
      expect(rowBox('Newest')).toBeChecked()
    })

    it('a tap with nothing ticked opens the message; a mouse never long-presses', () => {
      vi.useFakeTimers()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectMessage = vi.fn()
      renderList({ onSelectMessage })

      fireEvent.pointerDown(rowButton('Middle'), { pointerType: 'mouse', isPrimary: true, clientX: 10, clientY: 10 })
      act(() => vi.advanceTimersByTime(600))
      expect(rowBox('Middle')).not.toBeChecked()

      tap(rowButton('Newest'))
      expect(onSelectMessage).toHaveBeenCalledWith({ folder: 'INBOX', message: page1[0], uidValidity: 7 })
    })
  })

  describe('selection bar', () => {
    it('with nothing ticked the header is the folder name and search, with no actions', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      // No unread mail: the name alone.
      expect(screen.getByRole('heading', { name: 'Inbox' })).toHaveAttribute('title', 'INBOX')
      expect(screen.getByRole('searchbox', { name: 'Search mail' })).toBeInTheDocument()
      for (const name of ['Archive', 'Delete', 'More', 'Mark as read', 'Flag']) {
        expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
      }
      expect(screen.queryByRole('checkbox', { name: /select all visible/i })).not.toBeInTheDocument()
    })

    it('ticking replaces the title with "N selected" and the bulk actions; there is no clear button', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      fireEvent.click(rowBox('Middle'))

      expect(screen.getByRole('status')).toHaveTextContent('1 selected')
      expect(screen.queryByRole('heading', { name: 'Inbox' })).not.toBeInTheDocument()
      for (const name of ['Archive', 'Delete', 'Mark as read', 'Flag', 'More']) {
        expect(screen.getByRole('button', { name })).toBeInTheDocument()
      }
      expect(screen.getByRole('button', { name: 'Move to' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /clear/i })).not.toBeInTheDocument()
      // The search stays.
      expect(screen.getByRole('searchbox', { name: 'Search mail' })).toBeInTheDocument()
    })

    it('select all is a dash while some are ticked, ticks all, then unticks every row', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      fireEvent.click(rowBox('Middle'))
      const partial = screen.getByRole('checkbox', { name: 'Select all visible messages' })
      expect(partial).toHaveAttribute('aria-checked', 'mixed')
      expect(partial.querySelector('svg.lucide-minus')).not.toBeNull()

      fireEvent.click(partial)
      const all = screen.getByRole('checkbox', { name: 'Deselect all visible messages' })
      expect(all).toHaveAttribute('aria-checked', 'true')
      expect(screen.getByRole('status')).toHaveTextContent('2 selected')
      expect(rowBox('Newest')).toBeChecked()

      fireEvent.click(all)
      expect(rowBox('Newest')).not.toBeChecked()
      expect(rowBox('Middle')).not.toBeChecked()
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Inbox' })).toBeInTheDocument()
    })

    it('unticking all in search results clears the selection there and in the folder', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      mockedSearchMessages.mockResolvedValue({
        results: [
          { folder: 'Archive', uidValidity: 4, message: summary(17, 'In archive', false) },
          { folder: 'INBOX', uidValidity: 7, message: summary(18, 'In inbox', false) },
        ],
      })
      renderList()

      await act(async () => {
        fireEvent.change(screen.getByRole('searchbox', { name: 'Search mail' }), { target: { value: 'hit' } })
        await new Promise((resolve) => setTimeout(resolve, 350))
      })
      await screen.findByText('In archive')

      selectAllVisible()
      // The results also carry their count in a status line; the selection's is its own.
      expect(screen.getByText('2 selected')).toHaveAttribute('role', 'status')

      fireEvent.click(screen.getByRole('checkbox', { name: 'Deselect all visible messages' }))
      expect(rowBox('In archive')).not.toBeChecked()
      expect(rowBox('In inbox')).not.toBeChecked()
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Clear search' }))
      await screen.findByText('Newest')
      expect(rowBox('Newest')).not.toBeChecked()
      expect(rowBox('Middle')).not.toBeChecked()
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
    })
  })

  describe('review follow-up', () => {
    const oldest = summary(8, 'Oldest', true)
    const ROW_HEIGHT = 60
    const VIEW_HEIGHT = 100
    let media: MatchMediaControl | null = null

    afterEach(() => {
      media?.restore()
      media = null
      vi.restoreAllMocks()
    })

    const viewport = () => {
      const element = document.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]')
      if (element === null) throw new Error('no scroll viewport')
      return element
    }

    /** jsdom has no layout: the viewport shows 100 px, rows are 60 px each in DOM order
     * and move with `scrollTop`. Returns every `scrollTop` the list writes. */
    function fakeScrollGeometry(): number[] {
      const element = viewport()
      const writes: number[] = []
      let scrollTop = 0
      Object.defineProperty(element, 'scrollTop', {
        configurable: true,
        get: () => scrollTop,
        set: (value: number) => {
          writes.push(value)
          scrollTop = value
        },
      })
      const rect = (top: number, height: number) =>
        ({ top, bottom: top + height, left: 0, right: 300, width: 300, height, x: 0, y: top, toJSON: () => ({}) }) as DOMRect
      vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
        if (this === element) return rect(0, VIEW_HEIGHT)
        const index = Array.from(element.querySelectorAll('[data-row-key]')).indexOf(this)
        return index === -1 ? rect(0, 0) : rect(index * ROW_HEIGHT - scrollTop, ROW_HEIGHT)
      })
      return writes
    }

    function rerenderList(view: ReturnType<typeof renderList>, props: Partial<ComponentProps<typeof MessageList>> = {}) {
      view.rerender(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={designFolders}
          {...props}
        />,
      )
    }

    it('scrolls the open row into view once, when its page loads', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const view = renderList({ selectedKey: 'INBOX:8' })
      const writes = fakeScrollGeometry()

      mockedUseMessages.mockReturnValue(makeResult({ data: [...page1, oldest] }))
      rerenderList(view, { selectedKey: 'INBOX:8' })

      // The third row (120–180) is brought just inside the 100 px view: block 'nearest'.
      expect(writes).toEqual([80])

      // A later update of the rows leaves the scroll where the user has it.
      mockedUseMessages.mockReturnValue(makeResult({ data: [...page1, { ...oldest, flags: [] }] }))
      rerenderList(view, { selectedKey: 'INBOX:8' })
      expect(writes).toEqual([80])
    })

    it.each([
      ['wheel', (target: HTMLElement) => fireEvent.wheel(target)],
      ['pointer', (target: HTMLElement) => fireEvent.pointerDown(target)],
    ])('does not scroll to the open row after the user’s own %s input', (_input, input) => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const view = renderList({ selectedKey: 'INBOX:8' })
      const writes = fakeScrollGeometry()

      input(viewport())
      mockedUseMessages.mockReturnValue(makeResult({ data: [...page1, oldest] }))
      rerenderList(view, { selectedKey: 'INBOX:8' })

      expect(screen.getByText('Oldest')).toBeInTheDocument()
      expect(writes).toEqual([])
    })

    it('outlines the whole row quietly on keyboard focus and keeps the initials', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      expect(rowCard('Newest')).toHaveClass(
        'outline-ring',
        'has-[>button:focus-visible]:outline-1',
        'has-[>button:focus-visible]:-outline-offset-1',
      )
      expect(rowButton('Newest')).toHaveClass('outline-none')
      const avatar = rowBox('Newest')
      expect(avatar.className).not.toContain('group-focus-within:scale')
      expect(avatar.querySelector('span')?.className ?? '').not.toContain('focus-within:opacity-0')
    })

    it('tints a ticked row primary/20 in dark', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      fireEvent.click(rowBox('Newest'))

      expect(rowCard('Newest')).toHaveClass('dark:bg-primary/20')
    })

    it('has Move in the selection bar as a ghost icon button whose menu lists display names', async () => {
      const user = userEvent.setup()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList({ folder: 'Projects' })

      fireEvent.click(rowBox('Newest'))
      const move = screen.getByRole('button', { name: 'Move to' })
      expect(move).toHaveClass('hover:bg-muted', 'size-7')
      expect(move).not.toHaveClass('bg-primary')
      expect(move.textContent).toBe('')
      expect(screen.queryByRole('combobox')).not.toBeInTheDocument()

      await user.click(move)
      const items = await screen.findAllByRole('menuitem')
      expect(items.map((item) => item.textContent)).toEqual(['Inbox', 'Archive'])
      expect(items[0]).toHaveAttribute('title', 'INBOX')
    })

    it('reports the selection size so the pane can drop its actions', () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      const onSelectionSizeChanged = vi.fn()
      renderList({ onSelectionSizeChanged })
      expect(onSelectionSizeChanged).toHaveBeenLastCalledWith(0)

      fireEvent.click(rowBox('Newest'))
      fireEvent.click(rowBox('Middle'))
      expect(onSelectionSizeChanged).toHaveBeenLastCalledWith(2)

      fireEvent.click(rowBox('Newest'))
      fireEvent.click(rowBox('Middle'))
      expect(onSelectionSizeChanged).toHaveBeenLastCalledWith(0)
    })

    it.each([
      [390, true],
      [820, false],
      [1280, false],
    ])('at %i px leaves room under the last row for the floating Compose: %s', (width, padded) => {
      media = installMatchMedia(width)
      mockedUseMessages.mockReturnValue(makeResult({ data: page1 }))
      renderList()

      const content = viewport().firstElementChild?.firstElementChild
      if (padded) expect(content).toHaveClass('pb-[calc(5.5rem+env(safe-area-inset-bottom))]')
      else expect(content?.className ?? '').not.toContain('pb-[')
    })
  })

  describe('an emptied list', () => {
    it('reloads from the first page when every loaded row is gone while older mail remains', () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: fullPage, refetch }))
      const ref = createRef<MessageListHandle>()
      const view = renderList({ ref })

      act(() => ref.current?.applyLive.remove(fullPage.map((message) => message.uid)))

      expect(refetch).toHaveBeenCalledTimes(1)
      expect(mockedUseMessages.mock.lastCall?.[2]).toEqual({ limit: 50 })

      // The first page comes back empty: the folder really is empty now, so no loop.
      mockedUseMessages.mockReturnValue(makeResult({ data: [], refetch }))
      view.rerender(
        <MessageList
          ref={ref}
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={designFolders}
        />,
      )

      expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
      expect(refetch).toHaveBeenCalledTimes(1)
    })

    it('stays empty without a reload when the folder had only one short page', () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, refetch }))
      const ref = createRef<MessageListHandle>()
      renderList({ ref })

      act(() => ref.current?.applyLive.remove([10, 9]))

      expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
      expect(refetch).not.toHaveBeenCalled()
    })

    it('never reloads a folder that is empty from the start', () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: [], refetch }))
      renderList()

      expect(screen.getByText('No messages in this folder')).toBeInTheDocument()
      expect(refetch).not.toHaveBeenCalled()
    })
  })

  describe('Undo after the list reloaded', () => {
    it('bulk Undo reloads a list whose generation changed during its moves instead of inserting', async () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, refetch }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 }],
      })
      let finishUndo: (value: { newUid: number | null; uidValidity?: number }) => void = () => {}
      mockedMoveMessage.mockReturnValueOnce(
        new Promise((resolve) => {
          finishUndo = resolve
        }),
      )
      const ref = createRef<MessageListHandle>()
      renderList({ ref })

      fireEvent.click(rowBox('Middle'))
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())

      fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))
      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Archive', 901, 'INBOX', 9))

      // The list reloads while the Undo's move is on its way.
      act(() => ref.current?.uidValidityChanged())
      expect(refetch).toHaveBeenCalledTimes(1)

      await act(async () => finishUndo({ newUid: 77, uidValidity: 7 }))

      // Loaded again, not put into a list whose page may predate the move.
      expect(refetch).toHaveBeenCalledTimes(2)
      expect(screen.queryByText('Middle')).not.toBeInTheDocument()
    })

    it('bulk Undo on an unchanged list puts the rows back without a reload', async () => {
      const refetch = vi.fn()
      mockedUseMessages.mockReturnValue(makeResult({ data: page1, refetch }))
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 901, uidValidity: 9 }],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      renderList()

      fireEvent.click(rowBox('Middle'))
      fireEvent.click(screen.getByRole('button', { name: 'Archive' }))
      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
      fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Undo' }))

      expect(await screen.findByText('Middle')).toBeInTheDocument()
      expect(refetch).not.toHaveBeenCalled()
    })
  })
  describe('keys, options and swipes', () => {
    const three = () => [summary(10, 'Newest', true), summary(9, 'Middle', false), summary(8, 'Oldest', true)]

    afterEach(() => {
      vi.restoreAllMocks()
    })

    /** Like `renderList`, with `preferences` provided as the app's provider would. */
    function renderWith(preferences: Preferences, props: Partial<ComponentProps<typeof MessageList>> = {}) {
      const value = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
      const ui = (
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={bothSpecialFolders}
          folders={designFolders}
          {...props}
        />
      )
      const result = rtlRender(withHandle(ui), {
        wrapper: ({ children }) => (
          <PreferencesContext value={value}>
            <Providers>{children}</Providers>
          </PreferencesContext>
        ),
      })
      return {
        ...result,
        rerenderWith: (next: Partial<ComponentProps<typeof MessageList>>) =>
          result.rerender(withHandle(<MessageList {...ui.props} {...next} />)),
      }
    }

    describe('list keys', () => {
      it('↑ ↓ Home End move focus only and never open a row', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        const onSelectMessage = vi.fn()
        renderList({ onSelectMessage })
        rowButton('Newest').focus()

        fireEvent.keyDown(rowButton('Newest'), { key: 'ArrowDown' })
        expect(rowButton('Middle')).toHaveFocus()
        fireEvent.keyDown(rowButton('Middle'), { key: 'End' })
        expect(rowButton('Oldest')).toHaveFocus()
        fireEvent.keyDown(rowButton('Oldest'), { key: 'ArrowUp' })
        fireEvent.keyDown(rowButton('Middle'), { key: 'Home' })
        expect(rowButton('Newest')).toHaveFocus()

        expect(onSelectMessage).not.toHaveBeenCalled()
        expect(screen.queryByText(/selected$/)).not.toBeInTheDocument()
      })

      it('Shift + ↓ ↑ tick a range from the focused row, like Shift-click', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList()
        rowButton('Newest').focus()

        fireEvent.keyDown(rowButton('Newest'), { key: 'ArrowDown', shiftKey: true })
        expect(rowButton('Middle')).toHaveFocus()
        expect(rowBox('Newest')).toBeChecked()
        expect(rowBox('Middle')).toBeChecked()
        expect(rowBox('Oldest')).not.toBeChecked()

        fireEvent.keyDown(rowButton('Middle'), { key: 'ArrowDown', shiftKey: true })
        expect(screen.getByText('3 selected')).toBeInTheDocument()
      })

      it('Shift + End only moves', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList()
        rowButton('Newest').focus()

        fireEvent.keyDown(rowButton('Newest'), { key: 'End', shiftKey: true })

        expect(rowButton('Oldest')).toHaveFocus()
        expect(screen.queryByText(/selected$/)).not.toBeInTheDocument()
      })

      it('Delete moves the focused row to Trash', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        renderList()
        rowButton('Middle').focus()

        fireEvent.keyDown(rowButton('Middle'), { key: 'Delete' })

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 9, 'Trash', 7))
      })

      it('Delete does nothing with Shift or with shortcuts off; arrows still move', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({ shortcuts: false })
        rowButton('Newest').focus()

        fireEvent.keyDown(rowButton('Newest'), { key: 'Delete' })
        fireEvent.keyDown(rowButton('Newest'), { key: 'Delete', shiftKey: true })
        expect(mockedMoveMessage).not.toHaveBeenCalled()

        fireEvent.keyDown(rowButton('Newest'), { key: 'ArrowDown' })
        expect(rowButton('Middle')).toHaveFocus()
      })

      it('keeps focus on the next open row after E removes the focused open row', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        const onMessageRemoved = vi.fn()
        const view = renderWith({}, { selectedKey: 'INBOX:10', onMessageRemoved })
        rowButton('Newest').focus()

        pressShortcut(rowButton('Newest'), 'e')
        await waitFor(() => expect(onMessageRemoved).toHaveBeenCalled())
        expect(onMessageRemoved.mock.calls[0][0]).toMatchObject({ folder: 'INBOX', message: { uid: 9 } })
        // App opens the next row.
        view.rerenderWith({ selectedKey: 'INBOX:9', onMessageRemoved })

        expect(screen.queryByText('Newest')).not.toBeInTheDocument()
        expect(rowButton('Middle')).toHaveFocus()
      })

      it('keeps focus in place after E removes a focused row that was not open', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        renderList()
        rowButton('Middle').focus()

        pressShortcut(rowButton('Middle'), 'e')

        await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
        expect(rowButton('Oldest')).toHaveFocus()
      })

      it('scrolls a row moved to fully into view, within the list only', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList()
        const viewport = document.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]')
        if (viewport === null) throw new Error('no viewport')
        const writes: number[] = []
        let scrollTop = 0
        Object.defineProperty(viewport, 'scrollTop', {
          configurable: true,
          get: () => scrollTop,
          set: (value: number) => {
            writes.push(value)
            scrollTop = value
          },
        })
        const rect = (top: number, height: number) =>
          ({ top, bottom: top + height, left: 0, right: 300, width: 300, height, x: 0, y: top, toJSON: () => ({}) }) as DOMRect
        vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
          if (this === viewport) return rect(0, 100)
          const index = Array.from(viewport.querySelectorAll('[data-row-key]')).indexOf(this)
          return index === -1 ? rect(0, 0) : rect(index * 60 - scrollTop, 60)
        })
        const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView')
        rowButton('Newest').focus()

        // Rows are 60 px in a 100 px view: each move scrolls just enough for the whole row.
        fireEvent.keyDown(rowButton('Newest'), { key: 'ArrowDown' })
        expect(writes).toEqual([20])
        fireEvent.keyDown(rowButton('Middle'), { key: 'ArrowDown' })
        expect(writes).toEqual([20, 80])
        fireEvent.keyDown(rowButton('Oldest'), { key: 'ArrowUp' })
        expect(writes).toEqual([20, 80, 60])
        expect(scrollIntoView).not.toHaveBeenCalled()
      })
    })

    describe('row styles', () => {
      it('the open row has the one open style; others have hover and the focus outline', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList({ selectedKey: 'INBOX:9' })

        const open = rowCard('Middle')
        expect(rowButton('Middle')).toHaveAttribute('aria-current', 'true')
        expect(open).toHaveClass('bg-selection', 'shadow-[inset_3px_0_0_var(--selection-bar)]')
        expect(open).not.toHaveClass('outline-ring', 'hover:bg-muted/60', 'bg-muted/35')

        const other = rowCard('Newest')
        expect(rowButton('Newest')).not.toHaveAttribute('aria-current')
        expect(other).toHaveClass('hover:bg-muted/60', 'outline-ring', 'has-[>button:focus-visible]:outline-1')
        expect(other).not.toHaveClass('bg-selection', 'shadow-[inset_3px_0_0_var(--selection-bar)]')
      })

      it('a ticked open row keeps the bar under the tint', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList({ selectedKey: 'INBOX:9' })

        fireEvent.click(rowBox('Middle'))

        expect(rowCard('Middle')).toHaveClass('bg-primary/8', 'shadow-[inset_3px_0_0_var(--selection-bar)]')
        expect(rowCard('Middle')).not.toHaveClass('bg-selection')
      })

      it("J/K's held highlight is drawn as the open row instead", () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList({ selectedKey: 'INBOX:10', highlightKey: 'INBOX:8' })

        expect(rowButton('Oldest')).toHaveAttribute('aria-current', 'true')
        expect(rowButton('Newest')).not.toHaveAttribute('aria-current')
        expect(rowCard('Oldest')).toHaveClass('bg-selection')
      })

      it('hovering the avatar shows the checkbox in place of the initials, never an empty box on row hover', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderList()

        const initials = rowBox('Newest').querySelector('span')
        expect(initials).toHaveClass('pointer-fine:group-hover/avatar:opacity-0')
        expect(initials?.className ?? '').not.toMatch(/(^|\s)group-hover:opacity-0/)
        expect(rowBox('Newest')).toHaveClass('pointer-fine:hover:rounded-lg')
      })
    })

    describe('appearance options', () => {
      const withSnippet = () => [{ ...summary(10, 'Newest', true), snippet: 'First words here' }]

      it('preview line on (default) shows the snippet', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: withSnippet() }))
        renderWith({})
        expect(screen.getByText('First words here')).toBeInTheDocument()
      })

      it('preview line off drops the snippet and its placeholder', () => {
        mockedUseMessages.mockReturnValue(
          makeResult({ data: [...withSnippet(), { ...summary(9, 'Middle', true), previewPending: true }] }),
        )
        renderWith({ previewLine: false })

        expect(screen.queryByText('First words here')).not.toBeInTheDocument()
        expect(screen.queryByTestId('preview-pending')).not.toBeInTheDocument()
      })

      it('sender pictures off: no initials, a plain checkbox that still ticks', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({ senderPictures: false })

        const box = rowBox('Newest')
        expect(box).not.toHaveClass('rounded-full')
        expect(box.textContent).toBe('')
        expect(box.parentElement).toHaveClass('opacity-0', 'group-hover:opacity-100', 'pointer-coarse:hidden')

        fireEvent.click(box)
        expect(rowBox('Newest')).toBeChecked()
        expect(rowBox('Newest').parentElement).not.toHaveClass('opacity-0')
      })

      it('sender pictures on (default) shows the initials', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({})
        expect(rowBox('Newest')).toHaveClass('rounded-full')
        expect(rowBox('Newest').textContent).not.toBe('')
      })
    })

    describe('confirm delete and undo time', () => {
      it('"always" asks before Delete on one row', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        renderWith({ confirmDelete: 'always' })
        rowButton('Newest').focus()

        pressShortcut(rowButton('Newest'), '#')
        const dialog = await screen.findByRole('alertdialog', { name: 'Delete message?' })
        expect(mockedMoveMessage).not.toHaveBeenCalled()

        fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))
        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash', 7))
      })

      it('"always" asks before a bulk delete of two', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({ confirmDelete: 'always' })

        fireEvent.click(rowBox('Newest'))
        fireEvent.click(rowBox('Middle'))
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        expect(await screen.findByRole('alertdialog', { name: 'Delete 2 messages?' })).toBeInTheDocument()
        expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      })

      it('"several" (default) deletes two at once and archive never asks', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedBulkMessageAction.mockResolvedValue({
          results: [
            { folder: 'INBOX', uid: 10, error: null, newUid: 610, uidValidity: 9 },
            { folder: 'INBOX', uid: 9, error: null, newUid: 609, uidValidity: 9 },
          ],
        })
        renderWith({})

        fireEvent.click(rowBox('Newest'))
        fireEvent.click(rowBox('Middle'))
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        await waitFor(() => expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1))
        expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      })

      it('"never" deletes more than 20 without asking', async () => {
        const many = Array.from({ length: 21 }, (_, i) => summary(i + 1, `Message ${i + 1}`, true))
        mockedUseMessages.mockReturnValue(makeResult({ data: many }))
        renderWith({ confirmDelete: 'never' })

        selectAllVisible()
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        // Straight to the action, which meets its (mocked-to-3) batch cap.
        expect(await screen.findByText(`Max ${BULK_ACTION_MAX_TARGETS} messages`)).toBeInTheDocument()
        expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      })

      it('"never" still deletes one row at once', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        renderWith({ confirmDelete: 'never' })
        rowButton('Newest').focus()

        pressShortcut(rowButton('Newest'), '#')

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalled())
        expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      })

      it('undo time 10 s keeps a move\'s Undo for 10 s', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true })
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600, uidValidity: 9 })
        renderWith({ undoSeconds: 10 }, { selectedKey: 'INBOX:10' })

        pressOnOpenRow('e')
        await screen.findByRole('button', { name: 'Undo' })
        await act(async () => {})
        act(() => {
          vi.advanceTimersByTime(9_000)
        })
        expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
        act(() => {
          vi.advanceTimersByTime(1_500)
        })
        expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
      })
    })

    describe('select-all delete wording', () => {
      it('with more on the server: "Delete the N loaded messages?" and the placeholder link', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))
        renderList()

        selectAllVisible()
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        const dialog = await screen.findByRole('alertdialog', { name: 'Delete the 50 loaded messages?' })
        expect(dialog).toHaveTextContent('Not every message in Inbox. To empty the folder: Delete all in Inbox')
        expect(within(dialog).getByRole('button', { name: 'Delete all in Inbox' })).toBeInTheDocument()
      })

      // The link runs Delete all for the folder instead of opening Settings.
      it('the link swaps the dialog for Delete all, without deleting the selection', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))
        renderList()

        selectAllVisible()
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
        fireEvent.click(await screen.findByRole('button', { name: 'Delete all in Inbox' }))

        expect(await screen.findByRole('alertdialog', { name: 'Delete all in Inbox?' })).toBeInTheDocument()
        expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      })

      it('everything loaded: the usual wording, no link', async () => {
        const many = Array.from({ length: 21 }, (_, i) => summary(i + 1, `Message ${i + 1}`, true))
        mockedUseMessages.mockReturnValue(makeResult({ data: many }))
        renderList()

        selectAllVisible()
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        const dialog = await screen.findByRole('alertdialog', { name: 'Delete 21 messages?' })
        expect(within(dialog).queryByRole('button', { name: 'Delete all in Inbox' })).not.toBeInTheDocument()
      })

      it('a selection that is not every loaded row: the usual wording', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))
        renderList()

        selectAllVisible()
        fireEvent.click(rowBox('Middle'))
        fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

        const dialog = await screen.findByRole('alertdialog', { name: 'Delete 49 messages?' })
        expect(within(dialog).queryByRole('link')).not.toBeInTheDocument()
      })

      it('archive of every loaded row keeps the move wording', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))
        renderList()

        selectAllVisible()
        fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

        expect(await screen.findByRole('alertdialog', { name: 'Move 50 messages to Archive?' })).toBeInTheDocument()
      })
    })

    describe('swipes (coarse pointer)', () => {
      const WIDTH = 300

      /** jsdom has no layout: every row is `WIDTH` px wide. */
      function rowsAreWide() {
        vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
          () => ({ top: 0, bottom: 60, left: 0, right: WIDTH, width: WIDTH, height: 60, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect,
        )
      }

      /** A finger down at x 200, through `moves`, then up (and the click a touch makes). */
      function swipe(element: HTMLElement, moves: [number, number][], pointerType = 'touch') {
        fireEvent.pointerDown(element, { pointerType, isPrimary: true, clientX: 200, clientY: 30 })
        for (const [clientX, clientY] of moves) {
          fireEvent.pointerMove(element, { pointerType, isPrimary: true, clientX, clientY })
        }
        fireEvent.pointerUp(element, { pointerType, isPrimary: true })
        fireEvent.click(element, { detail: 1 })
      }

      it('left past 30 % of the row archives it, with Undo, and does not open it', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        const onSelectMessage = vi.fn()
        renderWith({}, { onSelectMessage })
        rowsAreWide()

        // 100 px of 300.
        swipe(rowButton('Newest'), [[180, 30], [100, 30]])

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Archive', 7))
        expect(await screen.findByRole('button', { name: 'Undo' })).toBeInTheDocument()
        expect(onSelectMessage).not.toHaveBeenCalled()
      })

      it('right runs the right side: mark read', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedSetMessageFlags.mockResolvedValueOnce(undefined)
        renderWith({})
        rowsAreWide()

        swipe(rowButton('Middle'), [[220, 30], [300, 30]])

        await waitFor(() => expect(mockedSetMessageFlags).toHaveBeenCalledWith('test', 'INBOX', 9, ['\\Seen'], [], 7))
      })

      it('the preference picks the action: delete to the left', async () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedMoveMessage.mockResolvedValueOnce({ newUid: 600 })
        renderWith({ swipeLeft: 'delete' })
        rowsAreWide()

        swipe(rowButton('Newest'), [[180, 30], [100, 30]])

        await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 10, 'Trash', 7))
      })

      it('short of 30 % snaps back and does nothing', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        const onSelectMessage = vi.fn()
        renderWith({}, { onSelectMessage })
        rowsAreWide()

        swipe(rowButton('Newest'), [[180, 30], [120, 30]])

        expect(mockedMoveMessage).not.toHaveBeenCalled()
        expect(onSelectMessage).not.toHaveBeenCalled()
      })

      it('vertical first is a scroll, whatever follows', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({})
        rowsAreWide()

        swipe(rowButton('Newest'), [[200, 50], [40, 50]])

        expect(mockedMoveMessage).not.toHaveBeenCalled()
      })

      it('a side set to none does nothing', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({ swipeLeft: 'none' })
        rowsAreWide()

        swipe(rowButton('Newest'), [[180, 30], [20, 30]])

        expect(mockedMoveMessage).not.toHaveBeenCalled()
      })

      it('never swipes in selection mode', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({})
        rowsAreWide()
        fireEvent.click(rowBox('Middle'))

        swipe(rowButton('Newest'), [[180, 30], [20, 30]])

        expect(mockedMoveMessage).not.toHaveBeenCalled()
      })

      it('a mouse drag is no swipe', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({})
        rowsAreWide()

        swipe(rowButton('Newest'), [[180, 30], [20, 30]], 'mouse')

        expect(mockedMoveMessage).not.toHaveBeenCalled()
      })
    })

    describe('review follow-up', () => {
      const search = () => screen.getByRole('searchbox', { name: 'Search mail' })

      it('Esc in the search field clears the query, then moves focus to the open row', async () => {
        const user = userEvent.setup()
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        mockedSearchMessages.mockResolvedValue({ results: [] })
        renderWith({}, { selectedKey: rowKey('INBOX', 9) })

        await user.click(search())
        await user.keyboard('abc')
        expect(search()).toHaveValue('abc')

        await user.keyboard('{Escape}')
        expect(search()).toHaveValue('')
        expect(search()).toHaveFocus()

        await user.keyboard('{Escape}')
        expect(rowButton('Middle')).toHaveFocus()

        // Keys pressed now reach the list, not the field.
        await user.keyboard('j')
        expect(search()).toHaveValue('')
      })

      it('Esc in an empty search field focuses the first row when none is open', async () => {
        const user = userEvent.setup()
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        renderWith({})

        await user.click(search())
        await user.keyboard('{Escape}')

        expect(rowButton('Newest')).toHaveFocus()
        expect(search()).not.toHaveFocus()
      })

      it('Esc in an empty search field over an empty folder just leaves the field', async () => {
        const user = userEvent.setup()
        mockedUseMessages.mockReturnValue(makeResult({ data: [] }))
        renderWith({})

        await user.click(search())
        await user.keyboard('{Escape}')

        expect(search()).not.toHaveFocus()
      })

      it('focusList focuses the open row, else the first, and says false with no rows', () => {
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        const { rerenderWith } = renderWith({}, { selectedKey: rowKey('INBOX', 8) })

        let focused = false
        act(() => {
          focused = listHandle?.focusList() ?? false
        })
        expect(focused).toBe(true)
        expect(rowButton('Oldest')).toHaveFocus()

        rerenderWith({ selectedKey: null })
        act(() => {
          if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
          listHandle?.focusList()
        })
        // The row that last had focus.
        expect(rowButton('Oldest')).toHaveFocus()

        mockedUseMessages.mockReturnValue(makeResult({ data: [] }))
        rerenderWith({ folder: 'Archive' })
        act(() => {
          focused = listHandle?.focusList() ?? true
        })
        expect(focused).toBe(false)
      })

      it('reports the shown rows as loading until a new folder\'s first page arrives', () => {
        const onMessagesChanged = vi.fn()
        mockedUseMessages.mockReturnValue(makeResult({ data: three() }))
        const { rerenderWith } = renderWith({}, { onMessagesChanged })
        expect(onMessagesChanged).toHaveBeenLastCalledWith(expect.any(Array), false, false)

        mockedUseMessages.mockReturnValue(makeResult({ data: null, loading: true }))
        rerenderWith({ folder: 'Archive' })
        expect(onMessagesChanged).toHaveBeenLastCalledWith(expect.any(Array), false, true)

        const archived = [{ ...summary(30, 'Kept', true) }]
        mockedUseMessages.mockReturnValue(makeResult({ data: archived }))
        rerenderWith({ folder: 'Archive' })
        expect(onMessagesChanged).toHaveBeenLastCalledWith(
          [{ folder: 'Archive', message: archived[0], uidValidity: 7 }],
          false,
          false,
        )
      })

      it('compact density keeps the preview line', () => {
        mockedUseMessages.mockReturnValue(
          makeResult({
            data: [
              { ...summary(10, 'Newest', true), snippet: 'First words here' },
              { ...summary(9, 'Middle', true), previewPending: true },
            ],
          }),
        )
        renderWith({ density: 'compact' })

        const snippet = screen.getByText('First words here')
        expect(snippet.className).not.toMatch(/compact:hidden/)
        expect(screen.getByTestId('preview-pending').className).not.toMatch(/compact:hidden/)
      })

      it('compact density with the preview line off shows no snippet', () => {
        mockedUseMessages.mockReturnValue(
          makeResult({ data: [{ ...summary(10, 'Newest', true), snippet: 'First words here' }] }),
        )
        renderWith({ density: 'compact', previewLine: false })

        expect(screen.queryByText('First words here')).not.toBeInTheDocument()
      })
    })
  })
})

describe('everyday essentials', () => {
  const box = (name: string, exists: number, uidNext: number, attributes: string[] = [], uidValidity = 1): Folder => ({
    name,
    delimiter: '/',
    attributes,
    uidValidity,
    exists,
    unseen: 0,
    uidNext,
  })
  const count = (n: number) => new Intl.NumberFormat().format(n)

  const INBOX = box('INBOX', 1234, 2000)
  const SPAM = box('Bulk', 2, 40, ['\\Junk'], 3)
  const withSpam = [INBOX, box('Archive', 0, 1), box('Trash', 0, 1), SPAM]
  const noSpam = [INBOX, box('Archive', 0, 1), box('Trash', 0, 1)]

  beforeEach(() => {
    mockedMoveMessage.mockReset()
    mockedDeleteAll.mockReset()
    mockedBulkMessageAction.mockReset()
    mockedSearchMessages.mockReset()
    mockedUseMessages.mockReset().mockReturnValue(makeResult({ data: page1 }))
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })

  function listProps(props: Partial<ComponentProps<typeof MessageList>> = {}): ComponentProps<typeof MessageList> {
    return {
      accountId: 'test',
      folder: 'INBOX',
      selectedKey: null,
      onSelectMessage: vi.fn(),
      specialFolders: bothSpecialFolders,
      folders: withSpam,
      ...props,
    }
  }
  const renderList = (props: Partial<ComponentProps<typeof MessageList>> = {}) => render(<MessageList {...listProps(props)} />)

  const rowBox = (subject: string) =>
    screen.getByRole('checkbox', { name: `Select message from a@example.com: ${subject}` })
  const rowOpen = (subject: string) => screen.getByText(subject).closest('button') as HTMLButtonElement

  const middle = { folder: 'INBOX', uid: 9, uidValidity: 7 }

  describe('Spam in the selection bar', () => {
    it('sends the spam action for the ticked rows, says "Marked as spam", and Undo moves back and removes $Junk', async () => {
      mockedBulkMessageAction
        .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 900, uidValidity: 9 }] })
        .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 77, error: null }] })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      renderList()

      fireEvent.click(rowBox('Middle'))
      expect(screen.queryByRole('button', { name: 'Not spam' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

      await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', { action: 'spam', targets: [middle] })
      await screen.findByText('Marked as spam')

      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Bulk', 900, 'INBOX', 9))
      await waitFor(() => expect(screen.getByText('Middle')).toBeInTheDocument())
      expect(mockedBulkMessageAction).toHaveBeenLastCalledWith('test', {
        action: 'set_flags',
        targets: [{ folder: 'INBOX', uid: 77, uidValidity: 7 }],
        add: [],
        remove: ['$Junk'],
      })
    })

    it('in Spam it is Not spam: "Moved to Inbox", and Undo leaves $NotJunk', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'Bulk', uid: 9, error: null, newUid: 900, uidValidity: 9 }],
      })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      renderList({ folder: 'Bulk' })

      fireEvent.click(rowBox('Middle'))
      expect(screen.queryByRole('button', { name: 'Report spam' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Not spam' }))

      await screen.findByText('Moved to Inbox')
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'not_spam',
        targets: [{ folder: 'Bulk', uid: 9, uidValidity: 7 }],
      })

      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 900, 'Bulk', 9))
      await waitFor(() => expect(screen.getByText('Middle')).toBeInTheDocument())
      expect(mockedBulkMessageAction).toHaveBeenCalledTimes(1)
    })

    it('folds into More, which runs the same action', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 900, uidValidity: 9 }],
      })
      renderList()

      fireEvent.click(rowBox('Middle'))
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Report spam' }))

      await screen.findByText('Marked as spam')
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', { action: 'spam', targets: [middle] })
    })

    it('without a Spam folder it is still offered, in More too: its first use makes one', async () => {
      renderList({ folders: noSpam })

      fireEvent.click(rowBox('Middle'))
      expect(screen.getByRole('button', { name: 'Report spam' })).toBeEnabled()
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      expect(await screen.findByRole('menuitem', { name: 'Flag' })).toBeInTheDocument()
      expect(screen.getByRole('menuitem', { name: 'Report spam' })).not.toHaveAttribute('aria-disabled')
    })

    it('a large selection has no confirm', async () => {
      mockedUseMessages.mockReturnValue(
        makeResult({ data: [summary(10, 'Newest', true), summary(9, 'Middle', true), summary(8, 'Oldest', true)] }),
      )
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [10, 9, 8].map((uid) => ({ folder: 'INBOX', uid, error: null, newUid: uid + 900, uidValidity: 9 })),
      })
      renderList()

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

      await screen.findByText('Marked as spam')
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })

    it('a refused target reads "{n} not moved"', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 10, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 9, error: 'Refused by the mail server' },
        ],
      })
      renderList()

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

      expect(await screen.findByText('1 not moved')).toBeInTheDocument()
      expect(screen.getByText('Middle')).toBeInTheDocument()
    })
  })

  describe('! on a focused row', () => {
    it('marks that row as spam with Undo, which removes $Junk again', async () => {
      mockedBulkMessageAction
        .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 900, uidValidity: 9 }] })
        .mockResolvedValueOnce({ results: [{ folder: 'INBOX', uid: 77, error: null }] })
      mockedMoveMessage.mockResolvedValueOnce({ newUid: 77, uidValidity: 7 })
      renderList()

      pressShortcut(rowOpen('Middle'), '!')

      await screen.findByText('Marked as spam')
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', { action: 'spam', targets: [middle] })
      expect(screen.queryByText('Middle')).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'Bulk', 900, 'INBOX', 9))
      await waitFor(() =>
        expect(mockedBulkMessageAction).toHaveBeenLastCalledWith('test', {
          action: 'set_flags',
          targets: [{ folder: 'INBOX', uid: 77, uidValidity: 7 }],
          add: [],
          remove: ['$Junk'],
        }),
      )
    })

    it('in Spam, moves to Inbox as not spam', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'Bulk', uid: 9, error: null, newUid: 900, uidValidity: 9 }],
      })
      renderList({ folder: 'Bulk' })

      pressShortcut(rowOpen('Middle'), '!')

      await screen.findByText('Moved to Inbox')
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'not_spam',
        targets: [{ folder: 'Bulk', uid: 9, uidValidity: 7 }],
      })
    })

    it('does nothing without a Spam folder', () => {
      renderList({ folders: noSpam })

      pressShortcut(rowOpen('Middle'), '!')

      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(screen.getByText('Middle')).toBeInTheDocument()
    })

    it('a refused target shows the error and keeps the row', async () => {
      mockedBulkMessageAction.mockResolvedValueOnce({
        results: [{ folder: 'INBOX', uid: 9, error: 'Refused by the mail server' }],
      })
      renderList()

      pressShortcut(rowOpen('Middle'), '!')

      expect(await screen.findByRole('alert')).toHaveTextContent(/^Refused by the mail server/)
      expect(screen.getByText('Middle')).toBeInTheDocument()
    })
  })

  describe('in Spam, on an account with no Inbox', () => {
    const noInbox = [box('Archive', 0, 1), box('Trash', 0, 1), SPAM]
    const REASON = 'This account has no Inbox'

    it('shows Not spam in the selection bar disabled, with the reason, and sends nothing', async () => {
      renderList({ folder: 'Bulk', folders: noInbox })

      fireEvent.click(rowBox('Middle'))
      const notSpam = screen.getByRole('button', { name: 'Not spam' })
      expect(notSpam).toHaveAttribute('aria-disabled', 'true')
      expect(notSpam).toHaveAttribute('aria-description', REASON)
      fireEvent.click(notSpam)

      await act(async () => {})
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(screen.getByText('Middle')).toBeInTheDocument()
    })

    it('shows Not spam on the row menu with the reason', async () => {
      renderList({ folder: 'Bulk', folders: noInbox })

      fireEvent.contextMenu(screen.getByText('Middle').closest('li') as HTMLElement)
      const item = await screen.findByRole('menuitem', { name: /Not spam/ })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveTextContent(REASON)
    })

    it('! on a focused row sends no move', async () => {
      renderList({ folder: 'Bulk', folders: noInbox })

      pressShortcut(rowOpen('Middle'), '!')

      // Give a request the chance to go out before saying none did.
      await act(async () => {})
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      expect(mockedMoveMessage).not.toHaveBeenCalled()
      expect(screen.getByText('Middle')).toBeInTheDocument()
    })
  })

  describe('Empty in the list header', () => {
    it('shows in Spam as well as Trash, not elsewhere; opens the permanent confirm', async () => {
      const { rerender } = renderList()
      expect(screen.queryByRole('button', { name: /^Empty .+…$/ })).not.toBeInTheDocument()

      rerender(<MessageList {...listProps({ folder: 'Bulk' })} />)
      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))

      const dialog = await screen.findByRole('alertdialog', { name: 'Empty Spam?' })
      expect(dialog).toHaveAccessibleDescription('2 messages will be deleted permanently.')
    })

    it('is disabled when the folder holds nothing', () => {
      renderList({ folder: 'Trash' })

      expect(screen.getByRole('button', { name: /^Empty .+…$/ })).toBeDisabled()
    })

    it('after a delete, focus lands on Search mail: Empty is disabled by then', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 2, result: 'deleted' })
      renderList({ folder: 'Bulk' })

      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      const dialog = await screen.findByRole('alertdialog', { name: 'Empty Spam?' })
      fireEvent.click(within(dialog).getByRole('button', { name: 'Empty' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      await waitFor(() => expect(screen.getByRole('searchbox', { name: 'Search mail' })).toHaveFocus())
    })

    it('on success: closes, closes an open message of that folder, refreshes the folders and says what it did', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 2, result: 'deleted' })
      const onMessageRemoved = vi.fn()
      const onFoldersChanged = vi.fn()
      renderList({ folder: 'Bulk', selectedKey: rowKey('Bulk', 9), onMessageRemoved, onFoldersChanged })

      fireEvent.click(screen.getByRole('button', { name: /^Empty .+…$/ }))
      fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Empty' }))

      await waitFor(() => expect(mockedDeleteAll).toHaveBeenCalledWith('test', 'Bulk', { uidValidity: 3, uidNext: 40 }))
      expect(await screen.findByText('Deleted 2 messages')).toBeInTheDocument()
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(onMessageRemoved).toHaveBeenCalledWith(null)
      expect(onFoldersChanged).toHaveBeenCalled()
      expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })
  })

  describe('the select-all prompt', () => {
    it('its link runs Delete all on the folder snapshot, not on the selection', async () => {
      mockedUseMessages.mockReturnValue(makeResult({ data: fullPage }))
      mockedDeleteAll.mockResolvedValueOnce({ count: 1234, result: 'moved' })
      renderList()

      selectAllVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Delete all in Inbox' }))

      const dialog = await screen.findByRole('alertdialog', { name: 'Delete all in Inbox?' })
      expect(dialog).toHaveAccessibleDescription(`${count(1234)} messages will move to Trash.`)
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete all' }))

      await waitFor(() => expect(mockedDeleteAll).toHaveBeenCalledWith('test', 'INBOX', { uidValidity: 1, uidNext: 2000 }))
      expect(await screen.findByText(`Moved ${count(1234)} to Trash`)).toBeInTheDocument()
      expect(mockedBulkMessageAction).not.toHaveBeenCalled()
      // The ticks went with the messages.
      expect(screen.queryByRole('checkbox', { name: 'Deselect all visible messages' })).not.toBeInTheDocument()
    })
  })

  describe('the header count', () => {
    const heading = (name: string) => screen.getByRole('heading', { name })
    const unread = (n: number, extra: Folder[] = withSpam.slice(1)) => [{ ...INBOX, unseen: n }, ...extra]

    it('is the unread count, as the folder list has it, in muted text and read as the folder list reads it', () => {
      renderList({ folders: unread(77) })

      const title = heading('Inbox, 77 unread')
      const number = within(title).getByText('77')
      expect(number).toHaveAttribute('aria-hidden', 'true')
      expect(number).toHaveClass('text-muted-foreground')
      expect(within(title).getByText('Inbox, 77 unread')).toHaveClass('sr-only')
    })

    it('shows nothing with no unread mail, whatever the total', () => {
      renderList()

      expect(heading('Inbox')).toBeInTheDocument()
      expect(screen.queryByText(count(1234))).not.toBeInTheDocument()
    })

    it('follows the folder list as live events change the count', () => {
      const { rerender } = renderList({ folders: unread(77) })

      rerender(<MessageList {...listProps({ folders: unread(78) })} />)

      expect(heading('Inbox, 78 unread')).toBeInTheDocument()
    })

    it('is hidden during a search and back when it clears', async () => {
      mockedSearchMessages.mockResolvedValueOnce({ results: [] })
      renderList({ folders: unread(77) })
      const input = screen.getByRole('searchbox', { name: 'Search mail' })

      fireEvent.change(input, { target: { value: 'nomatch' } })
      await waitFor(() => expect(heading('Inbox')).toBeInTheDocument())

      fireEvent.change(input, { target: { value: '' } })
      await waitFor(() => expect(heading('Inbox, 77 unread')).toBeInTheDocument())
    })

    it('shows no number before the folder list has loaded', () => {
      renderList({ folders: undefined })

      expect(heading('Inbox')).toBeInTheDocument()
    })
  })
})

describe('quality of life', () => {
  const box = (name: string, extra: Partial<Folder> = {}): Folder => ({
    name,
    delimiter: '/',
    attributes: [],
    uidValidity: 7,
    exists: 2,
    unseen: 0,
    uidNext: 11,
    ...extra,
  })
  const rowBox = (subject: string) =>
    screen.getByRole('checkbox', { name: `Select message from a@example.com: ${subject}` })

  beforeEach(() => {
    mockedMoveMessage.mockReset()
    mockedBulkMessageAction.mockReset()
    vi.mocked(markAllRead).mockReset()
    vi.mocked(ensureSpecialFolder).mockReset()
    mockedUseMessages.mockReset().mockReturnValue(makeResult({ data: page1 }))
  })

  it('shows Mark all as read by the folder only with unread mail, and marks the folder as listed', async () => {
    vi.mocked(markAllRead).mockResolvedValue({ count: 1, uids: [[9, 9]] })
    const props = { accountId: 'test', folder: 'INBOX', selectedKey: null, onSelectMessage: vi.fn(), specialFolders: bothSpecialFolders }
    const { rerender } = render(<MessageList {...props} folders={[box('INBOX', { unseen: 0 })]} />)
    expect(screen.queryByRole('button', { name: 'Mark all as read' })).not.toBeInTheDocument()

    rerender(<MessageList {...props} folders={[box('INBOX', { unseen: 1 })]} />)
    fireEvent.click(screen.getByRole('button', { name: 'Mark all as read' }))

    await waitFor(() => expect(markAllRead).toHaveBeenCalledWith('test', 'INBOX', { uidValidity: 7, uidNext: 11 }))
    expect(await screen.findByText('Marked 1 as read')).toBeInTheDocument()
  })

  it('in Trash, Delete forever… for ticked rows asks with the count, then deletes them for good', async () => {
    mockedBulkMessageAction.mockResolvedValue({
      results: [
        { folder: 'Trash', uid: 10, error: null },
        { folder: 'Trash', uid: 9, error: null },
      ],
    })
    render(<MessageList accountId="test" folder="Trash" selectedKey={null} onSelectMessage={vi.fn()} specialFolders={bothSpecialFolders} folders={[box('INBOX'), box('Trash')]} />)

    fireEvent.click(rowBox('Newest'))
    fireEvent.click(rowBox('Middle'))
    fireEvent.click(screen.getByRole('button', { name: 'Delete forever…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete 2 messages forever?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete forever' }))

    await waitFor(() =>
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'permanent_delete',
        targets: [
          { folder: 'Trash', uid: 10, uidValidity: 7 },
          { folder: 'Trash', uid: 9, uidValidity: 7 },
        ],
      }),
    )
    await waitFor(() => expect(screen.queryByText('Middle')).not.toBeInTheDocument())
  })

  it('a row dropped on a folder moves there; where it came from takes no drop', async () => {
    mockedMoveMessage.mockResolvedValue({ newUid: 50, uidValidity: 8 })
    const ref = createRef<MessageListHandle>()
    const folders = [box('INBOX'), box('Trash'), box('Work')]
    render(<MessageList ref={ref} accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} specialFolders={bothSpecialFolders} folders={folders} />)

    const row = screen.getByText('Middle').closest('li') as HTMLElement
    fireEvent.dragStart(row, { dataTransfer: { setData: vi.fn(), setDragImage: vi.fn(), effectAllowed: '' } })

    expect(ref.current?.canDropOn(box('INBOX'))).toBe(false)
    expect(ref.current?.canDropOn(box('Work'))).toBe(true)
    act(() => ref.current?.dropOn('Work'))

    await waitFor(() => expect(mockedMoveMessage).toHaveBeenCalledWith('test', 'INBOX', 9, 'Work', 7))
  })

  it('Archive on an account without an Archive folder has the server make one, then archives there', async () => {
    vi.mocked(ensureSpecialFolder).mockResolvedValue('Archive')
    mockedBulkMessageAction.mockResolvedValue({ results: [{ folder: 'INBOX', uid: 9, error: null, newUid: 1, uidValidity: 3 }] })
    render(<MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} specialFolders={{ trash: 'Trash', archive: null }} folders={[box('INBOX'), box('Trash')]} />)

    fireEvent.click(rowBox('Middle'))
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(ensureSpecialFolder).toHaveBeenCalledWith('test', 'archive'))
    await waitFor(() =>
      expect(mockedBulkMessageAction).toHaveBeenCalledWith('test', {
        action: 'move',
        destFolder: 'Archive',
        targets: [{ folder: 'INBOX', uid: 9, uidValidity: 7 }],
      }),
    )
  })
})
