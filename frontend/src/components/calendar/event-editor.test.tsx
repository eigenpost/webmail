/** The event editor: a new event's starting values, dates that keep the length, repeating
 * occurrences, and a copy changed elsewhere. */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Calendar, CalendarEvent } from '@eigenpost/api/types'
import { EventEditor } from '@/components/calendar/event-editor'
import { CalendarContext, type CalendarSource, type CalendarValue, type EditorRequest } from '@/context/calendar-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { ApiError, createEvent, deleteEvent, updateEvent } from '@/lib/api'
import { localTimeZone, type SourceEvent } from '@/lib/calendar-dates'
import type { Preferences } from '@/lib/preferences'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, createEvent: vi.fn(), updateEvent: vi.fn(), deleteEvent: vi.fn() }
})
vi.mock('@/hooks/use-contacts', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-contacts')>('@/hooks/use-contacts')
  return { ...actual, useContacts: () => [] }
})
vi.mock('@/hooks/use-correspondents', async () => {
  const actual = await vi.importActual<typeof import('@/hooks/use-correspondents')>('@/hooks/use-correspondents')
  return { ...actual, useCorrespondents: () => [] }
})

const HOME: Calendar = { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }
const WORK: Calendar = { id: 'cal-work', accountId: 'acct-1', name: 'Work', color: 'green', readOnly: false }

const ALICE: CalendarSource = {
  kind: 'account',
  id: 'acct-1',
  name: 'alice@example.com',
  status: 'ready',
  reason: null,
  calendars: [HOME, WORK],
  sync: { url: 'https://mail.example.com/dav/cal/', username: 'alice@example.com' },
  phoneSetup: false,
  managed: null,
  link: null,
  subscription: null,
}

