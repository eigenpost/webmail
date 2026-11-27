import { render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { NotifyProvider } from '@/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { MessageListResponse, MessageSummary, ScheduledItem } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMessages: vi.fn(), fetchPreviews: vi.fn(), searchMessages: vi.fn(), listScheduled: vi.fn() }
})

import { fetchPreviews, listMessages, listScheduled } from '@/lib/api'

const mockedListMessages = vi.mocked(listMessages)
const mockedFetchPreviews = vi.mocked(fetchPreviews)
const mockedListScheduled = vi.mocked(listScheduled)

const TWENTY_FOUR_HOUR: PreferencesValue = {
  preferences: { clock: '24h' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <PreferencesContext.Provider value={TWENTY_FOUR_HOUR}>
        <NotifyProvider>{children}</NotifyProvider>
      </PreferencesContext.Provider>
    </MemoryRouter>
  )
}

/** Wednesday 25 November 2026, 14:30 local. */
const NOW = new Date(2026, 10, 25, 14, 30)
const UID_VALIDITY = 7

/** A message written on 20 November, at `uid` minutes past 10:00 UTC. */
function row(uid: number): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      to: [{ name: '', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      subject: `Subject ${uid}`,
      date: new Date(Date.UTC(2026, 10, 20, 10, uid)).toISOString(),
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: '',
    hasAttachments: false,
  }
}

function item(uid: number, sendAt: Date, overrides: Partial<ScheduledItem> = {}): ScheduledItem {
  return { uid, uidValidity: UID_VALIDITY, sendAt: sendAt.toISOString(), state: 'waiting', failure: null, ...overrides }
}

/** The rows on screen, top to bottom, by subject. */
function subjects(): string[] {
  return screen.getAllByText(/^Subject \d+$/).map((element) => element.textContent ?? '')
}

/** The row showing `subject`. */
function rowOf(subject: string): HTMLElement {
  const element = screen.getByText(subject).closest('li')
  if (element === null) throw new Error(`no row for ${subject}`)
  return element
}

function renderList(folder: string) {
  return render(<MessageList accountId="acc" folder={folder} selectedKey={null} onSelectMessage={vi.fn()} />, {
    wrapper: Providers,
  })
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  mockedListMessages.mockReset()
  mockedFetchPreviews.mockReset()
  mockedFetchPreviews.mockResolvedValue({})
  mockedListScheduled.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('MessageList in Scheduled', () => {
  // Newest first from the server; the schedule says another order.
  const page: MessageListResponse = { messages: [row(4), row(3), row(2), row(1)], uidValidity: UID_VALIDITY }

  it('shows when each goes instead of its date, earliest first, and Not sent on a failed one', async () => {
    mockedListMessages.mockResolvedValue(page)
    mockedListScheduled.mockResolvedValue({
      folder: 'Scheduled',
      items: [
        item(2, new Date(2026, 10, 25, 18, 0)),
        item(4, new Date(2026, 10, 26, 8, 0)),
        item(1, new Date(2026, 10, 30, 8, 0)),
        item(3, new Date(2026, 11, 24, 7, 45), { state: 'failed', failure: 'rejected' }),
      ],
    })
    renderList('Scheduled')

    await waitFor(() => expect(rowOf('Subject 2')).toHaveTextContent('Today 18:00'))
    expect(mockedListScheduled).toHaveBeenCalledWith('acc', undefined, expect.any(AbortSignal))
    expect(subjects()).toEqual(['Subject 2', 'Subject 4', 'Subject 1', 'Subject 3'])
    expect(rowOf('Subject 4')).toHaveTextContent('Tomorrow 08:00')
    expect(rowOf('Subject 1')).toHaveTextContent('Mon 08:00')
    expect(rowOf('Subject 3')).toHaveTextContent('Not sent')
    expect(rowOf('Subject 3')).not.toHaveTextContent('07:45')
    // No row shows the date it was written.
    for (const subject of subjects()) expect(rowOf(subject)).not.toHaveTextContent(/Nov 20|20 Nov/)
  })

  it('keeps a message the schedule does not have after the rest, with its date', async () => {
    mockedListMessages.mockResolvedValue(page)
    mockedListScheduled.mockResolvedValue({
      folder: 'Scheduled',
      items: [item(1, new Date(2026, 10, 26, 8, 0)), item(3, new Date(2026, 10, 25, 18, 0))],
    })
    renderList('Scheduled')

    await waitFor(() => expect(rowOf('Subject 3')).toHaveTextContent('Today 18:00'))
    expect(subjects()).toEqual(['Subject 3', 'Subject 1', 'Subject 4', 'Subject 2'])
    expect(rowOf('Subject 4')).toHaveTextContent(/Nov 20|20 Nov/)
  })

  it('ignores a schedule read before the folder was renumbered', async () => {
    mockedListMessages.mockResolvedValue(page)
    mockedListScheduled.mockResolvedValue({
      folder: 'Scheduled',
      items: [
        item(1, new Date(2026, 10, 26, 8, 0), { uidValidity: UID_VALIDITY - 1 }),
        item(3, new Date(2026, 10, 25, 18, 0)),
      ],
    })
    renderList('Scheduled')

    await waitFor(() => expect(rowOf('Subject 3')).toHaveTextContent('Today 18:00'))
    expect(subjects()).toEqual(['Subject 3', 'Subject 4', 'Subject 2', 'Subject 1'])
    expect(rowOf('Subject 1')).not.toHaveTextContent('Tomorrow')
  })

  it('reads no schedule for another folder', async () => {
    mockedListMessages.mockResolvedValue(page)
    renderList('INBOX')

    await screen.findByText('Subject 1')
    expect(subjects()).toEqual(['Subject 4', 'Subject 3', 'Subject 2', 'Subject 1'])
    expect(mockedListScheduled).not.toHaveBeenCalled()
  })

  it('reads no schedule for a Scheduled folder below another', async () => {
    mockedListMessages.mockResolvedValue(page)
    renderList('INBOX/Scheduled')

    await screen.findByText('Subject 1')
    expect(mockedListScheduled).not.toHaveBeenCalled()
  })
})
