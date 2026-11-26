import { render as rtlRender, screen, fireEvent, waitFor, within, type RenderOptions } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FolderSettingsSection } from '@/components/folder-settings-section'
import { NotifyProvider } from '@/components/notice-host'
import type { UseFoldersResult } from '@/hooks/use-folders'
import type { SessionContextValue } from '@/context/session-context'
import { ApiError } from '@/lib/api'
import type { ApiErrorCode, Folder } from '@/lib/api-types'

/**
 * `specs/005-search-and-folder-management/contracts/search-folder-api.md` defines
 * `protected_folder`/`conflict` as real server error codes for the folder-mutation
 * endpoints, but `api-types.ts`'s `ApiErrorCode` union (out of scope for this feature
 * to extend — see `use-folder-actions.test.ts`'s matching note) predates them. This
 * narrow cast is test-only scaffolding to construct a realistic `ApiError` for these
 * codes without widening the shared type.
 */
function folderApiError(code: string, message: string, status = 409): ApiError {
  return new ApiError({ status, code: code as ApiErrorCode, message })
}

vi.mock('@/hooks/use-folders', () => ({
  useFolders: vi.fn(),
}))
vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))
vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    createFolder: vi.fn(),
    renameFolder: vi.fn(),
    deleteFolder: vi.fn(),
    subscribeFolder: vi.fn(),
    unsubscribeFolder: vi.fn(),
    deleteAll: vi.fn(),
  }
})

import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useSession } from '@/hooks/use-session'
import { createFolder, deleteAll, deleteFolder, renameFolder, subscribeFolder, unsubscribeFolder } from '@/lib/api'

const mockedUseFolders = vi.mocked(useFolders)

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

async function expectBottomMessage(role: 'status' | 'alert', tone: string, text: string) {
  const notice = await waitFor(() => {
    const found = findBottomMessage(role)
    if (found === undefined) throw new Error(`no bottom message with role ${role}`)
    return found
  })
  expect(notice).toHaveAttribute('data-tone', tone)
  expect(notice.textContent).toBe(text)
}
const mockedUseSession = vi.mocked(useSession)

