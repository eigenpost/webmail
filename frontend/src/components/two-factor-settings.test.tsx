import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TwoFactorSettings } from '@/components/two-factor-settings'
import { ApiError } from '@/lib/api'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('qrcode', () => ({
  default: {
    toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,fake-qr'),
  },
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    enrollTwoFactor: vi.fn(),
    verifyTwoFactor: vi.fn(),
    disableTwoFactor: vi.fn(),
    regenerateRecoveryCodes: vi.fn(),
  }
})

import { useSession } from '@/hooks/use-session'
import { disableTwoFactor, enrollTwoFactor, regenerateRecoveryCodes, verifyTwoFactor } from '@/lib/api'

const mockedUseSession = vi.mocked(useSession)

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

describe('TwoFactorSettings', () => {
  beforeEach(() => {
    vi.mocked(enrollTwoFactor).mockReset()
    vi.mocked(verifyTwoFactor).mockReset()
    vi.mocked(disableTwoFactor).mockReset()
    vi.mocked(regenerateRecoveryCodes).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders inline (no trigger/panel to open) starting from the inactive state', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)

    expect(screen.getByRole('heading', { name: 'Two-factor authentication' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /enable two-factor authentication/i })).toBeInTheDocument()
  })

  it('renders the QR code and text fallback after starting enrollment', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)
    fireEvent.click(screen.getByRole('button', { name: /enable two-factor authentication/i }))

    await waitFor(() => expect(screen.getByRole('img', { name: /qr code/i })).toBeInTheDocument())
    expect(screen.getByDisplayValue(provisioningUri)).toBeInTheDocument()
  })

  it('rejects a wrong verify code without activating', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    vi.mocked(verifyTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_code', message: 'wrong code' }),
    )
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ setTwoFactorEnabled }))

    render(<TwoFactorSettings />)
    fireEvent.click(screen.getByRole('button', { name: /enable two-factor authentication/i }))
    await waitFor(() => expect(screen.getByLabelText('Verification code')).toBeInTheDocument())

    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '000000' } })
    fireEvent.click(screen.getByRole('button', { name: /verify and enable/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/wasn't accepted/i))
    expect(setTwoFactorEnabled).not.toHaveBeenCalled()
    // Still shows the verify form, not the "active" state.
    expect(screen.getByLabelText('Verification code')).toBeInTheDocument()
  })

  it('displays recovery codes exactly once after a successful verify, never on a fresh mount', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    vi.mocked(verifyTwoFactor).mockResolvedValueOnce({ recoveryCodes: ['ABCD-1234', 'EFGH-5678'] })
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ setTwoFactorEnabled }))

    const { unmount } = render(<TwoFactorSettings />)
    fireEvent.click(screen.getByRole('button', { name: /enable two-factor authentication/i }))
    await waitFor(() => expect(screen.getByLabelText('Verification code')).toBeInTheDocument())

    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: /verify and enable/i }))

    await waitFor(() => expect(screen.getByText('ABCD-1234')).toBeInTheDocument())
    expect(screen.getByText('EFGH-5678')).toBeInTheDocument()
    expect(setTwoFactorEnabled).toHaveBeenCalledWith(true)

    // SC-009: leaving and returning (a fresh mount, e.g. navigating away from
    // /settings and back) must not re-show the same codes — there is no code path
    // that requests them again, and local component state is gone with the mount.
    unmount()
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true },
      }),
    )
    render(<TwoFactorSettings />)
    expect(screen.queryByText('ABCD-1234')).not.toBeInTheDocument()
  })

  it('shows regenerated recovery codes once when already active', async () => {
    vi.mocked(regenerateRecoveryCodes).mockResolvedValueOnce({ recoveryCodes: ['WXYZ-9999'] })
    mockedUseSession.mockReturnValue(makeSessionResult({ session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true } }))

    render(<TwoFactorSettings />)
    fireEvent.click(screen.getByRole('button', { name: /regenerate recovery codes/i }))

    await waitFor(() => expect(screen.getByText('WXYZ-9999')).toBeInTheDocument())
  })

  it('disable clears the enrolled state', async () => {
    vi.mocked(disableTwoFactor).mockResolvedValueOnce(undefined)
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true },
        setTwoFactorEnabled,
      }),
    )

    render(<TwoFactorSettings />)
    expect(screen.getByRole('button', { name: /disable two-factor authentication/i })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(setTwoFactorEnabled).toHaveBeenCalledWith(false))
    expect(screen.getByRole('button', { name: /enable two-factor authentication/i })).toBeInTheDocument()
  })
})
