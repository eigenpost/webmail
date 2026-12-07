/** Settings → Security → Sign-ins. */
import { fireEvent, render as rtlRender, screen, waitFor, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { MySignIn } from '@eigenpost/api/types'
import { SignInsSection } from '@/components/sign-ins-section'
import { endOtherSessions, listMySignIns } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMySignIns: vi.fn(), endOtherSessions: vi.fn() }
})

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

function signIn(overrides: Partial<MySignIn> = {}): MySignIn {
  return {
    at: '2026-11-30T09:00:00Z',
    result: 'ok',
    clientAddress: '192.0.2.10',
    device: 'Firefox on Linux',
    current: false,
    ...overrides,
  }
}

function endButton() {
  return screen.getByRole('button', { name: 'Sign out everywhere else' })
}

beforeEach(() => {
  vi.mocked(listMySignIns).mockReset()
  vi.mocked(endOtherSessions).mockReset()
})

describe('SignInsSection', () => {
  it('lists sign-ins, marks this device and shows failures as badges', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([
      signIn({ current: true, device: 'Firefox on Linux' }),
      signIn({ result: 'wrong_password', device: 'Chrome on Windows', clientAddress: '198.51.100.7' }),
      signIn({ result: 'two_factor_failed', device: '' }),
    ])
    render(<SignInsSection />)

    const rows = await screen.findAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(within(rows[0]).getByText('Firefox on Linux')).toBeInTheDocument()
    expect(within(rows[0]).getByText('This device')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Wrong password')).toBeInTheDocument()
    expect(within(rows[1]).getByText('198.51.100.7')).toBeInTheDocument()
    expect(within(rows[1]).queryByText('This device')).not.toBeInTheDocument()
    expect(within(rows[2]).getByText('Unknown device')).toBeInTheDocument()
    expect(within(rows[2]).getByText('Two-factor failed')).toBeInTheDocument()
  })

  it('disables Sign out everywhere else when no other sign-in succeeded', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([
      signIn({ current: true }),
      signIn({ result: 'wrong_password' }),
    ])
    render(<SignInsSection />)

    await screen.findByText('This device')
    expect(endButton()).toHaveAttribute('aria-disabled', 'true')
    expect(endButton()).toHaveAttribute('aria-description', 'No other sessions')
    fireEvent.click(endButton())
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('keeps the action offered when this session has no row', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([])
    render(<SignInsSection />)

    expect(await screen.findByText('No sign-ins')).toBeInTheDocument()
    expect(endButton()).not.toHaveAttribute('aria-disabled', 'true')
    expect(endButton()).not.toHaveAttribute('aria-description')
  })

  it('confirms, ends the other sessions, says how many and then has none left', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([signIn({ current: true }), signIn()])
    vi.mocked(endOtherSessions).mockResolvedValue(2)
    render(<SignInsSection />)

    await screen.findByText('This device')
    fireEvent.click(endButton())
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Sign out everywhere else?')).toBeInTheDocument()
    expect(endOtherSessions).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Sign out' }))

    expect(await screen.findByText('Signed out 2 other sessions')).toBeInTheDocument()
    expect(endOtherSessions).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(endButton()).toHaveAttribute('aria-description', 'No other sessions'))
  })

  it('does nothing when the confirmation is cancelled', async () => {
    vi.mocked(listMySignIns).mockResolvedValue([signIn({ current: true }), signIn()])
    render(<SignInsSection />)

    await screen.findByText('This device')
    fireEvent.click(endButton())
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(endOtherSessions).not.toHaveBeenCalled()
  })
})
