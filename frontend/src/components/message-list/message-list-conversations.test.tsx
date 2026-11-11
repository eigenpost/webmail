/** The message list with conversations on (specs/022 contracts/ui.md "List",
 * contracts/conversations.md "Actions"). */
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { NotifyProvider } from '@/components/notice-host'
import type { ConversationListResponse, ConversationRow, Folder, MessageSummary } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listConversations: vi.fn(), listMessages: vi.fn(), bulkMessageAction: vi.fn(), fetchPreviews: vi.fn() }
})

import { bulkMessageAction, listConversations, listMessages } from '@/lib/api'

const mockedListConversations = vi.mocked(listConversations)
const mockedBulk = vi.mocked(bulkMessageAction)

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

function latest(uid: number, subject: string, flags: string[] = []): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: 'Bob Example', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject,
      date: '2026-10-27T10:00:00Z',
    },
    flags,
    size: 100,
    snippet: `${subject} preview`,
    hasAttachments: false,
  }
}

const ref = (folder: string, uid: number, uidValidity = 7) => ({ folder, uid, uidValidity })

/** Plan: three members, one of them the person's own copy in Sent; unread, with a file. */
const plan: ConversationRow = {
  latest: latest(30, 'Re: Plan'),
  count: 3,
  participants: [
    { name: 'Bob Example', address: 'bob@example.com' },
    { name: '', address: 'Alice@Example.com' },
    { name: '', address: 'team@example.org' },
  ],
  unread: true,
  flagged: false,
  hasAttachments: true,
  members: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
}

/** Lunch: one read message. */
const lunch: ConversationRow = {
  latest: { ...latest(20, 'Lunch', ['\\Seen']), envelope: { ...latest(20, 'Lunch').envelope, date: '2026-10-26T10:00:00Z' } },
  count: 1,
  participants: [{ name: 'Bob Example', address: 'bob@example.com' }],
  unread: false,
  flagged: false,
  hasAttachments: false,
  members: [ref('INBOX', 20)],
}

function page(conversations: ConversationRow[]): ConversationListResponse {
  return { uidValidity: 7, conversations }
}

const folders: Folder[] = ['INBOX', 'Archive', 'Projects', 'Sent', 'Trash'].map((name) => ({
  name,
  delimiter: '/',
  attributes: [],
  uidValidity: 1,
  exists: 0,
  unseen: 0,
  uidNext: 1,
}))

function renderList() {
  return render(
    <MessageList
      accountId="test"
      folder="INBOX"
      selectedKey={null}
      onSelectMessage={vi.fn()}
      specialFolders={{ trash: 'Trash', archive: 'Archive' }}
      folders={folders}
      conversations
      ownAddresses={['alice@example.com']}
    />,
    { wrapper: Providers },
  )
}

const planCheckbox = () => screen.getByRole('checkbox', { name: 'Select conversation from Bob, team@example.org, me: Re: Plan' })
const planRow = () => planCheckbox().closest('li') as HTMLElement

beforeEach(() => {
  // A new body each time, as a real response is.
  mockedListConversations.mockReset().mockImplementation(() => Promise.resolve(page([plan, lunch])))
  mockedBulk.mockReset()
  vi.mocked(listMessages).mockReset()
  vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
})

