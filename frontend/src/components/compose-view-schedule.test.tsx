import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ComposeView, type ComposeViewProps } from '@/components/compose-view'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    saveDraft: vi.fn(),
    sendMessage: vi.fn(),
    scheduleMessage: vi.fn(),
    cancelScheduled: vi.fn(),
  }
})

import { ApiError, cancelScheduled, scheduleMessage, sendMessage } from '@/lib/api'

const mockedSchedule = vi.mocked(scheduleMessage)
const mockedCancel = vi.mocked(cancelScheduled)
const mockedSend = vi.mocked(sendMessage)

const PLAIN_24H: PreferencesValue = {
  preferences: { composeFormat: 'plain', clock: '24h' },
  setPreference: () => {},
  resetLayout: () => {},
  setFolderOrder: () => {},
  setNotifyFolders: () => {},
}

const ONLINE: AppConnectionValue = {
  offline: false,
  eigenpostDown: false,
  mailDown: false,
  setEigenpostDown: () => {},
  setMailDown: () => {},
}

/** Wednesday 25 November 2026, 14:30 local. */
const NOW = new Date(2026, 10, 25, 14, 30)
const TOMORROW_MORNING = new Date(2026, 10, 26, 8)
const NO_OUTGOING_SERVER = 'No outgoing server'

function renderCompose(props: Partial<ComposeViewProps> = {}, connection: AppConnectionValue = ONLINE) {
  const onClose = vi.fn()
  const onReopenDraft = vi.fn()
  function Providers({ children }: { children: ReactNode }) {
    return (
      <AppConnectionContext value={connection}>
        <MemoryRouter initialEntries={['/']}>
          <PreferencesContext.Provider value={PLAIN_24H}>
            <NotifyProvider>{children}</NotifyProvider>
          </PreferencesContext.Provider>
        </MemoryRouter>
      </AppConnectionContext>
    )
  }
  render(
    <ComposeView
      accountId="acc"
      fromAddress="alice@example.com"
      onClose={onClose}
      onReopenDraft={onReopenDraft}
      {...props}
    />,
    { wrapper: Providers },
  )
  return { onClose, onReopenDraft, user: userEvent.setup() }
}

function fillRequiredFields() {
  fireEvent.change(screen.getByLabelText('To'), { target: { value: 'bob@example.com' } })
  fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Hello' } })
  fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'Body text' } })
}

async function scheduleTomorrow(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Schedule' }))
  await user.click(await screen.findByRole('menuitem', { name: /Tomorrow morning/ }))
}

/** The bottom message: the one notice with a Dismiss button. */
async function findBottomMessage(): Promise<HTMLElement> {
  let found: HTMLElement | undefined
  await waitFor(() => {
    found = Array.from(document.querySelectorAll<HTMLElement>('[data-slot="notice"]')).find((notice) =>
      notice.querySelector('[aria-label="Dismiss"]'),
    )
    expect(found).toBeDefined()
  })
  if (found === undefined) throw new Error('no bottom message')
  return found
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  mockedSchedule.mockReset()
  mockedCancel.mockReset()
  mockedSend.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('ComposeView scheduling', () => {
  it('schedules the message as Send carries it, with the time', async () => {
    mockedSchedule.mockResolvedValue({ uid: 12, uidValidity: 3, sendAt: TOMORROW_MORNING.toISOString(), draftRemoved: null })
    const { user, onClose } = renderCompose()
    fillRequiredFields()

    await scheduleTomorrow(user)

    await waitFor(() => expect(mockedSchedule).toHaveBeenCalledTimes(1))
    const [account, message] = mockedSchedule.mock.calls[0]
    expect(account).toBe('acc')
    expect(message).toMatchObject({
      from: 'alice@example.com',
      to: ['bob@example.com'],
      subject: 'Hello',
      textBody: 'Body text',
      sendAt: TOMORROW_MORNING,
    })
    expect(mockedSend).not.toHaveBeenCalled()
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
  })

  it('says when it goes, and Undo takes it back to Drafts and opens it again', async () => {
    mockedSchedule.mockResolvedValue({ uid: 12, uidValidity: 3, sendAt: TOMORROW_MORNING.toISOString(), draftRemoved: true })
    mockedCancel.mockResolvedValue({ draftUid: 41 })
    const { user, onReopenDraft } = renderCompose()
    fillRequiredFields()

    await scheduleTomorrow(user)

    const notice = await findBottomMessage()
    expect(notice).toHaveAttribute('data-tone', 'success')
    expect(notice).toHaveTextContent('Scheduled for Tomorrow 08:00')
    await user.click(within(notice).getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mockedCancel).toHaveBeenCalledWith('acc', 12))
    await waitFor(() => expect(onReopenDraft).toHaveBeenCalledWith({ accountId: 'acc', uid: 41 }))
  })

  it('warns when the draft it was written in stayed in Drafts', async () => {
    mockedSchedule.mockResolvedValue({ uid: 12, uidValidity: 3, sendAt: TOMORROW_MORNING.toISOString(), draftRemoved: false })
    const { user } = renderCompose()
    fillRequiredFields()

    await scheduleTomorrow(user)

    const notice = await findBottomMessage()
    expect(notice).toHaveAttribute('data-tone', 'warning')
    expect(notice).toHaveTextContent('Scheduled for Tomorrow 08:00, but the draft is still in Drafts')
  })

  it('keeps compose open when the schedule is refused, and offers no time without an outgoing server', async () => {
    mockedSchedule.mockRejectedValue(new ApiError({ status: 409, code: 'smtp_not_configured', message: 'no outgoing server' }))
    const { user, onClose } = renderCompose()
    fillRequiredFields()

    await scheduleTomorrow(user)

    const notice = await findBottomMessage()
    expect(notice).toHaveAttribute('data-tone', 'danger')
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled()

    await user.click(screen.getByRole('button', { name: 'Schedule' }))
    const tomorrow = await screen.findByRole('menuitem', { name: /Tomorrow morning/ })
    expect(tomorrow).toHaveAttribute('aria-disabled', 'true')
    expect(tomorrow).toHaveAttribute('aria-description', NO_OUTGOING_SERVER)
    await user.click(tomorrow)
    expect(mockedSchedule).toHaveBeenCalledTimes(1)
  })

  it('offers no time offline, with the reason', async () => {
    const { user } = renderCompose({}, { ...ONLINE, offline: true })
    fillRequiredFields()

    await user.click(screen.getByRole('button', { name: 'Schedule' }))
    const tomorrow = await screen.findByRole('menuitem', { name: /Tomorrow morning/ })
    expect(tomorrow).toHaveAttribute('aria-disabled', 'true')
    expect(tomorrow).toHaveAttribute('aria-description', 'Offline')
    await user.click(tomorrow)
    expect(mockedSchedule).not.toHaveBeenCalled()
  })
})
