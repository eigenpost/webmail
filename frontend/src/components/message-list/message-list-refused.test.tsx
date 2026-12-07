/** Refused (the bundled server's Rejects) inside Spam: the row that opens it, its title, and Move to. */
import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { ConversationListResponse, ConversationRow, Folder, SpecialFolders } from '@eigenpost/api/types'
import { markServerFolders } from '@/lib/folder-role'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listConversations: vi.fn(), listMessages: vi.fn(), bulkMessageAction: vi.fn(), fetchPreviews: vi.fn() }
})

import { listConversations } from '@/lib/api'

class FakeIntersectionObserver {
  observe = vi.fn()
  unobserve = vi.fn()
  disconnect = vi.fn()
  takeRecords = vi.fn(() => [])
  root = null
  rootMargin = ''
  thresholds: number[] = []
}

function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

const offer: ConversationRow = {
  latest: {
    uid: 5,
    envelope: {
      from: [{ name: 'Bob Example', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject: 'Offer',
      date: '2026-10-27T10:00:00Z',
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: 'Offer preview',
    hasAttachments: false,
  },
  count: 1,
  participants: [{ name: 'Bob Example', address: 'bob@example.com' }],
  unread: false,
  flagged: false,
  hasAttachments: false,
  members: [{ folder: 'Bulk', uid: 5, uidValidity: 7 }],
}

function page(): ConversationListResponse {
  return { uidValidity: 7, conversations: [{ ...offer }] }
}

const special: SpecialFolders = { trash: 'Trash', archive: 'Archive', rejects: 'Rejects' }

function folderList(rejectsTotal: number): Folder[] {
  const f = (name: string, attributes: string[] = [], exists = 1): Folder => ({
    name,
    delimiter: '/',
    attributes,
    uidValidity: 1,
    exists,
    unseen: 0,
    uidNext: 1,
  })
  return markServerFolders(
    [f('INBOX'), f('Archive'), f('Projects'), f('Bulk', ['\\Junk']), f('Rejects', [], rejectsTotal), f('Trash', ['\\Trash'])],
    special,
  )
}

function renderList({
  folder = 'Bulk',
  rejectsTotal = 3,
  specialFolders = special,
}: { folder?: string; rejectsTotal?: number; specialFolders?: SpecialFolders } = {}) {
  const onSelectFolder = vi.fn()
  render(
    <MessageList
      accountId="test"
      folder={folder}
      selectedKey={null}
      onSelectMessage={vi.fn()}
      specialFolders={specialFolders}
      folders={folderList(rejectsTotal)}
      conversations
      ownAddresses={['alice@example.com']}
      onSelectFolder={onSelectFolder}
    />,
    { wrapper: Providers },
  )
  return onSelectFolder
}

beforeEach(() => {
  vi.mocked(listConversations).mockReset().mockImplementation(() => Promise.resolve(page()))
  vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
})

describe('Refused inside Spam', () => {
  it('Spam shows a Refused row with its total, which opens Refused', async () => {
    const onSelectFolder = renderList()
    await screen.findByText('Offer')

    const link = screen.getByRole('link', { name: /^Refused/ })
    expect(link).toHaveTextContent('3')
    expect(within(link).getByText('3 messages')).toHaveClass('sr-only')
    fireEvent.click(link)
    expect(onSelectFolder).toHaveBeenCalledWith('Rejects')
  })

  it('has no Refused row when Refused is empty', async () => {
    renderList({ rejectsTotal: 0 })
    await screen.findByText('Offer')

    expect(screen.queryByRole('link', { name: /^Refused/ })).not.toBeInTheDocument()
  })

  it('has no Refused row when the server has no Rejects', async () => {
    renderList({ specialFolders: { trash: 'Trash', archive: 'Archive', rejects: null } })
    await screen.findByText('Offer')

    expect(screen.queryByRole('link', { name: /^Refused/ })).not.toBeInTheDocument()
  })

  it('has no Refused row outside Spam', async () => {
    renderList({ folder: 'INBOX' })
    await screen.findByText('Offer')

    expect(screen.queryByRole('link', { name: /^Refused/ })).not.toBeInTheDocument()
  })

  it('titles Refused "Spam › Refused", Spam a link back', async () => {
    const onSelectFolder = renderList({ folder: 'Rejects' })
    await screen.findByText('Offer')

    const heading = screen.getByRole('heading', { level: 2 })
    expect(heading).toHaveTextContent(/^Spam\s*Refused/)
    fireEvent.click(within(heading).getByRole('link', { name: 'Spam' }))
    expect(onSelectFolder).toHaveBeenCalledWith('Bulk')
  })

  it('never offers Refused in Move to', async () => {
    renderList({ folder: 'INBOX' })
    await screen.findByText('Offer')

    fireEvent.click(screen.getByRole('checkbox', { name: /Offer/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Move to' }))

    expect(await screen.findByRole('menuitem', { name: 'Projects' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Refused' })).not.toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Rejects' })).not.toBeInTheDocument()
  })
})