describe('MessageList with conversations', () => {
  it('pages conversations, not messages', async () => {
    renderList()
    await screen.findByText('Re: Plan')
    expect(mockedListConversations).toHaveBeenCalledWith('test', 'INBOX', { limit: 50, before: undefined, deferPreviews: true })
    expect(listMessages).not.toHaveBeenCalled()
  })

  it("shows the people with 'me' last, the count over 1, the latest subject and preview, and the marks", async () => {
    renderList()
    await screen.findByText('Re: Plan')

    const row = within(planRow())
    expect(row.getByTitle('Bob, team@example.org, me')).toBeInTheDocument()
    expect(row.getByText('3')).toBeInTheDocument()
    expect(row.getByText('3 messages')).toHaveClass('sr-only')
    // The count follows the names inside their truncating box, not at the row's end.
    expect(row.getByTitle('Bob, team@example.org, me').parentElement).toContainElement(row.getByText('3'))
    expect(row.getByText('Re: Plan preview')).toBeInTheDocument()
    expect(row.getByRole('img', { name: 'Unread' })).toBeInTheDocument()
    expect(row.getByLabelText('Has attachments')).toBeInTheDocument()

    const lunchRow = within(screen.getByRole('checkbox', { name: 'Select message from Bob: Lunch' }).closest('li') as HTMLElement)
    expect(lunchRow.queryByText('1')).not.toBeInTheDocument()
    expect(lunchRow.queryByRole('img', { name: 'Unread' })).not.toBeInTheDocument()
    expect(lunchRow.queryByLabelText('Has attachments')).not.toBeInTheDocument()
  })

  it('archive moves only the members in the folder read, and Undo moves exactly those back', async () => {
    mockedBulk
      .mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 30, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      .mockResolvedValueOnce({
        results: [
          { folder: 'Archive', uid: 900, error: null, newUid: 40, uidValidity: 7 },
          { folder: 'Archive', uid: 901, error: null, newUid: 41, uidValidity: 7 },
        ],
      })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [ref('INBOX', 25), ref('INBOX', 30)],
      destFolder: 'Archive',
    })
    expect(screen.getByText('2 messages moved')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await screen.findByText('Re: Plan')
    expect(mockedBulk).toHaveBeenLastCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'Archive', uid: 900, uidValidity: 9 },
        { folder: 'Archive', uid: 901, uidValidity: 9 },
      ],
      destFolder: 'INBOX',
    })
    // Back under its members' new UIDs: the row is keyed by its latest member's.
    fireEvent.click(planCheckbox())
    mockedBulk.mockResolvedValueOnce({ results: [] })
    fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
    await waitFor(() => expect(mockedBulk).toHaveBeenCalledTimes(3))
    expect(mockedBulk.mock.calls[2][1].targets).toEqual([ref('INBOX', 40), ref('Sent', 4, 3), ref('INBOX', 41)])
  })

  it('delete sends the members in the folder read', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
        { folder: 'INBOX', uid: 30, error: null, newUid: 901, uidValidity: 9 },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', { action: 'delete', targets: [ref('INBOX', 25), ref('INBOX', 30)] })
    expect(screen.getByText('2 messages deleted')).toBeInTheDocument()
    expect(screen.getByText('Lunch')).toBeInTheDocument()
  })

  it('a conversation only partly moved loads the list again', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
        { folder: 'INBOX', uid: 30, error: 'not_found', newUid: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')
    expect(mockedListConversations).toHaveBeenCalledTimes(1)

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(mockedListConversations).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('Re: Plan')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })

  it('mark read takes every member, Sent included, and the row follows', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 30, error: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))

    await waitFor(() => expect(within(planRow()).queryByRole('img', { name: 'Unread' })).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'set_flags',
      targets: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
      add: ['\\Seen'],
      remove: [],
    })
  })

  it('flag takes every member, and the selection then offers Unflag', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 30, error: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Flag' }))

    await waitFor(() =>
      expect(mockedBulk).toHaveBeenCalledWith('test', {
        action: 'set_flags',
        targets: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
        add: ['\\Flagged'],
        remove: [],
      }),
    )
    fireEvent.click(planCheckbox())
    expect(screen.getByRole('button', { name: 'Unflag' })).toBeInTheDocument()
  })

  it('a flagged or unread conversation sets the selection toggles', async () => {
    mockedListConversations.mockResolvedValue(page([{ ...plan, unread: false, flagged: true }]))
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())

    expect(screen.getByRole('button', { name: 'Mark as unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Unflag' })).toBeInTheDocument()
  })

  it('ticking two conversations acts on both sets of members', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [25, 30, 20].map((uid) => ({ folder: 'INBOX', uid, error: null, newUid: uid + 800, uidValidity: 9 })),
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from Bob: Lunch' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(screen.queryByText('Lunch')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [ref('INBOX', 25), ref('INBOX', 30), ref('INBOX', 20)],
      destFolder: 'Archive',
    })
    expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument()
    expect(screen.getByText('3 messages moved')).toBeInTheDocument()
  })

  describe('Spam (specs/023)', () => {
    const withSpam: Folder[] = [
      ...folders,
      { name: 'Bulk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    ]

    it('a ticked conversation goes to Spam by the members in the folder read; Sent copies stay', async () => {
      mockedBulk.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 25, error: null, newUid: 90, uidValidity: 9 },
          { folder: 'INBOX', uid: 30, error: null, newUid: 91, uidValidity: 9 },
        ],
      })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: 'Trash', archive: 'Archive' }}
          folders={withSpam}
          conversations
          ownAddresses={['alice@example.com']}
        />,
        { wrapper: Providers },
      )
      await screen.findByText('Re: Plan')

      fireEvent.click(planCheckbox())
      fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

      await screen.findByText('Marked as spam')
      expect(mockedBulk).toHaveBeenCalledWith('test', { action: 'spam', targets: [ref('INBOX', 25), ref('INBOX', 30)] })
      await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    })
  })
})
