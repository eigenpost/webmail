/** Settings → Calendar: each account's calendars, their actions, and phone setup. */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Calendar } from '@eigenpost/api/types'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { CalendarSettingsSection } from '@/components/calendar-settings-section'
import { CalendarContext, type CalendarSource, type CalendarValue } from '@/context/calendar-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import {
  ApiError,
  calendarExportUrl,
  createCalendar,
  deleteCalendar,
  downloadAuthorizedFile,
  importCalendar,
  requestCalendarAccess,
  requestPhoneLink,
  updateCalendar,
} from '@/lib/api'
import type { Preferences } from '@/lib/preferences'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    createCalendar: vi.fn(),
    updateCalendar: vi.fn(),
    deleteCalendar: vi.fn(),
    requestPhoneLink: vi.fn(),
    requestCalendarAccess: vi.fn(),
    importCalendar: vi.fn(),
    downloadAuthorizedFile: vi.fn(),
  }
})

const HOME: Calendar = { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }
const WORK: Calendar = { id: 'cal-work', accountId: 'acct-1', name: 'Work', color: 'green', readOnly: false }
const HOLIDAYS: Calendar = { id: 'cal-hol', accountId: 'acct-1', name: 'Holidays', color: 'red', readOnly: true }
const ONLY: Calendar = { id: 'cal-only', accountId: 'acct-3', name: 'Calendar', color: null, readOnly: false }

/** A mail account as the calendar provider lists it. */
function mailAccount(fields: Pick<CalendarSource, 'id' | 'name' | 'status' | 'calendars' | 'sync'> & Partial<CalendarSource>): CalendarSource {
  return { kind: 'account', reason: null, phoneSetup: false, managed: null, link: null, subscription: null, ...fields }
}

const ALICE = mailAccount({
  id: 'acct-1',
  name: 'alice@example.com',
  status: 'ready',
  calendars: [HOME, WORK, HOLIDAYS],
  sync: { url: 'https://mail.example.com/dav/cal/', username: 'alice@example.com' },
  phoneSetup: true,
})
const BOB = mailAccount({ id: 'acct-2', name: 'bob@example.org', status: 'unavailable', reason: 'no_calendar_server', calendars: [], sync: null })
const CAROL = mailAccount({
  id: 'acct-3',
  name: 'carol@example.net',
  status: 'ready',
  calendars: [ONLY],
  sync: { url: 'https://dav.example.net/', username: 'carol' },
})
// Google's calendars reach a phone through Google itself, so the server offers no phone setup.
const GOOGLE = mailAccount({
  id: 'acct-4',
  name: 'alice@gmail.example.com',
  status: 'ready',
  calendars: [{ id: 'cal-primary', accountId: 'acct-4', name: 'alice', color: null, readOnly: false }],
  sync: { url: 'https://apidata.example.com/caldav/v2/', username: 'alice@gmail.example.com' },
  managed: 'google',
})
const GOOGLE_NO_ACCESS = mailAccount({
  id: 'acct-5',
  name: 'bob@gmail.example.com',
  status: 'unavailable',
  reason: 'calendar_access_needed',
  calendars: [],
  sync: null,
})
const MICROSOFT = mailAccount({
  id: 'acct-6',
  name: 'bob@outlook.example.com',
  status: 'unavailable',
  reason: 'provider_unsupported',
  calendars: [],
  sync: null,
})

function renderSection(sources: CalendarSource[], preferences: Preferences = {}) {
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
  // The section reads the query Google's consent comes back with.
  render(
    <MemoryRouter>
      <NotifyProvider>
        <PreferencesContext value={prefs}>
          <CalendarContext value={calendar}>
            <CalendarSettingsSection />
          </CalendarContext>
        </PreferencesContext>
      </NotifyProvider>
    </MemoryRouter>,
  )
  return { calendar, prefs }
}

function account(address: string) {
  return within(screen.getByRole('region', { name: address }))
}

