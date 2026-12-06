/** The list's first paint from the local cache: the server's page replaces the
 * cached one without remounting rows, so scroll and selection stay. */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import type { UseMessagesResult } from '@/hooks/use-messages'
import type { Folder, MessageSummary } from '@eigenpost/api/types'

const mockedUseMessages = vi.hoisted(() => vi.fn<() => UseMessagesResult>())

vi.mock('@/hooks/use-messages', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-messages')>('@/hooks/use-messages')
  return { ...actual, useMessages: () => mockedUseMessages() }
})

vi.mock('@/lib/mail-cache/store', async () => {
  const actual = await vi.importActual<typeof import('@/lib/mail-cache/store')>('@/lib/mail-cache/store')
  return { ...actual, readFirstPage: vi.fn(), saveFirstPage: vi.fn(), dropFolderIfRenumbered: vi.fn() }
})

import { readFirstPage, saveFirstPage } from '@/lib/mail-cache/store'

function summary(uid: number, subject: string): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
      to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
      subject,
      date: `2026-07-${String(uid).padStart(2, '0')}T10:00:00Z`,
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: '',
    hasAttachments: false,
  }
}

const folders: Folder[] = [{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 7, exists: 2, unseen: 0, uidNext: 9 }]

const waiting = (): UseMessagesResult => ({
  data: null,
  uidValidity: null,
  error: null,
  dataFor: null,
  loading: true,
  refetch: vi.fn(),
})

const answered = (messages: MessageSummary[]): UseMessagesResult => ({
  data: messages,
  uidValidity: 7,
  error: null,
  dataFor: { accountId: 'test', folder: 'INBOX' },
  loading: false,
  refetch: vi.fn(),
})

function list(): ReactNode {
  return (
    <MemoryRouter>
      <NotifyProvider>
        <MessageList accountId="test" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} folders={folders} />
      </NotifyProvider>
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.mocked(saveFirstPage).mockReset().mockResolvedValue(undefined)
  vi.mocked(readFirstPage)
    .mockReset()
    .mockResolvedValue({
      accountId: 'test',
      folder: 'INBOX',
      view: 'messages',
      uidValidity: 7,
      rows: [2, 1].map((uid) => ({ folder: 'INBOX', message: summary(uid, `Cached ${uid}`), uidValidity: 7 })),
      size: 1,
      savedAt: 1,
    })
  mockedUseMessages.mockReset().mockReturnValue(waiting())
})

describe('MessageList from the local cache', () => {
  it('shows the kept rows while the server is asked, and saves nothing yet', async () => {
    render(list())
    expect(await screen.findByText('Cached 2')).toBeInTheDocument()
    expect(saveFirstPage).not.toHaveBeenCalled()
  })

  it('the server page replaces them keeping row elements, scroll and selection', async () => {
    const user = userEvent.setup()
    const { rerender } = render(list())
    const row = (await screen.findByText('Cached 2')).closest('[data-row-key]')
    expect(row).not.toBeNull()
    const scroller = row?.closest('[data-slot="scroll-area-viewport"]')
    expect(scroller).not.toBeNull()
    if (scroller) scroller.scrollTop = 120
    await user.click(screen.getByRole('checkbox', { name: /Cached 2/ }))

    mockedUseMessages.mockReturnValue(answered([summary(3, 'New 3'), summary(2, 'Fresh 2'), summary(1, 'Fresh 1')]))
    rerender(list())

    expect(await screen.findByText('Fresh 2')).toBeInTheDocument()
    expect(screen.queryByText('Cached 2')).not.toBeInTheDocument()
    expect(screen.getByText('New 3')).toBeInTheDocument()
    expect(screen.getByText('Fresh 2').closest('[data-row-key]')).toBe(row)
    expect(scroller?.scrollTop).toBe(120)
    expect(screen.getByRole('checkbox', { name: /Fresh 2/ })).toBeChecked()
  })

  it("saves the server's page, not the cached one", async () => {
    const { rerender } = render(list())
    await screen.findByText('Cached 2')
    mockedUseMessages.mockReturnValue(answered([summary(2, 'Fresh 2')]))
    rerender(list())
    await waitFor(() => expect(saveFirstPage).toHaveBeenCalled())
    const [, , view, uidValidity, rows] = vi.mocked(saveFirstPage).mock.calls[0]
    expect(view).toBe('messages')
    expect(uidValidity).toBe(7)
    expect(rows.map((r) => r.message.envelope.subject)).toEqual(['Fresh 2'])
  })

  describe('offline', () => {
    const offline: AppConnectionValue = {
      offline: true,
      eigenpostDown: false,
      mailDown: false,
      setEigenpostDown: () => {},
      setMailDown: () => {},
    }
    const noAnswer = (): UseMessagesResult => ({
      data: null,
      uidValidity: null,
      error: new TypeError('Failed to fetch'),
      dataFor: { accountId: 'test', folder: 'INBOX' },
      loading: false,
      refetch: vi.fn(),
    })
    const offlineList = () => <AppConnectionContext value={offline}>{list()}</AppConnectionContext>

    it('a folder kept empty shows as empty', async () => {
      vi.mocked(readFirstPage).mockResolvedValue({
        accountId: 'test',
        folder: 'INBOX',
        view: 'messages',
        uidValidity: 7,
        rows: [],
        size: 2,
        savedAt: 1,
      })
      const { rerender } = render(offlineList())
      await waitFor(() => expect(readFirstPage).toHaveBeenCalled())
      mockedUseMessages.mockReturnValue(noAnswer())
      rerender(offlineList())
      expect(await screen.findByText('No messages in this folder')).toBeInTheDocument()
      expect(screen.queryByText('Not available offline')).not.toBeInTheDocument()
    })

    it('a folder never kept is not available offline', async () => {
      vi.mocked(readFirstPage).mockResolvedValue(null)
      const { rerender } = render(offlineList())
      await waitFor(() => expect(readFirstPage).toHaveBeenCalled())
      mockedUseMessages.mockReturnValue(noAnswer())
      rerender(offlineList())
      expect(await screen.findByText('Not available offline')).toBeInTheDocument()
    })
  })

  it('an empty cache paints nothing', async () => {
    vi.mocked(readFirstPage).mockResolvedValue(null)
    render(list())
    await waitFor(() => expect(readFirstPage).toHaveBeenCalled())
    expect(screen.queryByText('Cached 2')).not.toBeInTheDocument()
  })
})
