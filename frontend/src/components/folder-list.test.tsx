import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import { SidebarProvider } from '@/components/ui/sidebar'
import { ApiError } from '@/lib/api'
import type { ApiErrorCode, Folder } from '@/lib/api-types'

/**
 * `specs/005-search-and-folder-management/contracts/search-folder-api.md` defines
 * `protected_folder`/`conflict`/`bad_request` as real server error codes for the
 * folder-mutation endpoints, but `api-types.ts`'s `ApiErrorCode` union (out of scope
 * for this feature to extend — see this suite's companion `use-folder-actions.test.ts`
 * for the same note) predates them. This narrow cast is test-only scaffolding to
 * construct a realistic `ApiError` for these codes without widening the shared type.
 */
function folderApiError(code: string, message: string, status = 409): ApiError {
  return new ApiError({ status, code: code as ApiErrorCode, message })
}

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    createFolder: vi.fn(),
    renameFolder: vi.fn(),
    deleteFolder: vi.fn(),
    subscribeFolder: vi.fn(),
    unsubscribeFolder: vi.fn(),
  }
})

import { createFolder, deleteFolder, renameFolder, subscribeFolder, unsubscribeFolder } from '@/lib/api'

// FolderList's rows are SidebarMenuButtons, which require the sidebar context they
// get from app-sidebar.tsx in the real app.
function renderFolderList(props: Partial<FolderListProps>) {
  const defaults: FolderListProps = {
    accountId: 'acct-1',
    folders: null,
    loading: false,
    error: null,
    selectedFolder: null,
    onSelectFolder: vi.fn(),
    specialFolders: null,
    refetch: vi.fn(),
  }
  return render(
    <SidebarProvider>
      <FolderList {...defaults} {...props} />
    </SidebarProvider>,
  )
}

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 3 },
  { name: 'Sent', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0 },
  { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 },
]

