/** The sheet's calendar: the chosen day's agenda, hidden calendars left out, and each event drawn in
 * its own colour or else its calendar's. */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Calendar, CalendarEvent } from '@eigenpost/api/types'
import { CalendarPanel } from '@/components/calendar/calendar-panel'
import { CalendarContext, type CalendarSource, type CalendarValue } from '@/context/calendar-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { listEvents, listSubscriptionEvents } from '@/lib/api'
import type { Preferences } from '@/lib/preferences'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listEvents: vi.fn(), listSubscriptionEvents: vi.fn() }
})

const HOME: Calendar = { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }
const WORK: Calendar = { id: 'cal-work', accountId: 'acct-1', name: 'Work', color: 'green', readOnly: false }
const PRIVATE: Calendar = { id: 'cal-private', accountId: 'acct-1', name: 'Private', color: 'purple', readOnly: false }

const ALICE: CalendarSource = {
  kind: 'account',
  id: 'acct-1',
  name: 'alice@example.com',
  status: 'ready',
  reason: null,
  calendars: [HOME, WORK, PRIVATE],
  sync: { url: 'https://mail.example.com/dav/cal/', username: 'alice@example.com' },
  phoneSetup: false,
  managed: null,
  link: null,
  subscription: null,
}

// A subscription's one calendar is itself, read-only, with the subscription's id.
const HOLIDAYS: CalendarSource = {
  kind: 'subscription',
  id: 'sub-1',
  name: 'Holidays',
  status: 'ready',
  reason: null,
  calendars: [{ id: 'sub-1', accountId: 'sub-1', name: 'Holidays', color: 'red', readOnly: true }],
  sync: null,
  phoneSetup: false,
  managed: null,
  link: null,
  subscription: {
    id: 'sub-1',
    url: 'https://example.org/holidays.ics',
    name: 'Holidays',
    color: 'red',
    stale: false,
    fetchedAt: '2026-05-11T06:00:00Z',
  },
}

const GREEN = 'rgb(22, 163, 74)'
const BLUE = 'rgb(59, 130, 246)'
const RED = 'rgb(220, 38, 38)'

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
    reminderMinutes: null,
    repeat: null,
    attendees: [],
    organizer: null,
    myStatus: null,
    ...overrides,
  }
}

const EVENTS: CalendarEvent[] = [
  event({ eventId: 'ev-holiday', title: 'Bank holiday', allDay: true, start: '2026-05-11', end: '2026-05-12' }),
  event({
    eventId: 'ev-sync',
    calendarId: 'cal-work',
    title: 'Team sync',
    start: new Date(2026, 4, 11, 9).toISOString(),
    end: new Date(2026, 4, 11, 9, 30).toISOString(),
    location: 'Room 2',
  }),
  event({
    eventId: 'ev-secret',
    calendarId: 'cal-private',
    title: 'Surprise party',
    start: new Date(2026, 4, 11, 18).toISOString(),
    end: new Date(2026, 4, 11, 20).toISOString(),
  }),
  event({
    eventId: 'ev-dentist',
    calendarId: 'cal-work',
    title: 'Dentist',
    color: 'red',
    start: new Date(2026, 4, 12, 10).toISOString(),
    end: new Date(2026, 4, 12, 11).toISOString(),
  }),
]

function renderPanel(preferences: Preferences = { 'calendarHidden:acct-1': ['cal-private'] }, sources: CalendarSource[] = [ALICE]) {
  const calendar: CalendarValue = {
    sources,
    extrasLoaded: true,
    unavailable: false,
    calendarOf: (sourceId, calendarId) =>
      sources.find((source) => source.id === sourceId)?.calendars.find((entry) => entry.id === calendarId),
    retrySource: vi.fn(),
    updateCalendars: vi.fn(),
    linkSaved: vi.fn(),
    subscriptionSaved: vi.fn(),
    sourceRemoved: vi.fn(),
    version: 0,
    eventsChanged: vi.fn(),
    openEditor: vi.fn(),
  }
  const prefs: PreferencesValue = {
    preferences,
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
  }
  const view = render(
    <MemoryRouter>
      <PreferencesContext value={prefs}>
        <CalendarContext value={calendar}>
          <CalendarPanel />
        </CalendarContext>
      </PreferencesContext>
    </MemoryRouter>,
  )
  return { calendar, view }
}

function agendaTitles() {
  const list = screen.queryByRole('list')
  if (list === null) return []
  return within(list)
    .getAllByRole('button')
    .map((row) => row.querySelector('.font-medium')?.textContent)
}

