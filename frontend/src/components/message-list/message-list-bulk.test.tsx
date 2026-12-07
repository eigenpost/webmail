/** MessageList: ticking rows and acting on the selection. */
import { screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { BULK_ACTION_MAX_TARGETS } from '@/lib/api'
import type { UseMessagesResult, MessageWindow } from '@/hooks/use-messages'
import type { Folder, MessageSummary } from '@eigenpost/api/types'
import {
  FakeIntersectionObserver,
  bothSpecialFolders,
  fullPage,
  makeResult,
  page1,
  render,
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
})
