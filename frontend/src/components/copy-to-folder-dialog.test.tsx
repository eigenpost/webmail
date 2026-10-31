import { render as rtlRender, screen, waitFor, within, type RenderOptions } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CopyToFolderDialog } from '@/components/copy-to-folder-dialog'
import { NotifyProvider } from '@/components/notice-host'
import type { Folder } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    copyMessage: vi.fn(),
  }
})

import { copyMessage } from '@/lib/api'

const mockedCopyMessage = vi.mocked(copyMessage)

/** Every render sits inside the app-level provider, as in the app. */
function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

/** The bottom message: the notice with a Dismiss button. */
function findBottomMessage(role: 'status' | 'alert') {
  return screen
    .queryAllByRole(role)
    .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
}

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

const allFolders: Folder[] = [folder('INBOX'), folder('Receipts'), folder('Archive')]

/** Selects `optionName` from the destination picker — `userEvent` (a realistic
 * pointerdown/pointerup/click sequence), not a raw `fireEvent.click`, because
 * `@base-ui/react`'s Select popup only commits a selection from that fuller
 * interaction sequence. */
async function chooseDestination(user: ReturnType<typeof userEvent.setup>, optionName: string) {
  await user.click(screen.getByRole('combobox', { name: /destination folder/i }))
  await user.click(await screen.findByRole('option', { name: optionName }))
}

describe('CopyToFolderDialog', () => {
  beforeEach(() => {
    mockedCopyMessage.mockReset()
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('populates the destination list from the passed-in folder list, excluding the current folder', async () => {
    const user = userEvent.setup()
    render(
      <CopyToFolderDialog
        open
        onOpenChange={() => {}}
        accountId="acct-1"
        folder="INBOX"
        uid={42}
        folders={allFolders}
      />,
    )

    await user.click(screen.getByRole('combobox', { name: /destination folder/i }))
    const listbox = await screen.findByRole('listbox')
    expect(within(listbox).getByText('Receipts')).toBeInTheDocument()
    expect(within(listbox).getByText('Archive')).toBeInTheDocument()
    expect(within(listbox).queryByText('INBOX')).not.toBeInTheDocument()
  })

  it('shows a "no destinations available" state when folders is null', () => {
    render(
      <CopyToFolderDialog open onOpenChange={() => {}} accountId="acct-1" folder="INBOX" uid={42} folders={null} />,
    )

    expect(screen.getByText(/no other folders are available/i)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copy' })).toBeDisabled()
  })

  it('copies to the chosen destination, closes the dialog and reports "Copied to {folder}"', async () => {
    mockedCopyMessage.mockResolvedValueOnce({ newUid: 17 })
    const onCopied = vi.fn()
    const onOpenChange = vi.fn()
    const user = userEvent.setup()

    /** As message-view.tsx mounts it: `onOpenChange` drives `open`. */
    function Host() {
      const [open, setOpen] = useState(true)
      return (
        <CopyToFolderDialog
          open={open}
          onOpenChange={(next) => {
            onOpenChange(next)
            setOpen(next)
          }}
          accountId="acct-1"
          folder="INBOX"
          uid={42}
          uidValidity={7}
          folders={allFolders}
          onCopied={onCopied}
        />
      )
    }
    render(<Host />)

    await chooseDestination(user, 'Receipts')
    await user.click(screen.getByRole('button', { name: 'Copy' }))

    await waitFor(() => expect(mockedCopyMessage).toHaveBeenCalledWith('acct-1', 'INBOX', 42, 'Receipts', 7))
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    expect(onCopied).toHaveBeenCalledWith({ destFolder: 'Receipts', newUid: 17 })
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const notice = await waitFor(() => {
      const found = findBottomMessage('status')
      if (found === undefined) throw new Error('no bottom message')
      return found
    })
    expect(notice).toHaveAttribute('data-tone', 'success')
    expect(notice.textContent).toBe('Copied to Receipts')
  })

  it('shows a distinguishable error and keeps the dialog open on failure', async () => {
    const { ApiError } = await import('@/lib/api')
    mockedCopyMessage.mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }),
    )
    const onOpenChange = vi.fn()
    const user = userEvent.setup()

    render(
      <CopyToFolderDialog
        open
        onOpenChange={onOpenChange}
        accountId="acct-1"
        folder="INBOX"
        uid={42}
        folders={allFolders}
      />,
    )

    await chooseDestination(user, 'Receipts')
    await user.click(screen.getByRole('button', { name: 'Copy' }))

    await waitFor(() => expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument())
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(within(screen.getByRole('dialog')).getByRole('alert')).toHaveTextContent('Server unreachable')
    expect(findBottomMessage('alert')).toBeUndefined()
  })

  it('disables the Copy button until a destination is chosen', () => {
    render(
      <CopyToFolderDialog
        open
        onOpenChange={() => {}}
        accountId="acct-1"
        folder="INBOX"
        uid={42}
        folders={allFolders}
      />,
    )

    expect(screen.getByRole('button', { name: 'Copy' })).toBeDisabled()
  })
})