/** The colour bar of the agenda row titled `title`. */
function barOf(title: string) {
  const row = screen.getByRole('button', { name: new RegExp(title) })
  const bar = row.querySelector<HTMLElement>('span[aria-hidden="true"]')
  if (bar === null) throw new Error(`no bar on ${title}`)
  return bar.style.backgroundColor
}

beforeEach(() => {
  // Only the date is fixed: the event loading and the minute timer run as they would.
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 4, 11, 8))
  vi.mocked(listEvents).mockReset()
  vi.mocked(listEvents).mockResolvedValue(EVENTS)
  vi.mocked(listSubscriptionEvents).mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('CalendarPanel', () => {
  it('lists today’s events, all-day first, and leaves hidden calendars out', async () => {
    renderPanel()

    await waitFor(() => expect(agendaTitles()).toEqual(['Bank holiday', 'Team sync']))
    expect(screen.getByText('Room 2')).toBeInTheDocument()
    expect(screen.queryByText('Surprise party')).not.toBeInTheDocument()
    expect(screen.queryByText('Dentist')).not.toBeInTheDocument()
    // The month's range, asked once for the account.
    expect(listEvents).toHaveBeenCalledWith(
      'acct-1',
      { from: new Date(2026, 3, 27).toISOString(), to: new Date(2026, 5, 8).toISOString() },
      expect.anything(),
    )
  })

  it('shows a hidden calendar’s events once it is shown again', async () => {
    renderPanel({})

    await waitFor(() => expect(agendaTitles()).toEqual(['Bank holiday', 'Team sync', 'Surprise party']))
  })

  it('shows the chosen day’s events', async () => {
    const { view } = renderPanel()
    await waitFor(() => expect(agendaTitles()).toContain('Team sync'))

    const tomorrow = view.container.querySelector<HTMLButtonElement>('[data-day="2026-05-12"]')
    expect(tomorrow).not.toBeNull()
    fireEvent.click(tomorrow as HTMLButtonElement)

    await waitFor(() => expect(agendaTitles()).toEqual(['Dentist']))
  })

  it('draws an event without a colour in its calendar’s, and one with its own in that', async () => {
    const { view } = renderPanel()
    await waitFor(() => expect(agendaTitles()).toContain('Team sync'))

    // Work is green; Home has no colour, so blue.
    expect(barOf('Team sync')).toBe(GREEN)
    expect(barOf('Bank holiday')).toBe(BLUE)

    fireEvent.click(view.container.querySelector('[data-day="2026-05-12"]') as HTMLButtonElement)
    // Dentist is in green Work but red itself.
    await waitFor(() => expect(barOf('Dentist')).toBe(RED))
  })

  it('opens an event in the editor', async () => {
    const { calendar } = renderPanel()
    await waitFor(() => expect(agendaTitles()).toContain('Team sync'))

    fireEvent.click(screen.getByRole('button', { name: /Team sync/ }))
    expect(calendar.openEditor).toHaveBeenCalledWith({
      kind: 'edit',
      event: expect.objectContaining({ eventId: 'ev-sync', sourceId: 'acct-1', sourceKind: 'account' }),
    })
  })

  it('says so when there are no events that day', async () => {
    vi.mocked(listEvents).mockResolvedValue([])
    renderPanel()

    expect(await screen.findByText('No events')).toBeInTheDocument()
  })
  it('shows a subscription’s events beside the account’s, in its colour, and opens them as the subscription’s', async () => {
    vi.mocked(listSubscriptionEvents).mockResolvedValue({
      stale: false,
      events: [
        event({
          eventId: 'ev-fair',
          calendarId: 'sub-1',
          etag: '',
          title: 'Town fair',
          start: new Date(2026, 4, 11, 12).toISOString(),
          end: new Date(2026, 4, 11, 13).toISOString(),
        }),
      ],
    })
    const { calendar } = renderPanel(undefined, [ALICE, HOLIDAYS])

    await waitFor(() => expect(agendaTitles()).toEqual(['Bank holiday', 'Team sync', 'Town fair']))
    expect(listSubscriptionEvents).toHaveBeenCalledWith(
      'sub-1',
      { from: new Date(2026, 3, 27).toISOString(), to: new Date(2026, 5, 8).toISOString() },
      expect.anything(),
    )
    expect(barOf('Town fair')).toBe(RED)

    fireEvent.click(screen.getByRole('button', { name: /Town fair/ }))
    expect(calendar.openEditor).toHaveBeenCalledWith({
      kind: 'edit',
      event: expect.objectContaining({ eventId: 'ev-fair', sourceId: 'sub-1', sourceKind: 'subscription' }),
    })
  })
})
