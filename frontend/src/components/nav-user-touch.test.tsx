import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'
import { NavUser } from '@/components/nav-user'
import { SidebarProvider } from '@eigenpost/ui/components/sidebar'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { ShortcutsContext } from '@/context/shortcuts-context'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@eigenpost/ui/hooks/use-touch', () => ({ useTouch: () => true }))
vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/lib/push', () => ({ signOutDevice: vi.fn(() => Promise.resolve()) }))

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'

function session(): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
}

function renderFooter(requestAccountSwitch = vi.fn()) {
  render(
    <SidebarProvider>
      <MemoryRouter>
        <ShortcutsContext value={vi.fn()}>
          <AccountSwitchContext value={requestAccountSwitch}>
            <NavUser />
          </AccountSwitchContext>
        </ShortcutsContext>
      </MemoryRouter>
    </SidebarProvider>,
  )
  return { requestAccountSwitch }
}

describe('NavUser on touch', () => {
  beforeEach(() => {
    vi.mocked(useSession).mockReturnValue(session())
    vi.mocked(useAccounts).mockReturnValue({
      data: [
        { id: 'acct-1', imapUsername: 'alice@example.org', isPrimary: true, credentialStatus: 'ok' },
        { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
      ],
      error: null,
      loading: false,
      refetch: vi.fn(),
    })
  })

  it('shows a two-line row with the name and the address, and no dropdown', () => {
    renderFooter()
    const row = screen.getByRole('button', { name: 'Alice' })
    expect(row).toHaveTextContent('Alice')
    expect(row).toHaveTextContent('alice@example.org')
    fireEvent.click(row)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('expands in place with the other accounts, Add account, Settings and Sign out set apart', async () => {
    renderFooter()
    const row = screen.getByRole('button', { name: 'Alice' })
    fireEvent.click(row)
    await waitFor(() => expect(row).toHaveAttribute('aria-expanded', 'true'))

    const labels = screen.getAllByRole('button').map((button) => button.textContent)
    // The current account is the row itself; the list names only the ones to switch to.
    expect(labels.filter((label) => label?.includes('alice@example.org'))).toHaveLength(1)
    expect(screen.getByRole('button', { name: /bob@example\.com/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Add another account…' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Settings' })).toBeInTheDocument()
    const signOut = screen.getByRole('button', { name: 'Sign out' })
    expect(signOut.previousElementSibling).toHaveAttribute('data-slot', 'separator')
    expect(screen.queryByText('Keyboard shortcuts')).not.toBeInTheDocument()
  })

  it('switches account from the expanded list', async () => {
    const { requestAccountSwitch } = renderFooter()
    fireEvent.click(screen.getByRole('button', { name: 'Alice' }))
    fireEvent.click(await screen.findByRole('button', { name: /bob@example\.com/ }))
    expect(requestAccountSwitch).toHaveBeenCalledWith('acct-2')
  })
})
