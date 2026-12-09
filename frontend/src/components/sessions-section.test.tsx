/** Settings → Security → Signed in: "Sign out everywhere else", moved here from the sign-ins history. */
import { fireEvent, render as rtlRender, screen, waitFor, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { MySession } from '@eigenpost/api/types'
import { SessionsSection } from '@/components/sessions-section'
import { endOtherSessions, listMySessions } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMySessions: vi.fn(), endOtherSessions: vi.fn(), endSession: vi.fn() }
})

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

let nextID = 0
function session(overrides: Partial<MySession> = {}): MySession {
  nextID += 1
  return {
    id: `s${nextID}`,
    device: 'Firefox on Linux',
    lastAddress: '192.0.2.10',
    lastActiveAt: '2026-11-30T09:00:00Z',
    createdAt: '2026-11-29T09:00:00Z',
    current: false,
    ...overrides,
  }
}

function endButton() {
  return screen.getByRole('button', { name: 'Sign out everywhere else' })
}

beforeEach(() => {
  vi.mocked(listMySessions).mockReset()
  vi.mocked(endOtherSessions).mockReset()
})

describe('SessionsSection, sign out everywhere else', () => {
  it('is disabled when this is the only session', async () => {
    vi.mocked(listMySessions).mockResolvedValue([session({ current: true })])
    render(<SessionsSection />)

    await screen.findByText('This device')
    expect(endButton()).toHaveAttribute('aria-disabled', 'true')
    expect(endButton()).toHaveAttribute('aria-description', 'No other sessions')
    fireEvent.click(endButton())
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('stays offered when the list could not be loaded', async () => {
    vi.mocked(listMySessions).mockRejectedValue(new Error('offline'))
    render(<SessionsSection />)

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(endButton()).not.toHaveAttribute('aria-disabled', 'true')
    expect(endButton()).not.toHaveAttribute('aria-description')
  })

  it('confirms, ends the other sessions, says how many and then has none left', async () => {
    vi.mocked(listMySessions).mockResolvedValue([session({ current: true }), session({ device: 'Safari on iOS' })])
    vi.mocked(endOtherSessions).mockResolvedValue(2)
    render(<SessionsSection />)

    await screen.findByText('This device')
    fireEvent.click(endButton())
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Sign out everywhere else?')).toBeInTheDocument()
    expect(endOtherSessions).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Sign out' }))

    expect(await screen.findByText('Signed out 2 other sessions')).toBeInTheDocument()
    expect(endOtherSessions).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(endButton()).toHaveAttribute('aria-description', 'No other sessions'))
    expect(screen.queryByText('Safari on iOS')).not.toBeInTheDocument()
  })

  it('does nothing when the confirmation is cancelled', async () => {
    vi.mocked(listMySessions).mockResolvedValue([session({ current: true }), session()])
    render(<SessionsSection />)

    await screen.findByText('This device')
    fireEvent.click(endButton())
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(endOtherSessions).not.toHaveBeenCalled()
  })
})
