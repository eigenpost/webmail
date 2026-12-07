/** Mute and Unmute on conversation rows: the row menu, the selection bar, M, and Undo. */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { ConversationListResponse, ConversationRow, Folder, MessageSummary } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listConversations: vi.fn(), listMessages: vi.fn(), bulkMessageAction: vi.fn(), fetchPreviews: vi.fn() }
})

import { bulkMessageAction, listConversations } from '@/lib/api'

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

function latest(uid: number, subject: string): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: 'Bob Example', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject,
      date: '2026-10-27T10:00:00Z',
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: `${subject} preview`,
    hasAttachments: false,
  }
}

const ref = (folder: string, uid: number, uidValidity = 7) => ({ folder, uid, uidValidity })

/** Plan: two members, one of them the person's own copy in Sent. */
function plan(muted: boolean): ConversationRow {
  return {
    latest: latest(30, 'Plan'),
    count: 2,
    participants: [{ name: 'Bob Example', address: 'bob@example.com' }],
    unread: false,
    flagged: false,
    muted,
    hasAttachments: false,
    members: [ref('Sent', 4, 3), ref('INBOX', 30)],
  }
}

function page(conversations: ConversationRow[]): ConversationListResponse {
  return { uidValidity: 7, conversations }
}

function folders(keywords: boolean): Folder[] {
  return ['INBOX', 'Archive', 'Sent', 'Trash'].map((name) => ({
    name,
    delimiter: '/',
    attributes: [],
    uidValidity: 1,
    exists: 0,
    unseen: 0,
    uidNext: 1,
    keywords,
  }))
}

function renderList({ keywords = true } = {}) {
  const handle = createRef<MessageListHandle>()
  render(
    <MessageList
      ref={handle}
      accountId="test"
      folder="INBOX"
      selectedKey={null}
      onSelectMessage={vi.fn()}
      specialFolders={{ trash: 'Trash', archive: 'Archive' }}
      folders={folders(keywords)}
      conversations
      ownAddresses={['alice@example.com']}
    />,
    { wrapper: Providers },
  )
  return handle
}

const planRow = () => screen.getByText('Plan').closest('li') as HTMLElement
const allDone = { results: [{ folder: 'Sent', uid: 4, error: null }, { folder: 'INBOX', uid: 30, error: null }] }

function setFlags(add: string[], remove: string[]) {
  return { action: 'set_flags', targets: [ref('Sent', 4, 3), ref('INBOX', 30)], add, remove }
}

beforeEach(() => {
  mockedListConversations.mockReset().mockImplementation(() => Promise.resolve(page([plan(false)])))
  mockedBulk.mockReset()
  vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
})

describe('Mute', () => {
  it('mutes from the row menu: every member gets $Muted, the row shows it, and Undo takes it off', async () => {
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')
    expect(within(planRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument()

    fireEvent.contextMenu(planRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Mute' }))

    expect(await screen.findByText('Muted', { selector: ':not([role=img])' })).toBeInTheDocument()
    expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], []))
    expect(within(planRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenLastCalledWith('test', setFlags([], ['$Muted'])))
    await waitFor(() => expect(within(planRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument())
    // Undo says nothing of its own.
    expect(screen.queryByText('Unmuted')).not.toBeInTheDocument()
  })

  it('offers Unmute on a muted conversation, and says Unmuted', async () => {
    mockedListConversations.mockImplementation(() => Promise.resolve(page([plan(true)])))
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')
    expect(within(planRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument()

    fireEvent.contextMenu(planRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Unmute' }))

    expect(await screen.findByText('Unmuted')).toBeInTheDocument()
    expect(mockedBulk).toHaveBeenCalledWith('test', setFlags([], ['$Muted']))
  })

  it('mutes the ticked conversations from the selection bar', async () => {
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')

    fireEvent.click(within(planRow()).getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: 'Mute' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], [])))
    expect(await screen.findByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  it('M acts on the ticked conversations first, else the row asked for', async () => {
    mockedBulk.mockResolvedValue(allDone)
    const handle = renderList()
    await screen.findByText('Plan')

    let ran: boolean | undefined
    act(() => {
      ran = handle.current?.muteSelection()
    })
    expect(ran).toBe(false)

    act(() => {
      ran = handle.current?.rowAction('toggleMute', { folder: 'INBOX', uid: 30 })
    })
    expect(ran).toBe(true)
    await waitFor(() => expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], [])))
    await waitFor(() => expect(within(planRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument())

    fireEvent.click(within(planRow()).getByRole('checkbox'))
    act(() => {
      ran = handle.current?.muteSelection()
    })
    expect(ran).toBe(true)
    // Every ticked one is muted, so M unmutes.
    await waitFor(() => expect(mockedBulk).toHaveBeenLastCalledWith('test', setFlags([], ['$Muted'])))
  })

  it('puts the row back and says so when the server refuses', async () => {
    mockedBulk.mockRejectedValue(new Error('boom'))
    renderList()
    await screen.findByText('Plan')

    fireEvent.contextMenu(planRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Mute' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(within(planRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })

  describe('in a folder that keeps no keywords', () => {
    const REASON = 'Not supported by this mail server'

    it('shows Mute on the row menu disabled, with the reason', async () => {
      renderList({ keywords: false })
      await screen.findByText('Plan')

      fireEvent.contextMenu(planRow())
      const item = await screen.findByRole('menuitem', { name: /Mute/ })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveTextContent(REASON)
    })

    it('shows Mute in the selection bar disabled, and M sends nothing', async () => {
      const handle = renderList({ keywords: false })
      await screen.findByText('Plan')

      fireEvent.click(within(planRow()).getByRole('checkbox'))
      const mute = screen.getByRole('button', { name: 'Mute' })
      expect(mute).toHaveAttribute('aria-disabled', 'true')
      expect(mute).toHaveAttribute('aria-description', REASON)
      fireEvent.click(mute)
      act(() => {
        handle.current?.muteSelection()
        handle.current?.rowAction('toggleMute', { folder: 'INBOX', uid: 30 })
      })

      await act(async () => {})
      expect(mockedBulk).not.toHaveBeenCalled()
    })
  })
})
