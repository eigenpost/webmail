/**
 * The Delete all / Empty confirm itself (specs/023 contracts/ui.md "Delete all and Empty",
 * contracts/notices.md). Its three entry points are tested where they live: the list header
 * and the select-all prompt in `message-list.test.tsx`, Settings → Folders in
 * `folder-settings-section.test.tsx`.
 */
import { fireEvent, render as rtlRender, screen, waitFor, within } from '@testing-library/react'
import { useRef, useState, type ComponentProps } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { DeleteAllDialog } from '@/components/delete-all-dialog'
import { NotifyProvider } from '@/components/notice-host'
import { useUndoKey } from '@/context/notify-context'
import { ApiError } from '@/lib/api'
import type { Folder, MovedUids, SpecialFolders } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, deleteAll: vi.fn(), moveUids: vi.fn() }
})

import { deleteAll, moveUids } from '@/lib/api'

const mockedDeleteAll = vi.mocked(deleteAll)
const mockedMoveUids = vi.mocked(moveUids)

function folder(name: string, exists: number, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 4, exists, unseen: 0, uidNext: 5000 }
}

const SPECIAL: SpecialFolders = { trash: 'Trash', archive: 'Archive' }
const RECEIPTS = folder('Receipts', 5)
const MOVED: MovedUids = { folder: 'Trash', uidValidity: 7, uids: [[101, 105]] }

/** Open until the dialog closes itself, as its callers keep it. */
function Harness(props: Partial<ComponentProps<typeof DeleteAllDialog>>) {
  const [open, setOpen] = useState(true)
  return (
    <DeleteAllDialog
      open={open}
      onOpenChange={setOpen}
      accountId="test"
      folder={RECEIPTS}
      specialFolders={SPECIAL}
      {...props}
    />
  )
}

function renderDialog(props: Partial<ComponentProps<typeof DeleteAllDialog>> = {}) {
  return rtlRender(<Harness {...props} />, { wrapper: NotifyProvider })
}

function confirm(name: string) {
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name }))
}

/** The bottom message: the notice with a Dismiss button. */
function findBottomMessage(role: 'status' | 'alert') {
  return waitFor(() => {
    const found = screen
      .queryAllByRole(role)
      .find((element) => within(element).queryByRole('button', { name: 'Dismiss' }) !== null)
    if (found === undefined) throw new Error(`no bottom message with role ${role}`)
    return found
  })
}

beforeEach(() => {
  mockedDeleteAll.mockReset()
  mockedMoveUids.mockReset()
})

