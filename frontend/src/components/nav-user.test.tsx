import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { NavUser } from '@/components/nav-user'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { SidebarProvider } from '@eigenpost/ui/components/sidebar'
import type { UseAccountsResult } from '@/hooks/use-accounts'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    logout: vi.fn(),
  }
})

vi.mock('@/lib/push', () => ({
  signOutDevice: vi.fn(() => Promise.resolve()),
}))

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { logout } from '@/lib/api'
import { signOutDevice } from '@/lib/push'

const mockedUseAccounts = vi.mocked(useAccounts)
const mockedUseSession = vi.mocked(useSession)

function makeAccountsResult(overrides: Partial<UseAccountsResult>): UseAccountsResult {
  return {
    data: [],
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

function renderNavUser() {
  return render(
    <SidebarProvider>
      <MemoryRouter initialEntries={['/']}>
        <Routes>
          <Route path="/" element={<NavUser />} />
          <Route path="/settings" element={<div>Settings screen</div>} />
          <Route path="/settings/accounts/:accountId" element={<div>Account detail screen</div>} />
        </Routes>
      </MemoryRouter>
    </SidebarProvider>,
  )
}

function openMenu() {
  fireEvent.click(screen.getByRole('button', { name: /alice/i }))
}

async function openSwitchAccountSubmenu() {
  const trigger = screen.getByRole('menuitem', { name: /switch account/i })
  fireEvent.click(trigger)
  await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'true'))
}

describe('NavUser', () => {
  beforeEach(() => {
    vi.mocked(logout).mockReset()
    vi.mocked(signOutDevice).mockReset().mockResolvedValue(undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows a display name derived from the active account email', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: true, twoFactorEnabled: false },
        activeAccountId: 'acct-1',
      }),
    )

    renderNavUser()
    openMenu()

    expect(screen.getAllByText('Alice').length).toBeGreaterThan(0)
    expect(screen.getAllByText('alice@example.com').length).toBeGreaterThan(0)
  })

  it('navigates to the account detail page when the current-account card is clicked', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /Alice/ }))

    expect(screen.getByText('Account detail screen')).toBeInTheDocument()
  })

  it('lists other accounts (derived name + email) inside the Switch account submenu and switches on click', async () => {
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'bob.jones@example.org', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    renderNavUser()
    openMenu()
    await openSwitchAccountSubmenu()

    expect(screen.getByText('Bob Jones')).toBeInTheDocument()
    fireEvent.click(screen.getByText('bob.jones@example.org'))

    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
  })

  it('inside a mailbox, switching goes through its requestAccountSwitch', async () => {
    const setActiveAccountId = vi.fn()
    const requestAccountSwitch = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    render(
      <SidebarProvider>
        <MemoryRouter initialEntries={['/']}>
          <AccountSwitchContext value={requestAccountSwitch}>
            <NavUser />
          </AccountSwitchContext>
        </MemoryRouter>
      </SidebarProvider>,
    )
    openMenu()
    await openSwitchAccountSubmenu()
    fireEvent.click(screen.getByText('bob@example.com'))

    expect(requestAccountSwitch).toHaveBeenCalledWith('acct-2')
    expect(setActiveAccountId).not.toHaveBeenCalled()
  })

  it('flags an other account with credentialStatus needs_update in the submenu', async () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'needs_update' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    await openSwitchAccountSubmenu()

    expect(screen.getByText('needs update')).toBeInTheDocument()
  })

  it('opens the add-account dialog from the submenu', async () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    await openSwitchAccountSubmenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /add another account/i }))

    expect(screen.getByRole('heading', { name: 'Add account' })).toBeInTheDocument()
  })

  it('navigates to /settings from the menu', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /settings/i }))

    expect(screen.getByText('Settings screen')).toBeInTheDocument()
  })

  it('signs out and clears the session even if the request fails', async () => {
    const failure = new Error('offline')
    vi.mocked(logout).mockRejectedValueOnce(failure)
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const setUnauthenticated = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setUnauthenticated }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /sign out/i }))

    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalled())
    expect(warn).toHaveBeenCalledWith(expect.any(String), failure)
  })

  it('ends push on this device before the session', async () => {
    let finishPush = () => {}
    vi.mocked(signOutDevice).mockReturnValueOnce(
      new Promise<void>((resolve) => {
        finishPush = resolve
      }),
    )
    vi.mocked(logout).mockResolvedValueOnce(undefined)
    const setUnauthenticated = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setUnauthenticated }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /sign out/i }))

    await waitFor(() => expect(signOutDevice).toHaveBeenCalledTimes(1))
    expect(logout).not.toHaveBeenCalled()
    finishPush()
    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalled())
    expect(logout).toHaveBeenCalledTimes(1)
  })
})
