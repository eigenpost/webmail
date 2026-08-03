import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { AccountDetailView } from '@/components/account-detail-view'
import { ApiError } from '@/lib/api'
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
    removeAccount: vi.fn(),
    updateAccountCredentials: vi.fn(),
  }
})

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { removeAccount } from '@/lib/api'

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

function renderAt(accountId: string) {
  return render(
    <MemoryRouter initialEntries={[`/accounts/${accountId}`]}>
      <Routes>
        <Route path="/accounts/:accountId" element={<AccountDetailView />} />
        <Route path="/settings" element={<div>Settings screen</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('AccountDetailView', () => {
  beforeEach(() => {
    vi.mocked(removeAccount).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows the account identity and status badges', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('acct-1')

    expect(screen.getByText('alice@example.com')).toBeInTheDocument()
    expect(screen.getByText('primary')).toBeInTheDocument()
    expect(screen.getByText('active')).toBeInTheDocument()
  })

  it('shows a not-found message for an unknown account id', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('does-not-exist')

    expect(screen.getByText(/no longer exists/i)).toBeInTheDocument()
  })

  it('disables removal for the primary account', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('acct-1')

    expect(screen.getByRole('button', { name: /remove account/i })).toBeDisabled()
  })

  it('offers Switch to this account only when not already active', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('acct-2')

    expect(screen.getByRole('button', { name: /switch to this account/i })).toBeInTheDocument()
  })

  it('removes a non-primary account, switches away if it was active, and returns to settings', async () => {
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(
      makeSessionResult({ activeAccountId: 'acct-2', setActiveAccountId }),
    )

    renderAt('acct-2')
    fireEvent.click(screen.getByRole('button', { name: /remove account/i }))

    await waitFor(() => expect(removeAccount).toHaveBeenCalledWith('acct-2'))
    expect(setActiveAccountId).toHaveBeenCalledWith('acct-1')
    expect(await screen.findByText('Settings screen')).toBeInTheDocument()
  })

  it('shows an error and stays put when removal fails', async () => {
    vi.mocked(removeAccount).mockRejectedValueOnce(
      new ApiError({ status: 500, code: 'invalid_request', message: 'boom' }),
    )
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('acct-2')
    fireEvent.click(screen.getByRole('button', { name: /remove account/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('boom'))
  })

  it('opens the update-credentials dialog', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'needs_update' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderAt('acct-1')
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    expect(screen.getByRole('heading', { name: /update credentials/i })).toBeInTheDocument()
  })
})
