/** The invitation card in a message: answering a request, and when it can't be answered. */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Calendar, Invitation } from '@eigenpost/api/types'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { InvitationCard } from '@/components/calendar/invitation-card'
import { CalendarContext, type CalendarSource, type CalendarValue } from '@/context/calendar-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { answerInvitation, listEvents } from '@/lib/api'
import type { Preferences } from '@/lib/preferences'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, answerInvitation: vi.fn(), applyInvitation: vi.fn(), listEvents: vi.fn() }
})
vi.mock('@/lib/mail-cache/read-through', () => ({ rememberInvitation: vi.fn().mockResolvedValue(undefined) }))

const HOME: Calendar = { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }
const WORK: Calendar = { id: 'cal-work', accountId: 'acct-1', name: 'Work', color: 'green', readOnly: false }

const READY: CalendarSource = {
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

function invitation(overrides: Partial<Invitation> = {}): Invitation {
  return {
    method: 'request',
    uid: 'uid-1',
    title: 'Team sync',
    start: '2026-05-11T09:00:00Z',
    end: '2026-05-11T09:30:00Z',
    allDay: false,
    occurrence: null,
    organizer: { address: 'bob@example.org', name: 'Bob' },
    from: 'bob@example.org',
    status: 'needs_action',
    inCalendar: false,
    calendarId: null,
    eventId: null,
    outdated: false,
    ...overrides,
  }
}

function renderCard(received: Invitation, account: CalendarSource = READY, preferences: Preferences = {}) {
  const calendar: CalendarValue = {
    sources: [account],
    extrasLoaded: true,
    unavailable: false,
    calendarOf: () => undefined,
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
  const notify = vi.fn(() => () => {})
  render(
    <MemoryRouter>
      <NotifyContext value={notify}>
        <PreferencesContext value={prefs}>
          <CalendarContext value={calendar}>
            <InvitationCard accountId="acct-1" folder="INBOX" uid={7} invitation={received} />
          </CalendarContext>
        </PreferencesContext>
      </NotifyContext>
    </MemoryRouter>,
  )
  return { calendar, notify }
}

function answers() {
  return within(screen.getByRole('group', { name: 'Answer' }))
}

beforeEach(() => {
  vi.mocked(answerInvitation).mockReset()
  vi.mocked(listEvents).mockReset()
  vi.mocked(listEvents).mockResolvedValue([])
})

describe('InvitationCard', () => {
  it.each([
    ['Accept', 'accepted'],
    ['Maybe', 'tentative'],
    ['Decline', 'declined'],
  ] as const)('%s answers into the default calendar', async (label, answer) => {
    vi.mocked(answerInvitation).mockResolvedValue(invitation({ status: answer, inCalendar: true, eventId: 'ev-1' }))
    const { calendar } = renderCard(invitation(), READY, { 'calendarDefault:acct-1': 'cal-work' })

    expect(screen.getByText('Team sync')).toBeInTheDocument()
    fireEvent.click(answers().getByRole('button', { name: label }))

    await waitFor(() =>
      expect(answerInvitation).toHaveBeenCalledWith('acct-1', 'INBOX', 7, { answer, calendarId: 'cal-work' }),
    )
    await waitFor(() => expect(answers().getByRole('button', { name: label })).toHaveAttribute('aria-pressed', 'true'))
    expect(calendar.eventsChanged).toHaveBeenCalled()
  })

  it('answers into the first writable calendar without a stored default', async () => {
    vi.mocked(answerInvitation).mockResolvedValue(invitation({ status: 'accepted' }))
    renderCard(invitation())

    fireEvent.click(answers().getByRole('button', { name: 'Accept' }))
    await waitFor(() =>
      expect(answerInvitation).toHaveBeenCalledWith('acct-1', 'INBOX', 7, { answer: 'accepted', calendarId: 'cal-home' }),
    )
  })

  it('offers the organiser no answers to their own invitation', () => {
    renderCard(invitation({ organizer: { address: 'Alice@Example.com', name: 'Alice' }, from: 'alice@example.com' }))

    expect(screen.getByText('Team sync')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Answer' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Accept' })).not.toBeInTheDocument()
  })

  it('disables the answers of an outdated invitation with the reason', () => {
    renderCard(invitation({ outdated: true }))

    expect(screen.getByText('A newer version is in your calendar')).toBeInTheDocument()
    for (const label of ['Accept', 'Maybe', 'Decline']) {
      const button = answers().getByRole('button', { name: label })
      expect(button).toHaveAttribute('aria-disabled', 'true')
      expect(button).toHaveAttribute('aria-description', 'A newer version is in your calendar')
      fireEvent.click(button)
    }
    expect(answerInvitation).not.toHaveBeenCalled()
  })

  it('disables the answers without a calendar server', () => {
    renderCard(invitation(), { ...READY, status: 'unavailable', reason: 'no_calendar_server', calendars: [], sync: null })

    const accept = answers().getByRole('button', { name: 'Accept' })
    expect(accept).toHaveAttribute('aria-description', 'Needs a mail server with calendars')
    fireEvent.click(accept)
    expect(answerInvitation).not.toHaveBeenCalled()
  })
})