describe('FolderList', () => {
  beforeEach(() => {
    vi.mocked(createFolder).mockReset()
    vi.mocked(renameFolder).mockReset()
    vi.mocked(deleteFolder).mockReset()
    vi.mocked(subscribeFolder).mockReset()
    vi.mocked(unsubscribeFolder).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders an icon-only button per folder (accessible name) with unseen-count badges', () => {
    renderFolderList({ folders })

    expect(screen.getByRole('button', { name: 'INBOX' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
  })

  it('calls onSelectFolder with the folder name when clicked', () => {
    const onSelectFolder = vi.fn()

    renderFolderList({ folders, onSelectFolder })
    fireEvent.click(screen.getByRole('button', { name: 'INBOX' }))

    expect(onSelectFolder).toHaveBeenCalledWith('INBOX')
  })

  it('highlights the selected folder', () => {
    renderFolderList({ folders, selectedFolder: 'Sent' })

    expect(screen.getByRole('button', { name: 'Sent' })).toHaveAttribute('aria-current', 'true')
  })

  it('renders a loading indicator when there is no data yet', () => {
    renderFolderList({ loading: true })

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  it('keeps rendering existing folders during a background revalidation instead of flashing a loading skeleton', () => {
    // loading:true here models a refetch() firing while folders are already on
    // screen (e.g. right after marking a message read) — this must not replace the
    // rail with a loading skeleton.
    renderFolderList({ folders, loading: true })

    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'INBOX' })).toBeInTheDocument()
  })

  it('keeps rendering existing folders when a background revalidation fails, instead of showing an error', () => {
    renderFolderList({ folders, error: new Error('boom') })

    expect(screen.getByRole('button', { name: 'INBOX' })).toBeInTheDocument()
    expect(screen.queryByText(/something went wrong/i)).not.toBeInTheDocument()
  })

  it('renders an empty state when there are zero folders', () => {
    renderFolderList({ folders: [] })

    expect(screen.getByText('No folders')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    renderFolderList({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) })

    expect(screen.getByText(/mail server unreachable/i)).toBeInTheDocument()
  })

  it('renders a distinct message for reauth_required', () => {
    renderFolderList({ error: new ApiError({ status: 401, code: 'reauth_required', message: 'x' }) })

    expect(screen.getByText(/sign in again/i)).toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    renderFolderList({ error: new Error('boom') })

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
    expect(screen.queryByText(/mail server unreachable/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/sign in again/i)).not.toBeInTheDocument()
  })

  describe('create folder', () => {
    it('opens a dialog from the "New folder" trigger and creates the folder on submit', async () => {
      vi.mocked(createFolder).mockResolvedValueOnce({
        name: 'Receipts 2',
        delimiter: '/',
        attributes: [],
        uidValidity: 1,
        exists: 0,
        unseen: 0,
      })
      vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()

      renderFolderList({ folders, refetch })
      fireEvent.click(screen.getByRole('button', { name: 'New folder' }))

      const nameInput = await screen.findByLabelText('Name')
      fireEvent.change(nameInput, { target: { value: 'Receipts 2' } })
      fireEvent.click(screen.getByRole('button', { name: 'Create folder' }))

      await waitFor(() => expect(createFolder).toHaveBeenCalledWith('acct-1', '', 'Receipts 2'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
      await waitFor(() => expect(screen.queryByLabelText('Name')).not.toBeInTheDocument())
    })

    it('shows the server error verbatim and keeps the dialog open on a 409 conflict', async () => {
      vi.mocked(createFolder).mockRejectedValueOnce(
        folderApiError('conflict', 'a folder named Receipts already exists'),
      )

      renderFolderList({ folders })
      fireEvent.click(screen.getByRole('button', { name: 'New folder' }))

      const nameInput = await screen.findByLabelText('Name')
      fireEvent.change(nameInput, { target: { value: 'Receipts' } })
      fireEvent.click(screen.getByRole('button', { name: 'Create folder' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('a folder named Receipts already exists')
      expect(screen.getByLabelText('Name')).toBeInTheDocument()
    })
  })

  describe('rename folder', () => {
    async function openFolderMenu(name: string) {
      fireEvent.click(screen.getByRole('button', { name: `${name} folder actions` }))
      return screen.findByRole('menu')
    }

    it('renames a non-protected folder via its dropdown menu', async () => {
      vi.mocked(renameFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()

      renderFolderList({ folders, refetch })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }))

      const input = await screen.findByLabelText('New name')
      expect(input).toHaveValue('Receipts')
      fireEvent.change(input, { target: { value: 'Receipts 2026' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save' }))

      await waitFor(() => expect(renameFolder).toHaveBeenCalledWith('acct-1', 'Receipts', 'Receipts 2026'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
    })

    it('shows the server error verbatim and keeps the dialog open on a 409 conflict', async () => {
      vi.mocked(renameFolder).mockRejectedValueOnce(
        folderApiError('conflict', 'a folder named Sent already exists'),
      )

      renderFolderList({ folders })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }))

      const input = await screen.findByLabelText('New name')
      fireEvent.change(input, { target: { value: 'Sent' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('a folder named Sent already exists')
    })

    it("disables Rename and Delete for INBOX and explains why, without sending a request", async () => {
      renderFolderList({ folders })
      const menu = await openFolderMenu('INBOX')

      const renameItem = within(menu).getByRole('menuitem', { name: /Rename/ })
      const deleteItem = within(menu).getByRole('menuitem', { name: /Delete/ })
      expect(renameItem).toHaveAttribute('aria-disabled', 'true')
      expect(deleteItem).toHaveAttribute('aria-disabled', 'true')
      expect(within(menu).getAllByText(/protected folder/i)).toHaveLength(2)

      fireEvent.click(renameItem)
      fireEvent.click(deleteItem)

      expect(renameFolder).not.toHaveBeenCalled()
      expect(deleteFolder).not.toHaveBeenCalled()
    })

    it('disables Rename and Delete for the special-use Trash folder', async () => {
      const foldersWithTrash: Folder[] = [
        ...folders,
        { name: 'Deleted Items', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 },
      ]
      renderFolderList({
        folders: foldersWithTrash,
        specialFolders: { trash: 'Deleted Items', archive: null },
      })
      const menu = await openFolderMenu('Deleted Items')

      expect(within(menu).getByRole('menuitem', { name: /Rename/ })).toHaveAttribute('aria-disabled', 'true')
      expect(within(menu).getByRole('menuitem', { name: /Delete/ })).toHaveAttribute('aria-disabled', 'true')
    })
  })

  describe('delete folder', () => {
    async function openFolderMenu(name: string) {
      fireEvent.click(screen.getByRole('button', { name: `${name} folder actions` }))
      return screen.findByRole('menu')
    }

    it('requires confirmation before deleting, and does nothing on cancel', async () => {
      renderFolderList({ folders })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }))

      expect(await screen.findByRole('alertdialog')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(deleteFolder).not.toHaveBeenCalled()
    })

    it('deletes the folder after confirming', async () => {
      vi.mocked(deleteFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()

      renderFolderList({ folders, refetch })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }))

      await screen.findByRole('alertdialog')
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(deleteFolder).toHaveBeenCalledWith('acct-1', 'Receipts'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    })

    it('shows the server error verbatim and keeps the confirmation open on failure', async () => {
      vi.mocked(deleteFolder).mockRejectedValueOnce(
        folderApiError('protected_folder', 'Sent cannot be deleted'),
      )

      renderFolderList({ folders })
      await openFolderMenu('Sent')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }))

      await screen.findByRole('alertdialog')
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('Sent cannot be deleted')
      expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    })
  })

  describe('subscribe / unsubscribe', () => {
    async function openFolderMenu(name: string) {
      fireEvent.click(screen.getByRole('button', { name: `${name} folder actions` }))
      return screen.findByRole('menu')
    }

    it('unsubscribing a folder that the server tracks subscription state for hides it from the default view', async () => {
      const subscribedFolders: Folder[] = [
        { name: 'INBOX', delimiter: '/', attributes: ['\\Subscribed'], uidValidity: 1, exists: 0, unseen: 0 },
        { name: 'Receipts', delimiter: '/', attributes: ['\\Subscribed'], uidValidity: 1, exists: 0, unseen: 0 },
      ]
      vi.mocked(unsubscribeFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()

      renderFolderList({ folders: subscribedFolders, refetch })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Unsubscribe' }))

      await waitFor(() => expect(unsubscribeFolder).toHaveBeenCalledWith('acct-1', 'Receipts'))
      expect(refetch).toHaveBeenCalled()
    })

    it('hides a folder whose attributes no longer include \\Subscribed once the server reflects the change, and a "show hidden folders" toggle brings it back', () => {
      const partlySubscribed: Folder[] = [
        { name: 'INBOX', delimiter: '/', attributes: ['\\Subscribed'], uidValidity: 1, exists: 0, unseen: 0 },
        { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0 },
      ]

      renderFolderList({ folders: partlySubscribed })

      expect(screen.queryByRole('button', { name: 'Receipts' })).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Show hidden folders' }))

      expect(screen.getByRole('button', { name: 'Receipts' })).toBeInTheDocument()
    })

    it('does not filter any folder when no folder in the list carries \\Subscribed (e.g. a server with no LIST-EXTENDED support)', () => {
      renderFolderList({ folders })

      expect(screen.getByRole('button', { name: 'INBOX' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Receipts' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Show hidden folders' })).not.toBeInTheDocument()
    })

    it('surfaces a server rejection for unsubscribe/subscribe in a dismissible banner rather than swallowing it', async () => {
      vi.mocked(unsubscribeFolder).mockRejectedValueOnce(new ApiError({ status: 404, code: 'not_found', message: 'no such folder' }))

      renderFolderList({ folders })
      await openFolderMenu('Receipts')
      fireEvent.click(screen.getByRole('menuitem', { name: 'Unsubscribe' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('no such folder')

      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    })
  })
})