function makeFoldersResult(overrides: Partial<UseFoldersResult>): UseFoldersResult {
  return {
    data: [],
    specialFolders: { trash: null, archive: null },
    subscriptionKnown: true,
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
    ...overrides,
  }
}

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 3, uidNext: 1 },
  { name: 'Sent', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 },
  { name: 'Clients', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
  { name: 'Receipts', delimiter: '/', attributes: ['\\Subscribed'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
]

describe('FolderSettingsSection', () => {
  beforeEach(() => {
    vi.mocked(createFolder).mockReset()
    vi.mocked(renameFolder).mockReset()
    vi.mocked(deleteFolder).mockReset()
    vi.mocked(subscribeFolder).mockReset()
    vi.mocked(unsubscribeFolder).mockReset()
    mockedUseSession.mockReturnValue(makeSessionResult({}))
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: false, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.com', isPrimary: true, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders a folder name per row with a subscribed toggle reflecting its state', () => {
    mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

    render(<FolderSettingsSection />)

    expect(screen.getByText('Inbox')).toHaveAttribute('title', 'INBOX')
    expect(screen.getByText('Sent')).toBeInTheDocument()
    expect(screen.getByText('Receipts')).toBeInTheDocument()

    // Only the person's own folders have a switch; Receipts carries \Subscribed.
    const switches = screen.getAllByRole('switch')
    expect(switches).toHaveLength(2)
    expect(switches[0]).not.toBeChecked()
    expect(switches[1]).toBeChecked()
  })

  describe('Delete all (specs/023)', () => {
    const rows: Folder[] = [
      { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 0, uidNext: 6 },
      { name: 'Trash', delimiter: '/', attributes: ['\\Trash'], uidValidity: 2, exists: 3, unseen: 0, uidNext: 9 },
      { name: 'Bulk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 3, exists: 2, unseen: 0, uidNext: 4 },
      { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 4, exists: 7, unseen: 0, uidNext: 80 },
      { name: 'Empty one', delimiter: '/', attributes: [], uidValidity: 5, exists: 0, unseen: 0, uidNext: 1 },
    ]

    beforeEach(() => {
      vi.mocked(deleteAll).mockReset()
    })

    function renderRows(refetch = vi.fn()) {
      mockedUseFolders.mockReturnValue(
        makeFoldersResult({ data: rows, specialFolders: { trash: 'Trash', archive: null }, refetch }),
      )
      render(<FolderSettingsSection />)
      return refetch
    }

    it('names each row\'s button: "Empty…" in Trash and Spam, "Delete all…" elsewhere', () => {
      renderRows()

      expect(screen.getByRole('button', { name: 'Delete all in Inbox' })).toHaveTextContent('Delete all…')
      expect(screen.getByRole('button', { name: 'Empty Trash' })).toHaveTextContent('Empty Trash…')
      expect(screen.getByRole('button', { name: 'Empty Spam' })).toHaveTextContent('Empty Spam…')
      expect(screen.getByRole('button', { name: 'Delete all in Receipts' })).toHaveTextContent('Delete all…')
    })

    it('every row shows its count; one reads "1 message", thousands are grouped', () => {
      mockedUseFolders.mockReturnValue(
        makeFoldersResult({
          data: [
            { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 1234, unseen: 0, uidNext: 1 },
            { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 1, exists: 1, unseen: 0, uidNext: 1 },
            { name: 'Empty one', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          ],
        }),
      )
      render(<FolderSettingsSection />)

      const count = new Intl.NumberFormat().format(1234)
      expect(within(screen.getByText('Inbox').closest('li')!).getByText(`${count} messages`)).toHaveClass('tabular-nums')
      expect(within(screen.getByText('Receipts').closest('li')!).getByText('1 message')).toBeInTheDocument()
      expect(within(screen.getByText('Empty one').closest('li')!).getByText('0 messages')).toBeInTheDocument()
      expect(screen.queryByText('System folder')).not.toBeInTheDocument()
    })

    it('orders a row Rename…, Delete all…, Delete folder…', () => {
      renderRows()

      const row = screen.getByText('Receipts').closest('li')!
      expect(within(row).getAllByRole('button').map((button) => button.textContent)).toEqual(['Rename…', 'Delete all…', 'Delete folder…'])
      expect(within(row).getByRole('button', { name: 'Delete folder Receipts' })).toHaveTextContent('Delete folder…')
    })

    it('after a delete, focus lands on New folder…: the row\'s button may be disabled by then', async () => {
      vi.mocked(deleteAll).mockResolvedValueOnce({ count: 7, result: 'moved' })
      renderRows()

      fireEvent.click(screen.getByRole('button', { name: 'Delete all in Receipts' }))
      fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete all' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      await waitFor(() => expect(screen.getByRole('button', { name: 'New folder…' })).toHaveFocus())
    })

    it('is disabled at 0 messages', () => {
      renderRows()

      expect(screen.getByRole('button', { name: 'Delete all in Empty one' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Delete all in Receipts' })).toBeEnabled()
    })

    it('confirms, runs on that row\'s snapshot, and refetches the folders', async () => {
      vi.mocked(deleteAll).mockResolvedValueOnce({ count: 7, result: 'moved' })
      const refetch = renderRows()

      fireEvent.click(screen.getByRole('button', { name: 'Delete all in Receipts' }))
      const dialog = await screen.findByRole('alertdialog', { name: 'Delete all in Receipts?' })
      expect(dialog).toHaveAccessibleDescription('7 messages will move to Trash.')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete all' }))

      await waitFor(() => expect(deleteAll).toHaveBeenCalledWith('acct-1', 'Receipts', { uidValidity: 4, uidNext: 80 }))
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(refetch).toHaveBeenCalled()
      await expectBottomMessage('status', 'neutral', 'Moved 7 to Trash')
    })

    it('Empty on Spam: the permanent wording', async () => {
      renderRows()

      fireEvent.click(screen.getByRole('button', { name: 'Empty Spam' }))

      const dialog = await screen.findByRole('alertdialog', { name: 'Empty Spam?' })
      expect(dialog).toHaveAccessibleDescription('2 messages will be deleted permanently.')
      expect(within(dialog).getByRole('button', { name: 'Empty' })).toBeInTheDocument()
    })
  })

  it('shows loading skeletons while the initial fetch is pending', () => {
    mockedUseFolders.mockReturnValue(makeFoldersResult({ data: null, loading: true }))

    render(<FolderSettingsSection />)

    expect(screen.getByRole('status')).toBeInTheDocument()
  })

  describe('loading skeleton (R14)', () => {
    function withAccount(id: string) {
      mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: id }))
      vi.mocked(useAccounts).mockReturnValue({
        data: [{ id, imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
        error: null,
        loading: false,
        refetch: vi.fn(),
      })
    }

    const skeletonRows = () => screen.getByRole('status').querySelectorAll('[data-slot="skeleton"]')

    it('shows six rows for an account not seen yet', () => {
      withAccount('acct-skeleton-new')
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: null, loading: true }))

      render(<FolderSettingsSection />)

      expect(skeletonRows()).toHaveLength(6)
    })

    it('shows as many rows as the account had last time', () => {
      withAccount('acct-skeleton-seen')
      const many: Folder[] = ['A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I'].map((name) => ({
        name,
        delimiter: '/',
        attributes: [],
        uidValidity: 1,
        exists: 0,
        unseen: 0,
        uidNext: 1,
      }))
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: many }))
      const { unmount } = render(<FolderSettingsSection />)
      unmount()

      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: null, loading: true }))
      render(<FolderSettingsSection />)

      expect(skeletonRows()).toHaveLength(9)
    })

    it('falls back to six when the account had no folders', () => {
      withAccount('acct-skeleton-empty')
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: [] }))
      const { unmount } = render(<FolderSettingsSection />)
      unmount()

      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: null, loading: true }))
      render(<FolderSettingsSection />)

      expect(skeletonRows()).toHaveLength(6)
    })
  })

  it('shows the fetch error', () => {
    mockedUseFolders.mockReturnValue(
      makeFoldersResult({ data: null, error: new Error('Could not reach the mail server') }),
    )

    render(<FolderSettingsSection />)

    expect(screen.getByRole('alert')).toHaveTextContent('Could not reach the mail server')
  })

  describe('subscribe / unsubscribe', () => {
    it('subscribes a folder when its toggle is switched on', async () => {
      vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, refetch }))

      render(<FolderSettingsSection />)
      const clientsRow = screen.getByText('Clients').closest('li')!
      fireEvent.click(clientsRow.querySelector('[role="switch"]')!)

      await waitFor(() => expect(subscribeFolder).toHaveBeenCalledWith('acct-1', 'Clients'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
    })

    it('unsubscribes a folder when its toggle is switched off', async () => {
      vi.mocked(unsubscribeFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, refetch }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(receiptsRow.querySelector('[role="switch"]')!)

      await waitFor(() => expect(unsubscribeFolder).toHaveBeenCalledWith('acct-1', 'Receipts'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
    })

    it('reports the server rejection in the bottom message, with no inline banner', async () => {
      vi.mocked(subscribeFolder).mockRejectedValueOnce(folderApiError('conflict', 'folder is already subscribed'))
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      const clientsRow = screen.getByText('Clients').closest('li')!
      fireEvent.click(clientsRow.querySelector('[role="switch"]')!)

      await expectBottomMessage('alert', 'danger', 'folder is already subscribed')
      expect(screen.getAllByRole('alert')).toHaveLength(1)

      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
      await waitFor(() => expect(screen.queryByText('folder is already subscribed')).not.toBeInTheDocument())
    })

    it('falls back to "Something went wrong" when an unsubscribe fails without a server message', async () => {
      vi.mocked(unsubscribeFolder).mockRejectedValueOnce(new TypeError('Failed to fetch'))
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(receiptsRow.querySelector('[role="switch"]')!)

      await expectBottomMessage('alert', 'danger', 'Something went wrong')
    })
  })

  describe('create folder', () => {
    it('opens a dialog from "New folder…" and creates a top-level folder on submit', async () => {
      vi.mocked(createFolder).mockResolvedValueOnce({
        name: 'Receipts 2',
        delimiter: '/',
        attributes: [],
        uidValidity: 1,
        exists: 0,
        unseen: 0,
        uidNext: 1,
      })
      vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, refetch }))

      render(<FolderSettingsSection />)
      fireEvent.click(screen.getByRole('button', { name: 'New folder…' }))

      const nameInput = await screen.findByLabelText('Name')
      fireEvent.change(nameInput, { target: { value: 'Receipts 2' } })
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Create' }))

      await waitFor(() => expect(createFolder).toHaveBeenCalledWith('acct-1', '', 'Receipts 2'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
      await waitFor(() => expect(screen.queryByLabelText('Name')).not.toBeInTheDocument())
    })

    it('shows the server error verbatim and keeps the dialog open on a 409 conflict', async () => {
      vi.mocked(createFolder).mockRejectedValueOnce(
        folderApiError('conflict', 'a folder named Receipts already exists'),
      )
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      fireEvent.click(screen.getByRole('button', { name: 'New folder…' }))

      const nameInput = await screen.findByLabelText('Name')
      fireEvent.change(nameInput, { target: { value: 'Receipts' } })
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Create' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('a folder named Receipts already exists')
      expect(screen.getByLabelText('Name')).toBeInTheDocument()
      expect(document.querySelector('[data-slot="notice"]')).toBeNull()
    })
  })

  describe('rename folder', () => {
    it('renames a non-protected folder via its Rename button', async () => {
      vi.mocked(renameFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, refetch }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(within(receiptsRow).getByRole('button', { name: 'Rename Receipts' }))

      const input = await screen.findByLabelText('New name')
      expect(input).toHaveValue('Receipts')
      fireEvent.change(input, { target: { value: 'Receipts 2026' } })
      fireEvent.click(screen.getByRole('button', { name: 'Rename' }))

      await waitFor(() => expect(renameFolder).toHaveBeenCalledWith('acct-1', 'Receipts', 'Receipts 2026'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
    })

    it('shows the server error verbatim and keeps the dialog open on a 409 conflict', async () => {
      vi.mocked(renameFolder).mockRejectedValueOnce(folderApiError('conflict', 'a folder named Sent already exists'))
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(within(receiptsRow).getByRole('button', { name: 'Rename Receipts' }))

      const input = await screen.findByLabelText('New name')
      fireEvent.change(input, { target: { value: 'Sent' } })
      fireEvent.click(screen.getByRole('button', { name: 'Rename' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('a folder named Sent already exists')
      expect(document.querySelector('[data-slot="notice"]')).toBeNull()
    })

    it('offers no Rename or Delete for INBOX and Sent', () => {
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      for (const name of ['Inbox', 'Sent']) {
        const row = screen.getByText(name).closest('li')!
        expect(within(row).queryByRole('button', { name: `Rename ${name}` })).not.toBeInTheDocument()
        expect(within(row).queryByRole('button', { name: `Delete folder ${name}` })).not.toBeInTheDocument()
      }
    })

    it('treats the special-use Trash folder as a system folder', () => {
      const foldersWithTrash: Folder[] = [
        ...folders,
        { name: 'Deleted Items', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
      ]
      mockedUseFolders.mockReturnValue(
        makeFoldersResult({ data: foldersWithTrash, specialFolders: { trash: 'Deleted Items', archive: null } }),
      )

      render(<FolderSettingsSection />)
      const trashRow = screen.getByText('Trash').closest('li')!

      expect(within(trashRow).queryByRole('button', { name: 'Delete folder Trash' })).not.toBeInTheDocument()
    })

    // R14: every special-use folder, by attribute or by name, is a system folder.
    it.each<[string, Folder[]]>([
      [
        'by attribute',
        [
          { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Outbox', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Unsent', delimiter: '/', attributes: ['\\Drafts'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Bin2', delimiter: '/', attributes: ['\\Trash'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Bulk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Kept', delimiter: '/', attributes: ['\\Archive'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
        ],
      ],
      [
        'by name',
        [
          { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Sent Items', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Drafts', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Deleted Items', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Spam', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Archive', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Receipts', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
        ],
      ],
    ])('marks Inbox, Sent, Drafts, Trash, Junk and Archive as system folders (%s)', (_, data) => {
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data }))

      render(<FolderSettingsSection />)

      for (const name of ['Inbox', 'Sent', 'Drafts', 'Trash', 'Spam', 'Archive']) {
        const row = screen.getByText(name).closest('li')!
        expect(within(row).queryByRole('button', { name: `Rename ${name}` })).not.toBeInTheDocument()
        expect(within(row).queryByRole('button', { name: `Delete folder ${name}` })).not.toBeInTheDocument()
      }
      const own = screen.getByText('Receipts').closest('li')!
      expect(within(own).getByRole('button', { name: 'Rename Receipts' })).toBeEnabled()
      expect(within(own).getByRole('button', { name: 'Delete folder Receipts' })).toBeEnabled()
    })

    it("treats the account's archive folder as a system folder whatever its name", () => {
      const data: Folder[] = [
        ...folders,
        { name: 'Kept', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
      ]
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data, specialFolders: { trash: null, archive: 'Kept' } }))

      render(<FolderSettingsSection />)
      const row = screen.getByText('Kept').closest('li')!

      expect(within(row).queryByRole('button', { name: 'Rename Kept' })).not.toBeInTheDocument()
    })
  })

  describe('delete folder', () => {
    it('requires confirmation before deleting, and does nothing on cancel', async () => {
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(within(receiptsRow).getByRole('button', { name: 'Delete folder Receipts' }))

      expect(await screen.findByRole('alertdialog')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(deleteFolder).not.toHaveBeenCalled()
    })

    it('deletes the folder after confirming', async () => {
      vi.mocked(deleteFolder).mockResolvedValueOnce(undefined)
      const refetch = vi.fn()
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, refetch }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(within(receiptsRow).getByRole('button', { name: 'Delete folder Receipts' }))

      await screen.findByRole('alertdialog')
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(deleteFolder).toHaveBeenCalledWith('acct-1', 'Receipts'))
      await waitFor(() => expect(refetch).toHaveBeenCalled())
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    })

    it('shows the server error verbatim and keeps the confirmation open on failure', async () => {
      vi.mocked(deleteFolder).mockRejectedValueOnce(folderApiError('protected_folder', 'Receipts cannot be deleted'))
      mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))

      render(<FolderSettingsSection />)
      const receiptsRow = screen.getByText('Receipts').closest('li')!
      fireEvent.click(within(receiptsRow).getByRole('button', { name: 'Delete folder Receipts' }))

      await screen.findByRole('alertdialog')
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('Receipts cannot be deleted')
      expect(screen.getByRole('alertdialog')).toBeInTheDocument()
      expect(document.querySelector('[data-slot="notice"]')).toBeNull()
    })
  })

  it('shows the primary account folders when there is no active account', () => {
    mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: null }))

    render(<FolderSettingsSection />)

    expect(mockedUseFolders).toHaveBeenLastCalledWith('acct-2')
    expect(screen.getByRole('button', { name: 'New folder…' })).toBeInTheDocument()
  })
})

