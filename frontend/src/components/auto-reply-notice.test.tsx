/**
 * The mail screen's auto-reply line (specs/023 contracts/ui.md "Mail screen"). Dismissals live
 * in a module-level Set for the life of the page, so every case uses its own account id.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AutoReplyNotice } from '@/components/auto-reply-notice'
import type { AutoReply } from '@/lib/api-types'
import { formatCalendarDay } from '@/lib/format-date'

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

function renderNotice(accountId: string) {
  return render(
    <MemoryRouter initialEntries={['/mail/acct/INBOX']}>
      <AutoReplyNotice accountId={accountId} />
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

    expect(await screen.findByRole('status')).toHaveTextContent(/^Auto-reply on/)
    expect(mockedGet.mock.calls[0][0]).toBe('acct-on')
    expect(screen.getByRole('button', { name: 'Settings' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeInTheDocument()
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
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByText(/Auto-reply/)).not.toBeInTheDocument()
  })

  it('shows nothing when the request fails', async () => {
    mockedGet.mockRejectedValue(new Error('offline'))
    renderNotice('acct-failed')

    await settled()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('Settings goes to /settings/auto-reply', async () => {
    mockedGet.mockResolvedValue(reply())
    renderNotice('acct-settings')

    fireEvent.click(await screen.findByRole('button', { name: 'Settings' }))

    expect(screen.getByTestId('location')).toHaveTextContent(/^\/settings\/auto-reply$/)
  })

  it('Dismiss hides the line, keeps the auto-reply running, and it stays hidden after a remount', async () => {
    mockedGet.mockResolvedValue(reply())
    const { unmount } = renderNotice('acct-dismissed')

    fireEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))

    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(saveAutoReply).not.toHaveBeenCalled()

    unmount()
    mockedGet.mockClear()
    renderNotice('acct-dismissed')

    await settled()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('Dismiss is per account', async () => {
    mockedGet.mockResolvedValue(reply())
    const { unmount } = renderNotice('acct-dismiss-a')
    fireEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
    unmount()

    renderNotice('acct-dismiss-b')

    expect(await screen.findByRole('status')).toHaveTextContent(/^Auto-reply on/)
  })
})