function row(name: string) {
  const row = screen.getByRole('switch', { name: `Show ${name}` }).closest('li')
  if (row === null) throw new Error(`no row for ${name}`)
  return row
}

async function openMenu(name: string) {
  fireEvent.click(screen.getByRole('button', { name: `More actions for ${name}` }))
  return screen.findByRole('menu')
}

async function pick(name: string, item: string) {
  const menu = await openMenu(name)
  fireEvent.click(within(menu).getByRole('menuitem', { name: item }))
}

function menuItem(menu: HTMLElement, label: string) {
  const item = within(menu)
    .getAllByRole('menuitem')
    .find((entry) => entry.textContent?.startsWith(label))
  if (item === undefined) throw new Error(`no menu item ${label}`)
  return item
}

function isOff(element: HTMLElement): boolean {
  return element.hasAttribute('disabled') || element.hasAttribute('data-disabled') || element.getAttribute('aria-disabled') === 'true'
}

const SETUP = 'https://mail.example.com/calendar-setup/token-1'

beforeEach(() => {
  vi.mocked(createCalendar).mockReset()
  vi.mocked(updateCalendar).mockReset()
  vi.mocked(deleteCalendar).mockReset()
  vi.mocked(requestPhoneLink).mockReset()
  vi.mocked(requestCalendarAccess).mockReset()
  vi.mocked(importCalendar).mockReset()
  vi.mocked(downloadAuthorizedFile).mockReset()
  vi.mocked(requestPhoneLink).mockResolvedValue({ url: SETUP, expiresAt: new Date(Date.now() + 15 * 60_000).toISOString() })
})

afterEach(() => {
  Reflect.deleteProperty(navigator, 'clipboard')
  vi.unstubAllGlobals()
})

