/** MessageList: keys, options and swipes. */
import { act, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { BULK_ACTION_MAX_TARGETS } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import { PreferencesContext } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { rowKey } from './list-state'
import {
  FakeIntersectionObserver,
  bothSpecialFolders,
  currentListHandle,
  designFolders,
  fullPage,
  makeResult,
  pressOnOpenRow,
  pressShortcut,
  render,
  renderDesignList as renderList,
  rowBox,
  rowButton,
  rowCard,
  selectAllVisible,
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

import { bulkMessageAction, moveMessage, searchMessages, setMessageFlags } from '@/lib/api'

const mockedSetMessageFlags = vi.mocked(setMessageFlags)
const mockedMoveMessage = vi.mocked(moveMessage)
const mockedSearchMessages = vi.mocked(searchMessages)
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
      const result = render(ui, {
        wrapper: ({ children }) => <PreferencesContext value={value}>{children}</PreferencesContext>,
      })
      return {
        ...result,
        rerenderWith: (next: Partial<ComponentProps<typeof MessageList>>) =>
          result.rerender(<MessageList {...ui.props} {...next} />),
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
          focused = currentListHandle()?.focusList() ?? false
        })
        expect(focused).toBe(true)
        expect(rowButton('Oldest')).toHaveFocus()

        rerenderWith({ selectedKey: null })
        act(() => {
          if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
          currentListHandle()?.focusList()
        })
        // The row that last had focus.
        expect(rowButton('Oldest')).toHaveFocus()

        mockedUseMessages.mockReturnValue(makeResult({ data: [] }))
        rerenderWith({ folder: 'Archive' })
        act(() => {
          focused = currentListHandle()?.focusList() ?? true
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
