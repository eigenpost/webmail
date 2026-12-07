import { render, screen, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { Fragment, type ComponentType, type ReactNode } from 'react'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import { SidebarProvider } from '@eigenpost/ui/components/sidebar'
import { ApiError } from '@/lib/api'
import { PreferencesContext } from '@/context/preferences-context'
import type { Folder } from '@eigenpost/api/types'
import { markServerFolders } from '@/lib/folder-role'

// FolderList's rows are SidebarMenuButtons, which require the sidebar context they
// get from app-sidebar.tsx in the real app.
function renderFolderList({ wrap: Wrap = Fragment, ...props }: Partial<FolderListProps> & { wrap?: ComponentType<{ children: ReactNode }> }) {
  const defaults: FolderListProps = {
    folders: null,
    loading: false,
    error: null,
    selectedFolder: null,
    onSelectFolder: vi.fn(),
  }
  return render(
    <Wrap>
      <SidebarProvider>
        <FolderList {...defaults} {...props} />
      </SidebarProvider>
    </Wrap>,
  )
}

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 3, uidNext: 1 },
  { name: 'Sent', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 0, uidNext: 1 },
]

describe('FolderList', () => {
  it('renders an icon-only button per folder (accessible name) with unseen-count badges', () => {
    renderFolderList({ folders })

    expect(screen.getByRole('button', { name: /^Inbox\b/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
  })

  it('puts the unseen count in the folder accessible name', () => {
    renderFolderList({ folders })

    expect(screen.getByRole('button', { name: 'Inbox, 3 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
  })

  it('shows unread counts only on Inbox and the person\'s own folders', () => {
    const f = (name: string, unseen: number, attributes: string[] = []) => ({ name, delimiter: '/', attributes, unseen, exists: 10, uidValidity: 1, uidNext: 1 })
    renderFolderList({
      folders: [
        f('INBOX', 5),
        f('Archive', 2),
        f('Junk', 22),
        f('Trash', 2),
        f('Sent', 1),
        f('Drafts', 1),
        f('Bulk', 4, ['\\Junk']),
        f('Projects', 3),
      ],
    })

    expect(screen.getByRole('button', { name: 'Inbox, 5 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Projects, 3 unread' })).toBeInTheDocument()
    for (const name of ['Archive', 'Trash', 'Sent']) {
      expect(screen.getByRole('button', { name })).toBeInTheDocument()
    }
    // Drafts shows how many there are, never unread.
    expect(screen.getByRole('button', { name: 'Drafts, 10 drafts' })).toBeInTheDocument()
    // "Bulk" is \Junk, so it shows as Spam too.
    expect(screen.getAllByRole('button', { name: 'Spam' })).toHaveLength(2)
    expect(screen.queryByText('22')).not.toBeInTheDocument()
    expect(screen.queryByText('4')).not.toBeInTheDocument()
  })

  it('marks Junk with the ban icon, not a warning', () => {
    renderFolderList({
      folders: [{ name: 'Junk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 1, exists: 1, unseen: 0, uidNext: 1 }],
    })

    const junk = screen.getByRole('button', { name: 'Spam' })
    expect(junk.querySelector('svg.lucide-shield-alert')).not.toBeNull()
    expect(junk.querySelector('svg.lucide-mail-warning')).toBeNull()
  })

  it('calls onSelectFolder with the folder name when clicked', () => {
    const onSelectFolder = vi.fn()

    renderFolderList({ folders, onSelectFolder })
    fireEvent.click(screen.getByRole('button', { name: /^Inbox\b/ }))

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
    expect(screen.getByRole('button', { name: 'Inbox, 3 unread' })).toBeInTheDocument()
  })

  it('keeps rendering existing folders when a background revalidation fails, instead of showing an error', () => {
    renderFolderList({ folders, error: new Error('boom') })

    expect(screen.getByRole('button', { name: 'Inbox, 3 unread' })).toBeInTheDocument()
    expect(screen.queryByText(/something went wrong/i)).not.toBeInTheDocument()
  })

  it('renders an empty state when there are zero folders', () => {
    renderFolderList({ folders: [] })

    expect(screen.getByText('No folders')).toBeInTheDocument()
  })

  it('excludes \\Noselect folders (pure hierarchy nodes, e.g. Gmail\'s "[Gmail]" container) from the rail entirely', () => {
    const withNoSelect: Folder[] = [
      ...folders,
      { name: '[Gmail]', delimiter: '/', attributes: ['\\Noselect', '\\HasChildren'], uidValidity: 0, exists: 0, unseen: 0, uidNext: 1 },
    ]

    renderFolderList({ folders: withNoSelect })

    expect(screen.getByRole('button', { name: 'Inbox, 3 unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sent' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '[Gmail]' })).not.toBeInTheDocument()
  })

  it('renders the empty state when every folder is \\Noselect', () => {
    const allNoSelect: Folder[] = [
      { name: '[Gmail]', delimiter: '/', attributes: ['\\Noselect'], uidValidity: 0, exists: 0, unseen: 0, uidNext: 1 },
    ]

    renderFolderList({ folders: allNoSelect })

    expect(screen.getByText('No folders')).toBeInTheDocument()
  })

  it('renders a distinct message for imap_unavailable', () => {
    renderFolderList({ error: new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }) })

    expect(screen.getByText(/^Server unreachable$/)).toBeInTheDocument()
  })

  it('shows no error line for reauth_required (the mail screen shows its password card)', () => {
    renderFolderList({ error: new ApiError({ status: 409, code: 'reauth_required', message: 'x' }) })

    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('renders a generic fallback for unknown/other errors', () => {
    renderFolderList({ error: new Error('boom') })

    expect(screen.getByText(/something went wrong/i)).toBeInTheDocument()
    expect(screen.queryByText(/^Server unreachable$/)).not.toBeInTheDocument()
    expect(screen.queryByText(/password changed/i)).not.toBeInTheDocument()
  })
})

describe('FolderList unread counts preference', () => {
  function renderWithCounts(unreadCounts: boolean) {
    return render(
      <PreferencesContext value={{ preferences: { unreadCounts }, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }}>
        <SidebarProvider>
          <FolderList folders={folders} loading={false} error={null} selectedFolder={null} onSelectFolder={vi.fn()} />
        </SidebarProvider>
      </PreferencesContext>,
    )
  }

  it('off: no badge and no count in the name', () => {
    renderWithCounts(false)

    expect(screen.getByRole('button', { name: 'Inbox' })).toBeInTheDocument()
    expect(screen.queryByText('3')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /unread/ })).not.toBeInTheDocument()
  })

  it('on: the count shows', () => {
    renderWithCounts(true)
    expect(screen.getByRole('button', { name: 'Inbox, 3 unread' })).toBeInTheDocument()
  })
})

describe('FolderList right-click menu', () => {
  const f = (name: string, attributes: string[] = [], unseen = 2): Folder => ({
    name,
    delimiter: '/',
    attributes: ['\\Subscribed', ...attributes],
    uidValidity: 1,
    exists: 4,
    unseen,
    uidNext: 1,
  })
  const all: Folder[] = [
    f('INBOX'),
    f('Sent', ['\\Sent']),
    f('Drafts', ['\\Drafts']),
    f('Trash', ['\\Trash']),
    f('Junk', ['\\Junk']),
    f('Archive', ['\\Archive']),
    f('Projects'),
    f('Receipts'),
  ]

  function renderWithMenu() {
    return renderFolderList({
      wrap: NotifyProvider,
      folders: all,
      menu: {
        accountId: 'acc-1',
        specialFolders: { trash: 'Trash', archive: 'Archive' },
        refetch: vi.fn(),
        onRenamed: vi.fn(),
        onRemoved: vi.fn(),
        onMarkAllRead: vi.fn(),
        subscriptionKnown: true,
      },
    })
  }

  async function menuOf(button: RegExp | string) {
    fireEvent.contextMenu(screen.getByRole('button', { name: button }))
    const menu = await screen.findByRole('menu')
    return within(menu)
      .getAllByRole('menuitem')
      .map((item) => item.textContent)
  }

  it('offers New folder on the space around the folders', async () => {
    renderWithMenu()
    fireEvent.contextMenu(screen.getByRole('list', { name: 'Folders' }))
    const menu = await screen.findByRole('menu')
    expect(within(menu).getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['New folder…'])
  })

  it('offers every folder action on a folder of the person\'s own', async () => {
    renderWithMenu()
    const items = await menuOf(/^Projects\b/)
    for (const label of [
      'New subfolder…',
      'Rename…',
      'Move to',
      'Mark all as read',
      'Hide from folder list',
      'Delete all…',
      'Delete folder…',
    ]) {
      expect(items).toContain(label)
    }
  })

  it.each([/^Inbox\b/, 'Sent', /^Drafts\b/, 'Trash', 'Spam', 'Archive'])(
    'offers no Rename, Move or Delete folder on %s',
    async (name) => {
      renderWithMenu()
      const items = await menuOf(name)
      expect(items).not.toContain('Rename…')
      expect(items).not.toContain('Move to')
      expect(items).not.toContain('Delete folder…')
      expect(items).not.toContain('Hide from folder list')
    },
  )

  it('offers Mark all as read and New subfolder on Inbox', async () => {
    renderWithMenu()
    const items = await menuOf(/^Inbox\b/)
    expect(items).toContain('Mark all as read')
    expect(items).toContain('New subfolder…')
  })

  it.each([
    ['Trash', 'Empty Trash…'],
    ['Spam', 'Empty Spam…'],
  ])('offers Empty on %s', async (name, empty) => {
    renderWithMenu()
    const items = await menuOf(name)
    expect(items).toContain(empty)
    expect(items).not.toContain('Delete all…')
  })

  it.each(['Sent', /^Drafts\b/])('offers no Mark all as read on %s', async (name) => {
    renderWithMenu()
    expect(await menuOf(name)).not.toContain('Mark all as read')
  })

  it('opens from the keyboard on a focused folder', async () => {
    const user = userEvent.setup()
    renderWithMenu()
    const projects = screen.getByRole('button', { name: /^Projects\b/ })
    projects.focus()
    await user.keyboard('{Shift>}{F10}{/Shift}')
    // A browser turns Shift+F10 (and the context-menu key) into a contextmenu event on
    // the focused element; jsdom doesn't, so the test sends that event itself.
    fireEvent.contextMenu(document.activeElement ?? projects)
    expect(await screen.findByRole('menuitem', { name: 'Rename…' })).toBeInTheDocument()
  })

  it('opens the rename dialog from Rename', async () => {
    renderWithMenu()
    fireEvent.contextMenu(screen.getByRole('button', { name: /^Projects\b/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Rename…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Rename folder' })
    expect(within(dialog).getByRole('textbox')).toHaveValue('Projects')
  })

  describe("the bundled server's folders", () => {
    const f = (name: string, unseen: number, attributes: string[] = []): Folder => ({
      name,
      delimiter: '/',
      attributes,
      unseen,
      exists: 10,
      uidValidity: 1,
      uidNext: 1,
    })
    const special = { trash: 'Trash', archive: null, rejects: 'Rejects', reports: ['DMARC'] }
    const serverFolders = markServerFolders(
      [f('INBOX', 1), f('Bulk', 0, ['\\Junk']), f('Rejects', 4), f('Projects', 3), f('DMARC', 6)],
      special,
    )

    it('never lists Rejects, and shows report folders without a count', () => {
      renderFolderList({ folders: serverFolders })

      expect(screen.queryByRole('button', { name: /Rejects|Refused/ })).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'DMARC' })).toBeInTheDocument()
      expect(screen.queryByText('6')).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Projects, 3 unread' })).toBeInTheDocument()
    })

    it('marks Spam as current while Refused is open', () => {
      renderFolderList({ folders: serverFolders, selectedFolder: 'Rejects' })

      expect(screen.getByRole('button', { name: 'Spam' })).toHaveAttribute('aria-current', 'true')
    })
  })
})
