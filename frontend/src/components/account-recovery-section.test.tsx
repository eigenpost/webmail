import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AccountRecoverySection } from '@/components/account-recovery-section'
import { ApiError } from '@/lib/api'
import type { UseRecoveryActionsResult } from '@/hooks/use-recovery-actions'

vi.mock('@/hooks/use-recovery-actions', () => ({
  useRecoveryActions: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    adminDisableTwoFactor: vi.fn(),
  }
})

import { useRecoveryActions } from '@/hooks/use-recovery-actions'
import { adminDisableTwoFactor } from '@/lib/api'

const mockedUseRecoveryActions = vi.mocked(useRecoveryActions)

function makeActionsResult(overrides: Partial<UseRecoveryActionsResult>): UseRecoveryActionsResult {
  return {
    data: [],
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

describe('AccountRecoverySection', () => {
  beforeEach(() => {
    vi.mocked(adminDisableTwoFactor).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders inline with a User ID field and disable action', () => {
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({}))

    render(<AccountRecoverySection />)

    expect(screen.getByRole('heading', { name: 'Recovery' })).toBeInTheDocument()
    expect(screen.getByLabelText('User ID')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /disable two-factor authentication/i })).toBeDisabled()
  })

  it('disables two-factor for the entered user ID and refetches the history', async () => {
    vi.mocked(adminDisableTwoFactor).mockResolvedValueOnce(undefined)
    const refetch = vi.fn()
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({ refetch }))

    render(<AccountRecoverySection />)
    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-42' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(adminDisableTwoFactor).toHaveBeenCalledWith('user-42'))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/disabled for user-42/i))
    expect(refetch).toHaveBeenCalled()
  })

  it('shows a generic not-found error without disabling anything', async () => {
    vi.mocked(adminDisableTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 404, code: 'not_found', message: 'nope' }),
    )
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({}))

    render(<AccountRecoverySection />)
    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'ghost' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/no such person/i))
  })

  it('renders the recovery action history table when actions exist', () => {
    mockedUseRecoveryActions.mockReturnValue(
      makeActionsResult({
        data: [
          {
            id: 'action-1',
            administratorUserId: 'admin-1',
            affectedUserId: 'user-42',
            action: 'disable_2fa',
            createdAt: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    )

    render(<AccountRecoverySection />)

    expect(screen.getByText('admin-1')).toBeInTheDocument()
    expect(screen.getByText('user-42')).toBeInTheDocument()
    expect(screen.getByText('disable_2fa')).toBeInTheDocument()
  })

  it('shows a distinct message when the caller lacks administrator privileges', () => {
    mockedUseRecoveryActions.mockReturnValue(
      makeActionsResult({
        data: null,
        error: new ApiError({ status: 403, code: 'administrator_required', message: 'nope' }),
      }),
    )

    render(<AccountRecoverySection />)

    expect(screen.getByRole('alert')).toHaveTextContent(/do not have administrator privileges/i)
  })
})