describe('FolderSettingsSection account picker and subscriptions (specs/020 R7)', () => {
  beforeEach(() => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: false, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.com', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-3', imapUsername: 'carol@example.net', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
    mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders }))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it("starts on the shown mailbox's account", () => {
    render(<FolderSettingsSection />)

    expect(mockedUseFolders).toHaveBeenLastCalledWith('acct-1')
    expect(screen.getByRole('combobox', { name: 'Account' })).toHaveTextContent('alice@example.com')
  })

  it('switches account with the picker without changing the active account', async () => {
    const setActiveAccountId = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ setActiveAccountId }))
    const user = userEvent.setup()
    render(<FolderSettingsSection />)

    await user.click(screen.getByRole('combobox', { name: 'Account' }))
    await user.click(await screen.findByRole('option', { name: 'bob@example.com' }))

    await waitFor(() => expect(mockedUseFolders).toHaveBeenLastCalledWith('acct-2'))
    expect(screen.getByRole('combobox', { name: 'Account' })).toHaveTextContent('bob@example.com')
    expect(setActiveAccountId).not.toHaveBeenCalled()
  })

  it('labels an account without an address by its login', async () => {
    const user = userEvent.setup()
    render(<FolderSettingsSection />)

    await user.click(screen.getByRole('combobox', { name: 'Account' }))
    expect(await screen.findByRole('option', { name: 'carol@example.net' })).toBeInTheDocument()
  })

  it('shows no subscription switches when the server does not report subscriptions', () => {
    mockedUseFolders.mockReturnValue(makeFoldersResult({ data: folders, subscriptionKnown: false }))

    render(<FolderSettingsSection />)

    expect(screen.getByText('Receipts')).toBeInTheDocument()
    expect(screen.queryAllByRole('switch')).toHaveLength(0)
    expect(screen.queryByText('Subscribed')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Rename Receipts' })).toBeInTheDocument()
  })

  it('names each switch after its folder when subscriptions are known', () => {
    mockedUseFolders.mockReturnValue(
      makeFoldersResult({
        data: [
          ...folders,
          { name: 'Old mail', delimiter: '/', attributes: ['\\Subscribed'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
        ],
      }),
    )

    render(<FolderSettingsSection />)

    expect(screen.queryByRole('switch', { name: 'Inbox Subscribed' })).not.toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Clients Subscribed' })).not.toBeChecked()
    expect(screen.getByRole('switch', { name: 'Receipts Subscribed' })).toBeChecked()
    expect(screen.getByRole('switch', { name: 'Old mail Subscribed' })).toBeChecked()
    expect(screen.queryByRole('switch', { name: 'Subscribed' })).not.toBeInTheDocument()
  })

  it('toggles a switch from its visible label', async () => {
    vi.mocked(subscribeFolder).mockReset()
    vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)

    render(<FolderSettingsSection />)
    const clientsRow = screen.getByText('Clients').closest('li')
    if (clientsRow === null) throw new Error('no Clients row')
    fireEvent.click(within(clientsRow).getByText('Subscribed'))

    await waitFor(() => expect(subscribeFolder).toHaveBeenCalledWith('acct-1', 'Clients'))
  })

  it('shows folder display names and keeps the server name as the title', () => {
    mockedUseFolders.mockReturnValue(
      makeFoldersResult({
        data: [
          { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Projects/2026', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
          { name: 'Gesendet', delimiter: '/', attributes: ['\\Sent'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
        ],
      }),
    )

    render(<FolderSettingsSection />)

    expect(screen.getByText('Inbox')).toHaveAttribute('title', 'INBOX')
    expect(screen.getByText('2026')).toHaveAttribute('title', 'Projects/2026')
    expect(screen.getByText('Sent')).toHaveAttribute('title', 'Gesendet')
    expect(screen.getByRole('button', { name: 'Rename 2026' })).toBeInTheDocument()
  })
})
