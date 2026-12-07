/** Users: making and stopping administrators (never the last), two-factor off, signing out everywhere. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, adminDisableTwoFactor, getSession, listDomains, listUsers, setAdministrator, signOutUser } from '@eigenpost/api'
import type { AdminUser } from '@eigenpost/api/types'
import { domain, pageLocation, renderPage } from '@/test-render'
import { UsersSection } from '@/sections/users-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const ALICE: AdminUser = { id: 'u1', address: 'alice@example.org', administrator: true, twoFactor: true, createdAt: '2026-01-05T00:00:00Z' }
const BOB: AdminUser = { id: 'u2', address: 'bob@example.org', administrator: false, twoFactor: false, createdAt: '2026-02-05T00:00:00Z' }
const CAROL: AdminUser = { id: 'u3', address: 'carol@example.net', administrator: false, twoFactor: true, createdAt: '2026-03-05T00:00:00Z' }

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(getSession).mockResolvedValue({ userId: 'u1', isAdministrator: true, twoFactorEnabled: true, accessToken: 't', accessTokenExpiresAt: '2099-01-01T00:00:00Z' })
  vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
  vi.mocked(listUsers).mockResolvedValue([ALICE, BOB, CAROL])
})

async function act(user: ReturnType<typeof setup>, address: string, item: string) {
  await user.click(await screen.findByRole('button', { name: `Actions for ${address}` }))
  await user.click(await screen.findByRole('menuitem', { name: item }))
  return screen.findByRole('alertdialog')
}

describe('Users', () => {
  it('lists everyone with role, two-factor and the year they joined, marking oneself', async () => {
    renderPage(<UsersSection />, '/users')
    const table = await screen.findByRole('table', { name: 'Users' })
    const alice = within(table).getAllByRole('row').find((row) => row.textContent?.includes('alice@example.org'))!
    expect(within(alice).getByText('Administrator')).toBeInTheDocument()
    expect(within(alice).getByText('You')).toBeInTheDocument()
    expect(within(alice).getByText(/2026/)).toBeInTheDocument()
  })

  it('filters by role, kept in the address', async () => {
    const user = setup()
    renderPage(<UsersSection />, '/users')
    await user.click(await screen.findByRole('radio', { name: 'Administrators (1)' }))
    expect(pageLocation().searchParams.get('role')).toBe('administrators')
    const table = screen.getByRole('table', { name: 'Users' })
    expect(within(table).queryByText('bob@example.org')).not.toBeInTheDocument()
    expect(within(table).getByText('alice@example.org')).toBeInTheDocument()
  })

  it('shows only the chosen domain’s people', async () => {
    renderPage(<UsersSection />, '/users?domain=example.net')
    const table = await screen.findByRole('table', { name: 'Users' })
    expect(within(table).getByText('carol@example.net')).toBeInTheDocument()
    expect(within(table).queryByText('bob@example.org')).not.toBeInTheDocument()
  })

  it('makes someone an administrator after asking', async () => {
    const user = setup()
    vi.mocked(setAdministrator).mockResolvedValue(undefined)
    renderPage(<UsersSection />, '/users')
    const dialog = await act(user, 'bob@example.org', 'Make administrator')
    expect(dialog).toHaveAccessibleName('Make bob@example.org an administrator?')
    await user.click(within(dialog).getByRole('button', { name: 'Make administrator' }))
    await waitFor(() => expect(setAdministrator).toHaveBeenCalledWith('u2', true))
  })

  it('refuses to remove the last administrator, saying why', async () => {
    const user = setup()
    vi.mocked(setAdministrator).mockRejectedValue(new ApiError({ status: 409, code: 'last_administrator', message: 'last administrator' }))
    renderPage(<UsersSection />, '/users')
    const dialog = await act(user, 'alice@example.org', 'Remove administrator')
    // Removing one's own role warns first.
    expect(within(dialog).getByText('You lose access to this app.')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Remove administrator' }))
    expect(await within(dialog).findByText('There must be at least one administrator.')).toBeInTheDocument()
    expect(setAdministrator).toHaveBeenCalledWith('u1', false)
  })

  it('turns off a person’s two-factor; offers it disabled, with the reason, when already off', async () => {
    const user = setup()
    vi.mocked(adminDisableTwoFactor).mockResolvedValue(undefined)
    renderPage(<UsersSection />, '/users')
    await user.click(await screen.findByRole('button', { name: 'Actions for bob@example.org' }))
    const off = await screen.findByRole('menuitem', { name: /Turn off two-factor/ })
    expect(off).toHaveAttribute('aria-disabled', 'true')
    expect(within(off).getByText('Two-factor is off')).toBeInTheDocument()
    await user.keyboard('{Escape}')

    const dialog = await act(user, 'carol@example.net', 'Turn off two-factor')
    await user.click(within(dialog).getByRole('button', { name: 'Turn off two-factor' }))
    await waitFor(() => expect(adminDisableTwoFactor).toHaveBeenCalledWith('u3'))
  })

  it('signs someone out everywhere', async () => {
    const user = setup()
    vi.mocked(signOutUser).mockResolvedValue(undefined)
    renderPage(<UsersSection />, '/users')
    const dialog = await act(user, 'bob@example.org', 'Sign out everywhere')
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }))
    await waitFor(() => expect(signOutUser).toHaveBeenCalledWith('u2'))
  })

  it('signing oneself out everywhere says this session ends too', async () => {
    const user = setup()
    renderPage(<UsersSection />, '/users')
    // The session's own id must be known before the row is marked as oneself.
    await screen.findByText('You')
    const dialog = await act(user, 'alice@example.org', 'Sign out everywhere')
    expect(within(dialog).getByText('This session ends too.')).toBeInTheDocument()
  })
})
