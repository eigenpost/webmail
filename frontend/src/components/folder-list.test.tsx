import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { FolderList, type FolderListProps } from '@/components/folder-list'
import { SidebarProvider } from '@/components/ui/sidebar'
import { ApiError } from '@/lib/api'
import { PreferencesContext } from '@/context/preferences-context'
import type { Folder } from '@/lib/api-types'

// FolderList's rows are SidebarMenuButtons, which require the sidebar context they
// get from app-sidebar.tsx in the real app.
function renderFolderList(props: Partial<FolderListProps>) {
  const defaults: FolderListProps = {
    folders: null,
    loading: false,
    error: null,
    selectedFolder: null,
    onSelectFolder: vi.fn(),
  }
  return render(
    <SidebarProvider>
      <FolderList {...defaults} {...props} />
    </SidebarProvider>,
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

  it('marks Junk with the ban icon, not a warning (spec 019 R17)', () => {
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

describe('FolderList unread counts preference (spec 020 R11)', () => {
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
