/**
 * The mail screen's auto-reply line. Dismissals live
 * in a module-level Set for the life of the page, so every case uses its own account id.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AutoReplyNotice } from '@/components/auto-reply-notice'
import type { AutoReply } from '@eigenpost/api/types'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getAutoReply: vi.fn(), saveAutoReply: vi.fn() }
})

import { getAutoReply, saveAutoReply } from '@/lib/api'

const mockedGet = vi.mocked(getAutoReply)

function reply(overrides: Partial<Extract<AutoReply, { available: true }>> = {}): AutoReply {
  return {
    available: true,
    dates: true,
    on: true,
    ended: false,
    scheduled: false,
    subject: 'Away',
    body: 'Back soon.',
    days: 7,
    ...overrides,
  }
}

function Where() {
  return <span data-testid="location">{useLocation().pathname}</span>
}

function renderNotice(accountId: string, onDismissed = vi.fn()) {
  return render(
    <MemoryRouter initialEntries={['/mail/acct/INBOX']}>
      <AutoReplyNotice accountId={accountId} onDismissed={onDismissed} />
      <Where />
    </MemoryRouter>,
  )
}

/** Lets the auto-reply request settle, for a case where nothing should appear. */
async function settled() {
  await waitFor(() => expect(mockedGet).toHaveBeenCalled())
  await act(async () => {})
}

beforeEach(() => {
  mockedGet.mockReset()
  vi.mocked(saveAutoReply).mockReset()
})

describe('AutoReplyNotice', () => {
  it('reads "Auto-reply on" with Settings and Dismiss while on', async () => {
    mockedGet.mockResolvedValue(reply())
    renderNotice('acct-on')

    expect(await screen.findByText('Auto-reply on')).toBeInTheDocument()
    expect(mockedGet.mock.calls[0][0]).toBe('acct-on')
    expect(screen.getByRole('button', { name: 'Auto-reply settings' })).toHaveTextContent(/^Settings$/)
    expect(screen.getByRole('button', { name: 'Dismiss auto-reply line' })).toHaveTextContent(/^Dismiss$/)
    // A standing line, not an announcement.
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('reads "Auto-reply from <date>" while scheduled', async () => {
    mockedGet.mockResolvedValue(reply({ scheduled: true, start: '2026-12-01' }))
    renderNotice('acct-scheduled')

    expect(await screen.findByText(`Auto-reply from ${formatCalendarDay('2026-12-01')}`)).toBeInTheDocument()
    expect(screen.queryByText('Auto-reply on')).not.toBeInTheDocument()
  })

  it.each<[string, AutoReply]>([
    ['off', reply({ on: false })],
    ['ended', reply({ ended: true, end: '2026-10-13' })],
    ['unavailable', { available: false }],
  ])('shows nothing when %s', async (name, value) => {
    mockedGet.mockResolvedValue(value)
    renderNotice(`acct-${name}`)

    await settled()
    expect(screen.queryByText(/Auto-reply/)).not.toBeInTheDocument()
  })

  it('shows nothing when the request fails', async () => {
    mockedGet.mockRejectedValue(new Error('offline'))
    renderNotice('acct-failed')

    await settled()
    expect(screen.queryByText(/Auto-reply/)).not.toBeInTheDocument()
  })

  it("Settings goes to the account's own Auto-reply page", async () => {
    mockedGet.mockResolvedValue(reply())
    renderNotice('acct-settings')

    fireEvent.click(await screen.findByRole('button', { name: 'Auto-reply settings' }))

    expect(screen.getByTestId('location')).toHaveTextContent(/^\/settings\/accounts\/acct-settings\/auto-reply$/)
  })

  it('Dismiss hides the line, hands focus on, keeps the auto-reply running, and it stays hidden after a remount', async () => {
    mockedGet.mockResolvedValue(reply())
    const onDismissed = vi.fn()
    const { unmount } = renderNotice('acct-dismissed', onDismissed)

    fireEvent.click(await screen.findByRole('button', { name: 'Dismiss auto-reply line' }))

    expect(screen.queryByText('Auto-reply on')).not.toBeInTheDocument()
    expect(onDismissed).toHaveBeenCalledTimes(1)
    expect(saveAutoReply).not.toHaveBeenCalled()

    unmount()
    mockedGet.mockClear()
    renderNotice('acct-dismissed')

    await settled()
    expect(screen.queryByText('Auto-reply on')).not.toBeInTheDocument()
  })

  it('Dismiss is per account', async () => {
    mockedGet.mockResolvedValue(reply())
    const { unmount } = renderNotice('acct-dismiss-a')
    fireEvent.click(await screen.findByRole('button', { name: 'Dismiss auto-reply line' }))
    unmount()

    renderNotice('acct-dismiss-b')

    expect(await screen.findByText('Auto-reply on')).toBeInTheDocument()
  })
})
