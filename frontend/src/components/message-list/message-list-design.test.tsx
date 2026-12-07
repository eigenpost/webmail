/** MessageList: the mail design pass, everyday essentials and quality of life. */
import { act, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { Folder } from '@eigenpost/api/types'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { rowKey } from './list-state'
import {
  FakeIntersectionObserver,
  bothSpecialFolders,
  designFolders,
  fullPage,
  makeResult,
  page1,
  pressShortcut,
  render,
  renderDesignList as renderList,
  rowBox,
  rowButton,
  rowCard,
  selectAllVisible,
  summary,
  tap,
  touchDown,
  searchFor,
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
  ensureSpecialFolder,
  markAllRead,
  moveMessage,
  searchMessages,
  setMessageFlags,
} from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedSearchMessages = vi.mocked(searchMessages)
const mockedDeleteAll = vi.mocked(deleteAll)
const mockedBulkMessageAction = vi.mocked(bulkMessageAction)

describe('mail design pass', () => {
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

      await searchFor('hit')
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
