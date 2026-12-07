/** Settings → Auto-reply. */
import { fireEvent, render as rtlRender, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AutoReplySettingsSection } from '@/components/auto-reply-settings-section'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { AccountListItem, AutoReply } from '@eigenpost/api/types'
import { ApiError } from '@/lib/api'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getAutoReply: vi.fn(), saveAutoReply: vi.fn() }
})

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { getAutoReply, saveAutoReply } from '@/lib/api'

const mockedGet = vi.mocked(getAutoReply)
const mockedSave = vi.mocked(saveAutoReply)

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }
const BOB: AccountListItem = { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' }

/** The contract's GET example. */
function available(overrides: Partial<Extract<AutoReply, { available: true }>> = {}): AutoReply {
  return {
    available: true,
    dates: true,
    on: true,
    ended: false,
    scheduled: false,
    subject: 'Away',
    body: 'Back on the 13th.',
    start: '2026-11-02',
    end: '2026-11-13',
    days: 7,
    ...overrides,
  }
}

function withAccounts(accounts: AccountListItem[]) {
  vi.mocked(useAccounts).mockReturnValue({ data: accounts, error: null, loading: false, refetch: vi.fn() })
}

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

beforeEach(() => {
  mockedGet.mockReset()
  mockedSave.mockReset()
  withAccounts([ALICE])
  vi.mocked(useSession).mockReturnValue({
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  })
})

describe('AutoReplySettingsSection', () => {
  describe('available', () => {
    it('shows the stored reply in the contract fields, with no account picker for one account', async () => {
      mockedGet.mockResolvedValueOnce(available())
      render(<AutoReplySettingsSection />)

      expect(await screen.findByRole('switch', { name: 'Auto-reply' })).toBeChecked()
      expect(mockedGet.mock.calls[0][0]).toBe('acct-1')
      expect(screen.getByText("Answers new mail while you're away.")).toBeInTheDocument()
      expect(screen.getByLabelText('Subject')).toHaveValue('Away')
      expect(screen.getByLabelText('Message')).toHaveValue('Back on the 13th.')
      expect(screen.getByLabelText('First day')).toHaveValue('2026-11-02')
      expect(screen.getByLabelText('Last day')).toHaveValue('2026-11-13')
      expect(screen.getByLabelText('Reply to each sender once every')).toHaveValue(7)
      expect(screen.getByLabelText('Reply to each sender once every')).toHaveAccessibleDescription('days')
      expect(screen.queryByLabelText('Account')).not.toBeInTheDocument()
      expect(screen.queryByText(/^Ended on/)).not.toBeInTheDocument()
    })

    it('saves what was edited, then says "Auto-reply saved" in the bottom message', async () => {
      mockedGet.mockResolvedValueOnce(available({ on: false, subject: '', body: '', start: undefined, end: undefined }))
      mockedSave.mockResolvedValueOnce(available({ subject: 'Out', body: 'Gone', start: '2026-12-01', end: undefined, days: 3 }))
      render(<AutoReplySettingsSection />)

      fireEvent.click(await screen.findByRole('switch', { name: 'Auto-reply' }))
      // Nothing to send yet: on stays local until the fields are filled in.
      expect(mockedSave).not.toHaveBeenCalled()
      expect(screen.getByRole('switch', { name: 'Auto-reply' })).toBeChecked()
      fireEvent.change(screen.getByLabelText('Subject'), { target: { value: '  Out ' } })
      fireEvent.change(screen.getByLabelText('Message'), { target: { value: 'Gone' } })
      fireEvent.change(screen.getByLabelText('First day'), { target: { value: '2026-12-01' } })
      fireEvent.change(screen.getByLabelText('Reply to each sender once every'), { target: { value: '3' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save' }))

      const notice = await screen.findByText('Auto-reply saved')
      expect(notice.closest('[data-tone]')).toHaveAttribute('data-tone', 'success')
      // No empty last day goes out: the contract's `end` is optional and validated when sent.
      expect(mockedSave).toHaveBeenCalledWith('acct-1', {
        on: true,
        subject: 'Out',
        body: 'Gone',
        start: '2026-12-01',
        days: 3,
      })
    })

    it('shows a refused save inline and keeps the typed text', async () => {
      mockedGet.mockResolvedValueOnce(available())
      mockedSave.mockRejectedValueOnce(new ApiError({ status: 400, code: 'invalid_request', message: 'Refused by the mail server' }))
      render(<AutoReplySettingsSection />)

      fireEvent.change(await screen.findByLabelText('Subject'), { target: { value: 'Typed' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('Refused by the mail server')
      expect(screen.getByLabelText('Subject')).toHaveValue('Typed')
      expect(screen.queryByText('Auto-reply saved')).not.toBeInTheDocument()
    })

    describe('the switch saves at once', () => {
      const toggle = () => screen.findByRole('switch', { name: 'Auto-reply' })

      it('off: sends what is stored, keeps what is typed, no bottom message', async () => {
        mockedGet.mockResolvedValueOnce(available())
        mockedSave.mockResolvedValueOnce(available({ on: false }))
        render(<AutoReplySettingsSection />)
        const control = await toggle()
        fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Half typed' } })

        fireEvent.click(control)

        await waitFor(() => expect(mockedSave).toHaveBeenCalledTimes(1))
        expect(mockedSave).toHaveBeenCalledWith('acct-1', {
          on: false,
          subject: 'Away',
          body: 'Back on the 13th.',
          start: '2026-11-02',
          end: '2026-11-13',
          days: 7,
        })
        await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-disabled', 'true'))
        expect(control).not.toBeChecked()
        expect(screen.getByLabelText('Subject')).toHaveValue('Half typed')
        expect(screen.queryByText('Auto-reply saved')).not.toBeInTheDocument()
      })

      it('on, with valid fields: sends the fields as shown, no bottom message', async () => {
        mockedGet.mockResolvedValueOnce(available({ on: false }))
        mockedSave.mockResolvedValueOnce(available({ subject: 'Out' }))
        render(<AutoReplySettingsSection />)
        const control = await toggle()
        fireEvent.change(screen.getByLabelText('Subject'), { target: { value: ' Out ' } })

        fireEvent.click(control)

        await waitFor(() =>
          expect(mockedSave).toHaveBeenCalledWith('acct-1', {
            on: true,
            subject: 'Out',
            body: 'Back on the 13th.',
            start: '2026-11-02',
            end: '2026-11-13',
            days: 7,
          }),
        )
        await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-disabled', 'true'))
        expect(control).toBeChecked()
        expect(screen.queryByText('Auto-reply saved')).not.toBeInTheDocument()
      })

      it.each([
        ['an empty subject', { subject: '', body: 'Gone' }],
        ['an empty message', { subject: 'Out', body: '' }],
      ])('on, with %s: stays on locally, nothing is sent, off again sends nothing', async (_name, fields) => {
        mockedGet.mockResolvedValueOnce(available({ on: false, ...fields }))
        render(<AutoReplySettingsSection />)
        const control = await toggle()

        fireEvent.click(control)
        expect(control).toBeChecked()
        expect(mockedSave).not.toHaveBeenCalled()

        fireEvent.click(control)
        expect(control).not.toBeChecked()
        expect(mockedSave).not.toHaveBeenCalled()
      })

      it('a failed save puts the switch back and shows the error', async () => {
        mockedGet.mockResolvedValueOnce(available())
        mockedSave.mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'Mail server did not respond' }))
        render(<AutoReplySettingsSection />)
        const control = await toggle()

        fireEvent.click(control)
        expect(control).not.toBeChecked()

        expect(await screen.findByRole('alert')).toHaveTextContent('Mail server did not respond')
        expect(control).toBeChecked()
      })

      it('a second click while saving is ignored', async () => {
        let finish: (value: AutoReply) => void = () => {}
        mockedGet.mockResolvedValueOnce(available())
        mockedSave.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)))
        render(<AutoReplySettingsSection />)
        const control = await toggle()

        fireEvent.click(control)
        fireEvent.click(control)
        expect(mockedSave).toHaveBeenCalledTimes(1)
        expect(control).not.toBeChecked()

        finish(available({ on: false }))
        await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-disabled', 'true'))
      })
    })

    it('Save keeps focus while it runs', async () => {
      let finish: (value: AutoReply) => void = () => {}
      mockedGet.mockResolvedValueOnce(available())
      mockedSave.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)))
      render(<AutoReplySettingsSection />)
      await screen.findByLabelText('Subject')
      const save = screen.getByRole('button', { name: 'Save' })
      save.focus()

      fireEvent.click(save)

      const saving = await screen.findByRole('button', { name: 'Saving…' })
      expect(saving).toBe(save)
      expect(saving).toHaveAttribute('aria-disabled', 'true')
      expect(saving).not.toHaveAttribute('disabled')
      expect(saving).toHaveFocus()

      finish(available())
      await screen.findByText('Auto-reply saved')
    })

    it('with several accounts, the picker reads the chosen account', async () => {
      withAccounts([ALICE, BOB])
      mockedGet.mockImplementation((accountId) =>
        Promise.resolve(available({ subject: accountId === 'acct-1' ? 'Alice away' : 'Bob away' })),
      )
      render(<AutoReplySettingsSection />)
      expect(await screen.findByLabelText('Subject')).toHaveValue('Alice away')

      await userEvent.click(screen.getByRole('combobox', { name: 'Account' }))
      await userEvent.click(await screen.findByRole('option', { name: 'bob@example.com' }))

      await waitFor(() => expect(screen.getByLabelText('Subject')).toHaveValue('Bob away'))
    })
  })

  it('unavailable: the fields are replaced by the one line', async () => {
    mockedGet.mockResolvedValueOnce({ available: false })
    render(<AutoReplySettingsSection />)

    expect(await screen.findByText("This server doesn't offer auto-reply.")).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })

  it('no dates: the date fields are hidden and none is sent', async () => {
    mockedGet.mockResolvedValueOnce(available({ dates: false, start: undefined, end: undefined }))
    mockedSave.mockResolvedValueOnce(available({ dates: false, start: undefined, end: undefined }))
    render(<AutoReplySettingsSection />)

    await screen.findByLabelText('Subject')
    expect(screen.queryByLabelText('First day')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Last day')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(mockedSave).toHaveBeenCalledTimes(1))
    expect(mockedSave.mock.calls[0][1]).toEqual({ on: true, subject: 'Away', body: 'Back on the 13th.', days: 7 })
    await screen.findByText('Auto-reply saved')
  })

  it('ended: an inline line under the switch names the last day', async () => {
    mockedGet.mockResolvedValueOnce(available({ ended: true, end: '2026-10-13', start: undefined }))
    render(<AutoReplySettingsSection />)

    expect(await screen.findByText(`Ended on ${formatCalendarDay('2026-10-13')}`)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Auto-reply' })).toBeChecked()
    expect(screen.getByRole('switch', { name: 'Auto-reply' })).toHaveAccessibleDescription(
      `Ended on ${formatCalendarDay('2026-10-13')}`,
    )
  })

  it('off, with a past last day: no Ended line', async () => {
    mockedGet.mockResolvedValueOnce(available({ on: false, ended: false, end: '2026-10-13', start: undefined }))
    render(<AutoReplySettingsSection />)

    await screen.findByLabelText('Subject')
    expect(screen.queryByText(/^Ended on/)).not.toBeInTheDocument()
  })

  it('a failed load shows the error and no form', async () => {
    mockedGet.mockRejectedValueOnce(new ApiError({ status: 502, code: 'imap_unavailable', message: 'Mail server did not respond' }))
    render(<AutoReplySettingsSection />)

    expect(await screen.findByRole('alert')).toHaveTextContent('Mail server did not respond')
    expect(screen.queryByLabelText('Subject')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })
})
