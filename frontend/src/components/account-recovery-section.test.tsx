import { render as rtlRender, screen, fireEvent, waitFor, type RenderOptions } from '@testing-library/react'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@/components/notice-host'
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

/** Every render sits inside the app-level provider, as in the app. */
function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

/** The bottom message: the notice with a Dismiss button. */
function findBottomMessage(role: 'status' | 'alert') {
  return screen
    .queryAllByRole(role)
    .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
}

async function expectBottomMessage(role: 'status' | 'alert', tone: string, text: string) {
  const notice = await waitFor(() => {
    const found = findBottomMessage(role)
    if (found === undefined) throw new Error(`no bottom message with role ${role}`)
    return found
  })
  expect(notice).toHaveAttribute('data-tone', tone)
  expect(notice.textContent).toBe(text)
}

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
    await expectBottomMessage('status', 'success', 'Two-factor authentication disabled for user-42')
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
    expect(findBottomMessage('alert')).toBeUndefined()
  })

  it('reports administrator_required as "Administrator only" in the bottom message', async () => {
    vi.mocked(adminDisableTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 403, code: 'administrator_required', message: 'nope' }),
    )
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({}))

    render(<AccountRecoverySection />)
    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-42' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await expectBottomMessage('alert', 'danger', 'Administrator only')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
  })

  it('reports other failures with the server message in the bottom message', async () => {
    vi.mocked(adminDisableTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 500, code: 'invalid_request', message: 'boom' }),
    )
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({}))

    render(<AccountRecoverySection />)
    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-42' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await expectBottomMessage('alert', 'danger', 'boom')
  })

  it('falls back to "Could not disable two-factor authentication" without a server message', async () => {
    vi.mocked(adminDisableTwoFactor).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    mockedUseRecoveryActions.mockReturnValue(makeActionsResult({}))

    render(<AccountRecoverySection />)
    fireEvent.change(screen.getByLabelText('User ID'), { target: { value: 'user-42' } })
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await expectBottomMessage('alert', 'danger', 'Could not disable two-factor authentication')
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