describe('DeleteAllDialog', () => {
  describe('wording', () => {
    const count = new Intl.NumberFormat().format(1234)

    it.each<[string, Folder, SpecialFolders, string, string, string]>([
      ['Trash', folder('Trash', 2), SPECIAL, 'Empty Trash?', '2 messages will be deleted permanently.', 'Empty'],
      [
        'Spam by its attribute',
        folder('Bulk', 3, ['\\Junk']),
        SPECIAL,
        'Empty Spam?',
        '3 messages will be deleted permanently.',
        'Empty',
      ],
      ['Spam by its name', folder('Junk', 1), SPECIAL, 'Empty Spam?', '1 message will be deleted permanently.', 'Empty'],
      ['another folder', RECEIPTS, SPECIAL, 'Delete all in Receipts?', '5 messages will move to Trash.', 'Delete all'],
      [
        'another folder with no Trash',
        RECEIPTS,
        { trash: null, archive: null },
        'Delete all in Receipts?',
        '5 messages will be deleted permanently.',
        'Delete all',
      ],
      [
        'a large folder',
        folder('Receipts', 1234),
        SPECIAL,
        'Delete all in Receipts?',
        `${count} messages will move to Trash.`,
        'Delete all',
      ],
      ['one message', folder('Receipts', 1), SPECIAL, 'Delete all in Receipts?', '1 message will move to Trash.', 'Delete all'],
    ])('%s', (_name, target, specialFolders, title, body, action) => {
      renderDialog({ folder: target, specialFolders })

      const dialog = screen.getByRole('alertdialog', { name: title })
      expect(dialog).toHaveAccessibleDescription(body)
      expect(within(dialog).getByRole('button', { name: action })).toBeInTheDocument()
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
    })
  })

  it('Cancel closes without deleting', async () => {
    renderDialog()

    confirm('Cancel')

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(mockedDeleteAll).not.toHaveBeenCalled()
  })

  it('sends the snapshot the folder list has, and shows "Deleting…" while running', async () => {
    let finish: (value: Awaited<ReturnType<typeof deleteAll>>) => void = () => {}
    mockedDeleteAll.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve
      }),
    )
    renderDialog()

    confirm('Delete all')

    expect(mockedDeleteAll).toHaveBeenCalledWith('test', 'Receipts', { uidValidity: 4, uidNext: 5000 })
    const dialog = screen.getByRole('alertdialog')
    // Disabled, but still focusable: focus must not fall out of the dialog while it runs.
    for (const name of ['Deleting…', 'Cancel']) {
      const button = within(dialog).getByRole('button', { name })
      expect(button).toHaveAttribute('aria-disabled', 'true')
      expect(button).not.toHaveAttribute('disabled')
    }
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()

    finish({ count: 5, result: 'moved' })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
  })

  describe('focus', () => {
    function WithTrigger() {
      const [open, setOpen] = useState(false)
      const target = useRef<HTMLButtonElement>(null)
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Open
          </button>
          <button ref={target} type="button">
            Target
          </button>
          <DeleteAllDialog
            open={open}
            onOpenChange={setOpen}
            accountId="test"
            folder={RECEIPTS}
            specialFolders={SPECIAL}
            focusAfterDeleted={target}
          />
        </>
      )
    }

    async function openDialog() {
      const trigger = screen.getByRole('button', { name: 'Open' })
      trigger.focus()
      fireEvent.click(trigger)
      await screen.findByRole('alertdialog')
      return trigger
    }

    it('after a delete, lands on the given element', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved' })
      rtlRender(<WithTrigger />, { wrapper: NotifyProvider })
      await openDialog()

      confirm('Delete all')

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      await waitFor(() => expect(screen.getByRole('button', { name: 'Target' })).toHaveFocus())
    })

    it('Cancel goes back to the trigger, even after an earlier delete', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved' })
      rtlRender(<WithTrigger />, { wrapper: NotifyProvider })
      await openDialog()
      confirm('Delete all')
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())

      const trigger = await openDialog()
      confirm('Cancel')

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      await waitFor(() => expect(trigger).toHaveFocus())
    })
  })

  describe('after success', () => {
    it('Empty closes, reloads and says "Deleted <n> messages" with no Undo', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 2, result: 'deleted' })
      const onDeleted = vi.fn()
      renderDialog({ folder: folder('Trash', 2), onDeleted })

      confirm('Empty')

      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Deleted 2 messages/)
      expect(message).toHaveAttribute('data-tone', 'neutral')
      expect(within(message).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
      expect(onDeleted).toHaveBeenCalledTimes(1)
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    })

    it('one deleted message reads "Deleted 1 message"', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 1, result: 'deleted' })
      renderDialog({ folder: folder('Trash', 1) })

      confirm('Empty')

      expect(await findBottomMessage('status')).toHaveTextContent(/^Deleted 1 message(?!s)/)
    })

    it('a move without `moved` (no COPYUID) says "Moved <n> to Trash" with no Undo', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved' })
      renderDialog()

      confirm('Delete all')

      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Moved 5 to Trash/)
      expect(within(message).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    })

    it('Undo moves the same messages back in one request, reloads, and the message closes', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved', moved: MOVED })
      mockedMoveUids.mockResolvedValueOnce(undefined)
      const onDeleted = vi.fn()
      const onFoldersChanged = vi.fn()
      renderDialog({ onDeleted, onFoldersChanged })

      confirm('Delete all')
      const message = await findBottomMessage('status')
      expect(message).toHaveTextContent(/^Moved 5 to Trash/)
      expect(onDeleted).toHaveBeenCalledTimes(1)

      fireEvent.click(within(message).getByRole('button', { name: 'Undo' }))

      await waitFor(() => expect(mockedMoveUids).toHaveBeenCalledWith('test', MOVED, 'Receipts'))
      expect(mockedMoveUids).toHaveBeenCalledTimes(1)
      await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(2))
      expect(onFoldersChanged).toHaveBeenCalledTimes(1)
      await waitFor(() => expect(screen.queryByText(/^Moved 5 to Trash/)).not.toBeInTheDocument())
    })

    it('Z runs the same Undo', async () => {
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved', moved: MOVED })
      mockedMoveUids.mockResolvedValueOnce(undefined)
      function PressZ() {
        const undoKey = useUndoKey()
        return (
          <button type="button" onClick={() => undoKey?.undoCurrent()}>
            Press Z
          </button>
        )
      }
      rtlRender(
        <>
          <Harness />
          <PressZ />
        </>,
        { wrapper: NotifyProvider },
      )

      confirm('Delete all')
      await findBottomMessage('status')
      // The dialog has closed, so the page behind it is reachable again.
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Press Z' }))

      await waitFor(() => expect(mockedMoveUids).toHaveBeenCalledWith('test', MOVED, 'Receipts'))
    })

    it('a failed Undo says "Not moved back" with a Retry that tries again', async () => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved', moved: MOVED })
      mockedMoveUids.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(undefined)
      const onDeleted = vi.fn()
      renderDialog({ onDeleted })

      confirm('Delete all')
      fireEvent.click(within(await findBottomMessage('status')).getByRole('button', { name: 'Undo' }))

      const failed = await findBottomMessage('alert')
      expect(failed).toHaveTextContent(/^Not moved back/)
      expect(failed).toHaveAttribute('data-tone', 'danger')
      expect(onDeleted).toHaveBeenCalledTimes(1)

      fireEvent.click(within(failed).getByRole('button', { name: 'Retry' }))

      await waitFor(() => expect(mockedMoveUids).toHaveBeenCalledTimes(2))
      await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(2))
      await waitFor(() => expect(screen.queryByText(/^Not moved back/)).not.toBeInTheDocument())
      warn.mockRestore()
    })

    it('an Undo refused for a changed folder offers no Retry and refreshes the folders', async () => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      mockedDeleteAll.mockResolvedValueOnce({ count: 5, result: 'moved', moved: MOVED })
      mockedMoveUids.mockRejectedValueOnce(new ApiError({ status: 409, code: 'uid_validity_changed', message: 'changed' }))
      const onFoldersChanged = vi.fn()
      renderDialog({ onFoldersChanged })

      confirm('Delete all')
      fireEvent.click(within(await findBottomMessage('status')).getByRole('button', { name: 'Undo' }))

      const failed = await findBottomMessage('alert')
      expect(failed).toHaveTextContent(/^Not moved back/)
      expect(within(failed).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
      expect(onFoldersChanged).toHaveBeenCalledTimes(1)
      warn.mockRestore()
    })
  })

  describe('errors', () => {
    it('shows inline with Retry, stays open, and Retry runs it again', async () => {
      mockedDeleteAll
        .mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }))
        .mockResolvedValueOnce({ count: 5, result: 'moved' })
      renderDialog()

      confirm('Delete all')

      const dialog = await screen.findByRole('alertdialog')
      expect(await within(dialog).findByText('Server unreachable')).toBeInTheDocument()
      expect(within(dialog).queryByRole('button', { name: 'Delete all' })).not.toBeInTheDocument()

      confirm('Retry')

      await waitFor(() => expect(mockedDeleteAll).toHaveBeenCalledTimes(2))
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    })

    it('a changed folder fetches the folder list again and stays open', async () => {
      mockedDeleteAll.mockRejectedValueOnce(new ApiError({ status: 409, code: 'uid_validity_changed', message: 'changed' }))
      const onFoldersChanged = vi.fn()
      const onDeleted = vi.fn()
      renderDialog({ onFoldersChanged, onDeleted })

      confirm('Delete all')

      await waitFor(() => expect(onFoldersChanged).toHaveBeenCalledTimes(1))
      expect(screen.getByRole('alertdialog')).toBeInTheDocument()
      expect(onDeleted).not.toHaveBeenCalled()
    })

    it('a fresh opening starts without the last error', async () => {
      mockedDeleteAll.mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }))
      const view = rtlRender(<DeleteAllDialog open onOpenChange={vi.fn()} accountId="test" folder={RECEIPTS} specialFolders={SPECIAL} />, {
        wrapper: NotifyProvider,
      })

      confirm('Delete all')
      await screen.findByText('Server unreachable')

      view.rerender(<DeleteAllDialog open={false} onOpenChange={vi.fn()} accountId="test" folder={RECEIPTS} specialFolders={SPECIAL} />)
      view.rerender(<DeleteAllDialog open onOpenChange={vi.fn()} accountId="test" folder={RECEIPTS} specialFolders={SPECIAL} />)

      expect(await screen.findByRole('button', { name: 'Delete all' })).toBeInTheDocument()
      expect(screen.queryByText('Server unreachable')).not.toBeInTheDocument()
    })
  })
})
