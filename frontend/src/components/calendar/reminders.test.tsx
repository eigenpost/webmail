/** Reminders while Eigenpost is open: a notice at the reminder time, gone when the person signs out. */
import { act, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AccountListItem, CalendarEvent } from '@eigenpost/api/types'
import { NotifyContext, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { CalendarProvider } from '@/components/calendar/calendar-provider'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { listCalendars, listEvents } from '@/lib/api'
import { formatTime } from '@/lib/calendar-format'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
// The editor's guest suggestions, which Open brings up.
vi.mock('@/hooks/use-contacts', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-contacts')>('@/hooks/use-contacts')
  return { ...actual, useContacts: () => [] }
})
vi.mock('@/hooks/use-correspondents', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-correspondents')>('@/hooks/use-correspondents')
  return { ...actual, useCorrespondents: () => [] }
})
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  // The provider also lists the linked accounts and subscriptions: none here.
  return {
    ...actual,
    listCalendars: vi.fn(),
    listEvents: vi.fn(),
    listCalendarLinks: vi.fn().mockResolvedValue([]),
    listCalendarSubscriptions: vi.fn().mockResolvedValue([]),
  }
})

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }

function event(overrides: Partial<CalendarEvent>): CalendarEvent {
  return {
    calendarId: 'cal-home',
    eventId: 'ev',
    etag: '"1"',
    occurrence: null,
    title: '',
    start: '',
    end: '',
    allDay: false,
    timeZone: null,
    location: '',
    color: null,
    notes: '',
    reminderMinutes: 10,
    repeat: null,
    attendees: [],
    organizer: null,
    myStatus: null,
    ...overrides,
  }
}

const SYNC_START = new Date(2026, 4, 11, 8, 20)

const EVENTS: CalendarEvent[] = [
  // Already under way when loaded: no reminder.
  event({ eventId: 'ev-started', title: 'Breakfast', start: new Date(2026, 4, 11, 7, 30).toISOString(), end: new Date(2026, 4, 11, 8, 30).toISOString() }),
  event({ eventId: 'ev-sync', title: 'Team sync', start: SYNC_START.toISOString(), end: new Date(2026, 4, 11, 8, 50).toISOString() }),
  // In a hidden calendar: no reminder.
  event({
    eventId: 'ev-secret',
    calendarId: 'cal-private',
    title: 'Surprise party',
    start: SYNC_START.toISOString(),
    end: new Date(2026, 4, 11, 9).toISOString(),
  }),
]

function signedIn(userId: string | null) {
  vi.mocked(useSession).mockReturnValue({
    session: userId === null ? { status: 'unauthenticated' } : { status: 'authenticated', userId, isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: userId === null ? null : 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  })
}

const dismiss = vi.fn()
const notify = vi.fn((input: NotifyInput) => {
  void input
  return dismiss
})

const PREFS: PreferencesValue = {
  preferences: { 'calendarHidden:acct-1': ['cal-private'] },
  setPreference: vi.fn(),
  resetLayout: vi.fn(),
  setFolderOrder: vi.fn(),
  setNotifyFolders: vi.fn(),
}

function Tree({ children }: { children?: ReactNode }) {
  return (
    <NotifyContext value={notify}>
      <PreferencesContext value={PREFS}>
        <CalendarProvider remind>{children}</CalendarProvider>
      </PreferencesContext>
    </NotifyContext>
  )
}

/** Moves the clock on, letting the loads between settle. */
async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026, 4, 11, 8, 0))
  window.sessionStorage.clear()
  notify.mockClear()
  dismiss.mockClear()
  signedIn('user-1')
  vi.mocked(useAccounts).mockReturnValue({ data: [ALICE], error: null, loading: false, refetch: vi.fn() })
  vi.mocked(listCalendars).mockReset()
  vi.mocked(listCalendars).mockResolvedValue({
    available: true,
    sync: { url: 'https://mail.example.com/dav/cal/', username: 'alice@example.com' },
    calendars: [
      { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false },
      { id: 'cal-private', accountId: 'acct-1', name: 'Private', color: null, readOnly: false },
    ],
  })
  vi.mocked(listEvents).mockReset()
  vi.mocked(listEvents).mockResolvedValue(EVENTS)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('Reminders', () => {
  it('shows a notice at the reminder time, once, and only for the event still to come', async () => {
    render(<Tree />)
    await advance(0)
    expect(listEvents).toHaveBeenCalledWith(
      'acct-1',
      { from: new Date(2026, 4, 11, 8).toISOString(), to: new Date(2026, 4, 12, 8).toISOString() },
      expect.anything(),
    )

    await advance(9 * 60_000)
    expect(notify).not.toHaveBeenCalled()

    await advance(60_000)
    expect(notify).toHaveBeenCalledTimes(1)
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        tone: 'neutral',
        text: `Team sync at ${formatTime(SYNC_START)}`,
        persistent: true,
        action: expect.objectContaining({ label: 'Open' }),
      }),
    )

    await advance(30 * 60_000)
    expect(notify).toHaveBeenCalledTimes(1)
  })

  it('opens the event from the notice', async () => {
    render(<Tree />)
    await advance(10 * 60_000)

    const input = notify.mock.calls[0][0]
    act(() => {
      void input.action?.onAction()
    })
    await advance(0)
    expect(screen.getByText('Edit event')).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Title' })).toHaveValue('Team sync')
  })

  it('takes the notice away when the person signs out', async () => {
    const { rerender } = render(<Tree />)
    await advance(10 * 60_000)
    expect(notify).toHaveBeenCalledTimes(1)
    expect(dismiss).not.toHaveBeenCalled()

    signedIn(null)
    rerender(<Tree />)
    expect(dismiss).toHaveBeenCalledTimes(1)
  })
})
