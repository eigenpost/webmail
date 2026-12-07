import { act, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { EnvelopeAddress, MessageListResponse, MessageSummary, ScheduledItem } from '@eigenpost/api/types'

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

function address(mailbox: string, name = ''): EnvelopeAddress {
  return { name, mailbox, host: 'example.com', email: `${mailbox}@example.com` }
}

/** `row(uid)` going to `to`, copied to `cc`. */
function addressed(uid: number, to: EnvelopeAddress[], cc?: EnvelopeAddress[]): MessageSummary {
  const message = row(uid)
  return { ...message, envelope: { ...message.envelope, to, cc } }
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
    for (const subject of subjects()) expect(rowOf(subject)).not.toHaveTextContent(/Fri|Nov 20|20 Nov/)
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
    // Written five days ago: its weekday, as the reading pane names it.
    expect(rowOf('Subject 4')).toHaveTextContent('Fri')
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

  it('names the recipients: To, else Cc, else none', async () => {
    mockedListMessages.mockResolvedValue({
      messages: [
        addressed(4, [address('bob', 'Bob'), address('carol')]),
        addressed(3, [], [address('dave', 'Dave')]),
        addressed(2, [], []),
        addressed(1, [address('erin', ' ')], [address('dave', 'Dave')]),
      ],
      uidValidity: UID_VALIDITY,
    })
    mockedListScheduled.mockResolvedValue({ folder: 'Scheduled', items: [] })
    renderList('Scheduled')

    await screen.findByText('Subject 1')
    expect(within(rowOf('Subject 4')).getByText('Bob, carol@example.com')).toBeInTheDocument()
    expect(within(rowOf('Subject 3')).getByText('Dave')).toBeInTheDocument()
    expect(within(rowOf('Subject 2')).getByText('(no recipients)')).toBeInTheDocument()
    expect(within(rowOf('Subject 1')).getByText('erin@example.com')).toBeInTheDocument()
    for (const subject of subjects()) expect(rowOf(subject)).not.toHaveTextContent('alice')
    expect(within(rowOf('Subject 4')).getByRole('checkbox', { name: 'Select message to Bob, carol@example.com: Subject 4' })).toBeInTheDocument()
    expect(within(rowOf('Subject 4')).getByText('BO')).toBeInTheDocument()
    expect(within(rowOf('Subject 3')).getByText('DA')).toBeInTheDocument()
  })

  it('still names the sender in Sent', async () => {
    mockedListMessages.mockResolvedValue({ messages: [addressed(1, [address('bob', 'Bob')])], uidValidity: UID_VALIDITY })
    renderList('Sent')

    await screen.findByText('Subject 1')
    expect(within(rowOf('Subject 1')).getByText('alice@example.com')).toBeInTheDocument()
    expect(rowOf('Subject 1')).not.toHaveTextContent('Bob')
    expect(within(rowOf('Subject 1')).getByRole('checkbox', { name: 'Select message from alice@example.com: Subject 1' })).toBeInTheDocument()
  })

  it('reads Sending… while it is being sent or once its time has passed, and keeps Not sent', async () => {
    mockedListMessages.mockResolvedValue(page)
    mockedListScheduled.mockResolvedValue({
      folder: 'Scheduled',
      items: [
        item(1, new Date(2026, 10, 25, 14, 0)),
        item(2, new Date(2026, 10, 25, 18, 0), { state: 'sending' }),
        item(3, new Date(2026, 10, 25, 14, 0), { state: 'failed', failure: 'rejected' }),
        item(4, new Date(2026, 10, 25, 18, 0)),
      ],
    })
    renderList('Scheduled')

    await waitFor(() => expect(rowOf('Subject 4')).toHaveTextContent('Today 18:00'))
    expect(rowOf('Subject 1')).toHaveTextContent('Sending…')
    expect(rowOf('Subject 1')).not.toHaveTextContent('14:00')
    expect(rowOf('Subject 2')).toHaveTextContent('Sending…')
    expect(rowOf('Subject 2')).not.toHaveTextContent('18:00')
    expect(rowOf('Subject 3')).toHaveTextContent('Not sent')
    expect(rowOf('Subject 3')).not.toHaveTextContent('Sending')
    expect(rowOf('Subject 4')).not.toHaveTextContent('Sending')
  })

  it('turns a waiting row to Sending… when its time comes', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    vi.setSystemTime(NOW)
    mockedListMessages.mockResolvedValue({ messages: [row(1)], uidValidity: UID_VALIDITY })
    mockedListScheduled.mockResolvedValue({ folder: 'Scheduled', items: [item(1, new Date(2026, 10, 25, 14, 31))] })
    renderList('Scheduled')
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(rowOf('Subject 1')).toHaveTextContent('Today 14:31')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(59_999)
    })
    expect(rowOf('Subject 1')).not.toHaveTextContent('Sending…')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(rowOf('Subject 1')).toHaveTextContent('Sending…')
    expect(rowOf('Subject 1')).not.toHaveTextContent('14:31')
  })
})
