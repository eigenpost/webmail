import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CopyToFolderDialog } from '@/components/copy-to-folder-dialog'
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

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 }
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

  it('calls copyMessage with the chosen destination on confirm and shows success feedback', async () => {
    mockedCopyMessage.mockResolvedValueOnce({ newUid: 17 })
    const onCopied = vi.fn()
    const user = userEvent.setup()

    render(
      <CopyToFolderDialog
        open
        onOpenChange={() => {}}
        accountId="acct-1"
        folder="INBOX"
        uid={42}
        uidValidity={7}
        folders={allFolders}
        onCopied={onCopied}
      />,
    )

    await chooseDestination(user, 'Receipts')
    await user.click(screen.getByRole('button', { name: 'Copy' }))

    await waitFor(() => expect(mockedCopyMessage).toHaveBeenCalledWith('acct-1', 'INBOX', 42, 'Receipts', 7))
    await waitFor(() => expect(screen.getByText(/copied to "receipts"/i)).toBeInTheDocument())
    expect(onCopied).toHaveBeenCalledWith({ destFolder: 'Receipts', newUid: 17 })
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