function event(overrides: Partial<SourceEvent> = {}): SourceEvent {
  return {
    sourceId: 'acct-1',
    sourceKind: 'account',
    calendarId: 'cal-work',
    eventId: 'ev-1',
    etag: '"a1"',
    occurrence: null,
    title: 'Team sync',
    start: new Date(2026, 4, 18, 9).toISOString(),
    end: new Date(2026, 4, 18, 9, 30).toISOString(),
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

function renderEditor(
  request: EditorRequest,
  preferences: Preferences = { 'calendarDefault:acct-1': 'cal-work' },
  sources: CalendarSource[] = [ALICE],
) {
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
  const onClose = vi.fn()
  render(
    <PreferencesContext value={prefs}>
      <CalendarContext value={calendar}>
        <EventEditor request={request} onClose={onClose} />
      </CalendarContext>
    </PreferencesContext>,
  )
  return { calendar, onClose }
}

function newTimed(): EditorRequest {
  return { kind: 'new', start: new Date(2026, 4, 11, 9), end: new Date(2026, 4, 11, 10), allDay: false }
}

function save() {
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
}

function title() {
  return screen.getByRole('textbox', { name: 'Title' })
}

beforeEach(() => {
  window.localStorage.clear()
  vi.mocked(createEvent).mockReset()
  vi.mocked(updateEvent).mockReset()
  vi.mocked(deleteEvent).mockReset()
})

describe('EventEditor', () => {
  it('makes a new event an hour long, with a 10-minute reminder, in the default calendar', async () => {
    vi.mocked(createEvent).mockResolvedValue(event())
    const { calendar, onClose } = renderEditor(newTimed())

    expect(screen.getByRole('combobox', { name: 'Reminder' })).toHaveTextContent('10 minutes before')
    expect(screen.getByRole('combobox', { name: 'Calendar' })).toHaveTextContent('Work')
    fireEvent.change(title(), { target: { value: 'Team sync' } })
    save()

    await waitFor(() => expect(createEvent).toHaveBeenCalledTimes(1))
    expect(createEvent).toHaveBeenCalledWith('acct-1', {
      calendarId: 'cal-work',
      title: 'Team sync',
      start: new Date(2026, 4, 11, 9).toISOString(),
      end: new Date(2026, 4, 11, 10).toISOString(),
      allDay: false,
      timeZone: localTimeZone(),
      location: '',
      color: null,
      notes: '',
      reminderMinutes: 10,
      repeat: null,
      attendees: [],
    })
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(calendar.eventsChanged).toHaveBeenCalled()
  })

  it('goes to the first writable calendar without a stored default', async () => {
    vi.mocked(createEvent).mockResolvedValue(event())
    renderEditor(newTimed(), {})

    fireEvent.change(title(), { target: { value: 'Lunch' } })
    save()
    await waitFor(() => expect(createEvent).toHaveBeenCalledWith('acct-1', expect.objectContaining({ calendarId: 'cal-home' })))
  })

  it('keeps the length when the start date is typed, through a half-typed year', async () => {
    vi.mocked(createEvent).mockResolvedValue(event())
    renderEditor(newTimed())

    const startDate = screen.getByLabelText('Start date')
    const endDate = screen.getByLabelText('End date')
    // A date field reports the year as it is typed: 0002, 0020, 0202, then 2026.
    for (const typed of ['0002-05-20', '0020-05-20', '0202-05-20']) {
      fireEvent.change(startDate, { target: { value: typed } })
      expect(endDate).toHaveValue('2026-05-11')
    }
    fireEvent.change(startDate, { target: { value: '2026-05-20' } })
    expect(endDate).toHaveValue('2026-05-20')

    fireEvent.change(title(), { target: { value: 'Team sync' } })
    save()
    await waitFor(() =>
      expect(createEvent).toHaveBeenCalledWith(
        'acct-1',
        expect.objectContaining({
          start: new Date(2026, 4, 20, 9).toISOString(),
          end: new Date(2026, 4, 20, 10).toISOString(),
        }),
      ),
    )
  })

  it('gives a new all-day event no reminder', async () => {
    vi.mocked(createEvent).mockResolvedValue(event())
    renderEditor({ kind: 'new', start: new Date(2026, 4, 11), end: new Date(2026, 4, 12), allDay: true })

    expect(screen.getByRole('switch', { name: 'All day' })).toBeChecked()
    expect(screen.getByRole('combobox', { name: 'Reminder' })).toHaveTextContent('None')
    expect(screen.queryByRole('combobox', { name: 'Start time' })).not.toBeInTheDocument()
    fireEvent.change(title(), { target: { value: 'Holiday' } })
    save()

    await waitFor(() =>
      expect(createEvent).toHaveBeenCalledWith(
        'acct-1',
        expect.objectContaining({ allDay: true, start: '2026-05-11', end: '2026-05-12', timeZone: null, reminderMinutes: null }),
      ),
    )
  })

  it('drops the reminder when a new event is made all-day, and brings it back when made timed again', async () => {
    vi.mocked(createEvent).mockResolvedValue(event())
    renderEditor(newTimed())
    const allDay = screen.getByRole('switch', { name: 'All day' })
    const reminder = screen.getByRole('combobox', { name: 'Reminder' })

    fireEvent.click(allDay)
    expect(reminder).toHaveTextContent('None')
    fireEvent.click(allDay)
    expect(reminder).toHaveTextContent('10 minutes before')
    fireEvent.click(allDay)
    fireEvent.change(title(), { target: { value: 'Holiday' } })
    save()

    await waitFor(() =>
      expect(createEvent).toHaveBeenCalledWith('acct-1', expect.objectContaining({ allDay: true, reminderMinutes: null })),
    )
  })

  it('asks This event or All events when saving an occurrence of a repeating event', async () => {
    const occurrence = new Date(2026, 4, 18, 9).toISOString()
    vi.mocked(updateEvent).mockResolvedValue(event())
    renderEditor({ kind: 'edit', event: event({ occurrence, repeat: { freq: 'weekly', interval: 1 } }) })

    save()
    const ask = await screen.findByRole('alertdialog', { name: 'Change repeating event' })
    expect(updateEvent).not.toHaveBeenCalled()
    fireEvent.click(within(ask).getByRole('button', { name: 'This event' }))

    await waitFor(() =>
      expect(updateEvent).toHaveBeenCalledWith('acct-1', 'ev-1', expect.objectContaining({ etag: '"a1"', title: 'Team sync' }), {
        scope: 'this',
        occurrence,
      }),
    )
  })

  it('changes every occurrence with All events', async () => {
    vi.mocked(updateEvent).mockResolvedValue(event())
    renderEditor({ kind: 'edit', event: event({ occurrence: new Date(2026, 4, 18, 9).toISOString(), repeat: { freq: 'weekly', interval: 1 } }) })

    save()
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'All events' }))
    await waitFor(() => expect(updateEvent).toHaveBeenCalledWith('acct-1', 'ev-1', expect.anything(), { scope: 'all' }))
  })

  it('asks the same before deleting an occurrence', async () => {
    const occurrence = new Date(2026, 4, 18, 9).toISOString()
    vi.mocked(deleteEvent).mockResolvedValue(undefined)
    renderEditor({ kind: 'edit', event: event({ occurrence, repeat: { freq: 'weekly', interval: 1 } }) })

    fireEvent.click(screen.getByRole('button', { name: 'Delete…' }))
    const ask = await screen.findByRole('alertdialog', { name: 'Delete repeating event' })
    fireEvent.click(within(ask).getByRole('button', { name: 'This event' }))
    await waitFor(() => expect(deleteEvent).toHaveBeenCalledWith('acct-1', 'ev-1', '"a1"', { scope: 'this', occurrence }))
  })

  describe('a copy changed elsewhere', () => {
    const newer: CalendarEvent = { ...event(), title: 'Team sync, moved', etag: '"b2"', location: 'Room 2' }

    function changedElsewhere() {
      return new ApiError({ status: 409, code: 'event_changed', message: 'changed', event: newer })
    }

    it('keeps the person’s edits until they take the newer copy', async () => {
      vi.mocked(updateEvent).mockRejectedValueOnce(changedElsewhere()).mockResolvedValueOnce(newer)
      const { onClose } = renderEditor({ kind: 'edit', event: event() })

      fireEvent.change(title(), { target: { value: 'Mine' } })
      save()

      expect(await screen.findByText('Changed elsewhere')).toBeInTheDocument()
      expect(title()).toHaveValue('Mine')
      expect(onClose).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: 'Use the newer copy' }))
      expect(title()).toHaveValue('Team sync, moved')
      expect(screen.getByRole('textbox', { name: 'Location' })).toHaveValue('Room 2')
      expect(screen.queryByText('Changed elsewhere')).not.toBeInTheDocument()

      save()
      await waitFor(() => expect(updateEvent).toHaveBeenCalledTimes(2))
      expect(vi.mocked(updateEvent).mock.calls[1][2]).toMatchObject({ etag: '"b2"', title: 'Team sync, moved' })
    })

    it('saves the person’s copy over it with Save mine', async () => {
      vi.mocked(updateEvent).mockRejectedValueOnce(changedElsewhere()).mockResolvedValueOnce(event())
      const { onClose } = renderEditor({ kind: 'edit', event: event() })

      fireEvent.change(title(), { target: { value: 'Mine' } })
      save()
      fireEvent.click(await screen.findByRole('button', { name: 'Save mine' }))

      await waitFor(() => expect(updateEvent).toHaveBeenCalledTimes(2))
      expect(vi.mocked(updateEvent).mock.calls[1][2]).toMatchObject({ etag: '"b2"', title: 'Mine' })
      await waitFor(() => expect(onClose).toHaveBeenCalled())
    })
  })
  it('shows a subscription’s event read-only, with its calendar named and only Close', () => {
    const holidays: CalendarSource = {
      ...ALICE,
      kind: 'subscription',
      id: 'sub-1',
      name: 'Holidays',
      calendars: [{ id: 'sub-1', accountId: 'sub-1', name: 'Holidays', color: 'red', readOnly: true }],
      sync: null,
    }
    const { onClose } = renderEditor(
      { kind: 'edit', event: event({ sourceId: 'sub-1', sourceKind: 'subscription', calendarId: 'sub-1', etag: '', title: 'Town fair' }) },
      {},
      [ALICE, holidays],
    )

    expect(title()).toHaveValue('Town fair')
    expect(title()).toBeDisabled()
    expect(screen.getByText('Holidays')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    // The footer's Close, not the corner button whose hidden label is also Close.
    const close = screen.getAllByRole('button', { name: 'Close' }).find((button) => button.querySelector('.sr-only') === null)
    if (close === undefined) throw new Error('no Close in the footer')
    fireEvent.click(close)
    expect(onClose).toHaveBeenCalled()
  })
})
