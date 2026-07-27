import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AccountSwitcher } from '@/components/account-switcher'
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
import { removeAccount, updateAccountCredentials } from '@/lib/api'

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

describe('AccountSwitcher', () => {
  beforeEach(() => {
    vi.mocked(removeAccount).mockReset()
    vi.mocked(updateAccountCredentials).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders the account list with primary and active indicators', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))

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

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))
    fireEvent.click(screen.getByText('alice@hobby.example'))

    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
  })

  it('disables the remove action for the primary account', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))

    expect(screen.getByRole('button', { name: /remove/i })).toBeDisabled()
  })

  it('removes a non-primary account and refetches', async () => {
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const refetch = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' },
        ],
        refetch,
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))

    const removeButtons = screen.getAllByRole('button', { name: /remove/i })
    // First remove button belongs to the primary (disabled); second to the non-primary.
    fireEvent.click(removeButtons[1])

    await waitFor(() => expect(removeAccount).toHaveBeenCalledWith('acct-2'))
    await waitFor(() => expect(refetch).toHaveBeenCalled())
  })

  it('flags an account with credentialStatus needs_update distinctly and offers an update action', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'needs_update' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))

    expect(screen.getByText('needs update')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /update credentials/i })).toBeInTheDocument()
  })

  it('opens the credential-update dialog for a flagged account and refetches on success', async () => {
    vi.mocked(updateAccountCredentials).mockResolvedValueOnce(undefined)
    const refetch = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'needs_update' },
        ],
        refetch,
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    render(<AccountSwitcher />)
    fireEvent.click(screen.getByRole('button', { name: 'Accounts' }))
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    expect(screen.getByRole('heading', { name: /update credentials/i })).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Host'), { target: { value: 'mail.hobby.example' } })
    fireEvent.change(screen.getByLabelText('Port'), { target: { value: '993' } })
    fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'alice@hobby.example' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'correct-new-password' } })
    const updateButtons = screen.getAllByRole('button', { name: /update credentials/i })
    fireEvent.click(updateButtons[updateButtons.length - 1])

    await waitFor(() => expect(updateAccountCredentials).toHaveBeenCalledWith('acct-2', expect.anything()))
    await waitFor(() => expect(refetch).toHaveBeenCalled())
  })
})