describe('CalendarSettingsSection', () => {
  it('marks the default and the read-only calendars, and shows the hidden one switched off', () => {
    renderSection([ALICE], { 'calendarDefault:acct-1': 'cal-work', 'calendarHidden:acct-1': ['cal-home'] })

    expect(within(row('Work')).getByText('Default')).toBeInTheDocument()
    expect(within(row('Home')).queryByText('Default')).not.toBeInTheDocument()
    expect(within(row('Holidays')).getByText('Read-only')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Show Home' })).not.toBeChecked()
    expect(screen.getByRole('switch', { name: 'Show Work' })).toBeChecked()
  })

  it('takes the first writable calendar as the default without a stored one', () => {
    renderSection([ALICE])

    expect(within(row('Home')).getByText('Default')).toBeInTheDocument()
    expect(within(row('Work')).queryByText('Default')).not.toBeInTheDocument()
  })

  it('hides and shows a calendar through the preference', () => {
    const { prefs } = renderSection([ALICE], { 'calendarHidden:acct-1': ['cal-home'] })

    fireEvent.click(screen.getByRole('switch', { name: 'Show Work' }))
    expect(prefs.setPreference).toHaveBeenLastCalledWith('calendarHidden:acct-1', ['cal-home', 'cal-work'])
    fireEvent.click(screen.getByRole('switch', { name: 'Show Home' }))
    expect(prefs.setPreference).toHaveBeenLastCalledWith('calendarHidden:acct-1', null)
  })

  it('disables a read-only calendar’s actions with the reason, but not its switch or Export', async () => {
    renderSection([ALICE])

    const menu = await openMenu('Holidays')
    for (const label of ['Rename…', 'Colour…', 'Make default', 'Import…', 'Delete…']) {
      const item = menuItem(menu, label)
      expect(isOff(item)).toBe(true)
      expect(item).toHaveAttribute('aria-description', 'Read-only')
    }
    expect(isOff(menuItem(menu, 'Export'))).toBe(false)
    expect(screen.getByRole('switch', { name: 'Show Holidays' })).not.toBeDisabled()
  })

  it('keeps the account’s last writable calendar', async () => {
    renderSection([CAROL])

    const menu = await openMenu('Calendar')
    const remove = menuItem(menu, 'Delete…')
    expect(isOff(remove)).toBe(true)
    expect(remove).toHaveAttribute('aria-description', 'An account keeps at least one calendar')
    expect(isOff(menuItem(menu, 'Rename…'))).toBe(false)
  })

  it('makes a calendar the default', async () => {
    const { prefs } = renderSection([ALICE])

    await pick('Work', 'Make default')
    expect(prefs.setPreference).toHaveBeenCalledWith('calendarDefault:acct-1', 'cal-work')
  })

  it('adds a calendar, blue unless another colour is chosen', async () => {
    const added: Calendar = { id: 'cal-new', accountId: 'acct-1', name: 'Sport', color: 'teal', readOnly: false }
    vi.mocked(createCalendar).mockResolvedValue(added)
    const { calendar } = renderSection([ALICE])

    fireEvent.click(account('alice@example.com').getByRole('button', { name: 'Add calendar…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add calendar' })
    expect(within(dialog).getByRole('radio', { name: 'Blue' })).toBeChecked()
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: '  Sport ' } })
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Teal' }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(createCalendar).toHaveBeenCalledWith('acct-1', { name: 'Sport', color: 'teal' }))
    await waitFor(() => expect(calendar.updateCalendars).toHaveBeenCalledTimes(1))
    const change = vi.mocked(calendar.updateCalendars).mock.calls[0]
    expect(change[0]).toBe('acct-1')
    expect(change[1]([HOME])).toEqual([HOME, added])
  })

  it('sends only the name when only renamed, keeping a calendar without colour without one', async () => {
    vi.mocked(updateCalendar).mockResolvedValue({ ...HOME, name: 'Family' })
    renderSection([ALICE])

    await pick('Home', 'Rename…')
    const dialog = await screen.findByRole('dialog', { name: 'Edit calendar' })
    expect(within(dialog).getByLabelText('Name')).toHaveValue('Home')
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Family' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateCalendar).toHaveBeenCalledWith('acct-1', 'cal-home', { name: 'Family' }))
  })

  it('sends only the colour when only recoloured', async () => {
    vi.mocked(updateCalendar).mockResolvedValue({ ...WORK, color: 'purple' })
    renderSection([ALICE])

    await pick('Work', 'Colour…')
    const dialog = await screen.findByRole('dialog', { name: 'Edit calendar' })
    expect(within(dialog).getByRole('radio', { name: 'Green' })).toBeChecked()
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Purple' }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateCalendar).toHaveBeenCalledWith('acct-1', 'cal-work', { color: 'purple' }))
  })

  it('asks nothing of the server when nothing changed', async () => {
    const { calendar } = renderSection([ALICE])

    await pick('Work', 'Rename…')
    const dialog = await screen.findByRole('dialog', { name: 'Edit calendar' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(updateCalendar).not.toHaveBeenCalled()
    expect(calendar.updateCalendars).toHaveBeenCalledTimes(1)
  })

  it('asks before deleting, then clears the calendar from the default and the hidden ones', async () => {
    vi.mocked(deleteCalendar).mockResolvedValue(undefined)
    const { calendar, prefs } = renderSection([ALICE], {
      'calendarDefault:acct-1': 'cal-work',
      'calendarHidden:acct-1': ['cal-work', 'cal-hol'],
    })

    await pick('Work', 'Delete…')
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete “Work” and its events?' })
    expect(deleteCalendar).not.toHaveBeenCalled()
    fireEvent.click(within(confirm).getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(deleteCalendar).toHaveBeenCalledWith('acct-1', 'cal-work'))
    await waitFor(() => expect(calendar.eventsChanged).toHaveBeenCalled())
    expect(prefs.setPreference).toHaveBeenCalledWith('calendarDefault:acct-1', null)
    expect(prefs.setPreference).toHaveBeenCalledWith('calendarHidden:acct-1', ['cal-hol'])
    const change = vi.mocked(calendar.updateCalendars).mock.calls[0]
    expect(change[1]([HOME, WORK])).toEqual([HOME])
  })

  it('deletes nothing when the confirmation is cancelled', async () => {
    renderSection([ALICE])

    await pick('Work', 'Delete…')
    const confirm = await screen.findByRole('alertdialog')
    fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(deleteCalendar).not.toHaveBeenCalled()
  })

  it('says so when the server keeps the calendar, and changes nothing', async () => {
    vi.mocked(deleteCalendar).mockRejectedValue(new ApiError({ status: 409, code: 'calendar_kept', message: 'kept' }))
    const { calendar, prefs } = renderSection([ALICE], { 'calendarDefault:acct-1': 'cal-work' })

    await pick('Work', 'Delete…')
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))

    expect(await screen.findByText('The mail server keeps this calendar')).toBeInTheDocument()
    expect(calendar.updateCalendars).not.toHaveBeenCalled()
    expect(prefs.setPreference).not.toHaveBeenCalled()
  })

  it('shows the setup link as a QR code once it arrives', async () => {
    renderSection([ALICE])

    const block = account('alice@example.com')
    expect(block.getByText('Phone')).toBeInTheDocument()
    expect(await block.findByRole('img', { name: "Scan with your phone's camera" })).toBeInTheDocument()
    expect(requestPhoneLink).toHaveBeenCalledWith('acct-1')
  })

  it('asks for a fresh link on Download and goes to it', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { ...window.location, assign })
    renderSection([ALICE])

    const block = account('alice@example.com')
    await block.findByRole('img', { name: "Scan with your phone's camera" })
    const fresh = 'https://mail.example.com/calendar-setup/token-2'
    vi.mocked(requestPhoneLink).mockResolvedValueOnce({ url: fresh, expiresAt: new Date(Date.now() + 15 * 60_000).toISOString() })
    fireEvent.click(block.getByRole('button', { name: 'Download' }))

    await waitFor(() => expect(assign).toHaveBeenCalledWith(fresh))
    expect(requestPhoneLink).toHaveBeenCalledTimes(2)
  })

  it('keeps manual setup closed, and opened shows the address and user name to copy, and the steps', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    renderSection([ALICE])

    const block = account('alice@example.com')
    expect(block.queryByText('https://mail.example.com/dav/cal/')).not.toBeInTheDocument()
    expect(block.queryByRole('button', { name: 'Copy address' })).not.toBeInTheDocument()

    fireEvent.click(block.getByRole('button', { name: 'Set up manually' }))
    expect(block.getByText('https://mail.example.com/dav/cal/').tagName).not.toBe('INPUT')
    expect(block.getByText('alice@example.com', { selector: 'span' })).toBeInTheDocument()
    expect(block.getByText('Your mail password')).toBeInTheDocument()
    expect(block.getByText(/^Android: install DAVx5/)).toBeInTheDocument()
    expect(block.queryByRole('textbox')).not.toBeInTheDocument()

    fireEvent.click(block.getByRole('button', { name: 'Copy address' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('https://mail.example.com/dav/cal/'))
    fireEvent.click(block.getByRole('button', { name: 'Copy user name' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('alice@example.com'))
  })

  it('shows an account without a calendar server disabled with the reason', () => {
    renderSection([ALICE, BOB])

    const block = account('bob@example.org')
    expect(block.getByText('Needs a mail server with calendars')).toBeInTheDocument()
    const add = block.getByRole('button', { name: 'Add calendar…' })
    expect(add).toHaveAttribute('aria-disabled', 'true')
    expect(add).toHaveAttribute('aria-description', 'Needs a mail server with calendars')
    fireEvent.click(add)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(block.queryByText('Phone')).not.toBeInTheDocument()
    expect(block.queryByRole('switch')).not.toBeInTheDocument()
  })
  it('offers no phone setup for a Google account, whose calendars Google keeps', () => {
    renderSection([GOOGLE])

    const block = account('alice@gmail.example.com')
    expect(block.getByRole('switch', { name: 'Show alice' })).toBeInTheDocument()
    expect(block.queryByText('Phone')).not.toBeInTheDocument()
    expect(block.queryByRole('button', { name: 'Set up manually' })).not.toBeInTheDocument()
    expect(requestPhoneLink).not.toHaveBeenCalled()
  })

  it('sends a Google account without calendar access to Google to allow it', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { ...window.location, assign })
    const consent = 'https://accounts.example.com/consent?state=s1'
    vi.mocked(requestCalendarAccess).mockResolvedValue(consent)
    renderSection([GOOGLE_NO_ACCESS])

    const block = account('bob@gmail.example.com')
    expect(block.queryByRole('switch')).not.toBeInTheDocument()
    fireEvent.click(block.getByRole('button', { name: 'Allow calendar access' }))

    await waitFor(() => expect(assign).toHaveBeenCalledWith(consent))
    expect(requestCalendarAccess).toHaveBeenCalledWith('acct-5')
  })

  it('shows a Microsoft account’s calendars disabled with the reason', () => {
    renderSection([MICROSOFT])

    const block = account('bob@outlook.example.com')
    const reason = 'Microsoft calendars aren\'t supported yet'
    expect(block.getByText(reason)).toBeInTheDocument()
    const add = block.getByRole('button', { name: 'Add calendar…' })
    expect(add).toHaveAttribute('aria-disabled', 'true')
    expect(add).toHaveAttribute('aria-description', reason)
    expect(block.queryByText('Phone')).not.toBeInTheDocument()
  })

  it('imports a file into the chosen calendar and says how many went in', async () => {
    vi.mocked(importCalendar).mockResolvedValue({ added: 2, updated: 1, failed: [] })
    const { calendar } = renderSection([ALICE])

    await pick('Work', 'Import…')
    const input = document.querySelector<HTMLInputElement>('input[type="file"]')
    if (input === null) throw new Error('no file input')
    const file = new File(['BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n'], 'events.ics', { type: 'text/calendar' })
    fireEvent.change(input, { target: { files: [file] } })

    await waitFor(() => expect(importCalendar).toHaveBeenCalledWith('acct-1', 'cal-work', file))
    expect(await screen.findByText('3 events imported')).toBeInTheDocument()
    expect(calendar.eventsChanged).toHaveBeenCalled()
  })

  it('lists the events an import left out, with how many went in', async () => {
    vi.mocked(importCalendar).mockResolvedValue({
      added: 1,
      updated: 1,
      failed: [{ uid: 'task-1@example.com', title: 'Buy milk', reason: 'not_an_event' }],
    })
    renderSection([ALICE])

    await pick('Home', 'Import…')
    const input = document.querySelector<HTMLInputElement>('input[type="file"]')
    if (input === null) throw new Error('no file input')
    fireEvent.change(input, { target: { files: [new File(['x'], 'mixed.ics', { type: 'text/calendar' })] } })

    const dialog = await screen.findByRole('dialog', { name: 'Imported 2 of 3' })
    expect(within(dialog).getByText('Buy milk')).toBeInTheDocument()
    expect(within(dialog).getByText('Not an event')).toBeInTheDocument()
  })

  it('downloads a calendar’s export, a read-only one too', async () => {
    vi.mocked(downloadAuthorizedFile).mockResolvedValue(undefined)
    renderSection([ALICE])

    await pick('Holidays', 'Export')

    await waitFor(() =>
      expect(downloadAuthorizedFile).toHaveBeenCalledWith(calendarExportUrl('acct-1', 'cal-hol'), 'Holidays.ics'),
    )
  })
})
