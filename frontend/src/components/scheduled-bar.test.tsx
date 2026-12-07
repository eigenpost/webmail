import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { ScheduledBar, type ScheduledBarProps } from '@/components/scheduled-bar'
import type { ComposeInitialValues } from '@/components/compose-view'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { ScheduledFailure, ScheduledItem } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listScheduled: vi.fn(), sendScheduledNow: vi.fn(), cancelScheduled: vi.fn() }
})

vi.mock('@/lib/scheduled-draft', () => ({ loadCancelledDraft: vi.fn() }))

import { cancelScheduled, listScheduled, sendScheduledNow, throwApiError } from '@/lib/api'
import { loadCancelledDraft } from '@/lib/scheduled-draft'

const mockedList = vi.mocked(listScheduled)
const mockedSendNow = vi.mocked(sendScheduledNow)
const mockedCancel = vi.mocked(cancelScheduled)
const mockedLoadDraft = vi.mocked(loadCancelledDraft)

const TWENTY_FOUR_HOUR: PreferencesValue = {
  preferences: { clock: '24h' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

/** Wednesday 25 November 2026, 14:30 local. */
const NOW = new Date(2026, 10, 25, 14, 30)
const TOMORROW_MORNING = new Date(2026, 10, 26, 8).toISOString()

function item(overrides: Partial<ScheduledItem> = {}): ScheduledItem {
  return { uid: 12, uidValidity: 3, sendAt: TOMORROW_MORNING, state: 'waiting', failure: null, ...overrides }
}

function serve(...items: ScheduledItem[]) {
  mockedList.mockResolvedValue({ folder: 'Scheduled', items })
}

/** The answer the server gives while it is sending the message. In English its own message is shown. */
async function busyError(): Promise<unknown> {
  const response = new Response(JSON.stringify({ error: 'schedule_busy', message: "It's being sent now" }), {
    status: 409,
    headers: { 'Content-Type': 'application/json' },
  })
  return throwApiError(response).catch((err: unknown) => err)
}

function renderBar(props: Partial<ScheduledBarProps> = {}, connection?: AppConnectionValue) {
  const callbacks = { onEdit: vi.fn(), onLeft: vi.fn(), onFoldersChanged: vi.fn() }
  const bar = (
    <PreferencesContext.Provider value={TWENTY_FOUR_HOUR}>
      <NotifyProvider>
        <ScheduledBar accountId="acc" folder="Scheduled" uid={12} uidValidity={3} folders={null} {...callbacks} {...props} />
      </NotifyProvider>
    </PreferencesContext.Provider>
  )
  const utils = render(connection ? <AppConnectionContext value={connection}>{bar}</AppConnectionContext> : bar)
  return { ...callbacks, ...utils, user: userEvent.setup() }
}

/** The bar: the one notice with Send now in it. */
async function findBar() {
  const sendNow = await screen.findByRole('button', { name: 'Send now' })
  const bar = sendNow.closest('[data-slot="notice"]')
  if (!(bar instanceof HTMLElement)) throw new Error('no scheduled bar')
  return bar
}

/** The bottom message: a notice with a Dismiss button. */
async function findBottomMessage(text: string) {
  await waitFor(() => {
    const found = Array.from(document.querySelectorAll('[data-slot="notice"]')).some(
      (notice) => notice.querySelector('[aria-label="Dismiss"]') && notice.textContent === text,
    )
    expect(found).toBe(true)
  })
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  mockedList.mockReset()
  mockedSendNow.mockReset()
  mockedCancel.mockReset()
  mockedLoadDraft.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('ScheduledBar', () => {
  it('says when it sends', async () => {
    serve(item())
    renderBar()
    const bar = await findBar()
    expect(bar).toHaveAttribute('data-tone', 'neutral')
    expect(bar).toHaveTextContent('Sends Tomorrow 08:00')
    expect(mockedList).toHaveBeenCalledWith('acc', undefined, expect.any(AbortSignal))
  })

  it.each<[ScheduledFailure, string]>([
    ['rejected', 'Not sent: The mail server refused it'],
    ['auth', 'Not sent: Sign in again to send it'],
    ['unreachable', "Not sent: The mail server couldn't be reached"],
    ['uncertain', 'Not sent: May have been sent; check Sent'],
  ])('says why it was not sent: %s', async (failure, text) => {
    serve(item({ state: 'failed', failure }))
    renderBar()
    const bar = await findBar()
    expect(bar).toHaveAttribute('data-tone', 'danger')
    expect(bar).toHaveTextContent(text)
    expect(bar).not.toHaveTextContent('Sends')
  })

  it('says Not sent when no reason is known', async () => {
    serve(item({ state: 'failed', failure: null }))
    renderBar()
    const bar = await findBar()
    expect(within(bar).getByText('Not sent')).toBeInTheDocument()
    expect(bar).not.toHaveTextContent('Not sent:')
  })

  it('turns its actions off while it is being sent', async () => {
    serve(item({ state: 'sending' }))
    renderBar()
    const bar = await findBar()
    expect(bar).toHaveTextContent('Sending…')
    for (const name of ['Send now', 'Edit', 'Cancel schedule']) {
      expect(screen.getByRole('button', { name })).toBeDisabled()
    }
  })

  it('reads as sending once its time has passed, its actions still on', async () => {
    serve(item({ sendAt: new Date(NOW.getTime() - 60_000).toISOString() }))
    renderBar()
    const bar = await findBar()
    expect(bar).toHaveTextContent('Sending…')
    expect(bar).not.toHaveTextContent('Sends')
    for (const name of ['Send now', 'Edit', 'Cancel schedule']) {
      expect(screen.getByRole('button', { name })).toBeEnabled()
    }
  })

  it('turns to sending when its time comes, without a reload', async () => {
    serve(item({ sendAt: new Date(NOW.getTime() + 60_000).toISOString() }))
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    vi.setSystemTime(NOW)
    renderBar()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    const bar = screen.getByRole('button', { name: 'Send now' }).closest('[data-slot="notice"]')
    expect(bar).toHaveTextContent('Sends Today 14:31')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(bar).toHaveTextContent('Sending…')
    expect(mockedList).toHaveBeenCalledTimes(1)
  })

  it('shows nothing for a message the schedule does not have', async () => {
    serve(item({ uid: 99 }))
    const { container } = renderBar()
    await waitFor(() => expect(mockedList).toHaveBeenCalled())
    await act(async () => {
      await mockedList.mock.results[0].value
    })
    expect(container).toBeEmptyDOMElement()
  })

  it('shows nothing for a message from before the folder was renumbered', async () => {
    serve(item({ uidValidity: 2 }))
    const { container } = renderBar()
    await waitFor(() => expect(mockedList).toHaveBeenCalled())
    await act(async () => {
      await mockedList.mock.results[0].value
    })
    expect(container).toBeEmptyDOMElement()
  })

  it('Send now hands it to the server and reads the schedule again', async () => {
    serve(item())
    mockedSendNow.mockResolvedValue(undefined)
    const { user, onFoldersChanged, onLeft } = renderBar()
    await findBar()
    expect(mockedList).toHaveBeenCalledTimes(1)

    await user.click(screen.getByRole('button', { name: 'Send now' }))

    expect(mockedSendNow).toHaveBeenCalledWith('acc', 12)
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(2))
    expect(onFoldersChanged).toHaveBeenCalledTimes(1)
    expect(onLeft).not.toHaveBeenCalled()
    expect(mockedCancel).not.toHaveBeenCalled()
  })

  it('Edit takes it out of the schedule and opens the draft', async () => {
    serve(item())
    mockedCancel.mockResolvedValue({ draftUid: 41 })
    const values: ComposeInitialValues = { to: 'bob@example.com', subject: 'Hello', body: 'Hi' }
    mockedLoadDraft.mockResolvedValue(values)
    const { user, onEdit, onLeft, onFoldersChanged } = renderBar()
    await findBar()

    await user.click(screen.getByRole('button', { name: 'Edit' }))

    expect(mockedCancel).toHaveBeenCalledWith('acc', 12)
    await waitFor(() => expect(onEdit).toHaveBeenCalledWith(values))
    expect(mockedLoadDraft).toHaveBeenCalledWith('acc', 41, null)
    expect(onLeft).toHaveBeenCalledTimes(1)
    expect(onFoldersChanged).toHaveBeenCalledTimes(1)
    expect(mockedSendNow).not.toHaveBeenCalled()
  })

  it('Edit says so when the draft would not open, though it left the schedule', async () => {
    serve(item())
    mockedCancel.mockResolvedValue({ draftUid: 41 })
    mockedLoadDraft.mockRejectedValue(new Error('gone'))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { user, onEdit, onLeft } = renderBar()
    await findBar()

    await user.click(screen.getByRole('button', { name: 'Edit' }))

    await waitFor(() => expect(onLeft).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(warn).toHaveBeenCalled())
    expect(onEdit).not.toHaveBeenCalled()
    warn.mockRestore()
  })

  it('Cancel schedule moves it to Drafts', async () => {
    serve(item())
    mockedCancel.mockResolvedValue({ draftUid: 41 })
    const { user, onEdit, onLeft, onFoldersChanged } = renderBar()
    await findBar()

    await user.click(screen.getByRole('button', { name: 'Cancel schedule' }))

    expect(mockedCancel).toHaveBeenCalledWith('acc', 12)
    await findBottomMessage('Moved to Drafts')
    expect(onLeft).toHaveBeenCalledTimes(1)
    expect(onFoldersChanged).toHaveBeenCalledTimes(1)
    expect(onEdit).not.toHaveBeenCalled()
    expect(mockedLoadDraft).not.toHaveBeenCalled()
  })

  it.each([
    ['Send now', mockedSendNow],
    ['Cancel schedule', mockedCancel],
    ['Edit', mockedCancel],
  ] as const)('%s while it is being sent says so and reads the schedule again', async (name, mocked) => {
    serve(item())
    mocked.mockRejectedValue(await busyError())
    const { user, onLeft, onEdit } = renderBar()
    await findBar()

    await user.click(screen.getByRole('button', { name }))

    await findBottomMessage("It's being sent now")
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(2))
    expect(onLeft).not.toHaveBeenCalled()
    expect(onEdit).not.toHaveBeenCalled()
  })

  it('keeps its actions in view offline, unavailable', async () => {
    serve(item())
    const online: AppConnectionValue = {
      offline: false,
      eigenpostDown: false,
      mailDown: false,
      setEigenpostDown: () => {},
      setMailDown: () => {},
    }
    const { user, rerender } = renderBar({}, online)
    await findBar()

    const props = { onEdit: vi.fn(), onLeft: vi.fn(), onFoldersChanged: vi.fn() }
    rerender(
      <AppConnectionContext value={{ ...online, offline: true }}>
        <PreferencesContext.Provider value={TWENTY_FOUR_HOUR}>
          <NotifyProvider>
            <ScheduledBar accountId="acc" folder="Scheduled" uid={12} uidValidity={3} folders={null} {...props} />
          </NotifyProvider>
        </PreferencesContext.Provider>
      </AppConnectionContext>,
    )

    for (const name of ['Send now', 'Edit', 'Cancel schedule']) {
      const button = screen.getByRole('button', { name })
      expect(button).toHaveAttribute('aria-disabled', 'true')
      expect(button).toHaveAttribute('aria-description', 'Offline')
      await user.click(button)
    }
    expect(mockedSendNow).not.toHaveBeenCalled()
    expect(mockedCancel).not.toHaveBeenCalled()
  })
})
