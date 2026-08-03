import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { AccountSettingsSection } from '@/components/account-settings-section'
import type { UseAccountsResult } from '@/hooks/use-accounts'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'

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
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

function renderSection() {
  return render(
    <MemoryRouter initialEntries={['/settings']}>
      <Routes>
        <Route path="/settings" element={<AccountSettingsSection />} />
        <Route path="/accounts/:accountId" element={<div>Account detail screen</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('AccountSettingsSection', () => {
  it('renders with primary and active indicators', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection()

    expect(screen.getByText('alice@example.com')).toBeInTheDocument()
    expect(screen.getByText('alice@hobby.example')).toBeInTheDocument()
    expect(screen.getByText('primary')).toBeInTheDocument()
    expect(screen.getByText('active')).toBeInTheDocument()
  })

  it('switches the active account when a non-active row is clicked', () => {
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    renderSection()
    fireEvent.click(screen.getByText('alice@hobby.example'))

    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
  })

  it('flags an account with credentialStatus needs_update distinctly', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'needs_update' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection()

    expect(screen.getByText('needs update')).toBeInTheDocument()
  })

  it('links each row to its account detail page via Manage', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection()
    fireEvent.click(screen.getByRole('link', { name: /manage/i }))

    expect(screen.getByText('Account detail screen')).toBeInTheDocument()
  })

  it('opens the add-account dialog', () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: [] }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: null }))

    renderSection()
    fireEvent.click(screen.getByRole('button', { name: /add account/i }))

    expect(screen.getByRole('heading', { name: 'Add account' })).toBeInTheDocument()
  })
})
