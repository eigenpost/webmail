/** Settings → Junk. */
import { fireEvent, render as rtlRender, screen, waitFor } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { AccountListItem, JunkSettings } from '@eigenpost/api/types'
import { JunkSettingsSection } from '@/components/junk-settings-section'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { ApiError, getJunkSettings, putJunkSettings } from '@/lib/api'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getJunkSettings: vi.fn(), putJunkSettings: vi.fn() }
})

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

function settings(overrides: Partial<JunkSettings> = {}): JunkSettings {
  return { filter: 'normal', keepRefused: false, keepRejects: false, ...overrides }
}

/** Off either way a control here is turned off: natively, or kept focusable with `aria-disabled`. */
function isOff(element: HTMLElement): boolean {
  return element.hasAttribute('disabled') || element.getAttribute('aria-disabled') === 'true'
}

function save() {
  return screen.getByRole('button', { name: 'Save' })
}

beforeEach(() => {
  vi.mocked(getJunkSettings).mockReset()
  vi.mocked(putJunkSettings).mockReset()
  vi.mocked(useAccounts).mockReturnValue({ data: [ALICE], error: null, loading: false, refetch: vi.fn() })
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

describe('JunkSettingsSection', () => {
  it('offers three choices with the stored one picked', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings({ filter: 'strict' }))
    render(<JunkSettingsSection />)

    const radios = await screen.findAllByRole('radio')
    expect(radios).toHaveLength(3)
    expect(screen.getByRole('radio', { name: 'Off' })).not.toBeChecked()
    expect(screen.getByRole('radio', { name: 'Normal' })).not.toBeChecked()
    expect(screen.getByRole('radio', { name: 'Strict' })).toBeChecked()
    expect(getJunkSettings).toHaveBeenCalledWith('acct-1')
  })

  it('disables Never empty Refused while no copies are kept', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings())
    render(<JunkSettingsSection />)

    const keepCopy = await screen.findByRole('switch', { name: 'Keep a copy of refused mail' })
    const neverEmpty = screen.getByRole('switch', { name: 'Never empty Refused' })
    expect(keepCopy).not.toBeChecked()
    expect(neverEmpty).toHaveAttribute('aria-disabled', 'true')
    expect(neverEmpty).toHaveAttribute('aria-description', 'No copies are kept')
    fireEvent.click(neverEmpty)
    expect(neverEmpty).not.toBeChecked()

    fireEvent.click(keepCopy)
    expect(keepCopy).toBeChecked()
    // Without the reason the switch is rendered afresh, so it is found again.
    await waitFor(() => expect(isOff(screen.getByRole('switch', { name: 'Never empty Refused' }))).toBe(false))
    expect(screen.queryByText('No copies are kept')).not.toBeInTheDocument()
  })

  it('keeps Save disabled until something changes, then sends the settings', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings())
    vi.mocked(putJunkSettings).mockResolvedValue(undefined)
    render(<JunkSettingsSection />)

    await screen.findByRole('radio', { name: 'Normal' })
    expect(isOff(save())).toBe(true)

    fireEvent.click(screen.getByRole('radio', { name: 'Strict' }))
    expect(isOff(save())).toBe(false)
    fireEvent.click(screen.getByRole('radio', { name: 'Normal' }))
    expect(isOff(save())).toBe(true)

    fireEvent.click(screen.getByRole('radio', { name: 'Strict' }))
    fireEvent.click(screen.getByRole('switch', { name: 'Keep a copy of refused mail' }))
    fireEvent.click(screen.getByRole('switch', { name: 'Never empty Refused' }))
    fireEvent.click(save())

    await waitFor(() => expect(putJunkSettings).toHaveBeenCalledTimes(1))
    expect(putJunkSettings).toHaveBeenCalledWith('acct-1', { filter: 'strict', keepRefused: true, keepRejects: true })
    expect(await screen.findByText('Junk settings saved')).toBeInTheDocument()
    await waitFor(() => expect(isOff(save())).toBe(true))
  })

  it('sends Never empty as off once copies stop being kept', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings({ keepRefused: true, keepRejects: true }))
    vi.mocked(putJunkSettings).mockResolvedValue(undefined)
    render(<JunkSettingsSection />)

    fireEvent.click(await screen.findByRole('switch', { name: 'Keep a copy of refused mail' }))
    expect(screen.getByRole('switch', { name: 'Never empty Refused' })).not.toBeChecked()
    fireEvent.click(save())

    await waitFor(() =>
      expect(putJunkSettings).toHaveBeenCalledWith('acct-1', { filter: 'normal', keepRefused: false, keepRejects: false }),
    )
  })

  it('shows the section disabled, with the reason, off the bundled server', async () => {
    vi.mocked(getJunkSettings).mockRejectedValue(
      new ApiError({ status: 409, code: 'needs_bundled_server', message: 'needs the bundled server' }),
    )
    render(<JunkSettingsSection />)

    expect(await screen.findByText('Needs the bundled mail server')).toBeInTheDocument()
    for (const radio of screen.getAllByRole('radio')) {
      expect(radio).toBeDisabled()
      expect(radio).not.toBeChecked()
    }
    expect(isOff(screen.getByRole('switch', { name: 'Keep a copy of refused mail' }))).toBe(true)
    expect(save()).toHaveAttribute('aria-disabled', 'true')
    expect(save()).toHaveAttribute('aria-description', 'Needs the bundled mail server')
    fireEvent.click(save())
    expect(putJunkSettings).not.toHaveBeenCalled()
  })
})
