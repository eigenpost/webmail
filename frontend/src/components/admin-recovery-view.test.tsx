import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AdminRecoveryView } from '@/components/admin-recovery-view'
import { ApiError } from '@/lib/api'
import type { RecoveryActionRow } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    adminDisableTwoFactor: vi.fn(),
    listRecoveryActions: vi.fn(),
  }
})

import { adminDisableTwoFactor, listRecoveryActions } from '@/lib/api'

const mockedAdminDisableTwoFactor = vi.mocked(adminDisableTwoFactor)
const mockedListRecoveryActions = vi.mocked(listRecoveryActions)

const sampleActions: RecoveryActionRow[] = [
  {
    id: 'action-1',
    administratorUserId: 'admin-1',
    affectedUserId: 'user-1',
    action: 'disable_two_factor',
    createdAt: '2026-07-27T10:00:00Z',
  },
]

describe('AdminRecoveryView', () => {
  beforeEach(() => {
    mockedAdminDisableTwoFactor.mockReset()
    mockedListRecoveryActions.mockReset()
    mockedListRecoveryActions.mockResolvedValue([])
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('locates a person by user ID and disables their two-factor authentication', async () => {
    mockedAdminDisableTwoFactor.mockResolvedValueOnce(undefined)

    render(<AdminRecoveryView />)

    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-1' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(mockedAdminDisableTwoFactor).toHaveBeenCalledWith('user-1'))
    expect(screen.getByRole('status')).toHaveTextContent(/disabled for user-1/i)
  })

  it('renders the recovery-action history table', async () => {
    mockedListRecoveryActions.mockReset()
    mockedListRecoveryActions.mockResolvedValueOnce(sampleActions)

    render(<AdminRecoveryView />)

    await waitFor(() => expect(screen.getByText('admin-1')).toBeInTheDocument())
    expect(screen.getByText('user-1')).toBeInTheDocument()
    expect(screen.getByText('disable_two_factor')).toBeInTheDocument()
    expect(screen.getByText('2026-07-27T10:00:00Z')).toBeInTheDocument()
  })

  it('shows administrator_required handling for the disable action', async () => {
    mockedAdminDisableTwoFactor.mockRejectedValueOnce(
      new ApiError({ status: 403, code: 'administrator_required', message: 'not an administrator' }),
    )

    render(<AdminRecoveryView />)

    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-1' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent(/do not have administrator privileges/i),
    )
  })

  it('shows administrator_required handling for the history list', async () => {
    mockedListRecoveryActions.mockReset()
    mockedListRecoveryActions.mockRejectedValueOnce(
      new ApiError({ status: 403, code: 'administrator_required', message: 'not an administrator' }),
    )

    render(<AdminRecoveryView />)

    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent(/do not have administrator privileges/i),
    )
  })
})
